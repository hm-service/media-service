package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"log/slog"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gen2brain/webp"
	"hiromuraki.dev/content-service/media/i18n"
	"hiromuraki.dev/content-service/media/internal/config"
	"hiromuraki.dev/content-service/media/internal/httpapi"
	"hiromuraki.dev/content-service/media/internal/media"
)

func newServer(origins []string, ffmpegPath, ffprobePath, cacheDir string) *httpapi.Server {
	s, err := httpapi.New(config.Config{AllowedOrigins: origins, FfmpegPath: ffmpegPath, FfprobePath: ffprobePath, CacheDir: cacheDir, MaxSourceBytes: 64 << 20, RequestTimeout: 30 * time.Second}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		panic(err)
	}
	return s
}

func queryRequest(s *httpapi.Server, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func encodeSrc(raw string) string { return base64.RawURLEncoding.EncodeToString([]byte(raw)) }

func probeContainers() {
	fmt.Println("== container sniff and /video/dimensions ==")
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		panic(err)
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		panic(err)
	}
	dir, err := os.MkdirTemp("", "media-review-containers-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	cases := []struct{ name, ext string }{{"ogg-video", "ogv"}, {"wmv-video", "wmv"}, {"mpeg-ps", "mpg"}, {"mpeg-ts", "ts"}}
	mux := map[string][]string{"ogv": {"-c:v", "libtheora", "-an", "-f", "ogg"}, "wmv": {"-c:v", "wmv2", "-an", "-f", "asf"}, "mpg": {"-c:v", "mpeg2video", "-an", "-f", "mpeg"}, "ts": {"-c:v", "mpeg2video", "-an", "-f", "mpegts"}}
	payloads := map[string][]byte{}
	for _, tc := range cases {
		path := filepath.Join(dir, tc.name+"."+tc.ext)
		args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=s=64x48:d=1"}
		args = append(args, mux[tc.ext]...)
		args = append(args, "-y", path)
		if out, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
			panic(fmt.Sprintf("ffmpeg %s: %v: %s", tc.ext, err, out))
		}
		b, err := os.ReadFile(path)
		if err != nil {
			panic(err)
		}
		payloads[tc.name+"."+tc.ext] = b
	}
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		b, ok := payloads[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	defer source.Close()
	cacheDir, _ := os.MkdirTemp("", "media-review-cache-")
	defer os.RemoveAll(cacheDir)
	s := newServer([]string{source.URL}, ffmpeg, ffprobe, cacheDir)
	for _, tc := range cases {
		name := tc.name + "." + tc.ext
		b := payloads[tc.name+"."+tc.ext]
		probe := exec.Command(ffprobe, "-v", "error", "-select_streams", "V:0", "-show_entries", "stream=codec_type,codec_name", "-of", "csv=p=0", filepath.Join(dir, name))
		codecOut, _ := probe.Output()
		q := url.Values{"src": {encodeSrc(source.URL + "/" + name)}}
		fileType := queryRequest(s, http.MethodGet, "/file/type?"+q.Encode())
		dim := queryRequest(s, http.MethodGet, "/video/dimensions?"+q.Encode())
		var p map[string]any
		_ = json.Unmarshal(dim.Body.Bytes(), &p)
		fmt.Printf("%-9s sniff=%-20q class=%d ffprobe=%q /file/type=%d %q /video/dimensions=%d %v\n", tc.name, media.Sniff(b[:min(512, len(b))]), media.ClassOf(media.Sniff(b[:min(512, len(b))])), strings.TrimSpace(string(codecOut)), fileType.Code, strings.TrimSpace(fileType.Body.String()), dim.Code, p)
	}
}

func probeMethodErrors() {
	fmt.Println("== non-problem error responses from ServeMux ==")
	dir, _ := os.MkdirTemp("", "media-review-cache-")
	defer os.RemoveAll(dir)
	s := newServer([]string{"https://example.test"}, "ffmpeg", "ffprobe", dir)
	for _, tc := range []struct{ name, method, target string }{{"wrong method", http.MethodPost, "/image/thumbnail"}, {"unknown path", http.MethodGet, "/does-not-exist"}} {
		rec := queryRequest(s, tc.method, tc.target)
		fmt.Printf("%s: status=%d content-type=%q cache-control=%q content-language=%q body=%q\n", tc.name, rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("Cache-Control"), rec.Header().Get("Content-Language"), rec.Body.String())
	}
}

func probeBase64Newlines() {
	fmt.Println("== base64url newline acceptance ==")
	payload := []byte("abc")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(payload) }))
	defer source.Close()
	dir, _ := os.MkdirTemp("", "media-review-cache-")
	defer os.RemoveAll(dir)
	s := newServer([]string{source.URL}, "ffmpeg", "ffprobe", dir)
	raw := encodeSrc(source.URL + "/file")
	withLF := raw[:4] + "\n" + raw[4:]
	for _, tc := range []struct{ name, src string }{{"canonical", raw}, {"percent-encoded LF in src", withLF}} {
		q := url.Values{"src": {tc.src}}
		rec := queryRequest(s, http.MethodGet, "/file/sha256?"+q.Encode())
		fmt.Printf("%s: status=%d body=%q\n", tc.name, rec.Code, strings.TrimSpace(rec.Body.String()))
	}
}

