// A run is one process executing: targets are scheduled with the
// process concurrency, connected, executed and saved while they run.

package process

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/amqq/SSHCab/internal/scripts"
	"github.com/amqq/SSHCab/internal/settings"
	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/store"
	"github.com/amqq/SSHCab/internal/textutil"
)

type liveTarget struct {
	// saveMu orders database writes of this target: a periodic output save
	// can never land after the final result.
	saveMu    sync.Mutex
	mu        sync.Mutex
	t         store.Target
	out, errb outBuf
	recent    []byte
	carry     map[string][]byte
	steps     []StepResult // Template Runner step results
	dirty     bool         // changed since last DB save
	viewDirty bool         // changed since last published target event
	cancel    context.CancelCauseFunc
}

type run struct {
	e      *Engine
	p      store.Process
	cfg    Config
	ctx    context.Context
	cancel context.CancelCauseFunc
	opts   sshx.Options

	mu        sync.Mutex
	targets   []*liveTarget
	byID      map[int64]*liveTarget
	done      int
	failed    int
	hasErrors bool
	stopped   bool
	stopHost  string
	preErr    error
	srcPath   string
	stepSrc   map[string]string // template upload step id -> local file
	downloads []string          // temp files to remove when the run ends
}

func (e *Engine) newRun(p store.Process, cfg Config, targets []store.Target) *run {
	ctx, cancel := context.WithCancelCause(context.Background())
	r := &run{e: e, p: p, cfg: cfg, ctx: ctx, cancel: cancel, opts: e.Servers.Options(), byID: map[int64]*liveTarget{}}
	limit := int(cfg.OutputLimit)
	for _, t := range targets {
		lt := &liveTarget{t: t, out: outBuf{limit: limit}, errb: outBuf{limit: limit}, carry: map[string][]byte{}}
		r.targets = append(r.targets, lt)
		r.byID[t.ID] = lt
	}
	return r
}

func (r *run) execute() {
	stopFlush := make(chan struct{})
	flushDone := make(chan struct{})
	go r.flusher(stopFlush, flushDone)

	defer func() {
		close(stopFlush)
		<-flushDone
		r.finish()
	}()

	prepare := r.prepareUpload
	if r.cfg.Template != nil {
		prepare = r.prepareTemplate
	}
	if r.cfg.Upload != nil || r.cfg.Template != nil {
		if err := prepare(); err != nil {
			r.mu.Lock()
			r.preErr = err
			r.mu.Unlock()
			r.skipRemaining("Not started: " + err.Error())
			return
		}
	}

	sem := make(chan struct{}, r.p.Concurrency)
	var wg sync.WaitGroup
	for _, lt := range r.targets {
		select {
		case sem <- struct{}{}:
		case <-r.ctx.Done():
		}
		if r.ctx.Err() != nil || r.isStopped() {
			break
		}
		wg.Add(1)
		go func(lt *liveTarget) {
			defer wg.Done()
			defer func() { <-sem }()
			r.runTarget(lt)
		}(lt)
	}
	wg.Wait()

	reason := "Not started: the process stopped after a failure"
	if r.ctx.Err() != nil {
		reason = "Not started: " + context.Cause(r.ctx).Error()
	}
	r.skipRemaining(reason)
}

func (r *run) isStopped() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stopped
}

func (r *run) skipRemaining(reason string) {
	for _, lt := range r.targets {
		lt.mu.Lock()
		if lt.t.Status != store.TargetPending {
			lt.mu.Unlock()
			continue
		}
		lt.t.Status = store.TargetSkipped
		lt.t.Error = reason
		t := lt.t
		lt.mu.Unlock()
		if err := r.e.Store.Processes().SaveTarget(context.Background(), &t); err != nil {
			r.e.Log.Error("save skipped target", "process", r.p.ID, "error", err)
		}
		v := targetView(t)
		r.e.hub.publish(r.p.ID, Event{Type: "target", Target: &v})
	}
}

// flusher publishes changed targets every second and saves them to the
// database every few seconds, so output survives a crash.
func (r *run) flusher(stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	t := time.NewTicker(flushEvery)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			n++
			r.flush(n%saveEvery == 0)
		}
	}
}

