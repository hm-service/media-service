package media

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/gen2brain/webp"
)

func TestAnimatedGIFThumbnailKeepsAnimation(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "data_media_samples", "图像", "19-gif-500x500-4f", "_.gif"))
	if err != nil {
		t.Skipf("fixture unavailable: %v", err)
	}
	out, err := CreateThumbnail(data, 100, 100, 45)
	if err != nil {
		t.Fatalf("CreateThumbnail: %v", err)
	}
	if !bytes.HasPrefix(out, []byte("RIFF")) || !bytes.Contains(out[:32], []byte("WEBP")) {
		t.Fatal("output is not a WebP")
	}
	if !bytes.Contains(out, []byte("ANIM")) {
		t.Fatal("animated GIF produced a still thumbnail")
	}
	if w, h := webpCanvasSize(t, out); w != 100 || h != 100 {
		t.Fatalf("canvas size = %dx%d, want 100x100", w, h)
	}
}

func TestCreateThumbnailPreservesStraightAlphaRGB(t *testing.T) {
	const size = 32
	src := image.NewNRGBA(image.Rect(0, 0, size, size))
	want := color.NRGBA{R: 200, G: 120, B: 40, A: 128}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			src.SetNRGBA(x, y, want)
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, src); err != nil {
		t.Fatalf("encode PNG: %v", err)
	}
	out, err := CreateThumbnail(encoded.Bytes(), size, size, 100)
	if err != nil {
		t.Fatalf("CreateThumbnail: %v", err)
	}
	decoded, err := webp.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode WebP: %v", err)
	}
	got := color.NRGBAModel.Convert(decoded.At(size/2, size/2)).(color.NRGBA)
	if absDiff(int(got.R), int(want.R)) > 12 || absDiff(int(got.G), int(want.G)) > 12 ||
		absDiff(int(got.B), int(want.B)) > 12 || absDiff(int(got.A), int(want.A)) > 8 {
		t.Fatalf("decoded RGBA = %v, want straight-alpha %v", got, want)
	}
}

func absDiff(a, b int) int {
	if a < b {
		return b - a
	}
	return a - b
}

func webpCanvasSize(t *testing.T, data []byte) (int, int) {
	t.Helper()
	if len(data) < 30 || string(data[12:16]) != "VP8X" {
		t.Fatal("expected a VP8X header for an animated WebP")
	}
	w := 1 + int(data[24]) | int(data[25])<<8 | int(data[26])<<16
	h := 1 + int(data[27]) | int(data[28])<<8 | int(data[29])<<16
	return w, h
}

func TestAnimatedGIFDecodeStopsAtFrameLimit(t *testing.T) {
	payload := makeManyFrameGIF(t, 40, 8, 8)
	end, frames, err := gifFrameLimit(payload, MaxAnimationFrames)
	if err != nil {
		t.Fatalf("gifFrameLimit: %v", err)
	}
	if frames != MaxAnimationFrames {
		t.Fatalf("frames = %d, want %d", frames, MaxAnimationFrames)
	}
	if end >= len(payload) {
		t.Fatalf("prefix end = %d, full length = %d; scanner read past the frame limit", end, len(payload))
	}

	out, err := CreateThumbnail(payload, 8, 8, 50)
	if err != nil {
		t.Fatalf("CreateThumbnail: %v", err)
	}
	anim, err := webp.DecodeAll(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode WebP: %v", err)
	}
	if len(anim.Image) != MaxAnimationFrames {
		t.Fatalf("animation frames = %d, want %d", len(anim.Image), MaxAnimationFrames)
	}
}

func makeManyFrameGIF(t testing.TB, count, width, height int) []byte {
	t.Helper()
	palette := color.Palette{color.Black, color.White}
	g := &gif.GIF{Config: image.Config{ColorModel: palette, Width: width, Height: height}}
	for i := 0; i < count; i++ {
		frame := image.NewPaletted(image.Rect(0, 0, width, height), palette)
		for j := range frame.Pix {
			frame.Pix[j] = uint8((i + j) % len(palette))
		}
		g.Image = append(g.Image, frame)
		g.Delay = append(g.Delay, 1)
		g.Disposal = append(g.Disposal, gif.DisposalNone)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("encode GIF: %v", err)
	}
	return buf.Bytes()
}

