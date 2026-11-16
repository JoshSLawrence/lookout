package clientip_test

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/clientip"
)

func TestResolve(t *testing.T) {
	compose := clientip.Resolver{TrustedProxies: []netip.Prefix{
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("fd00::/8"),
	}}
	tests := []struct {
		name     string
		resolver clientip.Resolver
		peer     string
		xff      []string
		want     string
	}{
		{
			name: "no trusted proxies: the peer, whatever the header says",
			peer: "203.0.113.7:51000", xff: []string{"198.51.100.1"},
			want: "203.0.113.7",
		},
		{
			name: "untrusted peer: its header is ignored", resolver: compose,
			peer: "203.0.113.7:51000", xff: []string{"198.51.100.1"},
			want: "203.0.113.7",
		},
		{
			name: "trusted peer without the header: the peer", resolver: compose,
			peer: "172.18.0.5:40000",
			want: "172.18.0.5",
		},
		{
			name: "trusted peer: the client it saw", resolver: compose,
			peer: "172.18.0.5:40000", xff: []string{"198.51.100.1"},
			want: "198.51.100.1",
		},
		{
			name: "a spoofed left part is ignored", resolver: compose,
			peer: "172.18.0.5:40000", xff: []string{"192.0.2.66, 10.9.9.9, 198.51.100.1"},
			want: "198.51.100.1",
		},
		{
			name: "a spoofed header line before the proxy's is ignored", resolver: compose,
			peer: "172.18.0.5:40000", xff: []string{"192.0.2.66", "198.51.100.1"},
			want: "198.51.100.1",
		},
		{
			name: "trusted hops are skipped", resolver: compose,
			peer: "172.18.0.5:40000", xff: []string{"192.0.2.66, 198.51.100.1, 172.18.0.9"},
			want: "198.51.100.1",
		},
		{
			name: "every hop trusted: the left-most", resolver: compose,
			peer: "172.18.0.5:40000", xff: []string{"172.18.0.1, 172.18.0.9"},
			want: "172.18.0.1",
		},
		{
			name: "garbage stops at the trusted hop to its right", resolver: compose,
			peer: "172.18.0.5:40000", xff: []string{"198.51.100.1, not-an-ip, 172.18.0.9"},
			want: "172.18.0.9",
		},
		{
			name: "garbage right after the peer: the peer", resolver: compose,
			peer: "172.18.0.5:40000", xff: []string{"198.51.100.1, unknown"},
			want: "172.18.0.5",
		},
		{
			name: "an empty header: the peer", resolver: compose,
			peer: "172.18.0.5:40000", xff: []string{""},
			want: "172.18.0.5",
		},
		{
			name: "IPv6 peer and client", resolver: compose,
			peer: "[fd00::5]:40000", xff: []string{"2001:db8::1"},
			want: "2001:db8::1",
		},
		{
			name: "a client with a port", resolver: compose,
			peer: "172.18.0.5:40000", xff: []string{"[2001:db8::1]:443"},
			want: "2001:db8::1",
		},
		{
			// Trusting only the Compose network, a LAN client behind a host
			// proxy can't forge an address further left.
			name:     "a LAN client behind the Compose gateway",
			resolver: clientip.Resolver{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("172.18.0.0/24")}},
			peer:     "172.18.0.3:40000", xff: []string{"6.6.6.6, 192.168.1.20, 172.18.0.1"},
			want: "192.168.1.20",
		},
		{
			name: "an IPv4-mapped peer is matched as IPv4", resolver: compose,
			peer: "[::ffff:172.18.0.5]:40000", xff: []string{"198.51.100.1"},
			want: "198.51.100.1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/auth/login", nil)
			r.RemoteAddr = tt.peer
			for _, v := range tt.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := tt.resolver.Resolve(r); got != netip.MustParseAddr(tt.want) {
				t.Errorf("Resolve = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestResolveUnparseablePeer(t *testing.T) {
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r.RemoteAddr = "@"
	if got := (clientip.Resolver{}).Resolve(r); got.IsValid() {
		t.Errorf("Resolve = %v, want the zero Addr", got)
	}
}

func TestKey(t *testing.T) {
	for addr, want := range map[string]string{
		"198.51.100.1":           "198.51.100.1",
		"2001:db8:1:2:3:4:5:6":   "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff::abc": "2001:db8:1:2::/64",
		"2001:db8:1:3::1":        "2001:db8:1:3::/64",
	} {
		if got := clientip.Key(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Key(%s) = %q, want %q", addr, got, want)
		}
	}
}
