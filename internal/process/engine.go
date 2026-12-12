package process

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/files"
	"github.com/amqq/SSHCab/internal/scripts"
	"github.com/amqq/SSHCab/internal/servers"
	"github.com/amqq/SSHCab/internal/settings"
	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/store"
	"github.com/amqq/SSHCab/internal/templates"
)

// Reasons a run or target ends early. They are shown in the panel.
var (
	errCancelled = errors.New("Cancelled by admin")                                             //nolint:staticcheck // shown to users as a sentence
	errStopped   = errors.New("Stopped: the process stopped after a failure on another server") //nolint:staticcheck // shown to users
	errShutdown  = errors.New(RestartReason)                                                    //nolint:staticcheck // shown to users
)

// RestartReason is stored for processes that were running when SSHCab stopped.
const RestartReason = "Interrupted by SSHCab restart"

const (
	flushEvery   = time.Second
	saveEvery    = 3 // flushes
	recentOutput = 4 << 10
	errTextLimit = 8 << 10
	maxNameLen   = 128
	maxCommands  = 1 << 20
)

// Deps are the engine's collaborators.
type Deps struct {
	Store     store.Store
	SSH       *sshx.Manager
	Servers   *servers.Service
	Settings  *settings.Service
	Files     *files.Service
	Scripts   *scripts.Service
	Templates *templates.Service
	TempDir   string
	Log       *slog.Logger
	// OnFinish, if set, is called after a process ended (with any status).
	// It must not block; set it before the first process starts.
	OnFinish func(ProcessView)
}

// Engine starts and tracks processes.
type Engine struct {
	Deps
	hub *Hub

	mu       sync.Mutex
	runs     map[int64]*run
	starting int    // Start calls past the first check, not yet in runs
	held     string // set by Hold: why new processes are refused
	closing  bool   // Shutdown was called; no new runs start
	wg       sync.WaitGroup
}

var errShuttingDown = &apperr.Unprocessable{Msg: "SSHCab is shutting down"}

// New creates the engine.
func New(d Deps) *Engine {
	return &Engine{Deps: d, hub: newHub(), runs: map[int64]*run{}}
}

// Hub returns the live event hub.
func (e *Engine) Hub() *Hub { return e.hub }

// Recover marks processes left running by a previous SSHCab instance as
// failed and empties the temp directory. It returns how many processes
// were interrupted. Call once at startup.
func (e *Engine) Recover(ctx context.Context) (int, error) {
	n, err := e.Store.Processes().Interrupt(ctx, RestartReason, hash(normalize(RestartReason)), time.Now())
	if err != nil {
		return 0, fmt.Errorf("process: recover: %w", err)
	}
	if n > 0 {
		e.Log.Warn("marked processes interrupted by the previous shutdown as failed", "count", n)
	}
	entries, err := os.ReadDir(e.TempDir)
	if err == nil {
		for _, ent := range entries {
			_ = os.RemoveAll(filepath.Join(e.TempDir, ent.Name()))
		}
	}
	return n, nil
}

// Shutdown cancels running processes and waits up to timeout for them.
func (e *Engine) Shutdown(timeout time.Duration) {
	e.mu.Lock()
	e.closing = true
	for _, r := range e.runs {
		r.cancel(errShutdown)
	}
	e.mu.Unlock()
	done := make(chan struct{})
	go func() { e.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(timeout):
		e.Log.Warn("processes did not stop in time; they will be marked failed on the next start")
	}
}

// Hold refuses new processes with the message reason until Release. It
// fails if a process is running or starting, so that once it returns nil
// nothing runs (used while a backup is restored).
func (e *Engine) Hold(reason string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case e.closing:
		return errShuttingDown
	case e.held != "":
		return &apperr.Unprocessable{Msg: e.held}
	case e.starting > 0 || len(e.runs) > 0:
		return &apperr.Unprocessable{Msg: "processes are running; try again when they have finished"}
	}
	e.held = reason
	return nil
}

// Release ends a Hold.
func (e *Engine) Release() {
	e.mu.Lock()
	e.held = ""
	e.mu.Unlock()
}

// ActiveCount returns the number of running processes.
func (e *Engine) ActiveCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.runs)
}

func (e *Engine) live(id int64) *run {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.runs[id]
}

// --- starting ------------------------------------------------------------

