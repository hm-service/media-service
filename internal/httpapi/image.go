package httpapi

import (
	"fmt"
	"net/http"
	"net/url"
	"os"

	"hiromuraki.dev/media-service/internal/media"
)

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
	s.imageResult(w, r, func(data []byte) (map[string]any, error) {
		hash, err := compute(data)
		if err != nil {
			return nil, err
		}
		return map[string]any{field: fmt.Sprintf("%016x", hash)}, nil
	})
}

func (s *Server) handleImageDimensions(w http.ResponseWriter, r *http.Request) {
	s.imageResult(w, r, func(data []byte) (map[string]any, error) {
		width, height, err := media.ImageDimensions(data)
		return map[string]any{"width": width, "height": height}, err
	})
}

func (s *Server) handleImageEXIF(w http.ResponseWriter, r *http.Request) {
	s.imageResult(w, r, func(data []byte) (map[string]any, error) {
		tags, err := media.ImageEXIF(data)
		return map[string]any{"exif": tags}, err
	})
}

func (s *Server) imageResult(w http.ResponseWriter, r *http.Request, compute func([]byte) (map[string]any, error)) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeProblem(w, r, http.StatusBadRequest, "error.request.query_malformed")
		return
	}
	ctx := r.Context()
	var source string
	var data []byte
	if r.Method == http.MethodPost {
		data = s.readPostedImage(w, r, q)
		if data == nil {
			return
		}
	} else {
		var path string
		var cleanup func()
		var ok bool
		source, path, ctx, cleanup, ok = s.downloadSource(w, r, q)
		if !ok {
			return
		}
		defer cleanup()
		if err := ctx.Err(); err != nil {
			s.writeError(w, r, err)
			return
		}
		data, err = os.ReadFile(path)
		if err != nil {
			s.writeError(w, r, media.ErrUnavailable)
			return
		}
		if err := ctx.Err(); err != nil {
			s.writeError(w, r, err)
			return
		}
	}
	result, err := compute(data)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := ctx.Err(); err != nil {
		s.writeError(w, r, err)
		return
	}
	if source != "" {
		result["src"] = source
	}
	if err := writeJSONResult(w, result); err != nil {
		s.writeError(w, r, err)
	}
}
