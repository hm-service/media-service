package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gen2brain/webp"

	"hiromuraki.dev/media-service/internal/config"
)

func newTestServer(t *testing.T, trusted []string, ffmpegPath, ffprobePath string) *Server {
	t.Helper()
	if ffmpegPath == "" {
		ffmpegPath = "ffmpeg"
	}
	if ffprobePath == "" {
		ffprobePath = "ffprobe"
	}
	cfg := config.Config{
		AllowedOrigins: trusted,
		CacheDir:       t.TempDir(),
		FfmpegPath:     ffmpegPath,
		FfprobePath:    ffprobePath,
		MaxSourceBytes: 16 << 20,
		RequestTimeout: 15 * time.Second,
	}
	s, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func thumbnailRequest(t *testing.T, s *Server, src string, width, height, quality int) *httptest.ResponseRecorder {
	t.Helper()
	return thumbnailRequestAt(t, s, "/image/thumbnail", src, width, height, quality)
}

func videoThumbnailRequest(t *testing.T, s *Server, src string, width, height, quality int) *httptest.ResponseRecorder {
	t.Helper()
	return thumbnailRequestAt(t, s, "/video/thumbnail", src, width, height, quality)
}

func thumbnailRequestAt(t *testing.T, s *Server, path, src string, width, height, quality int) *httptest.ResponseRecorder {
	t.Helper()
	q := url.Values{}
	q.Set("src", base64.RawURLEncoding.EncodeToString([]byte(src)))
	q.Set("width", strconv.Itoa(width))
	q.Set("height", strconv.Itoa(height))
	q.Set("quality", strconv.Itoa(quality))
	req := httptest.NewRequest(http.MethodGet, path+"?"+q.Encode(), nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func assertProblem(t *testing.T, rec *httptest.ResponseRecorder, wantStatus int) problem {
	t.Helper()
	if rec.Code != wantStatus {
		t.Fatalf("status = %d, want %d (body %s)", rec.Code, wantStatus, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != problemMediaType {
		t.Fatalf("Content-Type = %q, want %q", got, problemMediaType)
	}
	var p problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("decode problem: %v (body %s)", err, rec.Body.String())
	}
	if p.Status != wantStatus || p.Title == "" {
		t.Fatalf("problem = %+v", p)
	}
	return p
}

func makePNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeAnimatedGIF(t *testing.T, width, height, frames int) []byte {
	t.Helper()
	palette := color.Palette{color.Black, color.RGBA{R: 255, A: 255}, color.RGBA{G: 255, A: 255}, color.RGBA{B: 255, A: 255}}
	g := &gif.GIF{}
	for i := 0; i < frames; i++ {
		frame := image.NewPaletted(image.Rect(0, 0, width, height), palette)
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				frame.SetColorIndex(x, y, uint8(1+(i+x+y)%3))
			}
		}
		g.Image = append(g.Image, frame)
		g.Delay = append(g.Delay, 8)
		g.Disposal = append(g.Disposal, gif.DisposalNone)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestGenerateStillImage(t *testing.T) {
	payload := makePNG(t, 400, 200)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer source.Close()

	s := newTestServer(t, []string{source.URL}, "", "")
	rec := thumbnailRequest(t, s, source.URL+"/image.png", 100, 80, 77)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "image/webp" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(rec.Body.Len()) {
		t.Fatalf("Content-Length = %q, body = %d", got, rec.Body.Len())
	}
	cfg, err := webp.DecodeConfig(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode WebP: %v", err)
	}
	if cfg.Width != 100 || cfg.Height != 80 {
		t.Fatalf("output = %dx%d, want 100x80", cfg.Width, cfg.Height)
	}

	videoRec := videoThumbnailRequest(t, s, source.URL+"/image.png", 100, 80, 77)
	assertProblem(t, videoRec, http.StatusUnprocessableEntity)
}

func TestGenerateAnimatedGIF(t *testing.T) {
	payload := makeAnimatedGIF(t, 80, 60, 3)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer source.Close()

	s := newTestServer(t, []string{source.URL}, "", "")
	rec := thumbnailRequest(t, s, source.URL+"/anim.gif", 64, 64, 60)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	anim, err := webp.DecodeAll(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode animated WebP: %v", err)
	}
	if len(anim.Image) != 3 {
		t.Fatalf("frames = %d, want 3", len(anim.Image))
	}
	if got := anim.Image[0].Bounds(); got.Dx() != 64 || got.Dy() != 64 {
		t.Fatalf("frame bounds = %v, want 64x64", got)
	}
}

func TestGenerateVideo(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not found")
	}

	videoPath := filepath.Join(t.TempDir(), "source.mp4")
	cmd := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "color=c=red:s=320x240:d=1", "-c:v", "mpeg4", "-pix_fmt", "yuv420p", "-y", videoPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate test video: %v: %s", err, out)
	}
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, videoPath)
	}))
	defer source.Close()

	s := newTestServer(t, []string{source.URL}, ffmpeg, ffprobe)
	rec := videoThumbnailRequest(t, s, source.URL+"/source.mp4", 80, 60, 65)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	cfg, err := webp.DecodeConfig(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode WebP: %v", err)
	}
	if cfg.Width != 80 || cfg.Height != 60 {
		t.Fatalf("output = %dx%d, want 80x60", cfg.Width, cfg.Height)
	}

	imageRec := thumbnailRequest(t, s, source.URL+"/source.mp4", 80, 60, 65)
	assertProblem(t, imageRec, http.StatusUnprocessableEntity)
}

