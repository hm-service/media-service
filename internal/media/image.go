package media

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"github.com/disintegration/imaging"
	"github.com/gen2brain/webp"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/riff"
	_ "golang.org/x/image/tiff"
	xwebp "golang.org/x/image/webp"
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
	var img image.Image
	var err error
	if Sniff(data) == "image/webp" {
		img, err = decodeWebP(data)
	} else {
		img, _, err = image.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil, ErrUnprocessable
	}
	out := toNRGBA(img)
	if o := Orientation(data); o >= 2 {
		out = applyOrientation(out, o)
	}
	return out, nil
}

// Static WebP defaults to limited-range YUVA in gen2brain/webp.
// Request RGB from libwebp for VP8, but preserve straight alpha for VP8L.
func decodeWebP(data []byte) (image.Image, error) {
	_, chunks, err := riff.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	for {
		id, _, _, err := chunks.Next()
		if err != nil {
			return nil, err
		}
		switch string(id[:]) {
		case "ANIM", "ANMF":
			return webp.Decode(bytes.NewReader(data))
		case "VP8L":
			return xwebp.Decode(bytes.NewReader(data))
		case "VP8 ":
			// DecodeAll uses the RGB path. Never request all animated frames.
			cfg, err := webp.DecodeConfig(bytes.NewReader(data))
			if err != nil || cfg.ColorModel != color.NYCbCrAModel {
				return nil, ErrUnprocessable
			}
			frames, err := webp.DecodeAll(bytes.NewReader(data))
			if err != nil || len(frames.Image) != 1 {
				return nil, ErrUnprocessable
			}
			return frames.Image[0], nil
		}
	}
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
	ycc, ok := img.(*image.YCbCr)
	if !ok {
		return imaging.Clone(img)
	}
	// Preserve the JPEG rounding used by existing hashes.
	b := ycc.Bounds()
	out := image.NewNRGBA(image.Rectangle{Max: b.Size()})
	for y := range b.Dy() {
		for x := range b.Dx() {
			r, g, bl := ycbcrToRGB(ycc, x+b.Min.X, y+b.Min.Y)
			i := out.PixOffset(x, y)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = r, g, bl, 255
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

// EXIF angles are clockwise; imaging rotates counter-clockwise.
func applyOrientation(src *image.NRGBA, o int) *image.NRGBA {
	switch o {
	case 2:
		return imaging.FlipH(src)
	case 3:
		return imaging.Rotate180(src)
	case 4:
		return imaging.FlipV(src)
	case 5:
		return imaging.Transpose(src)
	case 6:
		return imaging.Rotate270(src)
	case 7:
		return imaging.Transverse(src)
	case 8:
		return imaging.Rotate90(src)
	default:
		return src
	}
}
