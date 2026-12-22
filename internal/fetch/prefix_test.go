package fetch

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReadPrefixReadsOnlyRequestedBytes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		_, _ = w.Write([]byte("abcdefghijklmnopqrstuvwxyz"))
	}))
	defer srv.Close()

	f := newTestFetcher(t, []string{srv.URL}, 1<<20)
	got, err := f.ReadPrefix(context.Background(), srv.URL+"/file", 8)
	if err != nil {
		t.Fatalf("ReadPrefix: %v", err)
	}
	if string(got) != "abcdefgh" {
		t.Fatalf("prefix = %q, want abcdefgh", got)
	}
}

func TestReadPrefixRejectsDisallowedOrigin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("unallowed origin was contacted")
	}))
	defer srv.Close()

	f := newTestFetcher(t, []string{"https://trusted.invalid"}, 1<<20)
	_, err := f.ReadPrefix(context.Background(), srv.URL+"/file", 8)
	if !errors.Is(err, ErrOriginNotAllowed) {
		t.Fatalf("ReadPrefix error = %v, want ErrOriginNotAllowed", err)
	}
}

func TestReadPrefixRejectsEmptySource(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	f := newTestFetcher(t, []string{srv.URL}, 1<<20)
	_, err := f.ReadPrefix(context.Background(), srv.URL+"/empty", 8)
	if !errors.Is(err, ErrEmptySource) {
		t.Fatalf("ReadPrefix error = %v, want ErrEmptySource", err)
	}
}
