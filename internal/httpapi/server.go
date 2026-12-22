// Package httpapi exposes the stateless media function over HTTP.
package httpapi

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
	"unicode/utf8"

	"hiromuraki.dev/content-service/media/i18n"
	"hiromuraki.dev/content-service/media/internal/config"
	"hiromuraki.dev/content-service/media/internal/fetch"
	"hiromuraki.dev/content-service/media/internal/media"
)

const (
	maxSourceURLLength = 8192
	problemMediaType   = "application/problem+json; charset=utf-8"
	jsonMediaType      = "application/json; charset=utf-8"
	defaultQuality     = 80
)

// functionsJSON is the discovery catalog stored as an embedded JSON resource.
//
//go:embed functions.json
var functionsJSON []byte

type problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// problemError is a user-facing failure: a stable message key plus its arguments.
type problemError struct {
	status int
	key    string
	args   []any
}

func (e *problemError) Error() string { return e.key }

// Server is the HTTP front end. It holds only immutable config and reusable
// clients; there is no persistent cache.
type Server struct {
	cfg     config.Config
	fetcher *fetch.Fetcher
	tools   *media.Toolchain
	logger  *slog.Logger
	mux     *http.ServeMux
}

// New wires the media function's routes and validates its configuration.
func New(cfg config.Config, logger *slog.Logger) (*Server, error) {
	if cfg.RequestTimeout <= 0 {
		return nil, fmt.Errorf("request timeout must be positive")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.FfmpegPath == "" {
		cfg.FfmpegPath = "ffmpeg"
	}
	if cfg.FfprobePath == "" {
		cfg.FfprobePath = "ffprobe"
	}
	fetcher, err := fetch.New(cfg.AllowedOrigins, cfg.MaxSourceBytes, cfg.CacheDir)
	if err != nil {
		return nil, fmt.Errorf("configure source fetcher: %w", err)
	}

	s := &Server{
		cfg:     cfg,
		fetcher: fetcher,
		tools:   media.NewToolchain(cfg.FfmpegPath, cfg.FfprobePath),
		logger:  logger,
		mux:     http.NewServeMux(),
	}
	s.mux.HandleFunc("GET /livez", s.handleLive)
	s.mux.HandleFunc("GET /readyz", s.handleReady)
	s.mux.HandleFunc("GET /functions", s.handleFunctions)
	s.mux.HandleFunc("GET /image/thumbnail", s.handleImageThumbnail)
	s.mux.HandleFunc("GET /video/thumbnail", s.handleVideoThumbnail)
	s.mux.HandleFunc("GET /image/average-hash", s.handleAverageHash)
	s.mux.HandleFunc("GET /image/perceptual-hash", s.handlePerceptualHash)
	s.mux.HandleFunc("GET /image/difference-hash", s.handleDifferenceHash)
	s.mux.HandleFunc("GET /image/exif", s.handleImageEXIF)
	s.mux.HandleFunc("GET /image/dimensions", s.handleImageDimensions)
	s.mux.HandleFunc("GET /video/dimensions", s.handleVideoDimensions)
	s.mux.HandleFunc("GET /video/duration", s.handleVideoDuration)
	s.mux.HandleFunc("GET /video/framerate", s.handleVideoFrameRate)
	s.mux.HandleFunc("GET /video/frames/{x}", s.handleVideoFrame)
	s.mux.HandleFunc("GET /video/poster", s.handleVideoPoster)
	s.mux.HandleFunc("GET /file/type", s.handleFileType)
	s.mux.HandleFunc("GET /file/sha256", s.handleFileSHA256)
	s.mux.HandleFunc("GET /file/sha512", s.handleFileSHA512)
	s.mux.HandleFunc("GET /file/md5", s.handleFileMD5)
	return s, nil
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(p)
}

// ServeHTTP logs access fields without ever logging the query string (src can
// contain a signed URL). The /livez probe is not logged.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w.Header())
	lang := i18n.Negotiate(r.Header.Get("Accept-Language"))
	w.Header().Set("Content-Language", string(lang))
	w.Header().Add("Vary", "Accept-Language")

	start := time.Now()
	rw := &statusRecorder{ResponseWriter: w}
	defer func() {
		if recovered := recover(); recovered != nil {
			s.logger.Error("request handler panic", "method", r.Method, "path", r.URL.Path, "panicType", fmt.Sprintf("%T", recovered))
			if rw.status == 0 {
				writeProblem(rw, r, http.StatusInternalServerError, "error.internal")
			}
		}
		if r.URL.Path != "/livez" {
			status := rw.status
			if status == 0 {
				status = http.StatusOK
			}
			s.logger.Info("request", "client_ip", clientIP(r, s.cfg.TrustedProxies), "method", r.Method, "path", r.URL.Path, "status", status, "duration_ms", time.Since(start).Milliseconds())
		}
	}()
	s.serveMux(rw, r)
}

