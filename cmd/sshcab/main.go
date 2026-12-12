// Command sshcab runs the SSHCab server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/api"
	"github.com/amqq/SSHCab/internal/auth"
	"github.com/amqq/SSHCab/internal/backup"
	"github.com/amqq/SSHCab/internal/clientip"
	"github.com/amqq/SSHCab/internal/cluster"
	"github.com/amqq/SSHCab/internal/config"
	"github.com/amqq/SSHCab/internal/files"
	"github.com/amqq/SSHCab/internal/hostmetrics"
	"github.com/amqq/SSHCab/internal/logging"
	"github.com/amqq/SSHCab/internal/process"
	"github.com/amqq/SSHCab/internal/scripts"
	"github.com/amqq/SSHCab/internal/servers"
	"github.com/amqq/SSHCab/internal/settings"
	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/store/sqlite"
	"github.com/amqq/SSHCab/internal/telegram"
	"github.com/amqq/SSHCab/internal/templates"
	"github.com/amqq/SSHCab/internal/version"
	"github.com/amqq/SSHCab/web"
)

func main() {
	configPath := flag.String("config", "config.yaml", "path to the configuration file")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("sshcab %s (commit %s)\n", version.Version, version.Commit)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		stop() // a second Ctrl-C ends the process at once
	}()

	// run returns restart=true after a backup was restored. The server then
	// starts again in this process; login sessions and request blocking
	// survive, so the admin stays signed in.
	var shared *sharedState
	for {
		restart, err := run(ctx, *configPath, &shared)
		if err != nil {
			fmt.Fprintln(os.Stderr, "sshcab:", err)
			stop()
			os.Exit(1) //nolint:gocritic // stop() is called above
		}
		if !restart || ctx.Err() != nil {
			return
		}
	}
}

// sharedState is kept across in-process restarts.
type sharedState struct {
	sessions *auth.Sessions
	limiter  *auth.FailureLimiter
}

