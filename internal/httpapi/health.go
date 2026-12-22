package httpapi

import (
	"fmt"
	"net/http"
	"os"
)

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
