package media

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/dsoprea/go-exif/v3"
	exifcommon "github.com/dsoprea/go-exif/v3/common"
)

func TestPerceptualHashFlatInput(t *testing.T) {
	for _, value := range []uint8{0, 128, 255} {
		img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		img.SetNRGBA(0, 0, color.NRGBA{value, value, value, 255})
		var want uint64
		if value != 0 {
			want = 1 << 63
		}
		if got := perceptualHashFromImage(img); got != want {
			t.Errorf("gray %d: got %016x want %016x", value, got, want)
		}
	}
}

func TestRenderFrameCopiesTransparentCrop(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 4, 3))
	src.SetNRGBA(2, 2, color.NRGBA{12, 34, 56, 0})
	got := renderFrame(src.SubImage(image.Rect(1, 1, 3, 3)), 2, 2)
	if got.NRGBAAt(1, 1) != src.NRGBAAt(2, 2) {
		t.Fatal("identity resize changed transparent RGB")
	}
}

func TestBoundaryVideo(t *testing.T) {
	root := filepath.Join("..", "..", "..", "data_media_samples", "视频")
	if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
		t.Skip("external video samples unavailable")
	}
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	tools := NewToolchain("ffmpeg", "ffprobe")
	for _, tc := range []struct {
		group, file       string
		ms, width, height int
	}{
		{"edge-sar", "_.mp4", 0, 427, 180},
		{"edge-rotate-90", "_.mp4", 0, 180, 427},
		{"edge-cover-first", "_.mp4", 1000, 320, 180},
		{"07-avi-320x240-mjpeg", "_.avi", 1999, 320, 240},
		{"edge-single", "_.mp4", 20, 160, 90},
	} {
		t.Run(tc.group, func(t *testing.T) {
			frame, err := tools.VideoFrame(ctx, filepath.Join(root, tc.group, tc.file), time.Duration(tc.ms)*time.Millisecond)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(frame))
			if err != nil || cfg.Width != tc.width || cfg.Height != tc.height {
				t.Fatalf("got %dx%d, %v; want %dx%d", cfg.Width, cfg.Height, err, tc.width, tc.height)
			}
		})
	}
	_, err := tools.VideoFrame(ctx, filepath.Join(root, "edge-audio-tail", "_.mp4"), 2500*time.Millisecond)
	if !errors.Is(err, ErrUnprocessable) {
		t.Errorf("audio-only tail: %v", err)
	}
	dir := filepath.Join(root, "edge-attachment-bmp")
	want, err := os.ReadFile(filepath.Join(dir, "poster.bmp"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := tools.VideoPoster(ctx, filepath.Join(dir, "_.mkv"))
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("poster: %d bytes, %v; want original attachment", len(got), err)
	}
}

func TestOrientationPixelOrder(t *testing.T) {
	// The crop has a non-contiguous stride and hidden RGB.
	parent := image.NewNRGBA(image.Rect(0, 0, 5, 3))
	for i, v := range []byte("ABCDEF") {
		parent.SetNRGBA(i%3, i/3, color.NRGBA{R: v})
	}
	src := toNRGBA(parent.SubImage(image.Rect(0, 0, 3, 2)))
	for o, want := range []string{"ABCDEF", "ABCDEF", "CBAFED", "FEDCBA", "DEFABC", "ADBECF", "DAEBFC", "FCEBDA", "CFBEAD", "ABCDEF"} {
		got := applyOrientation(src, o)
		size := image.Pt(3, 2)
		if o >= 5 && o <= 8 {
			size = image.Pt(2, 3)
		}
		if got.Bounds().Size() != size {
			t.Fatalf("orientation %d: %v", o, got.Bounds())
		}
		for i, v := range []byte(want) {
			if pixel := got.NRGBAAt(i%size.X, i/size.X); pixel != (color.NRGBA{R: v}) {
				t.Fatalf("orientation %d pixel %d: %v, want %c", o, i, pixel, v)
			}
		}
	}
}

func TestGIFPreviousAndDelays(t *testing.T) {
	pal := color.Palette{color.Black, color.White}
	g := &gif.GIF{Config: image.Config{ColorModel: pal, Width: 3, Height: 1}, Disposal: []byte{gif.DisposalPrevious, gif.DisposalPrevious, gif.DisposalNone}, Delay: []int{2, 7, 12}}
	for x := range 3 {
		f := image.NewPaletted(image.Rect(x, 0, x+1, 1), pal)
		f.SetColorIndex(x, 0, 1)
		g.Image = append(g.Image, f)
	}
	anim := composeGIFFrames(g, 3, 1)
	if !reflect.DeepEqual(anim.Delay, []int{20, 70, 120}) || len(anim.Image) != 3 {
		t.Fatalf("delays %v frames %d", anim.Delay, len(anim.Image))
	}
	for i, frame := range anim.Image {
		for x := range 3 {
			r, _, _, _ := frame.At(x, 0).RGBA()
			if (r == 65535) != (i == x) {
				t.Errorf("frame %d pixel %d: %d", i, x, r)
			}
		}
	}
}

func TestEXIFRationalValues(t *testing.T) {
	for _, tc := range []struct{ value, want any }{
		{[]exifcommon.Rational{{Numerator: 1, Denominator: 4}}, 0.25},
		{[]exifcommon.SignedRational{{Numerator: -1, Denominator: 2}, {Numerator: 1, Denominator: -4}}, []float64{-0.5, -0.25}},
		{[]exifcommon.Rational{{Numerator: 1, Denominator: 1}, {}}, "fallback"},
		{[]exifcommon.SignedRational{{Numerator: -1}}, "fallback"},
	} {
		got := exifValue(exif.ExifTag{Value: tc.value, Formatted: "fallback"})
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("got %#v want %#v", got, tc.want)
		}
	}
}