func TestGenerateRejectsDisallowedOriginWithoutFetching(t *testing.T) {
	var hits atomic.Int32
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write(makePNG(t, 10, 10))
	}))
	defer source.Close()

	s := newTestServer(t, []string{"https://trusted.example"}, "", "")
	rec := thumbnailRequest(t, s, source.URL+"/image.png", 10, 10, 50)
	assertProblem(t, rec, http.StatusForbidden)
	if hits.Load() != 0 {
		t.Fatalf("disallowed server received %d requests", hits.Load())
	}
}

func TestGenerateRejectsInvalidParameters(t *testing.T) {
	s := newTestServer(t, []string{"https://trusted.example"}, "", "")
	validSrc := base64.RawURLEncoding.EncodeToString([]byte("https://trusted.example/file.png"))

	cases := []struct {
		name  string
		query url.Values
	}{
		{"missing src", url.Values{"width": {"10"}, "height": {"10"}, "quality": {"80"}}},
		{"bad base64", url.Values{"src": {"!!not-base64!!"}, "width": {"10"}, "height": {"10"}, "quality": {"80"}}},
		{"missing width", url.Values{"src": {validSrc}, "height": {"10"}, "quality": {"80"}}},
		{"width zero", url.Values{"src": {validSrc}, "width": {"0"}, "height": {"10"}, "quality": {"80"}}},
		{"width too big", url.Values{"src": {validSrc}, "width": {"2049"}, "height": {"10"}, "quality": {"80"}}},
		{"height text", url.Values{"src": {validSrc}, "width": {"10"}, "height": {"ten"}, "quality": {"80"}}},
		{"quality zero", url.Values{"src": {validSrc}, "width": {"10"}, "height": {"10"}, "quality": {"0"}}},
		{"quality too high", url.Values{"src": {validSrc}, "width": {"10"}, "height": {"10"}, "quality": {"101"}}},
		{"duplicate width", url.Values{"src": {validSrc}, "width": {"10", "20"}, "height": {"10"}, "quality": {"80"}}},
		{"not an http source", url.Values{"src": {base64.RawURLEncoding.EncodeToString([]byte("file:///etc/passwd"))}, "width": {"10"}, "height": {"10"}, "quality": {"80"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/image/thumbnail?"+c.query.Encode(), nil)
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			assertProblem(t, rec, http.StatusBadRequest)
		})
	}
}

func TestGenerateMapsSourceStatus(t *testing.T) {
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing":
			http.NotFound(w, r)
		case "/broken":
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			http.Error(w, "bad request", http.StatusBadRequest)
		}
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, "", "")

	rec := thumbnailRequest(t, s, source.URL+"/missing", 10, 10, 80)
	assertProblem(t, rec, http.StatusNotFound)
	rec = thumbnailRequest(t, s, source.URL+"/broken", 10, 10, 80)
	assertProblem(t, rec, http.StatusBadGateway)
}

