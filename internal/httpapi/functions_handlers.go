package httpapi

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"

	"hiromuraki.dev/content-service/media/internal/media"
)

// openSourceForFunction downloads the query's src into a temporary file. The
// caller must call cleanup when ok is true.
func (s *Server) openSourceForFunction(w http.ResponseWriter, r *http.Request) (source, path string, ctx context.Context, cleanup func(), ok bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeProblem(w, r, http.StatusBadRequest, "error.request.query_malformed")
		return "", "", nil, nil, false
	}
	source, err = sourceFromQuery(q)
	if err != nil {
		s.writeError(w, r, err)
		return "", "", nil, nil, false
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
	path, _, err = s.fetcher.Download(ctx, source)
	if err != nil {
		cancel()
		s.writeError(w, r, err)
		return "", "", nil, nil, false
	}
	cleanup = func() {
		cancel()
		s.removeTempSource(path)
	}
	return source, path, ctx, cleanup, true
}

func writeJSONResult(w http.ResponseWriter, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	writeJSONResponse(w, body)
	return nil
}

func writeBinaryResponse(w http.ResponseWriter, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (s *Server) handleImageEXIF(w http.ResponseWriter, r *http.Request) {
	source, path, ctx, cleanup, ok := s.openSourceForFunction(w, r)
	if !ok {
		return
	}
	defer cleanup()

	data, err := os.ReadFile(path)
	if err != nil {
		s.writeError(w, r, media.ErrUnavailable)
		return
	}
	if err := ctx.Err(); err != nil {
		s.writeError(w, r, err)
		return
	}
	exif, err := media.ImageEXIF(data)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := ctx.Err(); err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := writeJSONResult(w, map[string]any{"src": source, "exif": exif}); err != nil {
		s.writeError(w, r, err)
	}
}

func (s *Server) handleImageDimensions(w http.ResponseWriter, r *http.Request) {
	source, path, ctx, cleanup, ok := s.openSourceForFunction(w, r)
	if !ok {
		return
	}
	defer cleanup()

	data, err := os.ReadFile(path)
	if err != nil {
		s.writeError(w, r, media.ErrUnavailable)
		return
	}
	if err := ctx.Err(); err != nil {
		s.writeError(w, r, err)
		return
	}
	width, height, err := media.ImageDimensions(data)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := ctx.Err(); err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := writeJSONResult(w, map[string]any{
		"src": source, "width": width, "height": height,
	}); err != nil {
		s.writeError(w, r, err)
	}
}

func (s *Server) handleVideoDimensions(w http.ResponseWriter, r *http.Request) {
	source, path, ctx, cleanup, ok := s.openSourceForFunction(w, r)
	if !ok {
		return
	}
	defer cleanup()

	info, err := s.tools.VideoInfo(ctx, path)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := writeJSONResult(w, map[string]any{
		"src": source, "width": info.Width, "height": info.Height,
	}); err != nil {
		s.writeError(w, r, err)
	}
}

func (s *Server) handleVideoDuration(w http.ResponseWriter, r *http.Request) {
	source, path, ctx, cleanup, ok := s.openSourceForFunction(w, r)
	if !ok {
		return
	}
	defer cleanup()

	info, err := s.tools.VideoInfo(ctx, path)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if info.DurationSeconds <= 0 {
		s.writeError(w, r, media.ErrUnprocessable)
		return
	}
	if err := writeJSONResult(w, map[string]any{"src": source, "duration": info.DurationSeconds}); err != nil {
		s.writeError(w, r, err)
	}
}

func (s *Server) handleVideoFrameRate(w http.ResponseWriter, r *http.Request) {
	source, path, ctx, cleanup, ok := s.openSourceForFunction(w, r)
	if !ok {
		return
	}
	defer cleanup()

	info, err := s.tools.VideoInfo(ctx, path)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if info.AverageFrameRate <= 0 {
		s.writeError(w, r, media.ErrUnprocessable)
		return
	}
	if err := writeJSONResult(w, map[string]any{"src": source, "framerate": info.AverageFrameRate}); err != nil {
		s.writeError(w, r, err)
	}
}

func (s *Server) handleVideoFrame(w http.ResponseWriter, r *http.Request) {
	at, err := media.ParseTimePoint(r.PathValue("x"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	_, path, ctx, cleanup, ok := s.openSourceForFunction(w, r)
	if !ok {
		return
	}
	defer cleanup()

	frame, err := s.tools.VideoFrame(ctx, path, at)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeBinaryResponse(w, "image/png", frame)
}

func (s *Server) handleVideoPoster(w http.ResponseWriter, r *http.Request) {
	_, path, ctx, cleanup, ok := s.openSourceForFunction(w, r)
	if !ok {
		return
	}
	defer cleanup()

	poster, err := s.tools.VideoPoster(ctx, path)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	contentType := media.Sniff(poster)
	if contentType == "" {
		contentType = media.DefaultContentType
	}
	writeBinaryResponse(w, contentType, poster)
}

func (s *Server) handleFileSHA256(w http.ResponseWriter, r *http.Request) {
	s.handleFileDigest(w, r, "sha256", sha256.New)
}

func (s *Server) handleFileSHA512(w http.ResponseWriter, r *http.Request) {
	s.handleFileDigest(w, r, "sha512", sha512.New)
}

func (s *Server) handleFileMD5(w http.ResponseWriter, r *http.Request) {
	s.handleFileDigest(w, r, "md5", md5.New)
}

func (s *Server) handleFileDigest(w http.ResponseWriter, r *http.Request, field string, newHash func() hash.Hash) {
	source, path, ctx, cleanup, ok := s.openSourceForFunction(w, r)
	if !ok {
		return
	}
	defer cleanup()

	file, err := os.Open(path)
	if err != nil {
		s.writeError(w, r, media.ErrUnavailable)
		return
	}
	defer func() { _ = file.Close() }()

	digest := newHash()
	if _, err := io.Copy(digest, file); err != nil {
		if ctx.Err() != nil {
			s.writeError(w, r, ctx.Err())
			return
		}
		s.writeError(w, r, media.ErrUnavailable)
		return
	}
	if err := ctx.Err(); err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := writeJSONResult(w, map[string]string{
		"src": source, field: hex.EncodeToString(digest.Sum(nil)),
	}); err != nil {
		s.writeError(w, r, err)
	}
}