func run(parent context.Context, configPath string, shared **sharedState) (restart bool, err error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return false, err
	}
	log, logCloser, err := logging.New(cfg.Logging)
	if err != nil {
		return false, err
	}
	defer logCloser.Close()
	if *shared == nil {
		*shared = &sharedState{sessions: auth.NewSessions(cfg.Cache.MaxEntries), limiter: auth.NewFailureLimiter(cfg.Cache.MaxEntries)}
	}

	log.Info("starting SSHCab", "version", version.Version, "config", cfg.Path)
	if cfg.Auth.Password == "change-me" {
		log.Warn("auth.password is still the example value; change it in config.yaml")
	}
	if !cfg.Server.TLS.Enabled() && !cfg.CDN.Enabled {
		log.Warn("serving plain HTTP without a trusted proxy; use TLS or a TLS-terminating proxy in production")
	}

	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var restartOnce sync.Once
	restartFn := func() {
		restartOnce.Do(func() {
			log.Warn("restarting SSHCab")
			restart = true
			cancel()
		})
	}

	if err := backup.ApplyPending(backup.Paths{BackupsDir: cfg.Storage.BackupsDir, FilesDir: cfg.Storage.FilesDir,
		DBPath: cfg.Database.SQLite.Path}, log); err != nil {
		return false, err
	}

	db, err := sqlite.Open(ctx, cfg.Database.SQLite)
	if err != nil {
		return false, err
	}
	defer db.Close()
	// Background work and WebSocket handlers use the database: stop them
	// before it is closed (deferred calls run in reverse order).
	var bg, conns sync.WaitGroup
	defer func() {
		cancel()
		bg.Wait()
		waitTimeout(&conns, 10*time.Second, log)
	}()
	goBG := func(f func(context.Context)) {
		bg.Add(1)
		go func() { defer bg.Done(); f(ctx) }()
	}

	set, err := settings.NewService(ctx, db, cfg.SSH.MaxConnections, log)
	if err != nil {
		return false, err
	}

	mgr := sshx.NewManager(cfg.SSH.MaxConnections)
	metrics := hostmetrics.NewSampler(func() time.Duration { return set.Get().DashboardInterval.D() }, log)
	goBG(metrics.Run)

	srvSvc := servers.NewService(db, mgr, set, log)
	scriptSvc := scripts.NewService(db.Scripts())
	fileSvc := files.NewService(db.Files(), db.Processes(), cfg.Storage.FilesDir, log)
	tplSvc := templates.NewService(db)
	wireUsageChecks(fileSvc, scriptSvc, tplSvc)
	engine := process.New(process.Deps{Store: db, SSH: mgr, Servers: srvSvc, Settings: set, Files: fileSvc,
		Scripts: scriptSvc, Templates: tplSvc, TempDir: cfg.Storage.TempDir, Log: log})
	interrupted, err := engine.Recover(ctx)
	if err != nil {
		return false, err
	}
	defer engine.Shutdown(10 * time.Second)

	backups := backup.NewService(ctx, db, db.Files(), backup.Config{Dir: cfg.Storage.BackupsDir,
		FilesDir: cfg.Storage.FilesDir, AppVersion: version.Version, Processes: engine}, log)
	defer func() {
		cancel() // stop a backup being created, then wait for its cleanup
		backups.Wait()
	}()
	goBG(engine.RunRetention)

	clusterMgr := cluster.NewManager(api.ClusterBackend(db, srvSvc, mgr), cluster.Config{
		MaxServers:  func() int { return set.Get().ClusterMaxServers },
		IdleTimeout: func() time.Duration { return set.Get().TerminalIdleTimeout.D() },
		Log:         log,
	})
	defer clusterMgr.Shutdown()

	bot := telegram.New(telegram.Deps{Store: db, Engine: engine, Servers: srvSvc, Scripts: scriptSvc, Templates: tplSvc,
		Files: fileSvc, Settings: set, SSH: mgr, Metrics: metrics, Log: log, Version: version.Version})
	engine.OnFinish = bot.ProcessFinished // set before any process starts
	goBG(bot.Run)
	bot.Interrupted(interrupted)

	app := api.New(api.Deps{
		Config:    cfg,
		Store:     db,
		Settings:  set,
		Servers:   srvSvc,
		Scripts:   scriptSvc,
		Templates: tplSvc,
		Files:     fileSvc,
		Backups:   backups,
		Processes: engine,
		Cluster:   clusterMgr,
		Telegram:  bot,
		SSH:       mgr,
		Sessions:  (*shared).sessions,
		Tokens:    auth.NewTokens(db.APITokens()),
		Limiter:   (*shared).limiter,
		Metrics:   metrics,
		ClientIP:  &clientip.Resolver{Enabled: cfg.CDN.Enabled, Trusted: cfg.CDN.Prefixes, Headers: cfg.CDN.IPHeaders},
		Log:       log,
		UI:        web.Dist(),
		Restart:   restartFn,
		Context:   ctx,
		Conns:     &conns,
	})

	scheme := "http"
	if cfg.Server.TLS.Enabled() {
		scheme = "https"
	}
	log.Info("listening", "address", scheme+"://"+cfg.Server.Listen)

	err = app.Listen(cfg.Server.Listen, fiber.ListenConfig{
		ListenerNetwork:       fiber.NetworkTCP,
		CertFile:              cfg.Server.TLS.CertFile,
		CertKeyFile:           cfg.Server.TLS.KeyFile,
		DisableStartupMessage: true,
		GracefulContext:       ctx,
		ShutdownTimeout:       15 * time.Second,
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		return false, fmt.Errorf("http server: %w", err)
	}
	log.Info("SSHCab stopped")
	return restart, nil
}

// waitTimeout waits for wg, but at most d.
func waitTimeout(wg *sync.WaitGroup, d time.Duration, log *slog.Logger) {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
		log.Warn("some WebSocket connections did not close in time")
	}
}

// wireUsageChecks blocks deleting files and scripts that templates use.
func wireUsageChecks(f *files.Service, s *scripts.Service, t *templates.Service) {
	f.InUse = func(ctx context.Context, id int64) error {
		names, err := t.UsingFile(ctx, id)
		if err != nil {
			return err
		}
		if len(names) > 0 {
			return templates.InUseError("file", names)
		}
		return nil
	}
	s.InUse = func(ctx context.Context, id int64) error {
		names, err := t.UsingScript(ctx, id)
		if err != nil {
			return err
		}
		if len(names) > 0 {
			return templates.InUseError("script", names)
		}
		return nil
	}
}
