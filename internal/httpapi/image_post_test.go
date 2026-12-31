package httpapi

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"hiromuraki.dev/media-service/internal/media"
)

func postImage(s *Server, path string, data []byte) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("POST", path, bytes.NewReader(data)))
	return w
}

func TestImagePost(t *testing.T) {
	s := newTestServer(t, []string{"https://trusted.example"}, "", "")
	data := makePNG(t, 37, 25)
	for _, tc := range []struct {
		path, field string
		hash        func([]byte) (uint64, error)
	}{
		{"average-hash", "averageHash", media.AverageHash},
		{"difference-hash", "differenceHash", media.DifferenceHash},
		{"perceptual-hash", "perceptualHash", media.PerceptualHash},
	} {
		want, err := tc.hash(data)
		if err != nil {
			t.Fatal(err)
		}
		w := postImage(s, "/image/"+tc.path, data)
		var got map[string]string
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got) != 1 || got[tc.field] != fmt.Sprintf("%016x", want) {
			t.Errorf("%s: %d %s", tc.path, w.Code, w.Body.String())
		}
	}
	for path, want := range map[string]string{"exif": "{\"exif\":{}}", "dimensions": "{\"height\":25,\"width\":37}"} {
		w := postImage(s, "/image/"+path, data)
		if w.Code != 200 || string(bytes.TrimSpace(w.Body.Bytes())) != want {
			t.Errorf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	for _, input := range [][]byte{data, makeAnimatedGIF(t, 10, 10, 3)} {
		for _, query := range []string{"", "&quality=37"} {
			quality := 80
			if query != "" {
				quality = 37
			}
			want, err := media.CreateThumbnail(input, 9, 7, quality)
			if err != nil {
				t.Fatal(err)
			}
			w := postImage(s, "/image/thumbnail?width=9&height=7"+query, input)
			if w.Code != 200 || w.Header().Get("Content-Type") != "image/webp" || !bytes.Equal(w.Body.Bytes(), want) {
				t.Errorf("unexpected thumbnail, status %d", w.Code)
			}
		}
	}
}

func TestImagePostLimits(t *testing.T) {
	s := newTestServer(t, []string{"https://trusted.example"}, "", "")
	data := makePNG(t, 13, 17)
	s.cfg.MaxSourceBytes = int64(len(data))
	for _, path := range []string{"dimensions", "exif", "average-hash", "difference-hash", "perceptual-hash", "thumbnail?width=8&height=8"} {
		path = "/image/" + path
		for _, length := range []int64{-1, int64(len(data))} {
			r := httptest.NewRequest("POST", path, bytes.NewReader(data))
			r.ContentLength = length
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code != 200 {
				t.Fatalf("%s at limit: %d %s", path, w.Code, w.Body.String())
			}
		}
		for _, length := range []int64{-1, int64(len(data) + 10)} {
			reader := bytes.NewReader(make([]byte, len(data)+10))
			r := httptest.NewRequest("POST", path, reader)
			r.ContentLength = length
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			assertProblem(t, w, 413)
			if length == -1 && reader.Len() != 9 || length > 0 && reader.Len() != len(data)+10 {
				t.Fatalf("overread %s: %d left", path, reader.Len())
			}
		}
		assertProblem(t, postImage(s, path, nil), 422)
		assertProblem(t, postImage(s, path, []byte("invalid")), 422)
	}
	for _, path := range []string{"dimensions?src=", "exif?src=%zz", "thumbnail?width=1&height=1&src=a", "thumbnail?width=1", "thumbnail?width=1&height=1&quality=101"} {
		assertProblem(t, postImage(s, "/image/"+path, data), 400)
	}
	assertProblem(t, postImage(s, "/video/thumbnail", data), 405)
	s.cfg.MaxSourceBytes = 256 << 20
	r := httptest.NewRequest(http.MethodPost, "/image/dimensions", bytes.NewReader(data))
	r.ContentLength = media.MaxImageFileSize + 1
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	assertProblem(t, w, 413)
}

func TestImagePostConcurrent(t *testing.T) {
	s := newTestServer(t, []string{"https://trusted.example"}, "", "")
	data := makePNG(t, 37, 25)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			w := postImage(s, "/image/dimensions", data)
			if w.Code != 200 {
				t.Errorf("concurrent POST: %d", w.Code)
			}
		})
	}
	wg.Wait()
}

// Requires loopback TCP for the GET source.
func TestImageGETPOSTParity(t *testing.T) {
	data := makePNG(t, 37, 25)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(data)
	}))
	defer source.Close()
	s := newTestServer(t, []string{source.URL}, "", "")
	src := base64.RawURLEncoding.EncodeToString([]byte(source.URL + "/pic.png"))
	for _, name := range []string{"thumbnail", "average-hash", "difference-hash", "perceptual-hash", "dimensions", "exif"} {
		t.Run(name, func(t *testing.T) {
			path := "/image/" + name
			query := "?"
			if name == "thumbnail" {
				path += "?width=13&height=9&quality=67"
				query = "&"
			}
			get := httptest.NewRecorder()
			s.ServeHTTP(get, httptest.NewRequest("GET", path+query+"src="+src, nil))
			post := postImage(s, path, data)
			if get.Code != 200 || post.Code != 200 || get.Header().Get("Content-Type") != post.Header().Get("Content-Type") {
				t.Fatalf("GET %d, POST %d, expected matching successful responses", get.Code, post.Code)
			}
			if name == "thumbnail" {
				if !bytes.Equal(get.Body.Bytes(), post.Body.Bytes()) {
					t.Fatal("different WebP bytes")
				}
				return
			}
			var a, b map[string]any
			if json.Unmarshal(get.Body.Bytes(), &a) != nil || json.Unmarshal(post.Body.Bytes(), &b) != nil || a["src"] != source.URL+"/pic.png" {
				t.Fatal("invalid response")
			}
			delete(a, "src")
			if !reflect.DeepEqual(a, b) {
				t.Fatal("different JSON results")
			}
		})
	}
}

// Leave the body incomplete: waiting for another byte must not outlive the
// configured timeout. A context check after io.ReadAll would hang here.
func TestBinaryPostReadTimeout(t *testing.T) {
	s := newTestServer(t, []string{"https://trusted.example"}, "", "")
	s.cfg.RequestTimeout = 100 * time.Millisecond
	server := httptest.NewServer(s)
	defer server.Close()
	for _, path := range []string{"/file/type", "/image/dimensions"} {
		t.Run(path, func(t *testing.T) {
			c, err := net.DialTimeout("tcp", server.Listener.Addr().String(), 3*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: localhost\r\nContent-Length: 2\r\n\r\nx", path); err != nil {
				t.Fatal(err)
			}
			res, err := http.ReadResponse(bufio.NewReader(c), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != http.StatusGatewayTimeout {
				t.Fatalf("got %d, want 504", res.StatusCode)
			}
		})
	}
}
