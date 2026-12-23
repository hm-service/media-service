package fetch

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"
)

// allowlist keeps two forms of source allow rules. Full origins match their
// scheme, host, and port exactly. Host rules match the URL host only, so they
// ignore the scheme and port: exact names, wildcard subdomains, IPs, and CIDRs.
type allowlist struct {
	origins       map[string]struct{}
	hosts         map[string]struct{}
	wildcardHosts []string
	prefixes      []netip.Prefix
}

func newAllowlist(entries []string) (*allowlist, error) {
	allowed := &allowlist{
		origins: make(map[string]struct{}, len(entries)),
		hosts:   make(map[string]struct{}, len(entries)),
	}
	for _, raw := range entries {
		if err := allowed.add(raw); err != nil {
			return nil, fmt.Errorf("allowed origin %q: %w", raw, err)
		}
	}
	return allowed, nil
}

func (a *allowlist) add(raw string) error {
	entry := strings.TrimSpace(raw)
	if entry == "" {
		return fmt.Errorf("%w: empty allow rule", ErrInvalidSource)
	}

	// Keep the original, fully qualified origin syntax exact. In particular, a
	// full origin is not widened to all ports or both schemes.
	if strings.Contains(entry, "://") {
		if strings.Contains(entry, "*") {
			return fmt.Errorf("%w: wildcard hosts must be written without a scheme or port", ErrInvalidSource)
		}
		origin, err := NormalizeOrigin(entry)
		if err != nil {
			return err
		}
		a.origins[origin] = struct{}{}
		return nil
	}

	if strings.Contains(entry, "/") {
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			return fmt.Errorf("%w: invalid IP or CIDR %q", ErrInvalidSource, entry)
		}
		// Treat IPv4-mapped IPv6 prefixes like their IPv4 equivalents; URLs
		// commonly produce mapped addresses for dual-stack servers.
		if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		a.prefixes = append(a.prefixes, prefix.Masked())
		return nil
	}

	if addr, err := netip.ParseAddr(entry); err == nil {
		if addr.Zone() != "" {
			return fmt.Errorf("%w: zoned IP address %q is not allowed", ErrInvalidSource, entry)
		}
		addr = addr.Unmap()
		a.prefixes = append(a.prefixes, netip.PrefixFrom(addr, addr.BitLen()))
		return nil
	}

	if strings.HasPrefix(entry, "*.") {
		host, ok := normalizeHostname(entry[2:])
		if !ok {
			return fmt.Errorf("%w: invalid hostname %q", ErrInvalidSource, entry)
		}
		a.wildcardHosts = append(a.wildcardHosts, "."+host)
		return nil
	}

	host, ok := normalizeHostname(entry)
	if !ok {
		return fmt.Errorf("%w: expected a full origin, hostname, IP, or CIDR; got %q", ErrInvalidSource, entry)
	}
	a.hosts[host] = struct{}{}
	return nil
}

// normalizeHostname validates an ASCII DNS-style hostname and lowercases it.
// HTTP Host names are case-insensitive and a single trailing dot denotes the
// same name, so both are canonicalized. Underscores are accepted because they
// are common in service names even though they are not valid DNS hostnames.
func normalizeHostname(name string) (string, bool) {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if name == "" || len(name) > 253 {
		return "", false
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
				return "", false
			}
		}
	}
	return name, true
}

func (a *allowlist) allows(origin string, u *url.URL) bool {
	if _, ok := a.origins[origin]; ok {
		return true
	}

	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if _, ok := a.hosts[host]; ok {
		return true
	}
	for _, suffix := range a.wildcardHosts {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}

	addr, err := netip.ParseAddr(host)
	if err != nil || addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	for _, prefix := range a.prefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}
