package media

import (
	"bytes"
	"image"
	"image/color"
	stddraw "image/draw"
	"image/gif"
	"io"
	"math"

	"github.com/gen2brain/webp"
	xdraw "golang.org/x/image/draw"
)

func cropRect(srcW, srcH, targetW, targetH int) image.Rectangle {
	targetAspect := float64(targetW) / float64(targetH)
	if float64(srcW)/float64(srcH) >= targetAspect {
		croppedWidth := int(math.RoundToEven(float64(srcH) * targetAspect))
		if croppedWidth < 1 {
			croppedWidth = 1
		}
		if croppedWidth > srcW {
			croppedWidth = srcW
		}
		return image.Rect((srcW-croppedWidth)/2, 0, (srcW-croppedWidth)/2+croppedWidth, srcH)
	}
	croppedHeight := int(math.RoundToEven(float64(srcW) / targetAspect))
	if croppedHeight < 1 {
		croppedHeight = 1
	}
	if croppedHeight > srcH {
		croppedHeight = srcH
	}
	top := 0
	if srcW >= srcH {
		top = (srcH - croppedHeight) / 2
	}
	return image.Rect(0, top, srcW, top+croppedHeight)
}

// CreateThumbnail generates a lossy WebP thumbnail of exactly targetW x targetH
// pixels from the bytes of a supported image. Errors are ErrUnprocessable or
// ErrUnavailable.
func CreateThumbnail(data []byte, targetW, targetH, quality int) ([]byte, error) {
	if len(data) > MaxImageFileSize {
		return nil, ErrUnprocessable
	}
	w, h, err := imageConfig(data)
	if err != nil {
		return nil, ErrUnprocessable
	}
	if w <= 0 || h <= 0 || int64(w)*int64(h) > MaxPixels {
		return nil, ErrUnprocessable
	}

	if Sniff(data) == "image/gif" {
		if out, ok, err := createAnimatedGIFThumbnail(data, w, h, targetW, targetH, quality); ok || err != nil {
			return out, err
		}
	}

	img, err := DecodeOriented(data)
	if err != nil {
		return nil, err
	}

	// Auto-orientation can swap width and height; crop must use the oriented dimensions.
	ow, oh := img.Bounds().Dx(), img.Bounds().Dy()
	crop := cropRect(ow, oh, targetW, targetH)
	src := img.SubImage(crop).(*image.NRGBA)
	dst := renderFrame(src, targetW, targetH)

	var buf bytes.Buffer
	if err := webp.Encode(&buf, dst, webp.Options{Quality: quality, Method: 4}); err != nil {
		return nil, ErrUnprocessable
	}
	if buf.Len() == 0 {
		return nil, ErrUnprocessable
	}
	return buf.Bytes(), nil
}

func renderFrame(src image.Image, targetW, targetH int) *image.NRGBA {
	// WebP stores straight-alpha RGB. Scaling into image.RGBA would leave the
	// premultiplied RGB in place and darken semi-transparent pixels on encode.
	dst := image.NewNRGBA(image.Rect(0, 0, targetW, targetH))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	return dst
}

// createAnimatedGIFThumbnail renders an animated GIF as an animated WebP,
// keeping at most MaxAnimationFrames frames. The bool reports whether the GIF
// actually had more than one frame.
func createAnimatedGIFThumbnail(data []byte, srcW, srcH, targetW, targetH, quality int) ([]byte, bool, error) {
	end, frameCount, err := gifFrameLimit(data, MaxAnimationFrames)
	if err != nil {
		return nil, false, ErrUnprocessable
	}
	if frameCount <= 1 {
		return nil, false, nil
	}

	// Decode only the selected prefix. gif.DecodeAll retains every frame it
	// reads, so handing it the full input would make frame memory unbounded.
	r := io.MultiReader(bytes.NewReader(data[:end]), bytes.NewReader([]byte{0x3B}))
	g, err := gif.DecodeAll(r)
	if err != nil {
		return nil, false, ErrUnprocessable
	}
	limit := len(g.Image)

	frames, delays := composeGIFFrames(g, srcW, srcH, limit)
	crop := cropRect(srcW, srcH, targetW, targetH)
	images := make([]image.Image, 0, limit)
	for _, frame := range frames {
		images = append(images, renderFrame(frame.SubImage(crop), targetW, targetH))
	}

	var buf bytes.Buffer
	anim := &webp.WEBP{Image: images, Delay: delays}
	if err := webp.EncodeAll(&buf, anim, webp.Options{Quality: quality, Method: 4}); err != nil {
		return nil, true, ErrUnprocessable
	}
	if buf.Len() == 0 {
		return nil, true, ErrUnprocessable
	}
	return buf.Bytes(), true, nil
}