func (r *run) flush(save bool) {
	for _, lt := range r.targets {
		if save {
			lt.saveMu.Lock()
		}
		lt.mu.Lock()
		var (
			pub  *TargetView
			snap *store.Target
		)
		if lt.viewDirty {
			v := lt.viewLocked()
			pub = &v
			lt.viewDirty = false
		}
		if save && lt.dirty && lt.t.Status == store.TargetRunning {
			t := lt.snapshotLocked()
			snap = &t
			lt.dirty = false
		}
		lt.mu.Unlock()
		if pub != nil {
			r.e.hub.publish(r.p.ID, Event{Type: "target", Target: pub})
		}
		if snap != nil {
			if err := r.e.Store.Processes().SaveTarget(context.Background(), snap); err != nil {
				r.e.Log.Warn("save target output", "process", r.p.ID, "error", err)
			}
		}
		if save {
			lt.saveMu.Unlock()
		}
	}
	if save {
		r.mu.Lock()
		done, failed, hasErr := r.done, r.failed, r.hasErrors
		r.mu.Unlock()
		_ = r.e.Store.Processes().UpdateProgress(context.Background(), r.p.ID, done, failed, hasErr)
	}
}

func (lt *liveTarget) snapshotLocked() store.Target {
	t := lt.t
	if len(lt.steps) > 0 {
		b, _ := json.Marshal(lt.steps)
		t.Steps = string(b)
	}
	t.Stdout, t.Stderr = lt.out.String(), lt.errb.String()
	t.Truncated = lt.out.truncated || lt.errb.truncated
	return t
}

func (lt *liveTarget) viewLocked() TargetView {
	v := targetView(lt.t)
	v.Steps = append([]StepResult(nil), lt.steps...)
	v.Truncated = lt.out.truncated || lt.errb.truncated
	v.LastLine = lastLine(string(lt.recent))
	return v
}

// write appends output of one stream and publishes it live.
func (r *run) write(lt *liveTarget, stream string, p []byte) {
	lt.mu.Lock()
	defer lt.mu.Unlock()
	if stream == "stderr" {
		lt.errb.write(p)
	} else {
		lt.out.write(p)
	}
	lt.recent = append(lt.recent, p...)
	if len(lt.recent) > recentOutput {
		lt.recent = lt.recent[len(lt.recent)-recentOutput:]
	}
	lt.dirty, lt.viewDirty = true, true

	data := append(lt.carry[stream], p...)
	complete, rest := utf8Split(data)
	lt.carry[stream] = append([]byte(nil), rest...)
	if len(complete) > 0 {
		r.e.hub.publish(r.p.ID, Event{Type: "output", TargetID: lt.t.ID, Stream: stream, Data: string(complete)})
	}
}

func (r *run) setProgress(lt *liveTarget, done, total int64) {
	lt.mu.Lock()
	lt.t.BytesDone, lt.t.BytesTotal = done, total
	lt.dirty, lt.viewDirty = true, true
	lt.mu.Unlock()
}

func (r *run) runTarget(lt *liveTarget) {
	// A server that failed while this one was waiting for a slot stops the
	// process: this target stays pending and is skipped.
	if r.isStopped() {
		return
	}
	tctx, tcancel := context.WithCancelCause(r.ctx)
	defer tcancel(nil)
	ctx := tctx
	if r.cfg.Template == nil { // templates apply the timeout to each step
		var c context.CancelFunc
		ctx, c = r.stepContext(tctx)
		defer c()
	}

	now := time.Now().UTC()
	lt.saveMu.Lock()
	lt.mu.Lock()
	lt.cancel = tcancel
	lt.t.Status = store.TargetRunning
	lt.t.StartedAt = &now
	t := lt.t
	v := lt.viewLocked()
	lt.mu.Unlock()
	_ = r.e.Store.Processes().SaveTarget(context.Background(), &t)
	lt.saveMu.Unlock()
	// finishTarget sets stopped before it cancels running targets; checking
	// again after becoming running closes the gap between the two.
	if r.isStopped() {
		tcancel(errStopped)
	}
	r.e.hub.publish(r.p.ID, Event{Type: "target", Target: &v})
	r.publishProcess()

	code, msg := r.execTarget(ctx, lt)
	if msg != "" && ctx.Err() != nil {
		msg = context.Cause(ctx).Error() // timeout, cancel or stop explains the failure
	}
	r.finishTarget(lt, code, msg)
}

// stepContext applies the step timeout from Settings (0 = none).
func (r *run) stepContext(parent context.Context) (context.Context, context.CancelFunc) {
	if r.cfg.StepTimeout <= 0 {
		return context.WithCancel(parent)
	}
	return context.WithTimeoutCause(parent, r.cfg.StepTimeout,
		fmt.Errorf("Step timeout reached (%s)", r.cfg.StepTimeout)) //nolint:staticcheck // shown to users
}

