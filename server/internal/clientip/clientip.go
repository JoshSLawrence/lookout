// Package clientip works out which client sent an HTTP request, trusting
// X-Forwarded-For only as far as it was written by trusted proxies.
package clientip

import (
	"net/http"
	"net/netip"
	"strings"
)

// Resolver finds a request's client IP. The zero Resolver trusts no proxy,
// so the client is always the TCP peer.
type Resolver struct {
	// TrustedProxies are the networks whose X-Forwarded-For Lookout
	// believes, such as the network the web container's nginx is on.
	TrustedProxies []netip.Prefix
}

// Resolve returns r's client IP, or the zero Addr if r.RemoteAddr isn't an
// IP address.
//
// When the TCP peer is a trusted proxy, it reads X-Forwarded-For from the
// right, the end each proxy appends to, and returns the first address that
// isn't a trusted proxy: the client that the nearest trusted proxy saw.
// Anything to its left came from the client and could be forged. If every
// address is trusted, it returns the left-most. An entry that isn't an IP
// address stops the search at the address to its right, which a trusted
// proxy wrote.
func (res Resolver) Resolve(r *http.Request) netip.Addr {
	peer := parseAddr(r.RemoteAddr)
	if !peer.IsValid() || !res.trusted(peer) {
		return peer
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	client := peer
	for i := len(hops) - 1; i >= 0; i-- {
		hop := parseAddr(strings.TrimSpace(hops[i]))
		if !hop.IsValid() {
			break
		}
		client = hop
		if !res.trusted(hop) {
			break
		}
	}
	return client
}

func (res Resolver) trusted(addr netip.Addr) bool {
	for _, p := range res.TrustedProxies {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// parseAddr parses an IP address, with or without a port, and unmaps an
// IPv4-mapped IPv6 address to IPv4.
func parseAddr(s string) netip.Addr {
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap()
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap()
	}
	return netip.Addr{}
}

// Key is the key to rate-limit addr by: the address itself for IPv4, and
// its /64 network for IPv6, since one end site usually holds a whole /64
// and could otherwise step around a per-IP limit by changing address.
func Key(addr netip.Addr) string {
	if addr.Is6() {
		p, _ := addr.WithZone("").Prefix(64)
		return p.String()
	}
	return addr.String()
}
