package httpapi

import (
	"net/http"
	"net/netip"
	"strings"
)

// clientIP returns the client address as a bare IP. Forwarding headers are
// honored only when the direct peer is in trusted.
func clientIP(r *http.Request, trusted []netip.Prefix) string {
	peer, ok := parseClientAddr(r.RemoteAddr)
	if !ok {
		return ""
	}
	if !containsAddr(trusted, peer) {
		return peer.String()
	}

	forwarded := forwardedFor(r)
	if len(forwarded) > 0 {
		for i := len(forwarded) - 1; i >= 0; i-- {
			if !containsAddr(trusted, forwarded[i]) {
				return forwarded[i].String()
			}
		}
		return forwarded[0].String()
	}

	if realIP, ok := parseClientAddr(r.Header.Get("X-Real-IP")); ok {
		return realIP.String()
	}
	return peer.String()
}

func forwardedFor(r *http.Request) []netip.Addr {
	var addresses []netip.Addr
	for _, header := range r.Header.Values("X-Forwarded-For") {
		for _, entry := range strings.Split(header, ",") {
			if addr, ok := parseClientAddr(entry); ok {
				addresses = append(addresses, addr)
			}
		}
	}
	return addresses
}

func containsAddr(prefixes []netip.Prefix, addr netip.Addr) bool {
	for _, prefix := range prefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func parseClientAddr(raw string) (netip.Addr, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return netip.Addr{}, false
	}
	if addrPort, err := netip.ParseAddrPort(raw); err == nil {
		return addrPort.Addr().Unmap(), true
	}
	raw = strings.Trim(raw, "[]")
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}
