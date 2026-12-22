package media

import (
	"image"
	"math"
	"sort"

	"github.com/disintegration/imaging"
)

// Hash fingerprints follow the standard imagehash/Pillow definitions. All are
// 64-bit, row-major, with the first bit in the most significant position. They
// are calculated from the BT.601 luma of the auto-oriented first frame; alpha
// is deliberately ignored.
const (
	hashSize           = 8
	perceptualGridSize = 32
)

// grayscaleHashInput converts the oriented image to the same 8-bit BT.601
// luma values used by Pillow's L conversion. Alpha is intentionally ignored:
// transparent pixels contribute their stored RGB values unchanged.
func grayscaleHashInput(img *image.NRGBA) []uint8 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	gray := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		pix := img.Pix[img.PixOffset(b.Min.X, b.Min.Y+y):]
		for x := 0; x < w; x++ {
			i := x * 4
			r := uint32(pix[i])
			g := uint32(pix[i+1])
			bl := uint32(pix[i+2])
			gray[y*w+x] = uint8((r*19595 + g*38470 + bl*7471 + 32768) >> 16)
		}
	}
	return gray
}

// Pillow's 8-bit Lanczos path rounds normalized weights to signed fixed
// point and rounds pixels between passes. Near the hash threshold a single
// gray level can change a bit. Reuse one output coordinate's weights at a
// time so very wide sources do not require a full table of filter taps.
func resizeGrayAxis(src []byte, width, height, size int, vertical bool) []byte {
	length, lines := width, height
	if vertical {
		length, lines = height, width
	}
	if length == size {
		return src
	}
	const unit = 1 << 22
	ratio := float64(length) / float64(size)
	scale := max(1.0, ratio)
	radius := 3 * scale
	dst := make([]byte, size*lines)
	weights := make([]float64, min(length, int(math.Ceil(2*radius))+1))
	for i := range size {
		center := (float64(i) + 0.5) * ratio
		start := max(0, int(center-radius+0.5))
		end := min(length, int(center+radius+0.5))
		taps := weights[:end-start]
		total := 0.0
		for k := range taps {
			taps[k] = imaging.Lanczos.Kernel((float64(start+k) + 0.5 - center) / scale)
			total += taps[k]
		}
		for k := range taps {
			taps[k] = math.Round(taps[k] / total * unit)
		}
		for line := range lines {
			sum := unit / 2
			if vertical {
				for k, weight := range taps {
					sum += int(src[(start+k)*width+line]) * int(weight)
				}
				dst[i*width+line] = clamp8(sum >> 22)
			} else {
				row := src[line*width+start : line*width+end]
				for k, weight := range taps {
					sum += int(row[k]) * int(weight)
				}
				dst[line*size+i] = clamp8(sum >> 22)
			}
		}
	}
	return dst
}

func resizedHashPixels(img *image.NRGBA, dstW, dstH int) []uint8 {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	pixels := resizeGrayAxis(grayscaleHashInput(img), w, h, dstW, false)
	return resizeGrayAxis(pixels, dstW, h, dstH, true)
}

func averageHashFromImage(img *image.NRGBA) uint64 {
	pixels := resizedHashPixels(img, hashSize, hashSize)
	var sum float64
	for _, v := range pixels {
		sum += float64(v)
	}
	mean := sum / float64(len(pixels))
	var hash uint64
	for i, v := range pixels {
		if float64(v) > mean {
			hash |= 1 << uint(63-i)
		}
	}
	return hash
}

func perceptualHashFromImage(img *image.NRGBA) uint64 {
	grid := resizedHashPixels(img, perceptualGridSize, perceptualGridSize)
	block := perceptualBlock(grid)
	sorted := block
	sort.Float64s(sorted[:])
	median := (sorted[31] + sorted[32]) / 2
	var hash uint64
	for i, v := range block {
		if v > median {
			hash |= 1 << uint(63-i)
		}
	}
	return hash
}

// Only the low-frequency 8x8 block contributes to the hash.
var dctBasis = func() (basis [hashSize][perceptualGridSize]float64) {
	for i := range basis {
		for j := range basis[i] {
			basis[i][j] = math.Cos(float64(i) * float64(2*j+1) * math.Pi / float64(2*perceptualGridSize))
		}
	}
	return basis
}()

func perceptualBlock(grid []uint8) [hashSize * hashSize]float64 {
	var rows [hashSize][perceptualGridSize]float64
	for i := range rows {
		for j := 0; j < perceptualGridSize; j++ {
			var sum float64
			for k := 0; k < perceptualGridSize; k++ {
				sum += dctBasis[i][k] * float64(grid[k*perceptualGridSize+j])
			}
			rows[i][j] = sum
		}
	}
	var block [hashSize * hashSize]float64
	for i := 0; i < hashSize; i++ {
		for j := 0; j < hashSize; j++ {
			var sum float64
			for k := 0; k < perceptualGridSize; k++ {
				sum += rows[i][k] * dctBasis[j][k]
			}
			// A constant row or column has zero AC energy. Roundoff from
			// the two cosine sums must not decide bits when the median is zero.
			if math.Abs(sum) < 1e-9 {
				sum = 0
			}
			block[i*hashSize+j] = sum
		}
	}
	return block
}

func decodeHashImage(data []byte) (*image.NRGBA, error) {
	if len(data) > MaxImageFileSize {
		return nil, ErrUnprocessable
	}
	w, h, err := imageConfig(data)
	if err != nil || w <= 0 || h <= 0 || int64(w)*int64(h) > MaxPixels {
		return nil, ErrUnprocessable
	}
	img, err := DecodeOriented(data)
	if err != nil {
		return nil, err
	}
	return img, nil
}

// AverageHash calculates the standard average (aHash) fingerprint. The source
// limits are checked before the full image is decoded.
func AverageHash(data []byte) (uint64, error) {
	img, err := decodeHashImage(data)
	if err != nil {
		return 0, err
	}
	return averageHashFromImage(img), nil
}

// PerceptualHash calculates the standard perceptual (pHash) fingerprint.
func PerceptualHash(data []byte) (uint64, error) {
	img, err := decodeHashImage(data)
	if err != nil {
		return 0, err
	}
	return perceptualHashFromImage(img), nil
}

// differenceHashFromImage follows imagehash's difference_hash: compare each
// pixel with its right-hand neighbour after resizing the luma image to 9 x 8.
// The 8 comparisons in each row produce bits from most to least significant.
func differenceHashFromImage(img *image.NRGBA) uint64 {
	const width = hashSize + 1
	pixels := resizedHashPixels(img, width, hashSize)
	var hash uint64
	for y := 0; y < hashSize; y++ {
		for x := 0; x < hashSize; x++ {
			if pixels[y*width+x+1] > pixels[y*width+x] {
				hash |= 1 << uint(63-(y*hashSize+x))
			}
		}
	}
	return hash
}

// DifferenceHash calculates the standard difference (dHash) fingerprint.
func DifferenceHash(data []byte) (uint64, error) {
	img, err := decodeHashImage(data)
	if err != nil {
		return 0, err
	}
	return differenceHashFromImage(img), nil
}
