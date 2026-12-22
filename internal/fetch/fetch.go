// Package fetch downloads a source URL into an ephemeral file after applying
// the configured origin allowlist.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const maxRedirects = 5

var (
	ErrInvalidSource       = errors.New("fetch: invalid source URL")
	ErrOriginNotAllowed    = errors.New("fetch: source origin is not allowed")
	ErrSourceTooLarge      = errors.New("fetch: source exceeds size limit")
	ErrEmptySource         = errors.New("fetch: source is empty")
	ErrTooManyRedirects    = errors.New("fetch: too many redirects")
	ErrUpstreamUnavailable = errors.New("fetch: upstream unavailable")
)

// StatusError reports a non-200 response from the source.
type StatusError struct {
	Code int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("fetch: source responded with HTTP %d", e.Code)
}

// Fetcher downloads source URLs. It only makes GET requests and follows at most
// maxRedirects redirects, validating every hop against the origin allowlist.
type Fetcher struct {
	allowed  map[string]struct{}
	maxBytes int64
	cacheDir string
	client   *http.Client
}

// New constructs a fetcher from allowed origins. Origins are canonicalized;
// invalid entries make startup fail rather than silently widening the allowlist.
func New(allowedOrigins []string, maxBytes int64, cacheDir string) (*Fetcher, error) {
	if len(allowedOrigins) == 0 {
		return nil, fmt.Errorf("at least one allowed origin is required")
	}
	if maxBytes <= 0 {
		return nil, fmt.Errorf("max source bytes must be positive, got %d", maxBytes)
	}
	if cacheDir == "" {
		cacheDir = os.TempDir()
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return nil, fmt.Errorf("prepare cache directory: %w", err)
	}

	f := &Fetcher{
		allowed:  make(map[string]struct{}, len(allowedOrigins)),
		maxBytes: maxBytes,
		cacheDir: cacheDir,
	}
	for _, raw := range allowedOrigins {
		origin, err := NormalizeOrigin(raw)
		if err != nil {
			return nil, fmt.Errorf("allowed origin %q: %w", raw, err)
		}
		f.allowed[origin] = struct{}{}
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	f.client = &http.Client{Transport: transport, CheckRedirect: f.checkRedirect}
	return f, nil
}

// NormalizeOrigin validates one allowed-origin entry and returns its canonical
// scheme://host[:port] form. Entries with a path, query, fragment, or userinfo are
// rejected because ALLOWED_ORIGINS is an origin allowlist, not a URL list.
func NormalizeOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidSource, err)
	}
	if u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("%w: origin must not have a path, query, or fragment", ErrInvalidSource)
	}
	return canonicalOrigin(u)
}

func (f *Fetcher) validateURL(u *url.URL) error {
	origin, err := canonicalOrigin(u)
	if err != nil {
		return err
	}
	if _, ok := f.allowed[origin]; !ok {
		return ErrOriginNotAllowed
	}
	return nil
}

func canonicalOrigin(u *url.URL) (string, error) {
	if u == nil || u.Opaque != "" || u.User != nil || u.Host == "" {
		return "", ErrInvalidSource
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", ErrInvalidSource
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", ErrInvalidSource
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", ErrInvalidSource
		}
	}
	if port == "" {
		if scheme == "http" {
			port = "80"
		} else {
			port = "443"
		}
	}
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		return scheme + "://" + host + ":" + port, nil
	}
	return scheme + "://" + host, nil
}

func (f *Fetcher) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects {
		return ErrTooManyRedirects
	}
	if err := f.validateURL(req.URL); err != nil {
		return fmt.Errorf("%w: redirect target is not allowed", ErrOriginNotAllowed)
	}
	return nil
}

// Download fetches raw into a new temporary file. The caller owns the returned
// path and must remove it. No response body is retained by the Fetcher.
func (f *Fetcher) Download(ctx context.Context, raw string) (path string, size int64, err error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", 0, fmt.Errorf("%w: %v", ErrInvalidSource, err)
	}
	if err := f.validateURL(u); err != nil {
		return "", 0, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", 0, fmt.Errorf("%w: %v", ErrInvalidSource, err)
	}
	req.Header.Set("Accept", "*/*")

	resp, err := f.client.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", 0, ctxErr
		}
		if errors.Is(err, ErrOriginNotAllowed) || errors.Is(err, ErrTooManyRedirects) {
			return "", 0, err
		}
		return "", 0, fmt.Errorf("%w: %w", ErrUpstreamUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", 0, &StatusError{Code: resp.StatusCode}
	}
	if resp.ContentLength > f.maxBytes {
		return "", 0, ErrSourceTooLarge
	}

	tmp, err := os.CreateTemp(f.cacheDir, "content-media-*")
	if err != nil {
		return "", 0, fmt.Errorf("create temporary source file: %w", err)
	}
	tmpName := tmp.Name()
	keep := false
	defer func() {
		_ = tmp.Close()
		if !keep {
			_ = os.Remove(tmpName)
		}
	}()

	n, err := io.Copy(tmp, io.LimitReader(resp.Body, f.maxBytes+1))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", 0, ctxErr
		}
		return "", 0, fmt.Errorf("%w: %w", ErrUpstreamUnavailable, err)
	}
	if n > f.maxBytes {
		return "", 0, ErrSourceTooLarge
	}
	if n == 0 {
		return "", 0, ErrEmptySource
	}
	if err := tmp.Close(); err != nil {
		return "", 0, fmt.Errorf("close temporary source file: %w", err)
	}
	keep = true
	return tmpName, n, nil
}

// ReadPrefix downloads at most length bytes from the source and returns them.
// It is intended for header-only inspection: it never buffers the whole source
// and does not apply maxBytes to the response (the caller only consumes a fixed
// prefix). Redirects and every request still go through the same origin check.
func (f *Fetcher) ReadPrefix(ctx context.Context, raw string, length int) ([]byte, error) {
	if length <= 0 {
		return nil, fmt.Errorf("prefix length must be positive, got %d", length)
	}

	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSource, err)
	}
	if err := f.validateURL(u); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSource, err)
	}
	req.Header.Set("Accept", "*/*")

	resp, err := f.client.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if errors.Is(err, ErrOriginNotAllowed) || errors.Is(err, ErrTooManyRedirects) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %w", ErrUpstreamUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{Code: resp.StatusCode}
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(length)))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("%w: %w", ErrUpstreamUnavailable, err)
	}
	if len(data) == 0 {
		return nil, ErrEmptySource
	}
	return data, nil
}