func TestGenerateRejectsUnsupportedMedia(t *testing.T) {
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("this is plain text, not an image or video"))
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, "", "")

	rec := thumbnailRequest(t, s, source.URL+"/file.txt", 10, 10, 80)
	assertProblem(t, rec, http.StatusUnprocessableEntity)
}

func TestGenerateRejectsWrongMethod(t *testing.T) {
	s := newTestServer(t, []string{"https://trusted.example"}, "", "")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/image/thumbnail", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestGenerateRouteWasReplaced(t *testing.T) {
	s := newTestServer(t, []string{"https://trusted.example"}, "", "")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/thumbnail/generate", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("old route status = %d, want 404", rec.Code)
	}
}

func TestGenerateRequiresMatchingOriginPort(t *testing.T) {
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(makePNG(t, 10, 10))
	}))
	defer source.Close()
	u, err := url.Parse(source.URL)
	if err != nil {
		t.Fatal(err)
	}
	differentPort := "http://" + u.Hostname() + ":1"
	s := newTestServer(t, []string{differentPort}, "", "")
	rec := thumbnailRequest(t, s, source.URL+"/image.png", 10, 10, 50)
	assertProblem(t, rec, http.StatusForbidden)
}

func TestGenerateWithEmptyFile(t *testing.T) {
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, "", "")
	rec := thumbnailRequest(t, s, source.URL+"/empty", 10, 10, 50)
	assertProblem(t, rec, http.StatusUnprocessableEntity)
}

func TestGenerateTimesOut(t *testing.T) {
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer source.Close()

	cfg := config.Config{
		AllowedOrigins: []string{source.URL},
		FfmpegPath:     "ffmpeg",
		FfprobePath:    "ffprobe",
		MaxSourceBytes: 1 << 20,
		RequestTimeout: 50 * time.Millisecond,
	}
	s, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	rec := thumbnailRequest(t, s, source.URL+"/slow", 10, 10, 50)
	assertProblem(t, rec, http.StatusGatewayTimeout)
}

func TestDecodeSourceRejectsPaddedBase64URL(t *testing.T) {
	want := "https://example.com/a.png?x=1"
	raw := base64.RawURLEncoding.EncodeToString([]byte(want))
	got, err := decodeSource(raw)
	if err != nil || got != want {
		t.Fatalf("decodeSource(%q) = %q, %v; want %q", raw, got, err, want)
	}
	padded := base64.URLEncoding.EncodeToString([]byte(want))
	if padded == raw || !strings.HasSuffix(padded, "=") {
		t.Fatalf("padded test value = %q, want an unpadded value plus '=' padding", padded)
	}
	if _, err := decodeSource(padded); err == nil {
		t.Fatalf("decodeSource accepted padded base64url %q", padded)
	}
}

func TestGenerateDisposesTemporarySource(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	payload := makePNG(t, 20, 20)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, "", "")
	rec := thumbnailRequest(t, s, source.URL+"/image.png", 10, 10, 50)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("temporary directory still contains %v", entries)
	}
}
func hashRequest(t *testing.T, s *Server, path, src string) *httptest.ResponseRecorder {
	t.Helper()
	q := url.Values{}
	q.Set("src", base64.RawURLEncoding.EncodeToString([]byte(src)))
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+"?"+q.Encode(), nil))
	return rec
}

