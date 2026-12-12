// Package api is SSHCab's HTTP layer: the JSON API under /api and the
// embedded admin panel.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/auth"
	"github.com/amqq/SSHCab/internal/backup"
	"github.com/amqq/SSHCab/internal/clientip"
	"github.com/amqq/SSHCab/internal/cluster"
	"github.com/amqq/SSHCab/internal/config"
	"github.com/amqq/SSHCab/internal/files"
	"github.com/amqq/SSHCab/internal/hostmetrics"
	"github.com/amqq/SSHCab/internal/process"
	"github.com/amqq/SSHCab/internal/scripts"
	"github.com/amqq/SSHCab/internal/servers"
	"github.com/amqq/SSHCab/internal/settings"
	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/store"
	"github.com/amqq/SSHCab/internal/telegram"
	"github.com/amqq/SSHCab/internal/templates"
)

// maxJSONBody limits JSON request bodies (TXT imports and keys included).
const maxJSONBody = 16 << 20

// csrfHeader must be present on every state-changing API request. Browsers
// do not let other sites set custom headers without a CORS preflight,
// which SSHCab never allows.
const csrfHeader = "X-Requested-With"
const csrfValue = "SSHCab"

// Deps are the services the API needs.
type Deps struct {
	Config    *config.Config
	Store     store.Store
	Settings  *settings.Service
	Servers   *servers.Service
	Scripts   *scripts.Service
	Templates *templates.Service
	Files     *files.Service
	Backups   *backup.Service
	Processes *process.Engine
	Cluster   *cluster.Manager
	Telegram  *telegram.Bot // may be nil
	SSH       *sshx.Manager
	Sessions  *auth.Sessions
	Tokens    *auth.Tokens
	Limiter   *auth.FailureLimiter
	Metrics   *hostmetrics.Sampler
	ClientIP  *clientip.Resolver
	Log       *slog.Logger
	UI        fs.FS // built admin panel (web/dist); may be empty
	// Restart stops the server and starts it again (used after a restore).
	// May be nil.
	Restart func()
	// Context ends when the server stops; open WebSockets are closed then.
	// May be nil.
	Context context.Context
	// Conns, if set, counts open WebSocket handlers so that the caller can
	// wait for them before closing the database.
	Conns *sync.WaitGroup
}

type server struct{ Deps }

const (
	localIP          = "client_ip"
	localToken       = "api_token" // set when the request authenticated with an API token
	localNoFailCount = "no_fail_count"
)

