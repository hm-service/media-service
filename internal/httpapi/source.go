package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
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