func TestHashEndpointsReturnReferenceHash(t *testing.T) {
	imagePath := filepath.Join("..", "..", ".data-test-media", "图像", "07-jpg-500x500-small", "_.jpg")
	payload, err := os.ReadFile(imagePath)
	if err != nil {
		t.Skipf("fixture unavailable: %v", err)
	}
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, "", "")
	src := source.URL + "/small.jpg"
	cases := []struct{ path, key, sidecar string }{
		{"/image/average-hash", "averageHash", "ahash.txt"},
		{"/image/perceptual-hash", "perceptualHash", "phash.txt"},
		{"/image/difference-hash", "differenceHash", "dhash.txt"},
	}
	for _, tc := range cases {
		wantBytes, err := os.ReadFile(filepath.Join(filepath.Dir(imagePath), tc.sidecar))
		if err != nil {
			t.Fatalf("fixture sidecar unavailable: %v", err)
		}
		want := strings.TrimSpace(string(wantBytes))
		rec := hashRequest(t, s, tc.path, src)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body = %s", tc.path, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Fatalf("%s Content-Type = %q", tc.path, got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s Cache-Control = %q", tc.path, got)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s X-Content-Type-Options = %q", tc.path, got)
		}
		if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(rec.Body.Len()) {
			t.Fatalf("%s Content-Length = %q, body = %d", tc.path, got, rec.Body.Len())
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s decode JSON: %v; body = %s", tc.path, err, rec.Body.String())
		}
		if len(body) != 2 {
			t.Fatalf("%s response fields = %v, want src and %s only", tc.path, body, tc.key)
		}
		if body["src"] != src {
			t.Fatalf("%s src = %q, want %q", tc.path, body["src"], src)
		}
		if body[tc.key] != want {
			t.Fatalf("%s %s = %q, want %q", tc.path, tc.key, body[tc.key], want)
		}
		if len(body[tc.key]) != 16 || body[tc.key] != strings.ToLower(body[tc.key]) {
			t.Fatalf("%s %s = %q, want 16 lowercase hex digits", tc.path, tc.key, body[tc.key])
		}
	}
}

func TestHashEndpointsRejectInvalidSourceQuery(t *testing.T) {
	s := newTestServer(t, []string{"https://trusted.example"}, "", "")
	valid := base64.RawURLEncoding.EncodeToString([]byte("https://trusted.example/image.png"))
	fileSrc := base64.RawURLEncoding.EncodeToString([]byte("file:///etc/passwd"))
	queries := []string{"", "src=", "src=!!not-base64!!", "src=" + valid + "&src=" + valid, "src=" + fileSrc}
	for _, path := range []string{"/image/average-hash", "/image/perceptual-hash", "/image/difference-hash"} {
		for _, rawQuery := range queries {
			target := path
			if rawQuery != "" {
				target += "?" + rawQuery
			}
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
			assertProblem(t, rec, http.StatusBadRequest)
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, path, nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s PUT status = %d, want 405", path, rec.Code)
		}
	}
}

func TestHashEndpointsRejectNonImage(t *testing.T) {
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("this is plain text"))
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, "", "")
	for _, path := range []string{"/image/average-hash", "/image/perceptual-hash", "/image/difference-hash"} {
		rec := hashRequest(t, s, path, source.URL+"/file.txt")
		assertProblem(t, rec, http.StatusUnprocessableEntity)
	}
}

type catalogInput struct {
	Type        string `json:"type"`
	Required    bool   `json:"required"`
	Default     *int   `json:"default"`
	Description string `json:"description"`
}

type catalogOutput struct {
	ContentType string            `json:"contentType"`
	Fields      map[string]string `json:"fields"`
}

type catalogFunction struct {
	Name        string                  `json:"name"`
	Description string                  `json:"description"`
	Method      string                  `json:"method"`
	Path        string                  `json:"path"`
	Input       map[string]catalogInput `json:"input"`
	Output      catalogOutput           `json:"output"`
}

type catalogDocument struct {
	Functions []catalogFunction `json:"functions"`
}

