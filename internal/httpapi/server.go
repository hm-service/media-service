// Package httpapi exposes the stateless media function over HTTP.
package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"hiromuraki.dev/media-service/i18n"
	"hiromuraki.dev/media-service/internal/config"
	"hiromuraki.dev/media-service/internal/fetch"
	"hiromuraki.dev/media-service/internal/media"
)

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
	s.binaryRoute("/image/thumbnail", s.handleImageThumbnail)
	s.mux.HandleFunc("GET /video/thumbnail", s.handleVideoThumbnail)
	s.binaryRoute("/image/average-hash", s.handleAverageHash)
	s.binaryRoute("/image/perceptual-hash", s.handlePerceptualHash)
	s.binaryRoute("/image/difference-hash", s.handleDifferenceHash)
	s.binaryRoute("/image/exif", s.handleImageEXIF)
	s.binaryRoute("/image/dimensions", s.handleImageDimensions)
	s.mux.HandleFunc("GET /video/dimensions", s.handleVideoDimensions)
	s.mux.HandleFunc("GET /video/duration", s.handleVideoDuration)
	s.mux.HandleFunc("GET /video/framerate", s.handleVideoFrameRate)
	s.mux.HandleFunc("GET /video/frames/{x}", s.handleVideoFrame)
	s.mux.HandleFunc("GET /video/poster", s.handleVideoPoster)
	s.binaryRoute("/file/type", s.handleFileType)
	s.mux.HandleFunc("GET /file/sha256", s.handleFileSHA256)
	s.mux.HandleFunc("GET /file/sha512", s.handleFileSHA512)
	s.mux.HandleFunc("GET /file/md5", s.handleFileMD5)
	return s, nil
}

func (s *Server) binaryRoute(path string, handler http.HandlerFunc) {
	s.mux.HandleFunc("GET "+path, handler)
	s.mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
		defer cancel()
		// Context cancellation alone cannot interrupt a blocked request-body read.
		// Preserve a shorter server-wide read timeout when one is configured.
		server, _ := ctx.Value(http.ServerContextKey).(*http.Server)
		if server == nil || server.ReadTimeout <= 0 || s.cfg.RequestTimeout < server.ReadTimeout {
			deadline, _ := ctx.Deadline()
			err := http.NewResponseController(w).SetReadDeadline(deadline)
			if err != nil && !errors.Is(err, http.ErrNotSupported) {
				s.writeError(w, r, err)
				return
			}
		}
		handler(w, r.WithContext(ctx))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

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

func setSecurityHeaders(h http.Header) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
}
