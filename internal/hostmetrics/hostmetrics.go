// Package hostmetrics samples CPU, memory and network usage of the machine
// SSHCab runs on, for the Dashboard.
package hostmetrics

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
)

// Snapshot is one sample.
type Snapshot struct {
	CPUPercent    float64   `json:"cpu_percent"`
	MemoryPercent float64   `json:"memory_percent"`
	MemoryUsed    uint64    `json:"memory_used"`
	MemoryTotal   uint64    `json:"memory_total"`
	NetUpBps      float64   `json:"net_up_bps"`   // bytes per second sent
	NetDownBps    float64   `json:"net_down_bps"` // bytes per second received
	NetUpTotal    uint64    `json:"net_up_total"`
	NetDownTotal  uint64    `json:"net_down_total"`
	SampledAt     time.Time `json:"sampled_at"`
}

// Sampler keeps the latest snapshot, refreshed at an interval read from
// settings on every tick (so interval changes apply without a restart).
type Sampler struct {
	interval func() time.Duration
	log      *slog.Logger

	mu       sync.RWMutex
	last     Snapshot
	prevSent uint64
	prevRecv uint64
	prevAt   time.Time
}

// NewSampler creates a sampler. interval is called before each wait.
func NewSampler(interval func() time.Duration, log *slog.Logger) *Sampler {
	return &Sampler{interval: interval, log: log}
}

// Run samples until ctx is cancelled.
func (s *Sampler) Run(ctx context.Context) {
	// Prime CPU and network counters so the first real sample has deltas.
	_, _ = cpu.PercentWithContext(ctx, 0, false)
	s.sample(ctx)
	for {
		d := s.interval()
		if d < time.Second {
			d = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(d):
			s.sample(ctx)
		}
	}
}

// Latest returns the most recent snapshot.
func (s *Sampler) Latest() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.last
}

func (s *Sampler) sample(ctx context.Context) {
	now := time.Now()
	snap := Snapshot{SampledAt: now.UTC()}

	if p, err := cpu.PercentWithContext(ctx, 0, false); err == nil && len(p) > 0 {
		snap.CPUPercent = p[0]
	} else if err != nil {
		s.log.Debug("cpu sample failed", "error", err)
	}
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		snap.MemoryPercent, snap.MemoryUsed, snap.MemoryTotal = vm.UsedPercent, vm.Used, vm.Total
	} else {
		s.log.Debug("memory sample failed", "error", err)
	}

	var sent, recv uint64
	if io, err := net.IOCountersWithContext(ctx, true); err == nil {
		for _, c := range io {
			if c.Name == "lo" || c.Name == "lo0" {
				continue
			}
			sent += c.BytesSent
			recv += c.BytesRecv
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	snap.NetUpTotal, snap.NetDownTotal = sent, recv
	if !s.prevAt.IsZero() {
		if secs := now.Sub(s.prevAt).Seconds(); secs > 0 {
			if sent >= s.prevSent {
				snap.NetUpBps = float64(sent-s.prevSent) / secs
			}
			if recv >= s.prevRecv {
				snap.NetDownBps = float64(recv-s.prevRecv) / secs
			}
		}
	}
	s.prevSent, s.prevRecv, s.prevAt = sent, recv, now
	s.last = snap
}