func TestFunctionsEndpointServesEmbeddedCatalog(t *testing.T) {
	s := newTestServer(t, []string{"https://trusted.example"}, "", "")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/functions", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != jsonMediaType {
		t.Fatalf("Content-Type = %q, want %q", got, jsonMediaType)
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(rec.Body.Len()) {
		t.Fatalf("Content-Length = %q, body = %d", got, rec.Body.Len())
	}
	var doc catalogDocument
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode /functions JSON: %v", err)
	}

	type expectedFunction struct {
		name        string
		contentType string
		fields      []string
	}
	expected := map[string]expectedFunction{
		"/image/perceptual-hash": {"image.phash", "application/json", []string{"src", "perceptualHash"}},
		"/image/average-hash":    {"image.ahash", "application/json", []string{"src", "averageHash"}},
		"/image/difference-hash": {"image.dhash", "application/json", []string{"src", "differenceHash"}},
		"/image/thumbnail":       {"image.thumbnail", "image/webp", nil},
		"/image/exif":            {"image.exif", "application/json", []string{"src", "exif"}},
		"/image/dimensions":      {"image.dimensions", "application/json", []string{"src", "width", "height"}},
		"/video/thumbnail":       {"video.thumbnail", "image/webp", nil},
		"/video/dimensions":      {"video.dimensions", "application/json", []string{"src", "width", "height"}},
		"/video/duration":        {"video.duration", "application/json", []string{"src", "duration"}},
		"/video/framerate":       {"video.framerate", "application/json", []string{"src", "framerate"}},
		"/video/frames/{x}":      {"video.frames.{x}", "image/png", nil},
		"/video/poster":          {"video.poster", "image/*", nil},
		"/file/type":             {"file.type", "application/json", []string{"src", "contentType"}},
		"/file/sha256":           {"file.sha256", "application/json", []string{"src", "sha256"}},
		"/file/sha512":           {"file.sha512", "application/json", []string{"src", "sha512"}},
		"/file/md5":              {"file.md5", "application/json", []string{"src", "md5"}},
	}
	if len(doc.Functions) != len(expected)+7 {
		t.Fatalf("function count = %d, want %d", len(doc.Functions), len(expected)+7)
	}
	seen := make(map[string]bool)
	for _, fn := range doc.Functions {
		key := fn.Method + " " + fn.Path
		if seen[key] {
			t.Errorf("duplicate %s", key)
		}
		seen[key] = true
		if fn.Method == "POST" && fn.Path == "/file/type" {
			body := fn.Input["body"]
			if fn.Name != "file.type.prefix" || len(fn.Input) != 2 || body.Type != "binary" || !body.Required || body.Description == "" || fn.Input["fileName"].Type != "string" || len(fn.Output.Fields) != 1 || fn.Output.Fields["contentType"] != "string" {
				t.Errorf("invalid POST catalog entry: %+v", fn)
			}
			continue
		}
		want, ok := expected[fn.Path]
		if !ok {
			t.Errorf("unexpected function path %q", fn.Path)
			continue
		}
		input, kind := "src", "string"
		if fn.Method == "POST" && strings.HasPrefix(fn.Path, "/image/") {
			want.name += ".body"
			input, kind = "body", "binary"
			if len(want.fields) > 0 {
				want.fields = want.fields[1:]
			}
		} else if fn.Method != http.MethodGet {
			t.Errorf("unexpected method %s", key)
		}
		if fn.Name != want.name || fn.Description == "" {
			t.Errorf("function %s = name %q method %q description %q", fn.Path, fn.Name, fn.Method, fn.Description)
		}
		if fn.Output.ContentType != want.contentType {
			t.Errorf("%s output content type = %q, want %q", fn.Path, fn.Output.ContentType, want.contentType)
		}
		if len(fn.Output.Fields) != len(want.fields) {
			t.Errorf("%s output fields = %v, want %v", fn.Path, fn.Output.Fields, want.fields)
		}
		for _, field := range want.fields {
			if fn.Output.Fields[field] == "" {
				t.Errorf("%s output missing field %q in %v", fn.Path, field, fn.Output.Fields)
			}
		}

		src, ok := fn.Input[input]
		if !ok || src.Type != kind || !src.Required || src.Description == "" {
			t.Errorf("%s input = %+v, want required %s with description", key, src, kind)
		}
		switch fn.Path {
		case "/image/thumbnail", "/video/thumbnail":
			if len(fn.Input) != 4 {
				t.Errorf("%s input = %v, want src, width, height, quality", fn.Path, fn.Input)
			}
			for _, name := range []string{"width", "height"} {
				in, ok := fn.Input[name]
				if !ok || in.Type != "integer" || !in.Required {
					t.Errorf("function %s %s input = %+v, want required integer", fn.Path, name, in)
				}
			}
			quality, ok := fn.Input["quality"]
			if !ok || quality.Type != "integer" || quality.Required || quality.Default == nil || *quality.Default != 80 {
				t.Errorf("function %s quality input = %+v, want optional integer with default 80", fn.Path, quality)
			}
		case "/file/type":
			if len(fn.Input) != 2 {
				t.Errorf("function %s input = %v, want src and fileName", fn.Path, fn.Input)
			}
			fileName, ok := fn.Input["fileName"]
			if !ok || fileName.Type != "string" || fileName.Required {
				t.Errorf("function %s fileName input = %+v, want optional string", fn.Path, fileName)
			}
		case "/video/frames/{x}":
			if len(fn.Input) != 2 {
				t.Errorf("function %s input = %v, want src and x", fn.Path, fn.Input)
			}
			x, ok := fn.Input["x"]
			if !ok || x.Type != "string" || !x.Required || x.Description == "" {
				t.Errorf("function %s x input = %+v, want required string with description", fn.Path, x)
			}
		default:
			if len(fn.Input) != 1 {
				t.Errorf("function %s input = %v, want only src", fn.Path, fn.Input)
			}
		}
	}

	for _, fn := range doc.Functions {
		if fn.Method != http.MethodGet {
			continue
		}
		path := strings.ReplaceAll(fn.Path, "{x}", "0s")
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s without src status = %d, want 400 (route or parameter contract missing)", fn.Path, rec.Code)
		}
	}

	for _, path := range []string{"/api/functions"} {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", path, rec.Code)
		}
	}
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/functions", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /functions status = %d, want 405", rec.Code)
	}
}

