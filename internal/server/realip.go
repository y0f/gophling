package server

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// RealIP rewrites r.RemoteAddr to the client behind trusted proxies. The
// X-Forwarded-For header is read only when the TCP peer is trusted, and the
// rightmost untrusted hop is the client: entries left of it are unverifiable.
// Port 0 keeps the host:port shape that later readers split.
func RealIP(trusted []netip.Prefix) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if len(trusted) == 0 {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if peer, ok := parseAddr(r.RemoteAddr); ok && isTrusted(peer, trusted) {
				client := forwardedClient(peer, r.Header, trusted)
				r.RemoteAddr = net.JoinHostPort(client.String(), "0")
			}
			next.ServeHTTP(w, r)
		})
	}
}

func forwardedClient(peer netip.Addr, h http.Header, trusted []netip.Prefix) netip.Addr {
	hops := forwardedFor(h)
	client := peer
	for i := len(hops) - 1; i >= 0; i-- {
		hop, ok := parseAddr(hops[i])
		if !ok {
			// Do not guess past a hop a trusted proxy wrote as garbage.
			return peer
		}
		if !isTrusted(hop, trusted) {
			return hop
		}
		// Every hop so far is trusted infrastructure, so the leftmost one is
		// the originating client as that infrastructure saw it.
		client = hop
	}
	return client
}

func forwardedFor(h http.Header) []string {
	var hops []string
	for _, value := range h.Values("X-Forwarded-For") {
		for _, hop := range strings.Split(value, ",") {
			if hop = strings.TrimSpace(hop); hop != "" {
				hops = append(hops, hop)
			}
		}
	}
	return hops
}

// parseAddr accepts ip, ip:port and [ipv6]:port, and unmaps IPv4-mapped IPv6
// so such a peer matches an IPv4 prefix.
func parseAddr(s string) (netip.Addr, bool) {
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func isTrusted(addr netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}
