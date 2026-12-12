package auth

import (
	"net/netip"
	"time"

	"github.com/maypok86/otter/v2"
)

// Limits are the failed-request limits from the panel settings.
type Limits struct {
	MaxFailures int
	Window      time.Duration
	Block       time.Duration
}

type counter struct {
	count       int
	windowStart time.Time
	ttl         time.Duration
}

type block struct {
	until time.Time
	ttl   time.Duration
}

// FailureLimiter blocks client IPs that produce too many failed requests
// (failed logins and 401/403 responses) within a time window.
type FailureLimiter struct {
	counters *otter.Cache[string, counter]
	blocks   *otter.Cache[string, block]
	now      func() time.Time
}

// LimitKey is the key failed requests are counted under: the IPv4
// address, or the /64 network of an IPv6 address, since one client usually
// controls a whole /64 and could otherwise rotate addresses.
func LimitKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil || a.Unmap().Is4() {
		return ip
	}
	p, err := a.Prefix(64)
	if err != nil {
		return ip
	}
	return p.String()
}

// NewFailureLimiter creates a limiter that tracks at most maxEntries IPs.
func NewFailureLimiter(maxEntries int) *FailureLimiter {
	return &FailureLimiter{
		counters: otter.Must(&otter.Options[string, counter]{
			MaximumSize: maxEntries,
			ExpiryCalculator: otter.ExpiryWritingFunc(func(e otter.Entry[string, counter]) time.Duration {
				return e.Value.ttl
			}),
		}),
		blocks: otter.Must(&otter.Options[string, block]{
			MaximumSize: maxEntries,
			ExpiryCalculator: otter.ExpiryWritingFunc(func(e otter.Entry[string, block]) time.Duration {
				return e.Value.ttl
			}),
		}),
		now: time.Now,
	}
}

// Blocked reports whether ip is blocked and for how much longer.
func (l *FailureLimiter) Blocked(ip string) (bool, time.Duration) {
	b, ok := l.blocks.GetIfPresent(ip)
	if !ok {
		return false, 0
	}
	left := b.until.Sub(l.now())
	if left <= 0 {
		return false, 0
	}
	return true, left
}

// Fail records a failed request from ip and blocks it when the limit is
// reached. It reports whether ip is now blocked.
func (l *FailureLimiter) Fail(ip string, lim Limits) bool {
	now := l.now()
	var reached bool
	l.counters.Compute(ip, func(old counter, found bool) (counter, otter.ComputeOp) {
		if !found || now.Sub(old.windowStart) >= lim.Window {
			old = counter{windowStart: now}
		}
		old.count++
		old.ttl = lim.Window - now.Sub(old.windowStart)
		if old.ttl <= 0 {
			old.ttl = time.Second
		}
		if old.count >= lim.MaxFailures {
			reached = true
			return counter{}, otter.InvalidateOp
		}
		return old, otter.WriteOp
	})
	if reached {
		l.blocks.Set(ip, block{until: now.Add(lim.Block), ttl: lim.Block})
	}
	return reached
}

// Reset clears the failure count for ip (after a successful login).
func (l *FailureLimiter) Reset(ip string) { l.counters.Invalidate(ip) }
