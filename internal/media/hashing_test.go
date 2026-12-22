package media

import (
	"encoding/json"
	"errors"
	"math/bits"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// These tests follow the reference imagehash (Pillow) implementation. A few
// bits may differ because Pillow and imaging resample with slightly different
// floating-point paths. A wrong DCT, coefficient order, threshold, or bit order
// moves the result by far more than this bound.
const maxHashReferenceDistance = 4

func readHashSidecar(t *testing.T, path string) (uint64, bool) {
	t.Helper()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false
	}
	if err != nil {
		t.Fatalf("read hash reference %s: %v", path, err)
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 16, 64)
	if err != nil {
		t.Fatalf("parse hash reference %s: %v", path, err)
	}
	return v, true
}

func isImageFixture(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp":
		return true
	default:
		return false
	}
}

func hashTripleFromFile(t *testing.T, path string) (uint64, uint64, uint64) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read image fixture %s: %v", path, err)
	}
	img, err := DecodeOriented(data)
	if err != nil {
		t.Fatalf("decode image fixture %s: %v", path, err)
	}
	return averageHashFromImage(img), perceptualHashFromImage(img), differenceHashFromImage(img)
}

func hashPairFromFile(t *testing.T, path string) (uint64, uint64) {
	t.Helper()
	average, perceptual, _ := hashTripleFromFile(t, path)
	return average, perceptual
}

func TestHashesMatchPillowReferenceCorpus(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "data_test", "image")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("reference corpus unavailable: %v", err)
	}
	checked := 0
	for _, e := range entries {
		if e.IsDir() || !isImageFixture(e.Name()) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		wantAverage, hasAverage := readHashSidecar(t, path+".ahash")
		wantPerceptual, hasPerceptual := readHashSidecar(t, path+".phash")
		wantDifference, hasDifference := readHashSidecar(t, path+".dhash")
		if !hasAverage || !hasPerceptual || !hasDifference {
			continue
		}
		gotAverage, gotPerceptual, gotDifference := hashTripleFromFile(t, path)
		aDistance := bits.OnesCount64(gotAverage ^ wantAverage)
		pDistance := bits.OnesCount64(gotPerceptual ^ wantPerceptual)
		dDistance := bits.OnesCount64(gotDifference ^ wantDifference)
		if aDistance > maxHashReferenceDistance {
			t.Errorf("%s average hash differs from Pillow by %d bits: got %016x want %016x", e.Name(), aDistance, gotAverage, wantAverage)
		}
		if pDistance > maxHashReferenceDistance {
			t.Errorf("%s perceptual hash differs from Pillow by %d bits: got %016x want %016x", e.Name(), pDistance, gotPerceptual, wantPerceptual)
		}
		if dDistance > maxHashReferenceDistance {
			t.Errorf("%s difference hash differs from Pillow by %d bits: got %016x want %016x", e.Name(), dDistance, gotDifference, wantDifference)
		}
		if strings.HasPrefix(e.Name(), "07-") && (aDistance != 0 || pDistance != 0 || dDistance != 0) {
			t.Errorf("07 sample must match Pillow bit-for-bit: average %d bits, perceptual %d bits, difference %d bits", aDistance, pDistance, dDistance)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no reference hash pairs were checked")
	}
}

func TestHashesMatchPillowSimilarityBands(t *testing.T) {
	similarDir := filepath.Join("..", "..", "..", "data_test", "image", "similar")
	raw, err := os.ReadFile(filepath.Join(similarDir, "similar.json"))
	if err != nil {
		t.Skipf("similarity fixture unavailable: %v", err)
	}
	var manifest struct {
		Groups []struct {
			Name  string `json:"name"`
			Slots []struct {
				Slot        string `json:"slot"`
				File        string `json:"file"`
				MinDistance int    `json:"minDistance"`
				MaxDistance int    `json:"maxDistance"`
			} `json:"slots"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse similar.json: %v", err)
	}
	checked := 0
	for _, group := range manifest.Groups {
		dir := filepath.Join(similarDir, group.Name)
		baseAverage, basePerceptual := hashPairFromFile(t, filepath.Join(dir, "原图.png"))
		for _, slot := range group.Slots {
			a, p := hashPairFromFile(t, filepath.Join(dir, slot.File))
			ad := bits.OnesCount64(a ^ baseAverage)
			pd := bits.OnesCount64(p ^ basePerceptual)
			if ad < slot.MinDistance || ad > slot.MaxDistance {
				t.Errorf("%s/%s average hash distance %d outside band [%d,%d]", group.Name, slot.Slot, ad, slot.MinDistance, slot.MaxDistance)
			}
			if pd < slot.MinDistance || pd > slot.MaxDistance {
				t.Errorf("%s/%s perceptual hash distance %d outside band [%d,%d]", group.Name, slot.Slot, pd, slot.MinDistance, slot.MaxDistance)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("no similarity slots were checked")
	}
}

func TestHashesRejectUnusableImages(t *testing.T) {
	for _, fn := range []func([]byte) (uint64, error){AverageHash, PerceptualHash, DifferenceHash} {
		if _, err := fn([]byte("not an image")); !errors.Is(err, ErrUnprocessable) {
			t.Fatalf("non-image error = %v, want ErrUnprocessable", err)
		}
		if _, err := fn(nil); !errors.Is(err, ErrUnprocessable) {
			t.Fatalf("empty image error = %v, want ErrUnprocessable", err)
		}
	}

	oversizedPixels := filepath.Join("..", "..", "..", "data_test", "image", "04-jpg-8000x6000-exif685.jpg")
	data, err := os.ReadFile(oversizedPixels)
	if err != nil {
		t.Skipf("oversized fixture unavailable: %v", err)
	}
	if _, err := AverageHash(data); !errors.Is(err, ErrUnprocessable) {
		t.Fatalf("over-limit image error = %v, want ErrUnprocessable", err)
	}
}
