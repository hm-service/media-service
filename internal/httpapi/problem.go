package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"hiromuraki.dev/media-service/i18n"
	"hiromuraki.dev/media-service/internal/fetch"
	"hiromuraki.dev/media-service/internal/media"
)

const problemMediaType = "application/problem+json; charset=utf-8"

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