// Start validates spec, records the process and starts it in the background.
func (e *Engine) Start(ctx context.Context, spec Spec) (ProcessView, error) {
	e.mu.Lock()
	switch {
	case e.closing:
		e.mu.Unlock()
		return ProcessView{}, errShuttingDown
	case e.held != "":
		msg := e.held
		e.mu.Unlock()
		return ProcessView{}, &apperr.Unprocessable{Msg: msg}
	}
	e.starting++
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.starting--
		e.mu.Unlock()
	}()
	if v := e.validateSpec(&spec); v != nil {
		return ProcessView{}, v
	}
	srvs, sel, err := e.resolveTargets(ctx, spec.ServerIDs, spec.GroupIDs)
	if err != nil {
		return ProcessView{}, err
	}

	cur := e.Settings.Get()
	cfg := Config{
		StepTimeout:       cur.StepTimeout.D(),
		InactivityTimeout: cur.ScriptInactivityTimeout.D(),
		OutputLimit:       cur.OutputLimit.Int64(),
	}
	var fileID int64
	switch spec.Type {
	case TypeCommand:
		cfg.Command = &CommandConfig{Commands: strings.ReplaceAll(spec.Command.Commands, "\r\n", "\n")}
	case TypeScript:
		sc, err := e.Scripts.Get(ctx, spec.Script.ScriptID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return ProcessView{}, apperr.Field("script_id", "the script does not exist")
			}
			return ProcessView{}, err
		}
		cfg.Script = &sc
	case TypeUpload:
		u := *spec.Upload
		if u.Source == SourceLibrary {
			f, err := e.Files.Get(ctx, u.FileID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return ProcessView{}, apperr.Field("file_id", "the file does not exist")
				}
				return ProcessView{}, err
			}
			u.SourceName, u.Size, u.SHA256 = f.Name, f.Size, f.SHA256
			fileID = f.ID
		} else {
			u.SourceName = urlFileName(u.URL)
		}
		if u.FileName == "" {
			name, err := files.CleanName(u.SourceName)
			if err != nil {
				return ProcessView{}, apperr.Field("file_name", "enter a destination file name")
			}
			u.FileName = name
		}
		cfg.Upload = &u
	case TypeTemplate:
		snap, err := e.snapshotTemplate(ctx, spec.Template.TemplateID)
		if err != nil {
			return ProcessView{}, err
		}
		cfg.Template = snap
	}

	cfgJSON, _ := json.Marshal(cfg)
	selJSON, _ := json.Marshal(sel)
	p := store.Process{
		Name: spec.Name, Type: spec.Type, Status: store.ProcessRunning, Concurrency: spec.Concurrency,
		OnError: spec.OnError, TargetLabel: targetLabel(srvs, sel), Targets: string(selJSON), Config: string(cfgJSON),
		StartedAt: time.Now().UTC(),
	}
	targets := make([]store.Target, len(srvs))
	for i, s := range srvs {
		targets[i] = store.Target{ServerID: s.ID, ServerName: s.Name, Host: s.Host, Status: store.TargetPending}
	}
	if err := e.Store.Processes().Create(ctx, &p, targets); err != nil {
		return ProcessView{}, err
	}
	if cfg.Script != nil {
		_ = e.Store.Scripts().TouchUsed(ctx, cfg.Script.ID, p.StartedAt)
	}
	if fileID != 0 {
		e.Files.TouchUsed(ctx, fileID)
	}
	if t := cfg.Template; t != nil {
		_ = e.Store.Templates().TouchUsed(ctx, t.ID, p.StartedAt)
		for id := range t.Scripts {
			_ = e.Store.Scripts().TouchUsed(ctx, id, p.StartedAt)
		}
		for id := range t.Files {
			e.Files.TouchUsed(ctx, id)
		}
	}

	r := e.newRun(p, cfg, targets)
	e.mu.Lock()
	if e.closing {
		e.mu.Unlock()
		r.cancel(errShutdown)
		if err := e.Store.Processes().Finish(context.Background(), p.ID, store.ProcessFailed, RestartReason,
			true, 0, 0, time.Now()); err != nil {
			e.Log.Warn("mark process not started", "process", p.ID, "error", err)
		}
		return ProcessView{}, errShuttingDown
	}
	e.runs[p.ID] = r
	e.wg.Add(1)
	e.mu.Unlock()
	go func() {
		defer e.wg.Done()
		r.execute()
	}()
	e.Log.Info("process started", "id", p.ID, "name", p.Name, "type", p.Type, "servers", len(targets),
		"concurrency", p.Concurrency, "on_error", p.OnError)
	return r.view(), nil
}

// Cancel stops a running process.
func (e *Engine) Cancel(id int64) error {
	r := e.live(id)
	if r == nil {
		if _, err := e.Store.Processes().Get(context.Background(), id); err != nil {
			return err
		}
		return &apperr.Unprocessable{Msg: "the process has already finished"}
	}
	r.cancel(errCancelled)
	e.Log.Info("process cancelled by admin", "id", id)
	return nil
}
