package httpapi

import (
	"context"
	"net/http"
	"net/url"

	"hiromuraki.dev/media-service/internal/media"
)

const defaultQuality = 80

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
	if r.Method == http.MethodPost {
		data := s.readPostedImage(w, r, q)
		if data == nil {
			return
		}
		if media.ClassOf(media.Sniff(data)) != media.ClassImage {
			s.writeError(w, r, media.ErrUnprocessable)
			return
		}
		out, err := media.CreateThumbnail(data, width, height, quality)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		if err := r.Context().Err(); err != nil {
			s.writeError(w, r, err)
			return
		}
		writeBinaryResponse(w, "image/webp", out)
		return
	}
	_, path, ctx, cleanup, ok := s.downloadSource(w, r, q)
	if !ok {
		return
	}
	defer cleanup()
	out, err := render(ctx, path, width, height, quality)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeBinaryResponse(w, "image/webp", out)
}