// gifFrameLimit scans GIF blocks without decoding pixels. It returns the end
// offset of the last frame to decode and the number of frames found, capped at
// maxFrames. This lets the caller stop gif.DecodeAll before it retains the
// whole animation.
func gifFrameLimit(data []byte, maxFrames int) (end, frames int, err error) {
	if maxFrames <= 0 || len(data) < 13 {
		return 0, 0, ErrUnprocessable
	}
	if header := string(data[:6]); header != "GIF87a" && header != "GIF89a" {
		return 0, 0, ErrUnprocessable
	}
	pos := 13
	if data[10]&0x80 != 0 {
		pos += 3 * (1 << (1 + (data[10] & 0x07)))
		if pos > len(data) {
			return 0, 0, ErrUnprocessable
		}
	}

	for {
		if pos >= len(data) {
			return 0, 0, ErrUnprocessable
		}
		marker := data[pos]
		pos++
		switch marker {
		case 0x21: // extension: label followed by length-prefixed sub-blocks
			if pos >= len(data) {
				return 0, 0, ErrUnprocessable
			}
			pos++ // extension label
			if err := skipGIFSubBlocks(data, &pos); err != nil {
				return 0, 0, err
			}
		case 0x2C: // image descriptor and its LZW data sub-blocks
			if pos+9 > len(data) {
				return 0, 0, ErrUnprocessable
			}
			packed := data[pos+8]
			pos += 9
			if packed&0x80 != 0 {
				pos += 3 * (1 << (1 + (packed & 0x07)))
				if pos > len(data) {
					return 0, 0, ErrUnprocessable
				}
			}
			if pos >= len(data) {
				return 0, 0, ErrUnprocessable
			}
			pos++ // LZW minimum code size
			if err := skipGIFSubBlocks(data, &pos); err != nil {
				return 0, 0, err
			}
			frames++
			end = pos
			if frames == maxFrames {
				return end, frames, nil
			}
		case 0x3B: // trailer
			if frames == 0 {
				return 0, 0, ErrUnprocessable
			}
			return end, frames, nil
		default:
			return 0, 0, ErrUnprocessable
		}
	}
}

func skipGIFSubBlocks(data []byte, pos *int) error {
	for {
		if *pos >= len(data) {
			return ErrUnprocessable
		}
		n := int(data[*pos])
		*pos = *pos + 1
		if n == 0 {
			return nil
		}
		if *pos+n > len(data) {
			return ErrUnprocessable
		}
		*pos += n
	}
}

func composeGIFFrames(g *gif.GIF, srcW, srcH, limit int) ([]*image.NRGBA, []int) {
	canvas := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
	background := gifBackground(g)
	fillNRGBA(canvas, canvas.Rect, background)
	var restore *image.NRGBA
	frames := make([]*image.NRGBA, 0, limit)
	delays := make([]int, 0, limit)

	for i := 0; i < limit; i++ {
		if i > 0 {
			switch g.Disposal[i-1] {
			case gif.DisposalBackground:
				fillNRGBA(canvas, g.Image[i-1].Bounds(), background)
			case gif.DisposalPrevious:
				if restore != nil {
					copy(canvas.Pix, restore.Pix)
				}
			}
		}
		if g.Disposal[i] == gif.DisposalPrevious {
			restore = image.NewNRGBA(canvas.Rect)
			copy(restore.Pix, canvas.Pix)
		}

		frame := g.Image[i]
		stddraw.Draw(canvas, frame.Bounds().Intersect(canvas.Rect), frame, frame.Bounds().Min, stddraw.Over)

		snapshot := image.NewNRGBA(canvas.Rect)
		copy(snapshot.Pix, canvas.Pix)
		frames = append(frames, snapshot)
		delay := 0
		if i < len(g.Delay) {
			delay = g.Delay[i] * 10
		}
		delays = append(delays, delay)
	}
	return frames, delays
}

func gifBackground(g *gif.GIF) color.NRGBA {
	palette, ok := g.Config.ColorModel.(color.Palette)
	if !ok || int(g.BackgroundIndex) >= len(palette) {
		return color.NRGBA{}
	}
	return color.NRGBAModel.Convert(palette[g.BackgroundIndex]).(color.NRGBA)
}

func fillNRGBA(img *image.NRGBA, rect image.Rectangle, c color.NRGBA) {
	r := rect.Intersect(img.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := img.Pix[y*img.Stride+r.Min.X*4 : y*img.Stride+r.Max.X*4]
		for i := 0; i < len(row); i += 4 {
			row[i], row[i+1], row[i+2], row[i+3] = c.R, c.G, c.B, c.A
		}
	}
}
