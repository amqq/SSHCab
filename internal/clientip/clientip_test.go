package clientip

import (
	"net/netip"
	"testing"
)

func headers(m map[string]string) HeaderGetter {
	return func(n string) string { return m[n] }
}

func TestResolve(t *testing.T) {
	r := &Resolver{
		Enabled: true,
		Trusted: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("::1/128")},
		Headers: []string{"CF-Connecting-IP", "X-Forwarded-For"},
	}
	cases := []struct {
		name string
		peer string
		h    map[string]string
		want string
	}{
		{"untrusted peer ignores headers", "203.0.113.9", map[string]string{"CF-Connecting-IP": "1.1.1.1"}, "203.0.113.9"},
		{"trusted peer uses first header", "10.1.2.3", map[string]string{"CF-Connecting-IP": "1.1.1.1", "X-Forwarded-For": "2.2.2.2"}, "1.1.1.1"},
		{"falls back to XFF", "10.1.2.3", map[string]string{"X-Forwarded-For": "2.2.2.2"}, "2.2.2.2"},
		{"XFF skips trusted hops from the right", "10.1.2.3", map[string]string{"X-Forwarded-For": "6.6.6.6, 3.3.3.3, 10.9.9.9"}, "3.3.3.3"},
		{"invalid header ignored", "10.1.2.3", map[string]string{"CF-Connecting-IP": "nope"}, "10.1.2.3"},
		{"ipv6 trusted peer", "::1", map[string]string{"CF-Connecting-IP": "2001:db8::5"}, "2001:db8::5"},
		{"mapped ipv4 peer", "::ffff:10.0.0.1", map[string]string{"CF-Connecting-IP": "4.4.4.4"}, "4.4.4.4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := r.Resolve(tc.peer, headers(tc.h)); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestDisabledIgnoresHeaders(t *testing.T) {
	r := &Resolver{Enabled: false, Trusted: []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}, Headers: []string{"X-Real-IP"}}
	if got := r.Resolve("10.0.0.1", headers(map[string]string{"X-Real-IP": "1.1.1.1"})); got != "10.0.0.1" {
		t.Fatalf("got %s", got)
	}
}
