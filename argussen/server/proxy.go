package main

// A reverse proxy in front of a standalone ArgusSen (nginx, Caddy, Traefik, a tunnel …): only proxies listed in
// "trusted_proxies" are believed about the client's address (X-Forwarded-For) – anybody can send that header.

import (
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

var trustedProxies []netip.Prefix

// parseNets: "10.0.0.5" or "10.20.0.0/16" → networks (invalid entries are skipped).
func parseNets(list []string) []netip.Prefix {
	var out []netip.Prefix
	for _, v := range list {
		v = strings.TrimSpace(v)
		if p, err := netip.ParsePrefix(v); err == nil {
			out = append(out, p.Masked())
		} else if a, err := netip.ParseAddr(v); err == nil {
			out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
		}
	}
	return out
}

// fromProxy: the request was sent by a trusted proxy.
func fromProxy(r *http.Request) bool {
	a, err := netip.ParseAddrPort(r.RemoteAddr)
	return err == nil && slices.ContainsFunc(trustedProxies, func(p netip.Prefix) bool { return p.Contains(a.Addr().Unmap()) })
}

// proxiedIP: the client's address reported by a trusted proxy (the last address in X-Forwarded-For), or nil.
func proxiedIP(r *http.Request) net.IP {
	xff := strings.Join(r.Header.Values("X-Forwarded-For"), ",") // some proxies add a header line instead of extending the client's
	if xff == "" || !fromProxy(r) {
		return nil
	}
	parts := strings.Split(xff, ",")
	return net.ParseIP(strings.TrimSpace(parts[len(parts)-1]))
}

// trustedLAN: the request came through a trusted proxy from a client on a private network.
func trustedLAN(r *http.Request) bool {
	ip := proxiedIP(r)
	return ip != nil && (ip.IsPrivate() || ip.IsLoopback())
}
