package fetch

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func newTestFetcher(t *testing.T, origins []string, maxBytes int64) *Fetcher {
	t.Helper()
	f, err := New(origins, maxBytes, t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return f
}

func TestDownload(t *testing.T) {
	want := []byte("source bytes")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		_, _ = w.Write(want)
	}))
	defer srv.Close()

	f := newTestFetcher(t, []string{srv.URL}, 1<<20)
	path, size, err := f.Download(context.Background(), srv.URL+"/file")
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) || size != int64(len(want)) {
		t.Fatalf("got %q size %d, want %q", got, size, want)
	}
}

func TestDownloadUsesConfiguredCacheDir(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("cached source bytes"))
	}))
	defer srv.Close()
	cacheDir := filepath.Join(t.TempDir(), "nested", "cache")
	f, err := New([]string{srv.URL}, 1<<20, cacheDir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	path, _, err := f.Download(context.Background(), srv.URL+"/file")
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	if got := filepath.Dir(path); got != cacheDir {
		t.Fatalf("temporary file dir = %q, want configured cache dir %q", got, cacheDir)
	}
	if _, err := os.Stat(cacheDir); err != nil {
		t.Fatalf("configured cache dir was not created: %v", err)
	}
}

func TestDownloadRejectsDisallowedOriginBeforeRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("should not be read"))
	}))
	defer srv.Close()

	f := newTestFetcher(t, []string{"https://trusted.invalid"}, 1<<20)
	_, _, err := f.Download(context.Background(), srv.URL+"/file")
	if !errors.Is(err, ErrOriginNotAllowed) {
		t.Fatalf("Download error = %v, want ErrOriginNotAllowed", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("disallowed server received %d requests", hits.Load())
	}
}

func TestDownloadRejectsTrustedRedirectToDisallowedOrigin(t *testing.T) {
	var untrustedHits atomic.Int32
	untrusted := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		untrustedHits.Add(1)
		_, _ = w.Write([]byte("untrusted body"))
	}))
	defer untrusted.Close()

	trusted := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, untrusted.URL+"/file", http.StatusFound)
	}))
	defer trusted.Close()

	f := newTestFetcher(t, []string{trusted.URL}, 1<<20)
	_, _, err := f.Download(context.Background(), trusted.URL+"/redirect")
	if !errors.Is(err, ErrOriginNotAllowed) {
		t.Fatalf("Download error = %v, want ErrOriginNotAllowed", err)
	}
	if untrustedHits.Load() != 0 {
		t.Fatalf("untrusted redirect target received %d requests", untrustedHits.Load())
	}
}

func TestDownloadFollowsRedirectBetweenAllowedOrigins(t *testing.T) {
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("redirected body"))
	}))
	defer destination.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL+"/file", http.StatusTemporaryRedirect)
	}))
	defer origin.Close()

	f := newTestFetcher(t, []string{origin.URL, destination.URL}, 1<<20)
	path, _, err := f.Download(context.Background(), origin.URL+"/redirect")
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "redirected body" {
		t.Fatalf("body = %q", got)
	}
}

func TestDownloadRejectsTooManyRedirects(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/loop", http.StatusFound)
	}))
	defer srv.Close()

	f := newTestFetcher(t, []string{srv.URL}, 1<<20)
	_, _, err := f.Download(context.Background(), srv.URL+"/loop")
	if !errors.Is(err, ErrTooManyRedirects) {
		t.Fatalf("Download error = %v, want ErrTooManyRedirects", err)
	}
}

func TestDownloadFollowsExactlyMaxRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := 0
		if _, err := fmt.Sscanf(r.URL.Query().Get("n"), "%d", &n); err != nil {
			http.Error(w, "bad n", http.StatusBadRequest)
			return
		}
		if n == 0 {
			_, _ = w.Write([]byte("arrived"))
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/hop?n=%d", n-1), http.StatusFound)
	}))
	defer srv.Close()
	f := newTestFetcher(t, []string{srv.URL}, 1<<20)

	path, _, err := f.Download(context.Background(), fmt.Sprintf("%s/hop?n=%d", srv.URL, maxRedirects))
	if err != nil {
		t.Fatalf("Download after %d redirects: %v", maxRedirects, err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })

	_, _, err = f.Download(context.Background(), fmt.Sprintf("%s/hop?n=%d", srv.URL, maxRedirects+1))
	if !errors.Is(err, ErrTooManyRedirects) {
		t.Fatalf("Download error after %d redirects = %v, want ErrTooManyRedirects", maxRedirects+1, err)
	}
}

func TestDownloadRejectsOversizedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush() // force chunked transfer: Content-Length is unknown
		_, _ = w.Write([]byte("123456"))
	}))
	defer srv.Close()

	f := newTestFetcher(t, []string{srv.URL}, 5)
	_, _, err := f.Download(context.Background(), srv.URL+"/file")
	if !errors.Is(err, ErrSourceTooLarge) {
		t.Fatalf("Download error = %v, want ErrSourceTooLarge", err)
	}
}

func TestDownloadRejectsDeclaredOversizedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "6")
		_, _ = w.Write([]byte("123456"))
	}))
	defer srv.Close()

	f := newTestFetcher(t, []string{srv.URL}, 5)
	_, _, err := f.Download(context.Background(), srv.URL+"/file")
	if !errors.Is(err, ErrSourceTooLarge) {
		t.Fatalf("Download error = %v, want ErrSourceTooLarge", err)
	}
}

func TestDownloadRejectsEmptyResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	f := newTestFetcher(t, []string{srv.URL}, 5)
	_, _, err := f.Download(context.Background(), srv.URL+"/empty")
	if !errors.Is(err, ErrEmptySource) {
		t.Fatalf("Download error = %v, want ErrEmptySource", err)
	}
}

func TestDownloadReportsUpstreamStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusNotFound)
	}))
	defer srv.Close()

	f := newTestFetcher(t, []string{srv.URL}, 5)
	_, _, err := f.Download(context.Background(), srv.URL+"/missing")
	var statusErr *StatusError
	if !errors.As(err, &statusErr) || statusErr.Code != http.StatusNotFound {
		t.Fatalf("Download error = %v, want StatusError 404", err)
	}
}

func TestDownloadRejectsInvalidSource(t *testing.T) {
	f := newTestFetcher(t, []string{"http://source.test"}, 5)
	for _, raw := range []string{"file:///etc/passwd", "not a url", "ftp://source.test/file"} {
		if _, _, err := f.Download(context.Background(), raw); !errors.Is(err, ErrInvalidSource) {
			t.Errorf("Download(%q) error = %v, want ErrInvalidSource", raw, err)
		}
	}
}

func TestDownloadReportsUnavailableUpstream(t *testing.T) {
	f := newTestFetcher(t, []string{"http://127.0.0.1:1"}, 5)
	_, _, err := f.Download(context.Background(), "http://127.0.0.1:1/file")
	if !errors.Is(err, ErrUpstreamUnavailable) {
		t.Fatalf("Download error = %v, want ErrUpstreamUnavailable", err)
	}
}

func TestDownloadHonorsCanceledContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := newTestFetcher(t, []string{srv.URL}, 5)
	_, _, err := f.Download(ctx, srv.URL+"/file")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Download error = %v, want context.Canceled", err)
	}
}

func TestNormalizeOrigin(t *testing.T) {
	valid := []struct{ in, want string }{
		{"https://Example.com", "https://example.com"},
		{"HTTPS://Example.COM:443/", "https://example.com"},
		{"http://example.com:80", "http://example.com"},
		{"http://example.com:8080", "http://example.com:8080"},
		{"http://[::1]:8080", "http://[::1]:8080"},
		{"http://[::1]", "http://[::1]"},
	}
	for _, c := range valid {
		got, err := NormalizeOrigin(c.in)
		if err != nil || got != c.want {
			t.Errorf("NormalizeOrigin(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	invalid := []string{
		"", "example.com", "ftp://example.com", "https://example.com/path",
		"https://example.com?x=1", "https://example.com/#frag", "https://user@example.com",
	}
	for _, in := range invalid {
		if got, err := NormalizeOrigin(in); err == nil {
			t.Errorf("NormalizeOrigin(%q) = %q, want error", in, got)
		}
	}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cacheDir := t.TempDir()
	if _, err := New(nil, 5, cacheDir); err == nil {
		t.Fatal("New accepted no origins")
	}
	if _, err := New([]string{"https://example.com"}, 0, cacheDir); err == nil {
		t.Fatal("New accepted non-positive maxBytes")
	}
	if _, err := New([]string{"https://example.com/path"}, 5, cacheDir); err == nil {
		t.Fatal("New accepted an origin with a path")
	}
}
