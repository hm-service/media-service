package httpapi

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func requireVideoTools(t *testing.T) (string, string) {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not found")
	}
	return ffmpeg, ffprobe
}

func videoFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "data_media_samples", "视频", strings.TrimSuffix(name, filepath.Ext(name)), "_"+filepath.Ext(name)))
	if err != nil {
		t.Skipf("video fixture unavailable: %v", err)
	}
	return data
}

func servePayload(t *testing.T, handler http.HandlerFunc) (*Server, string) {
	t.Helper()
	source := httptest.NewServer(handler)
	t.Cleanup(source.Close)
	return newTestServer(t, []string{source.URL}, "", ""), source.URL + "/source"
}

func decodeJSONBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var body T
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode JSON: %v; body = %s", err, rec.Body.String())
	}
	return body
}

func assertJSONFieldCount(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != want {
		t.Fatalf("response fields = %v, want %d fields", fields, want)
	}
}

func TestImageDimensionsEndpointAppliesOrientation(t *testing.T) {
	payload, err := os.ReadFile(filepath.Join("..", "..", "..", "data_media_samples", "图像", "16-rot-jpg-1920x1080-orient6", "_.jpg"))
	if err != nil {
		t.Skipf("image fixture unavailable: %v", err)
	}
	s, src := servePayload(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	})
	rec := hashRequest(t, s, "/image/dimensions", src)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != jsonMediaType {
		t.Fatalf("Content-Type = %q", got)
	}
	assertJSONFieldCount(t, rec, 3)
	body := decodeJSONBody[struct {
		Src    string `json:"src"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	}](t, rec)
	if body.Src != src || body.Width != 1080 || body.Height != 1920 {
		t.Fatalf("body = %+v, want src %q 1080x1920", body, src)
	}
}

func TestImageEXIFEndpointReturnsDictionary(t *testing.T) {
	payload, err := os.ReadFile(filepath.Join("..", "..", "..", "data_media_samples", "图像", "12-png-1600x1000-exif302", "_.png"))
	if err != nil {
		t.Skipf("image fixture unavailable: %v", err)
	}
	s, src := servePayload(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	})
	rec := hashRequest(t, s, "/image/exif", src)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	assertJSONFieldCount(t, rec, 2)
	body := decodeJSONBody[struct {
		Src  string         `json:"src"`
		Exif map[string]any `json:"exif"`
	}](t, rec)
	if body.Src != src {
		t.Fatalf("src = %q, want %q", body.Src, src)
	}
	if body.Exif["Software"] != "Android V417IR release-keys" ||
		body.Exif["DateTimeOriginal"] != "2024:10:19 11:01:02" {
		t.Fatalf("exif = %v", body.Exif)
	}

	rec = hashRequest(t, s, "/image/exif", src)
	if rec.Code != http.StatusOK {
		t.Fatalf("second status = %d", rec.Code)
	}
}

func TestImageMetadataEndpointsRejectNonImage(t *testing.T) {
	s, src := servePayload(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not an image"))
	})
	for _, path := range []string{"/image/dimensions", "/image/exif"} {
		assertProblem(t, hashRequest(t, s, path, src), http.StatusUnprocessableEntity)
	}
}

func TestFileDigestEndpointsReturnLowercaseHex(t *testing.T) {
	payload := []byte("digest payload\n")
	s, src := servePayload(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	})

	sha256Sum := sha256.Sum256(payload)
	sha512Sum := sha512.Sum512(payload)
	md5Sum := md5.Sum(payload)
	cases := []struct {
		path, field, want string
	}{
		{"/file/sha256", "sha256", hex.EncodeToString(sha256Sum[:])},
		{"/file/sha512", "sha512", hex.EncodeToString(sha512Sum[:])},
		{"/file/md5", "md5", hex.EncodeToString(md5Sum[:])},
	}
	for _, tc := range cases {
		rec := hashRequest(t, s, tc.path, src)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body = %s", tc.path, rec.Code, rec.Body.String())
		}
		assertJSONFieldCount(t, rec, 2)
		body := decodeJSONBody[map[string]string](t, rec)
		if body["src"] != src || body[tc.field] != tc.want {
			t.Fatalf("%s body = %v, want src %q and %s %q", tc.path, body, src, tc.field, tc.want)
		}
		if body[tc.field] != strings.ToLower(body[tc.field]) {
			t.Fatalf("%s digest = %q, want lowercase", tc.path, body[tc.field])
		}
	}
}

func TestVideoMetadataEndpoints(t *testing.T) {
	ffmpeg, ffprobe := requireVideoTools(t)
	payload := videoFixture(t, "04-mp4-1440x1080-anamorphic.mp4")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, ffmpeg, ffprobe)
	src := source.URL + "/anamorphic.mp4"

	rec := hashRequest(t, s, "/video/dimensions", src)
	if rec.Code != http.StatusOK {
		t.Fatalf("/video/dimensions status = %d, body = %s", rec.Code, rec.Body.String())
	}
	assertJSONFieldCount(t, rec, 3)
	dimensions := decodeJSONBody[struct {
		Src    string `json:"src"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	}](t, rec)
	if dimensions.Src != src || dimensions.Width != 1920 || dimensions.Height != 1080 {
		t.Fatalf("dimensions = %+v, want %q 1920x1080", dimensions, src)
	}

	rec = hashRequest(t, s, "/video/duration", src)
	if rec.Code != http.StatusOK {
		t.Fatalf("/video/duration status = %d, body = %s", rec.Code, rec.Body.String())
	}
	assertJSONFieldCount(t, rec, 2)
	duration := decodeJSONBody[struct {
		Src      string  `json:"src"`
		Duration float64 `json:"duration"`
	}](t, rec)
	if duration.Src != src || duration.Duration != 20 {
		t.Fatalf("duration = %+v, want %q 20 seconds", duration, src)
	}

	rec = hashRequest(t, s, "/video/framerate", src)
	if rec.Code != http.StatusOK {
		t.Fatalf("/video/framerate status = %d, body = %s", rec.Code, rec.Body.String())
	}
	assertJSONFieldCount(t, rec, 2)
	framerate := decodeJSONBody[struct {
		Src       string  `json:"src"`
		Framerate float64 `json:"framerate"`
	}](t, rec)
	if framerate.Src != src || framerate.Framerate != 25 {
		t.Fatalf("framerate = %+v, want %q 25", framerate, src)
	}
}

