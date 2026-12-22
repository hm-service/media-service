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

// resizedHashPixels converts the image to the shared luma definition, then lets
// imaging apply its Lanczos3 resampler. The grayscale conversion stays local so
// the BT.601 rounding is identical across all hashes and Pillow's L mode.
func resizedHashPixels(img *image.NRGBA, dstW, dstH int) []uint8 {
	src := image.NewGray(img.Bounds())
	copy(src.Pix, grayscaleHashInput(img))
	resized := imaging.Resize(src, dstW, dstH, imaging.Lanczos)
	pixels := make([]uint8, dstW*dstH)
	for y := 0; y < dstH; y++ {
		for x := 0; x < dstW; x++ {
			pixels[y*dstW+x] = resized.NRGBAAt(x, y).R
		}
	}
	return pixels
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
	sorted := append([]float64(nil), block...)
	sort.Float64s(sorted)
	median := (sorted[31] + sorted[32]) / 2
	var hash uint64
	for i, v := range block {
		if v > median {
			hash |= 1 << uint(63-i)
		}
	}
	return hash
}

func perceptualBlock(grid []uint8) []float64 {
	basis := make([][]float64, perceptualGridSize)
	for i := range basis {
		basis[i] = make([]float64, perceptualGridSize)
		for j := range basis[i] {
			basis[i][j] = math.Cos(float64(i) * float64(2*j+1) * math.Pi / float64(2*perceptualGridSize))
		}
	}
	rows := make([][]float64, perceptualGridSize)
	for i := 0; i < perceptualGridSize; i++ {
		rows[i] = make([]float64, perceptualGridSize)
		for j := 0; j < perceptualGridSize; j++ {
			var sum float64
			for k := 0; k < perceptualGridSize; k++ {
				sum += basis[i][k] * float64(grid[k*perceptualGridSize+j])
			}
			rows[i][j] = sum
		}
	}
	block := make([]float64, hashSize*hashSize)
	for i := 0; i < hashSize; i++ {
		for j := 0; j < hashSize; j++ {
			var sum float64
			for k := 0; k < perceptualGridSize; k++ {
				sum += rows[i][k] * basis[j][k]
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
