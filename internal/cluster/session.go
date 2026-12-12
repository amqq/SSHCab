package cluster

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/textutil"
)

// Terminal states.
const (
	StateConnecting = "connecting"
	StateConnected  = "connected"
	StateClosed     = "closed" // the shell exited
	StateError      = "error"
)

// Comparison availability of a terminal.
const (
	ComparePending = "pending"
	CompareReady   = "ready"
	CompareNone    = "none"
)

// Warning kinds.
const (
	WarnError  = "error"  // failed command, connection error or dropped connection
	WarnExit   = "exit"   // exit code differs from the reference
	WarnOutput = "output" // same exit code, different output
)

const (
	bufferSize     = 1 << 20   // output kept per terminal for replay
	captureLimit   = 256 << 10 // command output kept for comparison
	inputQueue     = 4096      // input chunks queued per terminal
	eventQueue     = 4096      // events queued for the browser
	maxWarnings    = 500
	maxGroups      = 256
	orphanWindow   = 3 * time.Second // a terminal may start a command this long before the reference
	previewLines   = 3
	previewBytes   = 8 << 10
	replayChunk    = 32 << 10
	excerptMaxSize = 400
)

// Event is sent to the browser: terminal output of Server when Data is set,
// a JSON control message (Msg) otherwise.
type Event struct {
	Server int64
	Data   []byte
	Msg    any
}

// Stream delivers a session's events to one browser connection. C is
// closed when the stream is replaced, falls too far behind or the session
// ends.
type Stream struct {
	C <-chan Event
	c chan Event
}