func makeManyFrameGIF(frames int) []byte {
	palette := color.Palette{color.Black, color.RGBA{R: 255, A: 255}, color.RGBA{G: 255, A: 255}, color.RGBA{B: 255, A: 255}}
	g := &gif.GIF{}
	for i := 0; i < frames; i++ {
		im := image.NewPaletted(image.Rect(0, 0, 128, 128), palette)
		for y := 0; y < 128; y++ {
			for x := 0; x < 128; x++ {
				im.SetColorIndex(x, y, uint8((x+y+i)%4))
			}
		}
		g.Image = append(g.Image, im)
		g.Delay = append(g.Delay, 8)
		g.Disposal = append(g.Disposal, gif.DisposalNone)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func probeGIFAllocation() {
	fmt.Println("== animated GIF decoding allocation ==")
	const frames = 800
	b := makeManyFrameGIF(frames)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	out, err := media.CreateThumbnail(b, 64, 64, 50)
	runtime.ReadMemStats(&after)
	fmt.Printf("input_frames=%d input_bytes=%d output_bytes=%d err=%v total_alloc_delta=%d bytes (~%d/frame); MaxAnimationFrames=%d\n", frames, len(b), len(out), err, after.TotalAlloc-before.TotalAlloc, (after.TotalAlloc-before.TotalAlloc)/frames, media.MaxAnimationFrames)
}

func webpDecodeAll(b []byte) ([]image.Image, error) {
	anim, err := webp.DecodeAll(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return anim.Image, nil
}

func probeStraightAlphaResize() {
	fmt.Println("== straight-alpha resize ==")
	src := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 200, G: 120, B: 40, A: 128})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		panic(err)
	}
	out, err := media.CreateThumbnail(buf.Bytes(), 16, 16, 100)
	if err != nil {
		panic(err)
	}
	img, err := webp.Decode(bytes.NewReader(out))
	if err != nil {
		panic(err)
	}
	got := color.NRGBAModel.Convert(img.At(8, 8)).(color.NRGBA)
	fmt.Printf("32x32 -> 16x16 center=%+v (want ~ {200 120 40 128})\n", got)
}

func probeWriteTimeout() {
	fmt.Println("== response write deadline ==")
	img := image.NewNRGBA(image.Rect(0, 0, 1024, 1024))
	rng := rand.New(rand.NewSource(20261222))
	rng.Read(img.Pix)
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		panic(err)
	}
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(pngBuf.Bytes()) }))
	defer source.Close()
	dir, _ := os.MkdirTemp("", "media-review-cache-")
	defer os.RemoveAll(dir)
	const requestTimeout = 5 * time.Second
	hs, err := httpapi.New(config.Config{AllowedOrigins: []string{source.URL}, FfmpegPath: "ffmpeg", FfprobePath: "ffprobe", CacheDir: dir, MaxSourceBytes: 64 << 20, RequestTimeout: requestTimeout}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		panic(err)
	}
	var active atomic.Int32
	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { active.Add(1); defer active.Add(-1); hs.ServeHTTP(w, r) })
	srv := &http.Server{Addr: "127.0.0.1:0", Handler: root, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10}
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		panic(err)
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	q := url.Values{"src": {encodeSrc(source.URL + "/image.png")}, "width": {"512"}, "height": {"512"}, "quality": {"100"}}
	target := "/image/thumbnail?" + q.Encode()
	base := "http://" + ln.Addr().String() + target
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Get(base)
	if err != nil {
		panic(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	fmt.Printf("normal request: status=%d body_bytes=%d\n", resp.StatusCode, len(body))
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		panic(err)
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(1024)
	}
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", target, ln.Addr().String())
	_ = conn.SetReadDeadline(time.Now().Add(requestTimeout + 30*time.Second))
	br := bufio.NewReader(conn)
	headerResp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		panic(err)
	}
	fmt.Printf("slow client: header_status=%d content_length=%d handler_active=%d request_timeout=%v\n", headerResp.StatusCode, headerResp.ContentLength, active.Load(), requestTimeout)
	time.Sleep(requestTimeout + 3*time.Second)
	fmt.Printf("after %v without reading body: handler_active=%d\n", requestTimeout+3*time.Second, active.Load())
	_ = conn.Close()
	deadline := time.Now().Add(10 * time.Second)
	for active.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	fmt.Printf("after closing client: handler_active=%d\n", active.Load())
}

