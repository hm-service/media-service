package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"

	"hiromuraki.dev/media-service/internal/media"
)

// openSourceForFunction downloads the query's src into a temporary file. The
// caller must call cleanup when ok is true.
func (s *Server) openSourceForFunction(w http.ResponseWriter, r *http.Request) (source, path string, ctx context.Context, cleanup func(), ok bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeProblem(w, r, http.StatusBadRequest, "error.request.query_malformed")
		return "", "", nil, nil, false
	}
	return s.downloadSource(w, r, q)
}

func (s *Server) downloadSource(w http.ResponseWriter, r *http.Request, q url.Values) (source, path string, ctx context.Context, cleanup func(), ok bool) {
	source, err := sourceFromQuery(q)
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

func (s *Server) removeTempSource(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.logger.Warn("remove temporary source", "errorType", fmt.Sprintf("%T", err))
	}
}

// readBinaryBody returns nil after writing the error response.
func (s *Server) readBinaryBody(w http.ResponseWriter, r *http.Request, q url.Values, maxBytes int64) []byte {
	if q.Has("src") {
		writeProblem(w, r, http.StatusBadRequest, "error.request.body_src")
		return nil
	}
	if r.ContentLength > maxBytes {
		w.Header().Set("Connection", "close")
		writeProblem(w, r, http.StatusRequestEntityTooLarge, "error.request.body_limit", maxBytes)
		return nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	data, err := io.ReadAll(r.Body)
	var limit *http.MaxBytesError
	switch {
	case errors.As(err, &limit):
		w.Header().Set("Connection", "close")
		writeProblem(w, r, http.StatusRequestEntityTooLarge, "error.request.body_limit", maxBytes)
		return nil
	case os.IsTimeout(err):
		w.Header().Set("Connection", "close")
		s.writeError(w, r, context.DeadlineExceeded)
		return nil
	case r.Context().Err() != nil:
		s.writeError(w, r, r.Context().Err())
		return nil
	case err != nil:
		writeProblem(w, r, http.StatusBadRequest, "error.request.body_read")
		return nil
	case len(data) == 0:
		writeProblem(w, r, http.StatusUnprocessableEntity, "error.source.empty")
		return nil
	}
	return data
}

func (s *Server) readPostedImage(w http.ResponseWriter, r *http.Request, q url.Values) []byte {
	return s.readBinaryBody(w, r, q, min(s.cfg.MaxSourceBytes, media.MaxImageFileSize))
}
