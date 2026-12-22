package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestReadyzProbesCacheDirectory(t *testing.T) {
	s := newTestServer(t, []string{"https://allowed.example"}, "", "")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("readyz = %d, body = %s", rec.Code, rec.Body.String())
	}

	if err := os.RemoveAll(s.cfg.CacheDir); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz with missing cache dir = %d, want 503", rec.Code)
	}
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/livez", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("livez with missing cache dir = %d, want 200", rec.Code)
	}
}