// responseBuffer captures ServeMux-generated routing errors and redirects so
// they can be classified without writing a plain-text response to the client.
type responseBuffer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (b *responseBuffer) Header() http.Header { return b.header }
func (b *responseBuffer) WriteHeader(status int) {
	if b.status == 0 {
		b.status = status
	}
}
func (b *responseBuffer) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	return b.body.Write(p)
}

// serveMux converts ServeMux-built-in 404/405 responses into problem+json.
// Matched routes go through ServeMux.ServeHTTP so path values are populated.
func (s *Server) serveMux(w http.ResponseWriter, r *http.Request) {
	handler, pattern := s.mux.Handler(r)
	if pattern != "" {
		s.mux.ServeHTTP(w, r)
		return
	}

	captured := &responseBuffer{header: make(http.Header)}
	handler.ServeHTTP(captured, r)
	switch captured.status {
	case http.StatusNotFound:
		writeProblem(w, r, captured.status, "error.request.route_not_found")
		return
	case http.StatusMethodNotAllowed:
		if allow := captured.header.Get("Allow"); allow != "" {
			w.Header().Set("Allow", allow)
		}
		writeProblem(w, r, captured.status, "error.request.method_not_allowed")
		return
	}

	// Other ServeMux-generated responses (for example path-cleanup redirects)
	// are not API errors; forward them unchanged.
	for name, values := range captured.header {
		w.Header()[name] = append([]string(nil), values...)
	}
	status := captured.status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = w.Write(captured.body.Bytes())
}

func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if err := probeCacheDir(s.cfg.CacheDir); err != nil {
		s.logger.Warn("readiness probe failed", "error", err)
		writeProblem(w, r, http.StatusServiceUnavailable, "error.service.not_ready")
		return
	}
	w.WriteHeader(http.StatusOK)
}

func setSecurityHeaders(h http.Header) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
}

func probeCacheDir(dir string) error {
	f, err := os.CreateTemp(dir, "__probe-*")
	if err != nil {
		return fmt.Errorf("create cache directory probe: %w", err)
	}
	name := f.Name()
	removed := false
	defer func() {
		if !removed {
			_ = os.Remove(name)
		}
	}()
	if _, err := f.WriteString("ready"); err != nil {
		_ = f.Close()
		return fmt.Errorf("write cache directory probe: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close cache directory probe: %w", err)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return fmt.Errorf("read cache directory probe: %w", err)
	}
	if string(data) != "ready" {
		return fmt.Errorf("cache directory probe read back unexpected bytes")
	}
	if err := os.Remove(name); err != nil {
		return fmt.Errorf("remove cache directory probe: %w", err)
	}
	removed = true
	return nil
}

func (s *Server) handleFunctions(w http.ResponseWriter, r *http.Request) {
	body, err := localizedFunctions(i18n.Negotiate(r.Header.Get("Accept-Language")))
	if err != nil {
		s.logger.Error("localize function catalog", "error", err)
		writeProblem(w, r, http.StatusInternalServerError, "error.internal")
		return
	}
	writeJSONResponse(w, body)
}

// localizedFunctions resolves the human-readable descriptions in the embedded
// catalog. Names, paths, inputs and output types stay defined in functions.json.
func localizedFunctions(lang i18n.Language) ([]byte, error) {
	var doc struct {
		Functions []map[string]any `json:"functions"`
	}
	if err := json.Unmarshal(functionsJSON, &doc); err != nil {
		return nil, fmt.Errorf("decode embedded functions.json: %w", err)
	}

	for _, function := range doc.Functions {
		descriptionKey, ok := function["descriptionKey"].(string)
		if !ok {
			return nil, fmt.Errorf("function %v has no descriptionKey", function["name"])
		}
		delete(function, "descriptionKey")
		function["description"] = i18n.T(lang, descriptionKey)

		inputs, _ := function["input"].(map[string]any)
		for _, raw := range inputs {
			input, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			key, ok := input["descriptionKey"].(string)
			if !ok {
				continue
			}
			delete(input, "descriptionKey")
			input["description"] = i18n.T(lang, key)
		}
	}

	return json.Marshal(doc)
}

