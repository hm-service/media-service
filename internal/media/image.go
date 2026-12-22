package media

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"github.com/gen2brain/webp"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
)

// ErrUnprocessable marks input the service refuses by its very nature (bad image,
// over the limits, no video stream, no decodable frame). It is stable for the same
// bytes and is therefore safe to cache.
var ErrUnprocessable = errors.New("media: unprocessable")

// ErrUnavailable marks transient failures such as cancellation or I/O errors.
var ErrUnavailable = errors.New("media: unavailable")

// Limits mirror the .NET LocalMediaClientConfig defaults.
const (
	MaxImageFileSize   = 64 << 20
	MaxPixels          = 4096 * 4096
	MaxAnimationFrames = 10
	MaxThumbnailSize   = 2048
)

// ImageDimensions returns the pixel dimensions after EXIF orientation. It only
// reads the image header and metadata, so the pixel-count limit used by decoding
// operations does not apply.
func ImageDimensions(data []byte) (int, int, error) {
	if len(data) > MaxImageFileSize {
		return 0, 0, ErrUnprocessable
	}
	width, height, err := imageConfig(data)
	if err != nil || width <= 0 || height <= 0 {
		return 0, 0, ErrUnprocessable
	}
	if o := Orientation(data); o >= 5 {
		width, height = height, width
	}
	return width, height, nil
}

// DecodeOriented decodes an image and applies its EXIF orientation, returning
// uncompressed 8-bit NRGBA pixels.
func DecodeOriented(data []byte) (*image.NRGBA, error) {
	if Sniff(data) == "image/webp" {
		img, err := webp.Decode(bytes.NewReader(data), webp.Options{AutoRotate: true})
		if err != nil {
			return nil, ErrUnprocessable
		}
		return toNRGBA(img), nil
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrUnprocessable
	}
	out := toNRGBA(img)
	if o := Orientation(data); o >= 2 {
		out = applyOrientation(out, o)
	}
	return out, nil
}

// imageConfig returns the stored pixel dimensions without decoding the pixels.
func imageConfig(data []byte) (int, int, error) {
	if Sniff(data) == "image/webp" {
		cfg, err := webp.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return 0, 0, ErrUnprocessable
		}
		return cfg.Width, cfg.Height, nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, ErrUnprocessable
	}
	return cfg.Width, cfg.Height, nil
}

func toNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok && n.Rect.Min == (image.Point{}) {
		out := image.NewNRGBA(n.Rect)
		copy(out.Pix, n.Pix)
		return out
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	if ycc, ok := img.(*image.YCbCr); ok {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				r, g, bl := ycbcrToRGB(ycc, x+b.Min.X, y+b.Min.Y)
				i := out.PixOffset(x, y)
				out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = r, g, bl, 255
			}
		}
		return out
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, bl, a := rgba8(img.At(x+b.Min.X, y+b.Min.Y))
			i := out.PixOffset(x, y)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = r, g, bl, a
		}
	}
	return out
}

// ycbcrToRGB converts one YCbCr sample with the same float BT.601 formula
// ImageSharp uses during JPEG decoding (rounding halves away from zero).
func ycbcrToRGB(ycc *image.YCbCr, x, y int) (uint8, uint8, uint8) {
	yy := float32(ycc.Y[ycc.YOffset(x, y)])
	ci := ycc.COffset(x, y)
	cb := float32(int(ycc.Cb[ci]) - 128)
	cr := float32(int(ycc.Cr[ci]) - 128)

	const (
		rCrMult float32 = 1.402
		gCbMult float32 = float32(0.114 * 1.772 / 0.587)
		gCrMult float32 = float32(0.299 * 1.402 / 0.587)
		bCbMult float32 = 1.772
	)
	r := roundAway(yy + (rCrMult * cr))
	g := roundAway(yy - (gCbMult * cb) - (gCrMult * cr))
	bl := roundAway(yy + (bCbMult * cb))
	return clamp8(r), clamp8(g), clamp8(bl)
}

func roundAway(v float32) int {
	if v >= 0 {
		return int(v + 0.5)
	}
	return int(v - 0.5)
}

func clamp8(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

func rgba8(c color.Color) (uint8, uint8, uint8, uint8) {
	switch v := c.(type) {
	case color.NRGBA:
		return v.R, v.G, v.B, v.A
	case color.NRGBA64:
		return uint8(v.R >> 8), uint8(v.G >> 8), uint8(v.B >> 8), uint8(v.A >> 8)
	}
	r, g, b, a := c.RGBA()
	if a == 0 {
		return 0, 0, 0, 0
	}
	if a != 0xffff {
		r = r * 0xffff / a
		g = g * 0xffff / a
		b = b * 0xffff / a
	}
	return uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)
}

func applyOrientation(src *image.NRGBA, o int) *image.NRGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if o == 1 {
		return src
	}
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			var sx, sy int
			switch o {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			default:
				sx, sy = x, y
			}
			si := src.PixOffset(sx, sy)
			di := dst.PixOffset(x, y)
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}