// execTarget connects and runs the job. It returns the exit code (nil if
// none) and an error message ("" on success).
func (r *run) execTarget(ctx context.Context, lt *liveTarget) (*int, string) {
	srv, err := r.e.Store.Servers().Get(ctx, lt.t.ServerID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, "The server was deleted from the inventory"
		}
		return nil, err.Error()
	}
	c, err := r.e.Servers.Connect(ctx, srv, r.opts)
	if err != nil {
		return nil, "SSH connection failed: " + dialMessage(err)
	}
	defer c.Close()

	switch {
	case r.cfg.Command != nil:
		res := r.runCommands(ctx, c, lt, r.cfg.Command.Commands, nil)
		return res.exit(), commandMessage(res, r.cfg.Command.Commands)
	case r.cfg.Script != nil:
		res, w := r.runScript(ctx, c, lt, *r.cfg.Script, nil)
		return res.exit(), scriptMessage(res, w)
	case r.cfg.Upload != nil:
		if err := r.upload(ctx, c, lt, r.cfg.Upload, r.srcPath); err != nil {
			return nil, err.Error()
		}
		return nil, ""
	case r.cfg.Template != nil:
		return r.runTemplate(ctx, c, lt)
	}
	return nil, "unknown process type"
}

// runCommands runs Command Runner text on one server.
func (r *run) runCommands(ctx context.Context, c *sshx.Client, lt *liveTarget, commands string, capture *outBuf) wrapperResult {
	return r.runWrapper(ctx, c, lt, commandWrapper(commands), wrapOpts{capture: capture})
}

// runScript runs a saved script (snapshot) on one server.
func (r *run) runScript(ctx context.Context, c *sshx.Client, lt *liveTarget, sc scripts.Script, capture *outBuf) (wrapperResult, wrapper) {
	w := scriptWrapper(ScriptParts{Pre: sc.PreInstall, Body: sc.Body, InstallCommand: sc.InstallCommand, Post: sc.PostInstall})
	o := wrapOpts{secrets: secretsOf(sc.Inputs), inactivity: r.cfg.InactivityTimeout, capture: capture}
	if len(sc.Inputs) > 0 {
		o.drv = newInputDriver(sc.Inputs)
	}
	return r.runWrapper(ctx, c, lt, w, o), w
}

func commandMessage(res wrapperResult, commands string) string {
	if res.err != nil {
		return res.err.Error()
	}
	if res.code == 0 {
		return ""
	}
	msg := fmt.Sprintf("Exit code %d", res.code)
	if res.markers.Line > 0 {
		lines := strings.Split(commands, "\n")
		if res.markers.Line <= len(lines) {
			msg += fmt.Sprintf(" at line %d: %s", res.markers.Line, textutil.Cut(strings.TrimSpace(lines[res.markers.Line-1]), 200))
		}
	}
	return msg
}

func scriptMessage(res wrapperResult, w wrapper) string {
	if res.err != nil {
		return res.err.Error()
	}
	if res.code == 0 {
		return ""
	}
	msg := fmt.Sprintf("Exit code %d", res.code)
	if res.markers.sawStage && res.markers.Stage < len(w.Stages) {
		st := w.Stages[res.markers.Stage]
		msg += " in " + st.Label
		if st.Command != "" {
			msg += ": " + textutil.Cut(st.Command, 200)
		}
	}
	return msg
}

func (r *run) finishTarget(lt *liveTarget, code *int, msg string) {
	now := time.Now().UTC()
	lt.saveMu.Lock()
	lt.mu.Lock()
	for stream, rest := range lt.carry { // flush incomplete UTF-8 tails
		if len(rest) > 0 {
			r.e.hub.publish(r.p.ID, Event{Type: "output", TargetID: lt.t.ID, Stream: stream, Data: string(rest)})
		}
		delete(lt.carry, stream)
	}
	lt.t.ExitCode = code
	lt.t.EndedAt = &now
	lt.t.Error = msg
	if msg == "" {
		lt.t.Status = store.TargetSucceeded
	} else {
		lt.t.Status = store.TargetFailed
	}
	t := lt.snapshotLocked()
	if t.Status == store.TargetSucceeded {
		norm := normalize(t.Stdout)
		t.OutHash = hash(norm)
	} else {
		t.ErrText = errText(t)
		t.ErrHash = hash(normalize(t.ErrText))
	}
	lt.t.OutHash, lt.t.ErrText, lt.t.ErrHash = t.OutHash, t.ErrText, t.ErrHash
	lt.dirty, lt.viewDirty = false, false
	v := lt.viewLocked()
	lt.mu.Unlock()

	if err := r.e.Store.Processes().SaveTarget(context.Background(), &t); err != nil {
		r.e.Log.Error("save target result", "process", r.p.ID, "target", t.ID, "error", err)
	}
	lt.saveMu.Unlock()
	r.e.hub.publish(r.p.ID, Event{Type: "target", Target: &v})

	r.mu.Lock()
	r.done++
	var stopNow bool
	if t.Status == store.TargetFailed {
		r.failed++
		r.hasErrors = true
		if r.p.OnError == settings.OnErrorStop && !r.stopped && r.ctx.Err() == nil {
			r.stopped, r.stopHost, stopNow = true, t.Host, true
		}
	}
	r.mu.Unlock()
	if stopNow {
		r.e.Log.Info("stopping process after a failure", "process", r.p.ID, "server", t.Host)
		for _, other := range r.targets {
			other.mu.Lock()
			if other != lt && other.t.Status == store.TargetRunning && other.cancel != nil {
				other.cancel(errStopped)
			}
			other.mu.Unlock()
		}
	}
	r.publishProcess()
}

