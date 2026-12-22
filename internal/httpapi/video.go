package httpapi

import (
	"net/http"

	"hiromuraki.dev/media-service/internal/media"
)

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
