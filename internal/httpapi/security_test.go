package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSecurityHeaders(t *testing.T) {
	s := newTestServer(t, []string{"https://allowed.example"}, "", "")
	cases := []struct {
		name, method, path string
		want               int
	}{
		{"live", http.MethodGet, "/livez", http.StatusOK},
		{"functions", http.MethodGet, "/functions", http.StatusOK},
		{"invalid query", http.MethodGet, "/image/thumbnail", http.StatusBadRequest},
		{"not found", http.MethodGet, "/missing/path", http.StatusNotFound},
		{"method not allowed", http.MethodPost, "/livez", http.StatusMethodNotAllowed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.want, rec.Body.String())
			}
			for name, value := range map[string]string{
				"X-Content-Type-Options": "nosniff",
				"Referrer-Policy":        "no-referrer",
				"X-Frame-Options":        "DENY",
			} {
				if got := rec.Header().Get(name); got != value {
					t.Errorf("%s = %q, want %q", name, got, value)
				}
			}
		})
	}
}
