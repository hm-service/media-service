package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestClientIPUsesForwardedForOnlyForTrustedPeer(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("2001:db8::/32")}
	cases := []struct {
		name   string
		remote string
		xff    []string
		realIP string
		want   string
	}{
		{
			name:   "untrusted peer ignores forwarding headers",
			remote: "203.0.113.9:1234",
			xff:    []string{"198.51.100.1"},
			realIP: "198.51.100.2",
			want:   "203.0.113.9",
		},
		{
			name:   "trusted peer without forwarding returns peer",
			remote: "10.0.0.2:1234",
			want:   "10.0.0.2",
		},
		{
			name:   "walks forwarded chain right to left",
			remote: "10.0.0.2:1234",
			xff:    []string{"198.51.100.7, 10.0.0.3"},
			want:   "198.51.100.7",
		},
		{
			name:   "reads every forwarded header line",
			remote: "10.0.0.2:1234",
			xff:    []string{"ignored-bad, 198.51.100.8", "10.0.0.3"},
			want:   "198.51.100.8",
		},
		{
			name:   "all forwarded entries trusted falls back to leftmost",
			remote: "10.0.0.2:1234",
			xff:    []string{"10.0.0.4, 10.0.0.3"},
			want:   "10.0.0.4",
		},
		{
			name:   "trusted peer X-Real-IP fallback",
			remote: "10.0.0.2:1234",
			realIP: "198.51.100.50",
			want:   "198.51.100.50",
		},
		{
			name:   "forwarded value with port and IPv6",
			remote: "[2001:db8::1]:443",
			xff:    []string{"[2001:db8::5]:9000"},
			want:   "2001:db8::5",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tc.remote
			for _, value := range tc.xff {
				r.Header.Add("X-Forwarded-For", value)
			}
			if tc.realIP != "" {
				r.Header.Set("X-Real-IP", tc.realIP)
			}
			if got := clientIP(r, trusted); got != tc.want {
				t.Fatalf("clientIP = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseClientAddr(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "127.0.0.1:8080", "[::1]:8080", "::1", "[::1]"} {
		if _, ok := parseClientAddr(raw); !ok {
			t.Errorf("parseClientAddr(%q) failed", raw)
		}
	}
	for _, raw := range []string{"", "not-an-ip", "127.0.0.1:bad"} {
		if _, ok := parseClientAddr(raw); ok {
			t.Errorf("parseClientAddr(%q) succeeded", raw)
		}
	}
}