type thumbnailRenderer func(context.Context, string, int, int, int) ([]byte, error)

func (s *Server) handleImageThumbnail(w http.ResponseWriter, r *http.Request) {
	s.handleThumbnail(w, r, s.tools.ImageThumbnail)
}

func (s *Server) handleVideoThumbnail(w http.ResponseWriter, r *http.Request) {
	s.handleThumbnail(w, r, s.tools.VideoThumbnail)
}

func (s *Server) handleThumbnail(w http.ResponseWriter, r *http.Request, render thumbnailRenderer) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeProblem(w, r, http.StatusBadRequest, "error.request.query_malformed")
		return
	}

	width, err := queryInt(q, "width", 1, media.MaxThumbnailSize)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	height, err := queryInt(q, "height", 1, media.MaxThumbnailSize)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	quality := defaultQuality
	if _, ok := q["quality"]; ok {
		quality, err = queryInt(q, "quality", 1, 100)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
	}
	source, err := sourceFromQuery(q)
	if err != nil {
		s.writeError(w, r, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
	defer cancel()
	path, _, err := s.fetcher.Download(ctx, source)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	defer s.removeTempSource(path)

	out, err := render(ctx, path, width, height, quality)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := ctx.Err(); err != nil {
		s.writeError(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "image/webp")
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

func (s *Server) handleAverageHash(w http.ResponseWriter, r *http.Request) {
	s.handleHash(w, r, "averageHash", media.AverageHash)
}

func (s *Server) handlePerceptualHash(w http.ResponseWriter, r *http.Request) {
	s.handleHash(w, r, "perceptualHash", media.PerceptualHash)
}

func (s *Server) handleDifferenceHash(w http.ResponseWriter, r *http.Request) {
	s.handleHash(w, r, "differenceHash", media.DifferenceHash)
}

func (s *Server) handleHash(w http.ResponseWriter, r *http.Request, field string, compute func([]byte) (uint64, error)) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeProblem(w, r, http.StatusBadRequest, "error.request.query_malformed")
		return
	}
	source, err := sourceFromQuery(q)
	if err != nil {
		s.writeError(w, r, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
	defer cancel()
	path, _, err := s.fetcher.Download(ctx, source)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	defer s.removeTempSource(path)

	if err := ctx.Err(); err != nil {
		s.writeError(w, r, err)
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		s.writeError(w, r, media.ErrUnavailable)
		return
	}
	hash, err := compute(data)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := ctx.Err(); err != nil {
		s.writeError(w, r, err)
		return
	}

	body, err := json.Marshal(map[string]string{"src": source, field: fmt.Sprintf("%016x", hash)})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSONResponse(w, body)
}

func (s *Server) handleFileType(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeProblem(w, r, http.StatusBadRequest, "error.request.query_malformed")
		return
	}
	source, err := sourceFromQuery(q)
	if err != nil {
		s.writeError(w, r, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
	defer cancel()
	head, err := s.fetcher.ReadPrefix(ctx, source, media.SniffLength)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := ctx.Err(); err != nil {
		s.writeError(w, r, err)
		return
	}

	contentType := media.Sniff(head)
	if contentType == "" {
		if fileName, ok := singleQuery(q, "fileName"); ok {
			contentType = media.FromExtension(fileName)
		}
	}
	if contentType == "" {
		contentType = media.DefaultContentType
	}
	body, err := json.Marshal(map[string]string{"src": source, "contentType": contentType})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSONResponse(w, body)
}

func writeJSONResponse(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", jsonMediaType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (s *Server) removeTempSource(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.logger.Warn("remove temporary source", "errorType", fmt.Sprintf("%T", err))
	}
}

func sourceFromQuery(q url.Values) (string, error) {
	encoded, ok := singleQuery(q, "src")
	if !ok || encoded == "" {
		return "", &problemError{status: http.StatusBadRequest, key: "error.request.param_required", args: []any{"src"}}
	}
	return decodeSource(encoded)
}

func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var problemErr *problemError
	if errors.As(err, &problemErr) {
		writeProblem(w, r, problemErr.status, problemErr.key, problemErr.args...)
		return
	}

	var statusErr *fetch.StatusError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		writeProblem(w, r, http.StatusGatewayTimeout, "error.request.timed_out")
	case errors.Is(err, context.Canceled):
		writeProblem(w, r, 499, "error.request.canceled")
	case errors.Is(err, fetch.ErrInvalidSource):
		writeProblem(w, r, http.StatusBadRequest, "error.source.invalid_url")
	case errors.Is(err, fetch.ErrOriginNotAllowed):
		writeProblem(w, r, http.StatusForbidden, "error.source.origin_not_allowed")
	case errors.Is(err, fetch.ErrSourceTooLarge):
		writeProblem(w, r, http.StatusRequestEntityTooLarge, "error.source.too_large")
	case errors.Is(err, fetch.ErrEmptySource):
		writeProblem(w, r, http.StatusUnprocessableEntity, "error.source.empty")
	case errors.Is(err, fetch.ErrTooManyRedirects):
		writeProblem(w, r, http.StatusBadGateway, "error.source.too_many_redirects")
	case errors.Is(err, fetch.ErrUpstreamUnavailable):
		writeProblem(w, r, http.StatusBadGateway, "error.source.unavailable")
	case errors.As(err, &statusErr):
		if statusErr.Code == http.StatusNotFound || statusErr.Code == http.StatusGone {
			writeProblem(w, r, statusErr.Code, "error.source.status", statusErr.Code)
			return
		}
		writeProblem(w, r, http.StatusBadGateway, "error.source.status", statusErr.Code)
	case errors.Is(err, media.ErrUnprocessable):
		writeProblem(w, r, http.StatusUnprocessableEntity, "error.media.unprocessable")
	case errors.Is(err, media.ErrUnavailable):
		writeProblem(w, r, http.StatusServiceUnavailable, "error.media.unavailable")
	case errors.Is(err, media.ErrInvalidTimePoint):
		writeProblem(w, r, http.StatusBadRequest, "error.request.video_time_format")
	case errors.Is(err, media.ErrTimeOutOfRange):
		writeProblem(w, r, http.StatusBadRequest, "error.request.video_time_range")
	case errors.Is(err, media.ErrNoPoster):
		writeProblem(w, r, http.StatusNotFound, "error.media.poster_not_found")
	default:
		s.logger.Error("unexpected media method error", "errorType", fmt.Sprintf("%T", err))
		writeProblem(w, r, http.StatusInternalServerError, "error.internal")
	}
}

func queryInt(q url.Values, name string, min, max int) (int, error) {
	raw, ok := singleQuery(q, name)
	if !ok || raw == "" {
		return 0, &problemError{status: http.StatusBadRequest, key: "error.request.param_required", args: []any{name}}
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < min || n > max {
		return 0, &problemError{status: http.StatusBadRequest, key: "error.request.param_range", args: []any{name, min, max}}
	}
	return n, nil
}

func singleQuery(q url.Values, name string) (string, bool) {
	values, ok := q[name]
	if !ok || len(values) != 1 {
		return "", false
	}
	return values[0], true
}

func decodeSource(encoded string) (string, error) {
	if len(encoded) == 0 {
		return "", &problemError{status: http.StatusBadRequest, key: "error.request.param_required", args: []any{"src"}}
	}
	for i := 0; i < len(encoded); i++ {
		c := encoded[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
			continue
		}
		return "", &problemError{status: http.StatusBadRequest, key: "error.request.src_encoding"}
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return "", &problemError{status: http.StatusBadRequest, key: "error.request.src_encoding"}
	}
	if len(decoded) == 0 || len(decoded) > maxSourceURLLength || !utf8.Valid(decoded) {
		return "", &problemError{status: http.StatusBadRequest, key: "error.request.src_url_length", args: []any{maxSourceURLLength}}
	}
	return string(decoded), nil
}

func writeProblem(w http.ResponseWriter, r *http.Request, status int, key string, args ...any) {
	lang := i18n.Negotiate(r.Header.Get("Accept-Language"))
	w.Header().Set("Content-Type", problemMediaType)
	w.Header().Set("Content-Language", string(lang))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problem{
		Type:   "about:blank",
		Title:  i18n.T(lang, fmt.Sprintf("http.status.%d", status)),
		Status: status,
		Detail: i18n.T(lang, key, args...),
	})
}