func TestFunctionsJSONMatchesGenerator(t *testing.T) {
	want, err := CatalogJSON()
	if err != nil {
		t.Fatalf("CatalogJSON: %v", err)
	}
	if !bytes.Equal(functionsJSON, want) {
		t.Fatal("embedded functions.json is out of date; run go generate ./internal/httpapi")
	}
}

func TestGenerateDefaultsMissingQualityTo80(t *testing.T) {
	payload := makePNG(t, 400, 200)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, "", "")

	q := url.Values{}
	q.Set("src", base64.RawURLEncoding.EncodeToString([]byte(source.URL+"/image.png")))
	q.Set("width", "100")
	q.Set("height", "80")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/image/thumbnail?"+q.Encode(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("missing quality status = %d, body = %s", rec.Code, rec.Body.String())
	}
	explicit := thumbnailRequest(t, s, source.URL+"/image.png", 100, 80, 80)
	if !bytes.Equal(rec.Body.Bytes(), explicit.Body.Bytes()) {
		t.Fatal("missing quality did not produce the same WebP as quality=80")
	}
}

func TestLanguageNegotiationControlsProblemAndHeaders(t *testing.T) {
	s := newTestServer(t, []string{"https://trusted.example"}, "", "")
	cases := []struct {
		name       string
		header     string
		wantLang   string
		wantTitle  string
		wantDetail string
	}{
		{"default", "", "en-us", "Bad Request", "src is required exactly once"},
		{"chinese preferred", "zh-CN,zh;q=0.9,en;q=0.8", "zh-cn", "错误请求", "src 必须且只能提供一个"},
		{"quality order", "en;q=0.1, zh;q=0.9", "zh-cn", "错误请求", "src 必须且只能提供一个"},
		{"unsupported falls back to english", "fr-FR", "en-us", "Bad Request", "src is required exactly once"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/image/average-hash", nil)
			if tc.header != "" {
				req.Header.Set("Accept-Language", tc.header)
			}
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			assertProblem(t, rec, http.StatusBadRequest)
			if got := rec.Header().Get("Content-Language"); got != tc.wantLang {
				t.Fatalf("Content-Language = %q, want %q", got, tc.wantLang)
			}
			if got := rec.Header().Get("Vary"); !strings.Contains(got, "Accept-Language") {
				t.Fatalf("Vary = %q, want Accept-Language", got)
			}
			var p problem
			if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
				t.Fatal(err)
			}
			if p.Title != tc.wantTitle || p.Detail != tc.wantDetail {
				t.Fatalf("problem = %+v, want title %q detail %q", p, tc.wantTitle, tc.wantDetail)
			}
		})
	}
}