func probeWriteTimeoutBig() {
	fmt.Println("== response write deadline (large poster) ==")
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		panic(err)
	}
	dir, _ := os.MkdirTemp("", "media-review-bigposter-")
	defer os.RemoveAll(dir)
	img := image.NewNRGBA(image.Rect(0, 0, 4096, 4096))
	rng := rand.New(rand.NewSource(20261222))
	rng.Read(img.Pix)
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		panic(err)
	}
	bigPath := filepath.Join(dir, "big.png")
	if err := os.WriteFile(bigPath, pngBuf.Bytes(), 0o600); err != nil {
		panic(err)
	}
	basePath := filepath.Join(dir, "base.mp4")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "color=c=blue:s=64x48:d=1", "-c:v", "mpeg4", "-q:v", "2", "-y", basePath).CombinedOutput(); err != nil {
		panic(fmt.Sprintf("%v: %s", err, out))
	}
	posterPath := filepath.Join(dir, "poster.mp4")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-i", basePath, "-i", bigPath, "-map", "0", "-map", "1", "-c", "copy", "-disposition:v:1", "attached_pic", "-y", posterPath).CombinedOutput(); err != nil {
		panic(fmt.Sprintf("%v: %s", err, out))
	}
	posterBytes, err := os.ReadFile(posterPath)
	if err != nil {
		panic(err)
	}
	img = nil
	pngBuf.Reset()
	runtime.GC()
	fmt.Printf("generated poster source: png=%d bytes mp4=%d bytes\n", len(posterBytes), len(posterBytes))
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(posterBytes) }))
	defer source.Close()
	cacheDir, _ := os.MkdirTemp("", "media-review-cache-")
	defer os.RemoveAll(cacheDir)
	const requestTimeout = 20 * time.Second
	hs, err := httpapi.New(config.Config{AllowedOrigins: []string{source.URL}, FfmpegPath: ffmpeg, FfprobePath: "ffprobe", CacheDir: cacheDir, MaxSourceBytes: 256 << 20, RequestTimeout: requestTimeout}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		panic(err)
	}
	var active atomic.Int32
	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { active.Add(1); defer active.Add(-1); hs.ServeHTTP(w, r) })
	srv := &http.Server{Addr: "127.0.0.1:0", Handler: root, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10}
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		panic(err)
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	target := "/video/poster?src=" + url.QueryEscape(encodeSrc(source.URL+"/poster.mp4"))
	client := &http.Client{Timeout: 120 * time.Second}
	started := time.Now()
	resp, err := client.Get("http://" + ln.Addr().String() + target)
	if err != nil {
		panic(err)
	}
	n, _ := io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	fmt.Printf("normal request: status=%d body_bytes=%d elapsed=%v\n", resp.StatusCode, n, time.Since(started).Round(time.Millisecond))
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		panic(err)
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(1024)
	}
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", target, ln.Addr().String())
	_ = conn.SetReadDeadline(time.Now().Add(requestTimeout + 60*time.Second))
	br := bufio.NewReader(conn)
	headerResp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		panic(err)
	}
	fmt.Printf("slow client: header_status=%d content_length=%d handler_active=%d request_timeout=%v\n", headerResp.StatusCode, headerResp.ContentLength, active.Load(), requestTimeout)
	time.Sleep(requestTimeout + 3*time.Second)
	fmt.Printf("after %v without reading body: handler_active=%d\n", requestTimeout+3*time.Second, active.Load())
	_ = conn.Close()
	deadline := time.Now().Add(10 * time.Second)
	for active.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	fmt.Printf("after closing client: handler_active=%d\n", active.Load())
}

func probeGIFDisposalBackground() {
	fmt.Println("== GIF DisposalBackground color ==")
	palette := color.Palette{color.RGBA{R: 255, A: 255}, color.RGBA{G: 255, A: 255}}
	g := &gif.GIF{
		Image:           []*image.Paletted{image.NewPaletted(image.Rect(0, 0, 2, 2), palette), image.NewPaletted(image.Rect(2, 2, 4, 4), palette)},
		Delay:           []int{10, 10},
		Disposal:        []byte{gif.DisposalBackground, gif.DisposalNone},
		Config:          image.Config{ColorModel: palette, Width: 4, Height: 4},
		BackgroundIndex: 1,
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		panic(err)
	}
	decodedGIF, err := gif.DecodeAll(bytes.NewReader(buf.Bytes()))
	if err != nil {
		panic(err)
	}
	out, err := media.CreateThumbnail(buf.Bytes(), 4, 4, 100)
	if err != nil {
		panic(err)
	}
	anim, err := webpDecodeAll(out)
	if err != nil {
		panic(err)
	}
	got := color.NRGBAModel.Convert(anim[1].At(0, 0)).(color.NRGBA)
	fmt.Printf("source background index=%d disposal0=%d; WebP frame1 pixel(0,0)=%+v (want opaque background green %+v)\n", decodedGIF.BackgroundIndex, decodedGIF.Disposal[0], got, color.NRGBA{G: 255, A: 255})
}

func probeI18N() {
	fmt.Println("== Accept-Language specificity ==")
	for _, h := range []string{"en;q=0,zh;q=0.1,*;q=1", "en;q=0,*;q=0.5"} {
		fmt.Printf("Negotiate(%q)=%q\n", h, i18n.Negotiate(h))
	}
}

func main() {
	_ = context.Background()
	_ = strconv.Itoa
	probeContainers()
	probeMethodErrors()
	probeBase64Newlines()
	probeGIFAllocation()
	probeStraightAlphaResize()
	probeGIFDisposalBackground()
	probeWriteTimeoutBig()
	probeI18N()
}
