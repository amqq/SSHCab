// Reading processes: views for the API and the live event stream.

package process

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/amqq/SSHCab/internal/store"
)

func processView(p store.Process) ProcessView {
	v := ProcessView{
		ID: p.ID, Name: p.Name, Type: p.Type, Status: p.Status, HasErrors: p.HasErrors, Concurrency: p.Concurrency,
		OnError: p.OnError, TargetLabel: p.TargetLabel, Total: p.Total, Done: p.Done, Failed: p.Failed,
		Succeeded: p.Done - p.Failed, Error: p.Error, StartedAt: p.StartedAt, EndedAt: p.EndedAt,
	}
	if p.Targets != "" {
		v.Targets = json.RawMessage(p.Targets)
	}
	if p.Config != "" {
		v.Config = maskConfig(p.Config)
	}
	if p.Total > 0 {
		v.Percent = p.Done * 100 / p.Total
	}
	if p.Status != store.ProcessRunning {
		v.Percent = 100
	}
	return v
}

// Get returns a process view (live state when running).
func (e *Engine) Get(ctx context.Context, id int64) (ProcessView, error) {
	if r := e.live(id); r != nil {
		return r.view(), nil
	}
	p, err := e.Store.Processes().Get(ctx, id)
	if err != nil {
		return ProcessView{}, err
	}
	v := processView(p)
	if ts, err := e.Store.Processes().Targets(ctx, id); err == nil {
		v.Skipped = 0
		for _, t := range ts {
			if t.Status == store.TargetSkipped {
				v.Skipped++
			}
		}
	}
	return v, nil
}

// List returns active or finished processes. Lists carry no config.
func (e *Engine) List(ctx context.Context, active bool) ([]ProcessView, error) {
	list, err := e.Store.Processes().List(ctx, active)
	if err != nil {
		return nil, err
	}
	out := make([]ProcessView, 0, len(list))
	for _, p := range list {
		var v ProcessView
		if r := e.live(p.ID); r != nil {
			v = r.view()
		} else {
			v = processView(p)
		}
		v.Config, v.Targets = nil, nil
		out = append(out, v)
	}
	return out, nil
}

// Targets returns all targets of a process without full output.
func (e *Engine) Targets(ctx context.Context, id int64) ([]TargetView, error) {
	if r := e.live(id); r != nil {
		out := make([]TargetView, 0, len(r.targets))
		for _, lt := range r.targets {
			lt.mu.Lock()
			out = append(out, lt.viewLocked())
			lt.mu.Unlock()
		}
		return out, nil
	}
	if _, err := e.Store.Processes().Get(ctx, id); err != nil {
		return nil, err
	}
	ts, err := e.Store.Processes().Targets(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]TargetView, 0, len(ts))
	for _, t := range ts {
		out = append(out, targetView(t))
	}
	return out, nil
}

// Target returns one target with its full output.
func (e *Engine) Target(ctx context.Context, pid, tid int64) (TargetView, error) {
	if r := e.live(pid); r != nil {
		if lt := r.byID[tid]; lt != nil {
			lt.mu.Lock()
			defer lt.mu.Unlock()
			v := lt.viewLocked()
			so, se := lt.out.String(), lt.errb.String()
			v.Stdout, v.Stderr = &so, &se
			return v, nil
		}
		return TargetView{}, store.ErrNotFound
	}
	t, err := e.Store.Processes().Target(ctx, pid, tid)
	if err != nil {
		return TargetView{}, err
	}
	v := targetView(t)
	v.Stdout, v.Stderr = &t.Stdout, &t.Stderr
	v.LastLine = lastLine(t.Stdout)
	return v, nil
}

// Groups returns unique outputs or errors of finished targets.
func (e *Engine) Groups(ctx context.Context, id int64, errs bool) ([]store.OutputGroup, error) {
	g, err := e.Store.Processes().Groups(ctx, id, errs)
	if g == nil {
		g = []store.OutputGroup{}
	}
	for i := range g {
		// Shown as plain text, in the panel and in Telegram: drop colours
		// and the escape codes of template step headers.
		g[i].Text = ansiRE.ReplaceAllString(g[i].Text, "")
	}
	sort.SliceStable(g, func(i, j int) bool { return g[i].Count > g[j].Count })
	return g, err
}

// Subscribe returns a live subscription and the initial events (process,
// targets and, for targetID > 0, the output so far). For finished
// processes sub is nil and only the initial events are returned.
func (e *Engine) Subscribe(ctx context.Context, pid, targetID int64) (*Sub, []Event, error) {
	if r := e.live(pid); r != nil {
		var initial []Event
		if targetID > 0 {
			lt := r.byID[targetID]
			if lt == nil {
				return nil, nil, store.ErrNotFound
			}
			// Holding the target lock while subscribing guarantees no output
			// chunk is missed or sent twice.
			lt.mu.Lock()
			sub := e.hub.subscribe(pid, targetID)
			initial = append(initial, outputEvents(targetID, lt.t.Combined, lt.out.String(), lt.errb.String())...)
			lt.mu.Unlock()
			if e.live(pid) != r { // finished meanwhile: closeProcess may have missed sub
				e.hub.Unsubscribe(sub)
				return e.Subscribe(ctx, pid, targetID)
			}
			v := r.view()
			targets, _ := e.Targets(ctx, pid)
			return sub, append([]Event{{Type: "snapshot", Process: &v, Targets: targets}}, initial...), nil
		}
		sub := e.hub.subscribe(pid, 0)
		if e.live(pid) != r {
			e.hub.Unsubscribe(sub)
			return e.Subscribe(ctx, pid, targetID)
		}
		v := r.view()
		targets, _ := e.Targets(ctx, pid)
		return sub, []Event{{Type: "snapshot", Process: &v, Targets: targets}}, nil
	}
	v, err := e.Get(ctx, pid)
	if err != nil {
		return nil, nil, err
	}
	targets, err := e.Targets(ctx, pid)
	if err != nil {
		return nil, nil, err
	}
	events := []Event{{Type: "snapshot", Process: &v, Targets: targets}}
	if targetID > 0 {
		t, err := e.Store.Processes().Target(ctx, pid, targetID)
		if err != nil {
			return nil, nil, err
		}
		events = append(events, outputEvents(targetID, t.Combined, t.Stdout, t.Stderr)...)
	}
	return nil, events, nil
}

func outputEvents(tid int64, combined bool, stdout, stderr string) []Event {
	var ev []Event
	if stdout != "" {
		ev = append(ev, Event{Type: "output", TargetID: tid, Stream: "stdout", Data: strings.ToValidUTF8(stdout, "")})
	}
	if stderr != "" && !combined {
		ev = append(ev, Event{Type: "output", TargetID: tid, Stream: "stderr", Data: strings.ToValidUTF8(stderr, "")})
	}
	return ev
}

// Delete removes finished processes from history. Running processes are
// skipped (cancel them first). It returns how many were removed.
func (e *Engine) Delete(ctx context.Context, ids []int64) (int, error) {
	var finished []int64
	for _, id := range uniq(ids) {
		if e.live(id) == nil {
			finished = append(finished, id)
		}
	}
	if len(finished) == 0 {
		return 0, nil
	}
	n, err := e.Store.Processes().DeleteFinished(ctx, finished)
	if err == nil && n > 0 {
		e.Log.Info("process history deleted", "processes", n)
	}
	return n, err
}
