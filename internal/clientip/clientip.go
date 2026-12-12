// Package clientip finds the real client IP of a request, trusting forwarded
// headers only when the TCP peer is a configured CDN or proxy.
package clientip

import (
	"net/netip"
	"strings"
)

// Resolver resolves client IPs. The zero value trusts nothing.
type Resolver struct {
	Enabled bool
	Trusted []netip.Prefix
	Headers []string // checked in order; the first present header wins
}

// HeaderGetter returns the value of a request header ("" if absent).
type HeaderGetter func(name string) string

func (r *Resolver) isTrusted(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range r.Trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// IsTrustedPeer reports whether the TCP peer is a trusted CDN/proxy.
func (r *Resolver) IsTrustedPeer(peer string) bool {
	a, err := netip.ParseAddr(peer)
	return err == nil && r.Enabled && r.isTrusted(a)
}

// Resolve returns the client IP for a request from peer (the TCP remote
// address without port). Headers are ignored unless peer is trusted.
func (r *Resolver) Resolve(peer string, header HeaderGetter) string {
	pa, err := netip.ParseAddr(peer)
	if err != nil {
		return peer
	}
	pa = pa.Unmap()
	if !r.Enabled || !r.isTrusted(pa) {
		return pa.String()
	}
	for _, h := range r.Headers {
		v := strings.TrimSpace(header(h))
		if v == "" {
			continue
		}
		if strings.EqualFold(h, "X-Forwarded-For") || strings.Contains(v, ",") {
			if ip, ok := r.fromList(v); ok {
				return ip
			}
			continue
		}
		if a, ok := parseAddr(v); ok {
			return a.String()
		}
	}
	return pa.String()
}

// fromList walks an X-Forwarded-For list right to left and returns the first
// address that is not a trusted proxy.
func (r *Resolver) fromList(v string) (string, bool) {
	parts := strings.Split(v, ",")
	var last netip.Addr
	for i := len(parts) - 1; i >= 0; i-- {
		a, ok := parseAddr(strings.TrimSpace(parts[i]))
		if !ok {
			// An unparsable entry means the rest of the list is untrustworthy.
			break
		}
		last = a
		if !r.isTrusted(a) {
			return a.String(), true
		}
	}
	if last.IsValid() {
		return last.String(), true
	}
	return "", false
}

// parseAddr accepts "1.2.3.4", "1.2.3.4:567", "[::1]:80" and "::1".
func parseAddr(s string) (netip.Addr, bool) {
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap(), true
	}
	return netip.Addr{}, false
}