func TestVideoMetadataEndpointsRejectImage(t *testing.T) {
	ffmpeg, ffprobe := requireVideoTools(t)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(makePNG(t, 20, 20))
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, ffmpeg, ffprobe)
	assertProblem(t, hashRequest(t, s, "/video/dimensions", source.URL+"/image.png"), http.StatusUnprocessableEntity)
}

func TestVideoFrameEndpoint(t *testing.T) {
	ffmpeg, ffprobe := requireVideoTools(t)
	payload := videoFixture(t, "04-mp4-1440x1080-anamorphic.mp4")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, ffmpeg, ffprobe)
	src := source.URL + "/anamorphic.mp4"

	for _, timestamp := range []string{"0s", "5s"} {
		rec := hashRequest(t, s, "/video/frames/"+timestamp, src)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body = %s", timestamp, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != "image/png" {
			t.Fatalf("%s Content-Type = %q, want image/png", timestamp, got)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(rec.Body.Bytes()))
		if err != nil {
			t.Fatalf("%s decode PNG: %v", timestamp, err)
		}
		if cfg.Width != 1920 || cfg.Height != 1080 {
			t.Fatalf("%s frame = %dx%d, want 1920x1080", timestamp, cfg.Width, cfg.Height)
		}
	}

	for _, timestamp := range []string{"20s", "1h", "1.0001s", "bogus"} {
		rec := hashRequest(t, s, "/video/frames/"+timestamp, src)
		assertProblem(t, rec, http.StatusBadRequest)
	}
}

