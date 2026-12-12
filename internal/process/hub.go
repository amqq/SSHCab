package process

import "sync"

// subBuffer is the event queue length per subscriber. A subscriber that
// falls this far behind is disconnected instead of slowing the engine.
const subBuffer = 512

// Sub is a live subscription to one process.
type Sub struct {
	C        chan Event
	targetID int64 // receive output of this target (0 = none)
	pid      int64
	closed   bool
	dropped  bool // set before C is closed, so readable once C is drained
}

// Dropped reports whether the subscription was ended because the
// subscriber fell behind, not because the process finished. Only valid
// after C is closed.
func (s *Sub) Dropped() bool { return s.dropped }

// Hub fans events out to subscribers.
type Hub struct {
	mu   sync.Mutex
	subs map[int64]map[*Sub]struct{}
}

func newHub() *Hub { return &Hub{subs: map[int64]map[*Sub]struct{}{}} }

func (h *Hub) subscribe(pid, targetID int64) *Sub {
	s := &Sub{C: make(chan Event, subBuffer), targetID: targetID, pid: pid}
	h.mu.Lock()
	if h.subs[pid] == nil {
		h.subs[pid] = map[*Sub]struct{}{}
	}
	h.subs[pid][s] = struct{}{}
	h.mu.Unlock()
	return s
}

// Unsubscribe stops a subscription and closes its channel.
func (h *Hub) Unsubscribe(s *Sub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.drop(s)
}

func (h *Hub) drop(s *Sub) {
	if s.closed {
		return
	}
	s.closed = true
	delete(h.subs[s.pid], s)
	if len(h.subs[s.pid]) == 0 {
		delete(h.subs, s.pid)
	}
	close(s.C)
}

func (h *Hub) publish(pid int64, ev Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs[pid] {
		if ev.Type == "output" && s.targetID != ev.TargetID {
			continue
		}
		select {
		case s.C <- ev:
		default:
			s.dropped = true
			h.drop(s) // too slow: the client reconnects and gets a fresh snapshot
		}
	}
}

// closeProcess ends all subscriptions of a finished process after the
// final events were queued.
func (h *Hub) closeProcess(pid int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs[pid] {
		h.drop(s)
	}
}