// errText is what identifies a failure when grouping unique errors: the
// error message plus the end of stderr (or of the combined output).
func errText(t store.Target) string {
	tail := t.Stderr
	if t.Combined || strings.TrimSpace(tail) == "" {
		tail = t.Stdout
		if !t.Combined {
			tail = ""
		}
	}
	tail = strings.TrimSpace(tail)
	tail = textutil.Tail(tail, errTextLimit)
	if tail == "" {
		return t.Error
	}
	return t.Error + "\n" + tail
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:12])
}

func (r *run) finish() {
	r.mu.Lock()
	status, errMsg := store.ProcessSucceeded, ""
	cause := context.Cause(r.ctx)
	switch {
	case errors.Is(cause, errCancelled):
		status, errMsg = store.ProcessCancelled, errCancelled.Error()
	case errors.Is(cause, errShutdown):
		status, errMsg = store.ProcessFailed, errShutdown.Error()
	case r.preErr != nil:
		status, errMsg = store.ProcessFailed, r.preErr.Error()
	case r.stopped:
		status, errMsg = store.ProcessFailed, "Stopped after a failure on "+r.stopHost
	case r.failed > 0 && r.failed == len(r.targets):
		status, errMsg = store.ProcessFailed, "Failed on every server"
	}
	hasErrors := r.hasErrors || status == store.ProcessFailed
	done, failed := r.done, r.failed
	r.mu.Unlock()

	now := time.Now().UTC()
	if err := r.e.Store.Processes().Finish(context.Background(), r.p.ID, status, errMsg, hasErrors, done, failed, now); err != nil {
		r.e.Log.Error("save process result", "process", r.p.ID, "error", err)
	}
	if r.srcPath != "" && r.cfg.Upload != nil && r.cfg.Upload.Source == SourceURL {
		_ = os.Remove(r.srcPath)
	}
	for _, p := range r.downloads {
		_ = os.Remove(p)
	}

	r.mu.Lock()
	r.p.Status, r.p.Error, r.p.HasErrors, r.p.EndedAt = status, errMsg, hasErrors, &now
	r.p.Done, r.p.Failed = done, failed
	r.mu.Unlock()
	r.cancel(nil)

	v := r.view()
	r.e.hub.publish(r.p.ID, Event{Type: "process", Process: &v})
	r.e.mu.Lock()
	delete(r.e.runs, r.p.ID)
	r.e.mu.Unlock()
	r.e.hub.closeProcess(r.p.ID)
	r.e.Log.Info("process finished", "id", r.p.ID, "status", status, "succeeded", done-failed, "failed", failed)
	if f := r.e.OnFinish; f != nil {
		f(v)
	}
}

func (r *run) publishProcess() {
	v := r.view()
	r.e.hub.publish(r.p.ID, Event{Type: "process", Process: &v})
}

func (r *run) view() ProcessView {
	r.mu.Lock()
	p := r.p
	done, failed, hasErr := r.done, r.failed, r.hasErrors
	r.mu.Unlock()
	if p.Status == store.ProcessRunning {
		p.Done, p.Failed, p.HasErrors = done, failed, hasErr
	}
	v := processView(p)
	v.Running, v.Skipped, v.Succeeded = 0, 0, 0
	for _, lt := range r.targets {
		lt.mu.Lock()
		switch lt.t.Status {
		case store.TargetRunning:
			v.Running++
		case store.TargetSkipped:
			v.Skipped++
		case store.TargetSucceeded:
			v.Succeeded++
		}
		lt.mu.Unlock()
	}
	return v
}