func TestGIFBackgroundDisposalUsesPaletteColor(t *testing.T) {
	palette := color.Palette{color.RGBA{R: 255, A: 255}, color.RGBA{G: 255, A: 255}}
	g := &gif.GIF{
		Image: []*image.Paletted{
			image.NewPaletted(image.Rect(0, 0, 2, 2), palette),
			image.NewPaletted(image.Rect(2, 2, 4, 4), palette),
		},
		Delay:           []int{10, 10},
		Disposal:        []byte{gif.DisposalBackground, gif.DisposalNone},
		Config:          image.Config{ColorModel: palette, Width: 4, Height: 4},
		BackgroundIndex: 1,
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("encode GIF: %v", err)
	}
	out, err := CreateThumbnail(buf.Bytes(), 4, 4, 100)
	if err != nil {
		t.Fatalf("CreateThumbnail: %v", err)
	}
	anim, err := webp.DecodeAll(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode WebP: %v", err)
	}
	if len(anim.Image) != 2 {
		t.Fatalf("frames = %d, want 2", len(anim.Image))
	}
	// Frame 0 only covers the top-left 2x2; the uncovered logical screen starts
	// with the GIF background color. Frame 1 then disposes frame 0 to that color.
	assertColorNear(t, anim.Image[0].At(3, 3), color.NRGBA{G: 255, A: 255})
	assertColorNear(t, anim.Image[1].At(0, 0), color.NRGBA{G: 255, A: 255})
}

func assertColorNear(t *testing.T, got color.Color, want color.NRGBA) {
	t.Helper()
	c := color.NRGBAModel.Convert(got).(color.NRGBA)
	if absDiff(int(c.R), int(want.R)) > 6 || absDiff(int(c.G), int(want.G)) > 6 ||
		absDiff(int(c.B), int(want.B)) > 6 || absDiff(int(c.A), int(want.A)) > 6 {
		t.Fatalf("color = %+v, want near %+v", c, want)
	}
}

func TestWebPStillColorRange(t *testing.T) {
	for _, lossless := range []bool{false, true} {
		src := image.NewNRGBA(image.Rect(0, 0, 16, 16))
		for y := range 16 {
			for x := range 16 {
				c := color.NRGBA{A: 255}
				if x >= 8 {
					c = color.NRGBA{255, 255, 255, 255}
				}
				if lossless {
					c = color.NRGBA{31, 157, 218, uint8(x * 16)}
				}
				src.SetNRGBA(x, y, c)
			}
		}
		var data bytes.Buffer
		if err := webp.Encode(&data, src, webp.Options{Quality: 100, Lossless: lossless, Exact: true}); err != nil {
			t.Fatal(err)
		}
		got, err := DecodeOriented(data.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if lossless && !bytes.Equal(src.Pix, got.Pix) {
			t.Fatal("lossless WebP changed straight-alpha colors")
		}
		if !lossless && (got.NRGBAAt(0, 0).R > 3 || got.NRGBAAt(15, 15).R < 252) {
			t.Fatalf("limited range: %v .. %v", got.NRGBAAt(0, 0), got.NRGBAAt(15, 15))
		}
	}
}

func TestWebPAnimationUsesFirstFrame(t *testing.T) {
	a, b := image.NewNRGBA(image.Rect(0, 0, 8, 8)), image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := 0; i < len(a.Pix); i += 4 {
		a.Pix[i], a.Pix[i+3] = 255, 255
		b.Pix[i+2], b.Pix[i+3] = 255, 255
	}
	var data bytes.Buffer
	if err := webp.EncodeAll(&data, &webp.WEBP{Image: []image.Image{a, b}, Delay: []int{100, 200}}, webp.Options{Lossless: true}); err != nil {
		t.Fatal(err)
	}
	got, err := DecodeOriented(data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Pix, a.Pix) {
		t.Fatalf("unexpected first pixel %v", got.NRGBAAt(0, 0))
	}
}

func BenchmarkGIFThumbnail(b *testing.B) {
	data := makeManyFrameGIF(b, 10, 640, 360)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := CreateThumbnail(data, 160, 90, 80); err != nil {
			b.Fatal(err)
		}
	}
}