func TestFunctionsDescriptionsUseAcceptLanguage(t *testing.T) {
	s := newTestServer(t, []string{"https://trusted.example"}, "", "")
	req := httptest.NewRequest(http.MethodGet, "/functions", nil)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Language"); got != "zh-cn" {
		t.Fatalf("Content-Language = %q, want zh-cn", got)
	}
	if got := rec.Header().Get("Vary"); !strings.Contains(got, "Accept-Language") {
		t.Fatalf("Vary = %q, want Accept-Language", got)
	}
	var doc catalogDocument
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode /functions: %v", err)
	}
	want := map[string]string{
		"/image/perceptual-hash": "计算图片的感知哈希。",
		"/image/average-hash":    "计算图片的均值哈希。",
		"/image/difference-hash": "计算图片的差值哈希。",
		"/image/thumbnail":       "生成 WebP 缩略图。",
		"/image/exif":            "读取图片的 EXIF 元数据并返回标签字典。",
		"/image/dimensions":      "获取按 EXIF 方向摆正后的图片像素尺寸。",
		"/video/thumbnail":       "从视频生成 WebP 缩略图。",
		"/video/dimensions":      "获取第一条视频流的显示尺寸。",
		"/video/duration":        "获取视频时长，单位为秒。",
		"/video/framerate":       "获取视频的平均帧率（每秒帧数）。",
		"/video/frames/{x}":      "以 PNG 图片返回时间点 x 处的视频帧。",
		"/video/poster":          "返回视频附加的封面图片。",
		"/file/type":             "根据文件内容检测 MIME 类型。",
		"/file/sha256":           "计算文件的 SHA-256 摘要。",
		"/file/sha512":           "计算文件的 SHA-512 摘要。",
		"/file/md5":              "计算文件的 MD5 摘要。",
	}
	if len(doc.Functions) != len(want)+7 {
		t.Fatalf("function count = %d, want %d", len(doc.Functions), len(want)+7)
	}
	for _, fn := range doc.Functions {
		if fn.Description != want[fn.Path] {
			t.Errorf("%s description = %q, want %q", fn.Path, fn.Description, want[fn.Path])
		}
	}
}

func TestFileTypePost(t *testing.T) {
	s := newTestServer(t, []string{"https://trusted.example"}, "", "")
	png := makePNG(t, 2, 2)
	for _, tc := range []struct {
		name, query string
		body        []byte
		unknown     bool
		status      int
		typ         string
	}{
		{"png", "?fileName=wrong.txt", png, false, 200, "image/png"},
		{"single-byte", "", []byte("x"), false, 200, "application/octet-stream"},
		{"extension", "?fileName=note.txt", []byte("abc"), true, 200, "text/plain"},
		{"exact", "", make([]byte, 512), false, 200, "application/octet-stream"},
		{"exact-stream", "", make([]byte, 512), true, 200, "application/octet-stream"},
		{"oversize", "", make([]byte, 513), false, 413, ""},
		{"oversize-stream", "", make([]byte, 4096), true, 413, ""},
		{"empty", "?fileName=pic.png", nil, false, 422, ""},
		{"mixed", "?src=ignored", png, false, 400, ""},
		{"invalid-query", "?fileName=%XX", png, false, 400, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := bytes.NewReader(tc.body)
			req := httptest.NewRequest(http.MethodPost, "/file/type"+tc.query, reader)
			req.Header.Set("Content-Type", "application/octet-stream")
			if tc.unknown {
				req.ContentLength = -1
			}
			w := httptest.NewRecorder()
			s.ServeHTTP(w, req)
			if tc.status != 200 {
				assertProblem(t, w, tc.status)
				if tc.status == 413 {
					expectedRead := 0
					if tc.unknown {
						expectedRead = 513
					}
					if got := len(tc.body) - reader.Len(); got != expectedRead {
						t.Errorf("read %d bytes, want %d", got, expectedRead)
					}
				}
				return
			}
			body := decodeJSONBody[map[string]string](t, w)
			if w.Code != 200 || len(body) != 1 || body["contentType"] != tc.typ {
				t.Fatalf("status %d body %v", w.Code, body)
			}
		})
	}
}

