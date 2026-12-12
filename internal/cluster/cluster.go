// Package cluster runs Cluster Terminal sessions: one interactive shell per
// selected server, with the keystrokes typed into the reference terminal
// forwarded byte for byte to every attached terminal.
//
// Each shell is started with invisible hooks that mark the start, end and
// exit code of every command (bash and zsh). Commands that run on the
// reference and on attached terminals are matched and compared; differences
// become warnings. Warnings never stop or change anything.
//
// The package has no dependency on the web layer; the API streams Events to
// the browser and passes its requests to Session methods.
package cluster

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/amqq/SSHCab/internal/sshx"
)

// Info describes a server for display.
type Info struct {
	Name string
	Host string
}

// Backend gives sessions access to the server inventory and SSH.
type Backend interface {
	// Lookup returns the display info of a server.
	Lookup(ctx context.Context, id int64) (Info, error)
	// Dial opens an SSH connection to a server.
	Dial(ctx context.Context, id int64) (*sshx.Client, error)
}

// Config holds the limits and timings of sessions. Zero durations use the
// defaults.
type Config struct {
	MaxServers   func() int           // servers per session (Settings)
	IdleTimeout  func() time.Duration // closes a session without input; 0 = never
	ResumeWindow time.Duration        // how long a session waits for the browser to come back (60s)
	HookTimeout  time.Duration        // how long to wait for the shell hooks (10s)
	PreviewEvery time.Duration        // preview update interval (500ms)
	DialWait     time.Duration        // max wait for a free connection slot and the handshake (60s)
	Log          *slog.Logger
}

// ErrNotFound is returned for unknown sessions or servers.
var ErrNotFound = errors.New("not found")

// Manager owns all sessions.
type Manager struct {
	b   Backend
	cfg Config

	mu       sync.Mutex
	sessions map[string]*Session
}

// NewManager creates a manager.
func NewManager(b Backend, cfg Config) *Manager {
	if cfg.ResumeWindow <= 0 {
		cfg.ResumeWindow = 60 * time.Second
	}
	if cfg.HookTimeout <= 0 {
		cfg.HookTimeout = 10 * time.Second
	}
	if cfg.PreviewEvery <= 0 {
		cfg.PreviewEvery = 500 * time.Millisecond
	}
	if cfg.DialWait <= 0 {
		cfg.DialWait = 60 * time.Second
	}
	if cfg.MaxServers == nil {
		cfg.MaxServers = func() int { return 50 }
	}
	if cfg.IdleTimeout == nil {
		cfg.IdleTimeout = func() time.Duration { return 0 }
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	return &Manager{b: b, cfg: cfg, sessions: map[string]*Session{}}
}

// Create starts a session with shells on the given servers. reference must
// be one of them (0 picks the first).
func (m *Manager) Create(ctx context.Context, owner string, ids []int64, reference int64, cols, rows int) (*Session, error) {
	ids = dedupe(ids)
	if len(ids) == 0 {
		return nil, errors.New("select at least one server")
	}
	if limit := m.cfg.MaxServers(); len(ids) > limit {
		return nil, fmt.Errorf("a cluster terminal can have at most %d servers (Settings > Terminal)", limit)
	}
	if reference == 0 {
		reference = ids[0]
	}
	if !slices.Contains(ids, reference) {
		return nil, errors.New("the reference server must be one of the selected servers")
	}
	infos, err := m.lookup(ctx, ids)
	if err != nil {
		return nil, err
	}

	s := &Session{ID: randomHex(16), owner: owner, m: m, tok: randomHex(8),
		cols: clampSize(cols, 120), rows: clampSize(rows, 32),
		members: map[int64]*member{}, groups: map[int64]*group{}}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.lastInput.Store(time.Now().UnixNano())
	s.detachedAt = time.Now()
	s.log = m.cfg.Log.With("cluster_session", s.ID[:8])

	s.mu.Lock()
	for i, id := range ids {
		s.addMemberLocked(id, infos[i])
	}
	s.ref.Store(reference)
	s.mu.Unlock()

	m.mu.Lock()
	m.sessions[s.ID] = s
	m.mu.Unlock()

	s.log.Info("cluster terminal opened", "servers", len(ids), "reference", reference)
	go s.loop()
	return s, nil
}

func (m *Manager) lookup(ctx context.Context, ids []int64) ([]Info, error) {
	infos := make([]Info, len(ids))
	for i, id := range ids {
		info, err := m.b.Lookup(ctx, id)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, fmt.Errorf("server %d not found", id)
			}
			return nil, err
		}
		infos[i] = info
	}
	return infos, nil
}

// Get returns a session of owner.
func (m *Manager) Get(id, owner string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil || s.owner != owner {
		return nil, ErrNotFound
	}
	return s, nil
}

// Count returns the number of open sessions.
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

// Shutdown closes every session.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	all := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		all = append(all, s)
	}
	m.mu.Unlock()
	for _, s := range all {
		s.Close("SSHCab is shutting down")
	}
}

func (m *Manager) remove(id string) {
	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()
}

func dedupe(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func clampSize(v, def int) int {
	if v <= 0 {
		return def
	}
	return min(v, 1000)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