// New builds the Fiber application.
func New(d Deps) *fiber.App {
	s := &server{d}
	cfg := d.Config.Server
	app := fiber.New(fiber.Config{
		AppName:           "SSHCab",
		BodyLimit:         int(cfg.BodyLimit),
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		StreamRequestBody: true,
		ErrorHandler:      s.errorHandler,
	})

	app.Use(recover.New())
	app.Use(s.clientIPMiddleware)
	app.Use(securityHeaders)

	// rateLimit must wrap apiErrors so it sees the final status code.
	a := app.Group("/api", s.rateLimit, s.apiErrors)
	a.Get("/health", func(c fiber.Ctx) error { return c.JSON(fiber.Map{"status": "ok"}) })
	a.Post("/auth/login", s.csrfCheck, s.login)
	a.Get("/auth/me", s.me)

	p := a.Group("", s.requireSession, s.csrfCheck, s.restoreGate)
	p.Post("/auth/logout", s.logout)

	p.Get("/dashboard", s.dashboard)

	p.Get("/settings", s.getSettings)
	p.Put("/settings", s.updateSettings)
	p.Get("/telegram/status", func(c fiber.Ctx) error { return c.JSON(s.Telegram.Status()) })

	// API tokens are managed only from a panel login, so a leaked token
	// cannot create new tokens that outlive it.
	t := p.Group("/tokens", s.panelOnly)
	t.Get("", s.listTokens)
	t.Post("", s.createToken)
	t.Delete("/:id", s.deleteToken)

	// Backups contain every secret SSHCab stores, so they are managed only
	// from a panel login too.
	b := p.Group("/backups", s.panelOnly)
	b.Get("", s.listBackups)
	b.Post("", s.createBackup)
	b.Get("/estimate", s.backupEstimate)
	b.Get("/job", s.backupJob)
	b.Post("/restore", s.restoreBackup)
	b.Get("/:name/download", s.downloadBackup)
	b.Delete("/:name", s.deleteBackup)

	p.Get("/groups", s.listGroups)
	p.Post("/groups", s.createGroup)
	p.Put("/groups/:id", s.updateGroup)
	p.Delete("/groups/:id", s.deleteGroup)

	p.Get("/servers", s.listServers)
	p.Post("/servers", s.createServer)
	p.Get("/servers/import-format", s.importFormat)
	p.Post("/servers/import", s.importServers)
	p.Post("/servers/delete", s.deleteServers)
	p.Post("/servers/move", s.moveServers)
	p.Get("/servers/:id", s.getServer)
	p.Put("/servers/:id", s.updateServer)
	p.Delete("/servers/:id", s.deleteServer)
	p.Get("/servers/:id/credentials", s.panelOnly, s.serverCredentials) // plaintext secrets: no tokens
	p.Post("/servers/:id/reset-host-key", s.resetHostKey)
	p.Post("/servers/:id/system-info", s.refreshSystemInfo)
	p.Get("/servers/:id/fs/list", s.fsList)
	p.Get("/servers/:id/fs/download", s.fsDownload)
	p.Post("/servers/:id/fs/upload", s.fsUpload)
	p.Post("/servers/:id/fs/mkdir", s.fsMkdir)
	p.Post("/servers/:id/fs/rename", s.fsRename)
	p.Post("/servers/:id/fs/delete", s.fsDelete)

	p.Get("/logs", s.logs)
	p.Get("/servers/:id/terminal", s.wsGuard, s.terminalStream())
	p.Get("/servers/:id/monitor", s.wsGuard, s.monitorStream())
	p.Get("/cluster/ws", s.wsGuard, s.clusterOwner, s.clusterStream())
	p.Get("/servers/:id/operations", s.serverCompleted)
	p.Get("/servers/:id/active", s.serverActive)

	p.Get("/scripts", s.listScripts)
	p.Post("/scripts", s.createScript)
	p.Get("/scripts/:id", s.getScript)
	p.Put("/scripts/:id", s.updateScript)
	p.Delete("/scripts/:id", s.deleteScript)

	p.Get("/templates", s.listTemplates)
	p.Post("/templates", s.createTemplate)
	p.Get("/templates/:id", s.getTemplate)
	p.Put("/templates/:id", s.updateTemplate)
	p.Delete("/templates/:id", s.deleteTemplate)

	p.Get("/files", s.listFiles)
	p.Post("/files", s.uploadFile)
	p.Delete("/files/:id", s.deleteFile)
	p.Get("/files/:id/usage", s.fileUsage)
	p.Get("/files/:id/download", s.downloadFile)

	p.Get("/processes", s.listProcesses)
	p.Post("/processes", s.startProcess)
	p.Post("/processes/check/command", s.checkCommand)
	p.Post("/processes/check/upload", s.checkUpload)
	p.Post("/processes/delete", s.deleteProcesses)
	p.Get("/processes/:id", s.getProcess)
	p.Get("/processes/:id/targets", s.processTargets)
	p.Get("/processes/:id/targets/:tid", s.processTarget)
	p.Get("/processes/:id/groups", s.processGroups)
	p.Post("/processes/:id/cancel", s.cancelProcess)
	p.Delete("/processes/:id", s.deleteProcess)
	p.Get("/processes/:id/stream", s.wsGuard, s.processStream())

	a.Use(func(c fiber.Ctx) error { return fiber.NewError(fiber.StatusNotFound, "API endpoint not found") })

	app.Use(s.uiHandler())
	return app
}

// --- helpers ----------------------------------------------------------------

func readJSON(c fiber.Ctx, v any) error {
	if cl := c.Request().Header.ContentLength(); cl > maxJSONBody {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "request body is too large")
	}
	var r io.Reader
	if bs := c.Request().BodyStream(); bs != nil {
		r = io.LimitReader(bs, maxJSONBody+1)
	} else {
		r = bytes.NewReader(c.Body())
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "could not read request body")
	}
	if len(data) > maxJSONBody {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "request body is too large")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "request body is empty")
	}
	if err := json.Unmarshal(data, v); err != nil {
		var te *json.UnmarshalTypeError
		if errors.As(err, &te) && te.Field != "" {
			return apperr.Field(te.Field, "must be a "+te.Type.String())
		}
		return fiber.NewError(fiber.StatusBadRequest, "invalid JSON body")
	}
	return nil
}

func idParam(c fiber.Ctx) (int64, error) {
	id, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil || id < 1 {
		return 0, fiber.NewError(fiber.StatusNotFound, "not found")
	}
	return id, nil
}

func timePtr(t *time.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	return t
}