func TestFileTypeEndpointDetectsContent(t *testing.T) {
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/plain" {
			_, _ = w.Write([]byte("plain text"))
			return
		}
		_, _ = w.Write(makePNG(t, 10, 10))
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, "", "")

	cases := []struct {
		path        string
		contentType string
	}{
		{"/image.png", "image/png"},
		{"/plain", "application/octet-stream"},
	}
	for _, tc := range cases {
		src := source.URL + tc.path
		rec := hashRequest(t, s, "/file/type", src)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body = %s", tc.path, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != jsonMediaType {
			t.Errorf("%s Content-Type = %q", tc.path, got)
		}
		if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(rec.Body.Len()) {
			t.Errorf("%s Content-Length = %q, body = %d", tc.path, got, rec.Body.Len())
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s decode JSON: %v", tc.path, err)
		}
		if len(body) != 2 || body["src"] != src || body["contentType"] != tc.contentType {
			t.Fatalf("%s body = %v, want src %q contentType %q", tc.path, body, src, tc.contentType)
		}
	}
}

func TestFileTypeEndpointValidatesQuery(t *testing.T) {
	s := newTestServer(t, []string{"https://trusted.example"}, "", "")
	for _, target := range []string{"/file/type", "/file/type?src=!!bad!!"} {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		assertProblem(t, rec, http.StatusBadRequest)
	}
}

func TestFileTypeUsesFileNameFallback(t *testing.T) {
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("plain text"))
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, "", "")

	q := url.Values{}
	q.Set("src", base64.RawURLEncoding.EncodeToString([]byte(source.URL+"/file")))
	q.Set("fileName", "note.txt")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/file/type?"+q.Encode(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["contentType"] != "text/plain" {
		t.Fatalf("contentType = %q, want text/plain", body["contentType"])
	}
}

func TestRoutingErrorsUseProblemJSON(t *testing.T) {
	s := newTestServer(t, []string{"https://allowed.example"}, "", "")
	cases := []struct {
		name, method, path string
		status             int
		title              string
	}{
		{"unknown path", http.MethodGet, "/does-not-exist", http.StatusNotFound, "未找到"},
		{"wrong method", http.MethodPut, "/image/thumbnail", http.StatusMethodNotAllowed, "方法不允许"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("Accept-Language", "zh-CN")
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			p := assertProblem(t, rec, tc.status)
			if p.Title != tc.title || p.Detail == "" {
				t.Fatalf("problem = %+v, want Chinese title %q and non-empty detail", p, tc.title)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("Cache-Control = %q, want no-store", got)
			}
			if got := rec.Header().Get("Content-Language"); got != "zh-cn" {
				t.Fatalf("Content-Language = %q, want zh-cn", got)
			}
			if tc.status == http.StatusMethodNotAllowed && !strings.Contains(rec.Header().Get("Allow"), "GET") {
				t.Fatalf("Allow = %q, want GET", rec.Header().Get("Allow"))
			}
		})
	}
}

func TestDecodeSourceRejectsNonBase64URLCharacters(t *testing.T) {
	want := "https://example.com/a.png?x=1"
	raw := base64.RawURLEncoding.EncodeToString([]byte(want))
	if got, err := decodeSource(raw); err != nil || got != want {
		t.Fatalf("decodeSource(%q) = %q, %v; want %q", raw, got, err, want)
	}
	for _, bad := range []string{
		raw[:4] + "\n" + raw[4:],
		raw[:4] + "\r" + raw[4:],
		raw[:4] + " " + raw[4:],
		raw + "=",
		raw[:4] + "+" + raw[4:],
	} {
		if _, err := decodeSource(bad); err == nil {
			t.Errorf("decodeSource accepted invalid base64url %q", bad)
		}
	}
}