func TestVideoPosterEndpoint(t *testing.T) {
	ffmpeg, ffprobe := requireVideoTools(t)
	dir := t.TempDir()
	basePath := filepath.Join(dir, "base.mp4")
	coverPath := filepath.Join(dir, "cover.png")
	withCoverPath := filepath.Join(dir, "with-cover.mp4")

	cover := makePNG(t, 64, 48)
	if err := os.WriteFile(coverPath, cover, 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(ffmpeg, args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %v: %v: %s", args, err, out)
		}
	}
	run("-v", "error", "-f", "lavfi", "-i", "testsrc2=s=160x90:r=10:d=1",
		"-c:v", "mpeg4", "-pix_fmt", "yuv420p", "-y", basePath)
	run("-v", "error", "-i", basePath, "-i", coverPath, "-map", "0", "-map", "1",
		"-c", "copy", "-disposition:v:1", "attached_pic", "-y", withCoverPath)

	base, err := os.ReadFile(basePath)
	if err != nil {
		t.Fatal(err)
	}
	withCover, err := os.ReadFile(withCoverPath)
	if err != nil {
		t.Fatal(err)
	}

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "base.mp4") {
			_, _ = w.Write(base)
			return
		}
		_, _ = w.Write(withCover)
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, ffmpeg, ffprobe)

	rec := hashRequest(t, s, "/video/poster", source.URL+"/with-cover.mp4")
	if rec.Code != http.StatusOK {
		t.Fatalf("poster status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("poster Content-Type = %q, want image/png", got)
	}
	if !bytes.Equal(rec.Body.Bytes(), cover) {
		t.Fatalf("poster bytes differ from the attached PNG (got %d bytes, want %d)", rec.Body.Len(), len(cover))
	}
	noPoster := hashRequest(t, s, "/video/poster", source.URL+"/base.mp4")
	assertProblem(t, noPoster, http.StatusNotFound)

	rec = hashRequest(t, s, "/video/dimensions", source.URL+"/with-cover.mp4")
	if rec.Code != http.StatusOK {
		t.Fatalf("dimensions with cover status = %d, body = %s", rec.Code, rec.Body.String())
	}
	assertJSONFieldCount(t, rec, 3)
	dimensions := decodeJSONBody[struct {
		Src    string `json:"src"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	}](t, rec)
	if dimensions.Width != 160 || dimensions.Height != 90 {
		t.Fatalf("dimensions with cover = %dx%d, want main stream 160x90", dimensions.Width, dimensions.Height)
	}
}

func TestVideoMetadataAcceptsRecognizedContainers(t *testing.T) {
	ffmpeg, ffprobe := requireVideoTools(t)
	cases := []struct {
		name, ext string
		mux       []string
	}{
		{"Ogg Theora", "ogv", []string{"-c:v", "libtheora", "-an", "-f", "ogg"}},
		{"ASF/WMV", "wmv", []string{"-c:v", "wmv2", "-an", "-f", "asf"}},
		{"MPEG program stream", "mpg", []string{"-c:v", "mpeg2video", "-an", "-f", "mpeg"}},
		{"MPEG transport stream", "ts", []string{"-c:v", "mpeg2video", "-an", "-f", "mpegts"}},
	}
	payloads := make(map[string][]byte, len(cases))
	for _, tc := range cases {
		path := filepath.Join(t.TempDir(), "clip."+tc.ext)
		args := append([]string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=s=32x24:d=0.2"}, tc.mux...)
		args = append(args, "-y", path)
		if out, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
			t.Skipf("generate %s container: %v: %s", tc.name, err, out)
		}
		payload, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		payloads["/clip."+tc.ext] = payload
	}
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, ok := payloads[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(payload)
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, ffmpeg, ffprobe)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := hashRequest(t, s, "/video/dimensions", source.URL+"/clip."+tc.ext)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			body := decodeJSONBody[struct {
				Width  int `json:"width"`
				Height int `json:"height"`
			}](t, rec)
			if body.Width != 32 || body.Height != 24 {
				t.Fatalf("dimensions = %dx%d, want 32x24", body.Width, body.Height)
			}
		})
	}
}