// Warning is one difference or error.
type Warning struct {
	ID        int64     `json:"id"`
	Server    int64     `json:"server_id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	Message   string    `json:"message"`
	Command   string    `json:"command,omitempty"`
	Exit      int       `json:"exit"`
	RefExit   int       `json:"ref_exit"`
	RefName   string    `json:"ref_name,omitempty"`
	Output    string    `json:"output,omitempty"`
	RefOutput string    `json:"ref_output,omitempty"`
	Time      time.Time `json:"time"`
}

// MemberState is a terminal as shown in the list.
type MemberState struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	State    string `json:"state"`
	Error    string `json:"error,omitempty"`
	Attached bool   `json:"attached"`
	Compare  string `json:"compare"`
	Warnings int    `json:"warnings"`
}

// Preview is the last lines of a terminal.
type Preview struct {
	ID    int64    `json:"id"`
	Lines []string `json:"lines"`
}

// Session is one Cluster Terminal.
type Session struct {
	ID    string
	owner string
	m     *Manager
	tok   string
	log   *slog.Logger

	ctx    context.Context // cancelled on Close; bounds dials
	cancel context.CancelFunc

	// Lock order: mu, then member.mu, then sinkMu.
	mu        sync.Mutex
	members   map[int64]*member
	order     []int64
	cols      int
	rows      int
	groups    map[int64]*group
	nextGroup int64
	nextWarn  int64
	warnings  []Warning
	closed    bool

	ref       atomic.Int64 // reference terminal
	view      atomic.Int64 // terminal open in the viewer (0 = none)
	lastInput atomic.Int64 // unix nanoseconds

	sinkMu     sync.Mutex
	sink       *Stream
	detachedAt time.Time // when the last stream went away (guarded by sinkMu)
}

type member struct {
	id   int64
	s    *Session
	info Info

	// Guarded by s.mu.
	gen       int // incremented when the shell is replaced or closed
	state     string
	err       string
	attached  bool
	compare   string
	readyBy   time.Time // comparison becomes unavailable without hooks by then
	solo      bool      // the last input was typed only into this terminal
	overflow  bool      // input queue full was reported; cleared when input fits again
	queue     []int64   // command groups this terminal has not started yet
	run       *run      // the command running now
	orphan    *run      // a command started before the reference's
	warnCount int
	client    *sshx.Client
	sh        *sshx.Shell
	in        chan []byte

	// Guarded by mu.
	mu        sync.Mutex
	buf       ring
	filter    markerFilter
	capturing bool
	capture   []byte
	dirty     bool
}

type run struct {
	group   int64 // 0 = not matched yet (orphan)
	started time.Time
	res     *result // set when it finished
}

type result struct {
	exit       int
	cmd        string
	out        string
	fullScreen bool
}

// group is one command typed into the reference and the terminals that
// were attached when it started.
type group struct {
	ref     int64
	refRes  *result
	members map[int64]*result // nil until that terminal finished
}

// markEvent is a marker with the captured output of a finished command.
type markEvent struct {
	marker
	started bool // D: a C was seen before it
	res     result
}

func (s *Session) addMemberLocked(id int64, info Info) {
	m := &member{id: id, s: s, info: info, attached: true, buf: ring{max: bufferSize},
		filter: markerFilter{tok: s.tok}}
	s.members[id] = m
	s.order = append(s.order, id)
	s.startLocked(m)
}

// startLocked connects m in the background.
func (s *Session) startLocked(m *member) {
	m.gen++
	m.state, m.err, m.compare = StateConnecting, "", ComparePending
	gen, cols, rows := m.gen, s.cols, s.rows
	go s.connect(m, gen, cols, rows)
}

func (s *Session) connect(m *member, gen, cols, rows int) {
	ctx, cancel := context.WithTimeout(s.ctx, s.m.cfg.DialWait)
	defer cancel()
	client, err := s.m.b.Dial(ctx, m.id)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("timed out waiting for a free SSH connection (ssh.max_connections) or the server")
		}
		s.failed(m, gen, "SSH connection failed: "+err.Error())
		return
	}
	sh, err := startShell(ctx, client, s.tok, cols, rows)
	if err != nil {
		_ = client.Close()
		s.failed(m, gen, err.Error())
		return
	}

	s.mu.Lock()
	if s.closed || m.gen != gen || s.members[m.id] != m {
		s.mu.Unlock()
		_ = sh.Close()
		_ = client.Close()
		return
	}
	m.client, m.sh = client, sh
	m.state = StateConnected
	m.readyBy = time.Now().Add(s.m.cfg.HookTimeout)
	m.in = make(chan []byte, inputQueue)
	if s.cols != cols || s.rows != rows {
		c, r := s.cols, s.rows
		go func() { _ = sh.Resize(c, r) }() // network write: not under the lock
	}
	m.mu.Lock()
	m.filter = markerFilter{tok: s.tok}
	m.capturing, m.capture = false, nil
	m.mu.Unlock()
	go writeInput(m.in, sh.Stdin)
	go m.read(sh, gen)
	s.mu.Unlock()
	s.sendState()
}

func writeInput(in <-chan []byte, w io.Writer) {
	for d := range in {
		if _, err := w.Write(d); err != nil {
			for range in { // drain until the member is closed
			}
			return
		}
	}
}

// failed records a connection error.
func (s *Session) failed(m *member, gen int, msg string) {
	s.mu.Lock()
	if s.closed || m.gen != gen || s.members[m.id] != m {
		s.mu.Unlock()
		return
	}
	s.stopLocked(m, StateError, msg)
	s.warnLocked(Warning{Server: m.id, Name: m.info.Name, Kind: WarnError, Message: msg})
	s.mu.Unlock()
	s.sendState()
}

// stopLocked closes m's shell and connection.
func (s *Session) stopLocked(m *member, state, msg string) {
	m.gen++
	m.state, m.err = state, msg
	if m.in != nil {
		close(m.in)
		m.in = nil
	}
	// Closing writes to the network, which can block on a dead
	// connection; do it without holding the session lock.
	if sh, c := m.sh, m.client; sh != nil || c != nil {
		go func() {
			if c != nil {
				_ = c.Close() // the connection first, so the channel close fails fast
			}
			if sh != nil {
				_ = sh.Close()
			}
		}()
	}
	m.sh, m.client = nil, nil
	m.queue, m.run, m.orphan = nil, nil, nil
	if m.compare == ComparePending {
		m.compare = CompareNone
	}
}

func (m *member) read(sh *sshx.Shell, gen int) {
	buf := make([]byte, 32<<10)
	for {
		n, err := sh.Output.Read(buf)
		if n > 0 {
			m.output(buf[:n])
		}
		if err != nil {
			s := m.s
			s.mu.Lock()
			if s.closed || m.gen != gen {
				s.mu.Unlock()
				return
			}
			if errors.Is(err, io.EOF) {
				s.stopLocked(m, StateClosed, "The shell exited")
			} else {
				msg := "Connection to the server lost"
				s.stopLocked(m, StateError, msg)
				s.warnLocked(Warning{Server: m.id, Name: m.info.Name, Kind: WarnError, Message: msg})
			}
			s.mu.Unlock()
			s.sendState()
			return
		}
	}
}

// output stores, forwards and scans a chunk of terminal output.
func (m *member) output(p []byte) {
	s := m.s
	var marks []markEvent
	m.mu.Lock()
	m.filter.feed(p, func(d []byte) {
		m.buf.write(d)
		m.dirty = true
		if m.capturing {
			if room := captureLimit - len(m.capture); room > 0 {
				m.capture = append(m.capture, d[:min(room, len(d))]...)
			}
		}
		if m.watched() {
			s.send(Event{Server: m.id, Data: append([]byte(nil), d...)})
		}
	}, func(mk marker) {
		ev := markEvent{marker: mk}
		switch mk.kind {
		case 'C':
			m.capturing = true
			m.capture = m.capture[:0]
		case 'D':
			if m.capturing {
				ev.started = true
				raw := m.capture
				ev.res = result{exit: mk.exit, cmd: mk.cmd, fullScreen: isFullScreen(raw), out: string(raw)}
				m.capturing = false
				m.capture = nil
			}
		}
		marks = append(marks, ev)
	})
	m.mu.Unlock()
	if len(marks) == 0 {
		return
	}
	for i := range marks {
		if marks[i].started && !marks[i].res.fullScreen {
			marks[i].res.out = normalize([]byte(marks[i].res.out))
		}
	}
	s.markers(m, marks)
}

func (m *member) watched() bool {
	return m.id == m.s.ref.Load() || m.id == m.s.view.Load()
}

func (s *Session) markers(m *member, marks []markEvent) {
	changed := false
	s.mu.Lock()
	if s.closed || s.members[m.id] != m {
		s.mu.Unlock()
		return
	}
	for _, mk := range marks {
		switch mk.kind {
		case 'R':
			changed = changed || m.compare != CompareReady
			m.compare = CompareReady
		case 'N':
			changed = changed || m.compare != CompareNone
			m.compare = CompareNone
		case 'C':
			s.commandStartedLocked(m)
		case 'D':
			if mk.started {
				s.commandDoneLocked(m, mk.res)
			}
		}
	}
	s.mu.Unlock()
	if changed {
		s.sendState()
	}
}

func (s *Session) commandStartedLocked(m *member) {
	now := time.Now()
	if m.id == s.ref.Load() {
		m.run = nil
		if m.solo {
			return
		}
		s.nextGroup++
		gid := s.nextGroup
		g := &group{ref: m.id, members: map[int64]*result{}}
		for _, id := range s.order {
			o := s.members[id]
			if o == m || !o.attached || o.solo || o.state != StateConnected || o.compare == CompareNone {
				continue
			}
			g.members[id] = nil
			if r := o.orphan; r != nil && len(o.queue) == 0 && now.Sub(r.started) < orphanWindow {
				// This terminal was faster than the reference.
				o.orphan = nil
				r.group = gid
				if r.res != nil {
					g.members[id] = r.res
				}
				continue
			}
			o.queue = append(o.queue, gid)
		}
		s.groups[gid] = g
		m.run = &run{group: gid, started: now}
		if len(s.groups) > maxGroups {
			oldest := gid
			for id := range s.groups {
				oldest = min(oldest, id)
			}
			delete(s.groups, oldest)
		}
		return
	}
	m.run = nil
	if !m.attached || m.solo {
		return
	}
	if len(m.queue) > 0 {
		gid := m.queue[0]
		m.queue = m.queue[1:]
		m.run = &run{group: gid, started: now}
		return
	}
	m.run = &run{started: now}
	m.orphan = m.run
}

func (s *Session) commandDoneLocked(m *member, res result) {
	r := m.run
	m.run = nil
	if r == nil {
		return
	}
	if r.group == 0 {
		r.res = &res // an orphan waits for the reference's command
		return
	}
	g := s.groups[r.group]
	if g == nil {
		return
	}
	if m.id == g.ref {
		g.refRes = &res
	} else if _, ok := g.members[m.id]; ok {
		g.members[m.id] = &res
	}
	s.compareLocked(r.group, g)
}

// compareLocked compares finished terminals of g with the reference.
func (s *Session) compareLocked(gid int64, g *group) {
	if g.refRes == nil {
		return
	}
	ref := s.members[g.ref]
	refName := ""
	if ref != nil {
		refName = ref.info.Name
	}
	for id, res := range g.members {
		if res == nil {
			continue
		}
		delete(g.members, id)
		m := s.members[id]
		if m == nil || res.fullScreen || g.refRes.fullScreen {
			continue
		}
		w := Warning{Server: id, Name: m.info.Name, Command: firstNonEmpty(g.refRes.cmd, res.cmd),
			Exit: res.exit, RefExit: g.refRes.exit, RefName: refName}
		switch {
		case res.exit != 0 && g.refRes.exit == 0:
			w.Kind = WarnError
			w.Message = fmt.Sprintf("Command failed with exit code %d (reference: 0)", res.exit)
		case res.exit != g.refRes.exit:
			w.Kind = WarnExit
			w.Message = fmt.Sprintf("Exit code %d differs from the reference (%d)", res.exit, g.refRes.exit)
		case res.out != g.refRes.out:
			w.Kind = WarnOutput
			w.Message = "Output differs from the reference"
		default:
			continue
		}
		w.RefOutput, w.Output = diffExcerpts(g.refRes.out, res.out)
		if w.Kind != WarnOutput && w.RefOutput == w.Output {
			w.RefOutput, w.Output = textutil.Cut(g.refRes.out, excerptMaxSize), textutil.Cut(res.out, excerptMaxSize)
		}
		s.warnLocked(w)
	}
	if len(g.members) == 0 {
		delete(s.groups, gid)
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// warnLocked records a warning and sends it.
func (s *Session) warnLocked(w Warning) {
	s.nextWarn++
	w.ID = s.nextWarn
	w.Time = time.Now().UTC()
	s.warnings = append(s.warnings, w)
	if len(s.warnings) > maxWarnings {
		s.warnings = slices.Delete(s.warnings, 0, len(s.warnings)-maxWarnings)
	}
	if m := s.members[w.Server]; m != nil {
		m.warnCount++
	}
	s.send(Event{Msg: map[string]any{"type": "warning", "item": w}})
	s.sendStateLocked()
}

// resetMatchingLocked forgets all pending command matches.
func (s *Session) resetMatchingLocked() {
	clear(s.groups)
	for _, m := range s.members {
		m.queue, m.run, m.orphan = nil, nil, nil
	}
}

// ---- requests from the browser ----

// Attach makes st the session's browser stream, replacing any previous one,
// and sends the full state.
func (s *Session) Attach() *Stream {
	c := make(chan Event, eventQueue)
	st := &Stream{C: c, c: c}
	s.sinkMu.Lock()
	if s.sink != nil {
		close(s.sink.c)
	}
	s.sink = st
	s.sinkMu.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		s.sinkMu.Lock()
		if s.sink == st {
			close(st.c)
			s.sink = nil
		}
		s.sinkMu.Unlock()
		return st
	}
	s.send(Event{Msg: map[string]any{"type": "session", "id": s.ID}})
	s.sendStateLocked()
	s.send(Event{Msg: map[string]any{"type": "warnings", "items": slices.Clone(s.warnings)}})
	s.sendPreviewsLocked(true)
	if m := s.members[s.ref.Load()]; m != nil {
		s.replayLocked(m, "ref", func() {})
	}
	if v := s.view.Load(); v != 0 && v != s.ref.Load() {
		if m := s.members[v]; m != nil {
			s.replayLocked(m, "view", func() {})
		}
	}
	return st
}

// Detach ends st if it is still the session's stream. The session waits
// ResumeWindow for a new stream before it closes.
func (s *Session) Detach(st *Stream) {
	s.sinkMu.Lock()
	defer s.sinkMu.Unlock()
	if s.sink == st {
		close(st.c)
		s.sink = nil
		s.detachedAt = time.Now()
	}
}

// Input sends keystrokes. target 0 sends to the reference and every
// attached terminal; a server id sends to that terminal only.
func (s *Session) Input(target int64, data []byte) {
	if len(data) == 0 {
		return
	}
	s.lastInput.Store(time.Now().UnixNano())
	d := append([]byte(nil), data...)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if target != 0 {
		if m := s.members[target]; m != nil {
			m.solo = true
			s.enqueueLocked(m, d)
		}
		return
	}
	ref := s.ref.Load()
	for _, id := range s.order {
		m := s.members[id]
		if m.id == ref || m.attached {
			m.solo = false
			s.enqueueLocked(m, d)
		}
	}
}

func (s *Session) enqueueLocked(m *member, d []byte) {
	if m.in == nil {
		return
	}
	select {
	case m.in <- d:
		m.overflow = false
	default:
		// The server does not read its input fast enough; stop sending to it
		// instead of blocking everybody. The reference keeps receiving
		// input, so this is reported once until its queue drains.
		if m.overflow {
			return
		}
		m.overflow = true
		m.attached = false
		m.queue, m.run, m.orphan = nil, nil, nil
		s.warnLocked(Warning{Server: m.id, Name: m.info.Name, Kind: WarnError,
			Message: "Input queue full: the terminal was detached"})
		s.log.Warn("cluster terminal detached: input queue full", "server", m.id)
	}
}

// Add opens terminals on more servers.
func (s *Session) Add(ctx context.Context, ids []int64) error {
	ids = dedupe(ids)
	s.mu.Lock()
	var fresh []int64
	for _, id := range ids {
		if s.members[id] == nil {
			fresh = append(fresh, id)
		}
	}
	total := len(s.members) + len(fresh)
	s.mu.Unlock()
	if len(fresh) == 0 {
		return nil
	}
	if limit := s.m.cfg.MaxServers(); total > limit {
		return fmt.Errorf("a cluster terminal can have at most %d servers (Settings > Terminal)", limit)
	}
	infos, err := s.m.lookup(ctx, fresh)
	if err != nil {
		return err
	}
	info := make(map[int64]Info, len(fresh))
	for i, id := range fresh {
		info[id] = infos[i]
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrNotFound
	}
	// Checked again under the lock: two Add calls may run at once.
	fresh = slices.DeleteFunc(fresh, func(id int64) bool { return s.members[id] != nil })
	if limit := s.m.cfg.MaxServers(); len(s.members)+len(fresh) > limit {
		s.mu.Unlock()
		return fmt.Errorf("a cluster terminal can have at most %d servers (Settings > Terminal)", limit)
	}
	for _, id := range fresh {
		s.addMemberLocked(id, info[id])
	}
	if s.members[s.ref.Load()] == nil && len(s.order) > 0 {
		s.setReferenceLocked(s.order[0])
	}
	s.mu.Unlock()
	s.log.Info("cluster terminal servers added", "servers", fresh)
	s.sendState()
	return nil
}

// Remove closes a terminal and removes it from the session. The server
// itself is not touched.
func (s *Session) Remove(id int64) error {
	s.mu.Lock()
	m := s.members[id]
	if m == nil {
		s.mu.Unlock()
		return ErrNotFound
	}
	s.stopLocked(m, StateClosed, "")
	delete(s.members, id)
	s.order = slices.DeleteFunc(s.order, func(v int64) bool { return v == id })
	for _, g := range s.groups {
		delete(g.members, id)
	}
	if s.view.Load() == id {
		s.view.Store(0)
	}
	if s.ref.Load() == id {
		s.ref.Store(0)
		s.resetMatchingLocked()
		if next := s.firstConnectedLocked(); next != 0 {
			s.setReferenceLocked(next)
		}
	}
	s.mu.Unlock()
	s.log.Info("cluster terminal removed", "server", id)
	s.sendState()
	return nil
}

func (s *Session) firstConnectedLocked() int64 {
	for _, id := range s.order {
		if s.members[id].state == StateConnected {
			return id
		}
	}
	if len(s.order) > 0 {
		return s.order[0]
	}
	return 0
}

// SetAttached attaches or detaches a terminal. Detached terminals keep
// running and can be inspected but receive no input.
func (s *Session) SetAttached(id int64, on bool) error {
	s.mu.Lock()
	m := s.members[id]
	if m == nil {
		s.mu.Unlock()
		return ErrNotFound
	}
	if id == s.ref.Load() {
		s.mu.Unlock()
		return errors.New("the reference terminal is always attached")
	}
	changed := m.attached != on
	m.attached = on
	m.solo = false
	m.queue, m.run, m.orphan = nil, nil, nil
	s.mu.Unlock()
	if changed {
		s.log.Info("cluster terminal attach changed", "server", id, "attached", on)
		s.sendState()
	}
	return nil
}

// SetReference makes id the reference terminal. The previous reference
// becomes an attached terminal; the others keep their state.
func (s *Session) SetReference(id int64) error {
	s.mu.Lock()
	if s.members[id] == nil {
		s.mu.Unlock()
		return ErrNotFound
	}
	if s.ref.Load() == id {
		s.mu.Unlock()
		return nil
	}
	s.setReferenceLocked(id)
	s.mu.Unlock()
	s.log.Info("cluster terminal reference changed", "server", id)
	s.sendState()
	return nil
}

func (s *Session) setReferenceLocked(id int64) {
	if old := s.members[s.ref.Load()]; old != nil {
		old.attached = true
	}
	m := s.members[id]
	m.attached = true
	m.solo = false
	s.resetMatchingLocked()
	if s.view.Load() == id {
		s.view.Store(0)
	}
	s.replayLocked(m, "ref", func() { s.ref.Store(id) })
}

// Watch opens a terminal in the viewer (0 closes the viewer).
func (s *Session) Watch(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == 0 {
		s.view.Store(0)
		return nil
	}
	m := s.members[id]
	if m == nil {
		return ErrNotFound
	}
	s.replayLocked(m, "view", func() { s.view.Store(id) })
	return nil
}

// replayLocked sends a reset and the stored output of m for the reference
// terminal (role "ref") or the viewer (role "view"). watch runs under
// m's output lock so no live output is lost or sent twice.
func (s *Session) replayLocked(m *member, role string, watch func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	watch()
	s.send(Event{Msg: map[string]any{"type": "reset", "id": m.id, "role": role}})
	b := m.buf.bytes()
	for len(b) > 0 {
		n := min(len(b), replayChunk)
		s.send(Event{Server: m.id, Data: append([]byte(nil), b[:n]...)})
		b = b[n:]
	}
}

// Resize sets the size of every terminal (all use the reference's size).
func (s *Session) Resize(cols, rows int) {
	s.mu.Lock()
	s.cols, s.rows = clampSize(cols, s.cols), clampSize(rows, s.rows)
	cols, rows = s.cols, s.rows
	var shells []*sshx.Shell
	for _, m := range s.members {
		if m.sh != nil {
			shells = append(shells, m.sh)
		}
	}
	s.send(Event{Msg: map[string]any{"type": "size", "cols": cols, "rows": rows}})
	s.mu.Unlock()
	// A resize is a network write that can block on a dead server; do not
	// hold the session lock meanwhile. Closed shells just return an error.
	for _, sh := range shells {
		go func() { _ = sh.Resize(cols, rows) }()
	}
}

// Reconnect reopens a terminal whose shell ended or failed.
func (s *Session) Reconnect(id int64) error {
	s.mu.Lock()
	m := s.members[id]
	if m == nil {
		s.mu.Unlock()
		return ErrNotFound
	}
	if m.state == StateConnecting || m.state == StateConnected {
		s.mu.Unlock()
		return nil
	}
	note := []byte("\r\n\x1b[2m--- reconnecting ---\x1b[0m\r\n")
	m.mu.Lock()
	m.buf.write(note)
	m.dirty = true
	if m.watched() {
		s.send(Event{Server: m.id, Data: note})
	}
	m.mu.Unlock()
	s.startLocked(m)
	s.mu.Unlock()
	s.sendState()
	return nil
}

// ClearWarnings removes all warnings.
func (s *Session) ClearWarnings() {
	s.mu.Lock()
	s.warnings = nil
	for _, m := range s.members {
		m.warnCount = 0
	}
	s.send(Event{Msg: map[string]any{"type": "warnings", "items": []Warning{}}})
	s.sendStateLocked()
	s.mu.Unlock()
}

// Close ends every terminal and the session.
func (s *Session) Close(reason string) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	for _, m := range s.members {
		s.stopLocked(m, StateClosed, "")
	}
	n := len(s.members)
	s.mu.Unlock()
	s.cancel()
	s.m.remove(s.ID)

	s.sinkMu.Lock()
	if s.sink != nil {
		select {
		case s.sink.c <- Event{Msg: map[string]any{"type": "closed", "reason": reason}}:
		default:
		}
		close(s.sink.c)
		s.sink = nil
	}
	s.sinkMu.Unlock()
	s.log.Info("cluster terminal closed", "servers", n, "reason", reason)
}

// ---- internals ----

// send queues an event for the browser without blocking. A stream that
// cannot keep up is closed; the browser resumes and gets a full replay.
func (s *Session) send(ev Event) {
	s.sinkMu.Lock()
	defer s.sinkMu.Unlock()
	if s.sink == nil {
		return
	}
	select {
	case s.sink.c <- ev:
	default:
		close(s.sink.c)
		s.sink = nil
		s.detachedAt = time.Now()
	}
}

func (s *Session) sendState() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.sendStateLocked()
	}
}

func (s *Session) sendStateLocked() {
	s.send(Event{Msg: map[string]any{"type": "state", "ref": s.ref.Load(), "cols": s.cols, "rows": s.rows,
		"members": s.membersLocked()}})
}

func (s *Session) membersLocked() []MemberState {
	out := make([]MemberState, 0, len(s.order))
	for _, id := range s.order {
		m := s.members[id]
		out = append(out, MemberState{ID: id, Name: m.info.Name, Host: m.info.Host, State: m.state, Error: m.err,
			Attached: m.attached || id == s.ref.Load(), Compare: m.compare, Warnings: m.warnCount})
	}
	return out
}

// Members returns the terminals (for tests and logs).
func (s *Session) Members() []MemberState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.membersLocked()
}

// Reference returns the reference terminal's server id.
func (s *Session) Reference() int64 { return s.ref.Load() }

// Warnings returns the current warnings.
func (s *Session) Warnings() []Warning {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.warnings)
}

// Output returns the stored output of a terminal without markers.
func (s *Session) Output(id int64) []byte {
	s.mu.Lock()
	m := s.members[id]
	s.mu.Unlock()
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]byte(nil), m.buf.bytes()...)
}

func (s *Session) sendPreviewsLocked(all bool) {
	var items []Preview
	for _, id := range s.order {
		m := s.members[id]
		m.mu.Lock()
		if all || m.dirty {
			m.dirty = false
			items = append(items, Preview{ID: id, Lines: tailLines(m.buf.tail(previewBytes), previewLines)})
		}
		m.mu.Unlock()
	}
	if len(items) > 0 {
		s.send(Event{Msg: map[string]any{"type": "previews", "items": items}})
	}
}

// loop sends previews and enforces the idle timeout, the resume window and
// the hook timeout.
func (s *Session) loop() {
	t := time.NewTicker(s.m.cfg.PreviewEvery)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-t.C:
			s.sinkMu.Lock()
			gone := s.sink == nil && now.Sub(s.detachedAt) > s.m.cfg.ResumeWindow
			s.sinkMu.Unlock()
			if gone {
				s.Close("The browser did not come back")
				return
			}
			if idle := s.m.cfg.IdleTimeout(); idle > 0 && now.Sub(time.Unix(0, s.lastInput.Load())) > idle {
				s.Close(fmt.Sprintf("Session closed after %s without input", idle))
				return
			}
			changed := false
			s.mu.Lock()
			for _, m := range s.members {
				if m.state == StateConnected && m.compare == ComparePending && now.After(m.readyBy) {
					m.compare = CompareNone
					changed = true
				}
			}
			s.sendPreviewsLocked(false)
			if changed {
				s.sendStateLocked()
			}
			s.mu.Unlock()
		}
	}
}
