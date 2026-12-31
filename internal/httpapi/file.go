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

	"hiromuraki.dev/media-service/internal/media"
)

func (s *Server) handleFileType(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeProblem(w, r, http.StatusBadRequest, "error.request.query_malformed")
		return
	}
	var head []byte
	var source string
	if r.Method == http.MethodPost {
		head = s.readBinaryBody(w, r, q, media.SniffLength)
		if head == nil {
			return
		}
	} else {
		source, err = sourceFromQuery(q)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
		defer cancel()
		head, err = s.fetcher.ReadPrefix(ctx, source, media.SniffLength)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		if err := ctx.Err(); err != nil {
			s.writeError(w, r, err)
			return
		}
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
	result := map[string]string{"contentType": contentType}
	if source != "" {
		result["src"] = source
	}
	body, err := json.Marshal(result)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSONResponse(w, body)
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
