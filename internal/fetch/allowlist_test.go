package fetch

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
)

func TestAllowlistHostRules(t *testing.T) {
	tests := []struct {
		name   string
		rules  []string
		rawURL string
		allow  bool
	}{
		{"full origin matches exact scheme", []string{"https://example.com"}, "https://example.com/a", true},
		{"full origin rejects other scheme", []string{"https://example.com"}, "http://example.com/a", false},
		{"full origin rejects other port", []string{"https://example.com"}, "https://example.com:8443/a", false},
		{"full origin does not widen subdomains", []string{"https://example.com"}, "https://www.example.com/a", false},
		{"domain allows http", []string{"example.com"}, "http://example.com/a", true},
		{"domain allows any port and https", []string{"example.com"}, "https://example.com:9443/a", true},
		{"domain is case-insensitive and accepts a trailing dot", []string{"Example.COM."}, "https://example.com./a", true},
		{"domain does not match subdomains", []string{"example.com"}, "https://www.example.com/a", false},
		{"domain does not match suffix lookalike", []string{"example.com"}, "https://notexample.com/a", false},
		{"wildcard matches direct subdomain", []string{"*.example.com"}, "https://img.example.com/a", true},
		{"wildcard matches deeper subdomain", []string{"*.example.com"}, "https://a.b.example.com/a", true},
		{"wildcard does not match apex", []string{"*.example.com"}, "https://example.com/a", false},
		{"wildcard does not match suffix lookalike", []string{"*.example.com"}, "https://notexample.com/a", false},
		{"wildcard does not match trailing suffix lookalike", []string{"*.example.com"}, "https://example.com.evil/a", false},
		{"IP host matches any scheme and port", []string{"10.8.0.7"}, "http://10.8.0.7:8080/a", true},
		{"IP host rejects another address", []string{"10.8.0.7"}, "http://10.8.0.8/a", false},
		{"IPv4-mapped IPv6 matches IPv4 rule", []string{"10.8.0.7"}, "http://[::ffff:10.8.0.7]/a", true},
		{"CIDR matches start address", []string{"10.8.0.0/24"}, "http://10.8.0.0/a", true},
		{"CIDR matches last address on any port", []string{"10.8.0.0/24"}, "https://10.8.0.255:8443/a", true},
		{"CIDR rejects address outside range", []string{"10.8.0.0/24"}, "http://10.8.1.0/a", false},
		{"CIDR does not apply to domain name", []string{"10.8.0.0/24"}, "http://localhost/a", false},
		{"IPv6 host rule", []string{"2001:db8::1"}, "https://[2001:db8::1]:8443/a", true},
		{"IPv6 CIDR rule", []string{"2001:db8::/32"}, "https://[2001:db8:ffff::1]/a", true},
		{"IPv6 CIDR rejects another prefix", []string{"2001:db8::/32"}, "https://[2001:db9::1]/a", false},
		{"IPv4-mapped IPv6 CIDR matches IPv4 host", []string{"::ffff:10.8.0.0/120"}, "http://10.8.0.7/a", true},
		{"mixed rules leave exact origin restricted", []string{"example.com", "https://api.example.com"}, "https://api.example.com:8443/a", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, err := New(tc.rules, 1<<20, t.TempDir())
			if err != nil {
				t.Fatalf("New(%q): %v", tc.rules, err)
			}
			u, err := url.Parse(tc.rawURL)
			if err != nil {
				t.Fatalf("url.Parse(%q): %v", tc.rawURL, err)
			}
			err = f.validateURL(u)
			if tc.allow && err != nil {
				t.Fatalf("validateURL(%q) with %q = %v, want allowed", tc.rawURL, tc.rules, err)
			}
			if !tc.allow && !errors.Is(err, ErrOriginNotAllowed) {
				t.Fatalf("validateURL(%q) with %q = %v, want ErrOriginNotAllowed", tc.rawURL, tc.rules, err)
			}
		})
	}
}

func TestDownloadAcceptsCIDRHostRule(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("cidr source bytes"))
	}))
	defer srv.Close()

	f := newTestFetcher(t, []string{"127.0.0.0/8"}, 1<<20)
	path, size, err := f.Download(context.Background(), srv.URL+"/file")
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	if size != int64(len("cidr source bytes")) {
		t.Fatalf("size = %d", size)
	}
}

func TestNewRejectsInvalidHostRules(t *testing.T) {
	invalid := []string{
		"10.8.0.0/33",
		"not-a-cidr/24",
		"example..com",
		"-example.com",
		"example-.com",
		"exa mple.com",
		"*.example..com",
		"*",
		"*.",
		"https://*.example.com",
		"https://example.com/path",
	}
	for _, raw := range invalid {
		t.Run(raw, func(t *testing.T) {
			if _, err := New([]string{raw}, 1<<20, t.TempDir()); err == nil {
				t.Fatalf("New accepted invalid allow rule %q", raw)
			}
		})
	}
}
