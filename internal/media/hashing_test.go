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

func readHashSidecar(t *testing.T, path string) uint64 {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read hash reference %s: %v", path, err)
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 16, 64)
	if err != nil {
		t.Fatalf("parse hash reference %s: %v", path, err)
	}
	return v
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
	dir := filepath.Join("..", "..", "..", "data_media_samples", "图像")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("reference corpus unavailable: %v", err)
	}
	checked := 0
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), "invalid-") || strings.HasPrefix(e.Name(), "unusual-") {
			continue
		}
		group := filepath.Join(dir, e.Name())
		files, err := filepath.Glob(filepath.Join(group, "_.*"))
		if err != nil || len(files) != 1 {
			t.Fatalf("expected one source in %s: %v", group, files)
		}
		info, err := os.Stat(files[0])
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > MaxImageFileSize {
			continue
		}
		data, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		w, h, err := imageConfig(data)
		if err != nil {
			t.Fatalf("%s: %v", group, err)
		}
		if int64(w)*int64(h) > MaxPixels {
			continue
		}
		img, err := decodeHashImage(data)
		if err != nil {
			t.Fatalf("%s: %v", group, err)
		}
		wantAverage := readHashSidecar(t, filepath.Join(group, "ahash.txt"))
		wantPerceptual := readHashSidecar(t, filepath.Join(group, "phash.txt"))
		wantDifference := readHashSidecar(t, filepath.Join(group, "dhash.txt"))
		gotAverage, gotPerceptual, gotDifference := averageHashFromImage(img), perceptualHashFromImage(img), differenceHashFromImage(img)
		// Keep all non-JPEG references exact. JPEG decoder rounding can
		// change one threshold bit. The small HTTP reference stays exact.
		limit := 0
		if filepath.Ext(files[0]) == ".jpg" && !strings.HasPrefix(e.Name(), "07-") {
			limit = 1
		}
		for _, pair := range []struct {
			name      string
			got, want uint64
		}{
			{"ahash", gotAverage, wantAverage},
			{"phash", gotPerceptual, wantPerceptual},
			{"dhash", gotDifference, wantDifference},
		} {
			if n := bits.OnesCount64(pair.got ^ pair.want); n > limit {
				t.Errorf("%s %s differs by %d bits: got %016x want %016x", e.Name(), pair.name, n, pair.got, pair.want)
			}
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no reference hash pairs were checked")
	}
}

func TestHashesMatchPillowSimilarityBands(t *testing.T) {
	similarDir := filepath.Join("..", "..", "..", "data_media_samples", "感知哈希计算", "image", "similar")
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

	oversizedPixels := filepath.Join("..", "..", "..", "data_media_samples", "图像", "04-jpg-8000x6000-exif685", "_.jpg")
	data, err := os.ReadFile(oversizedPixels)
	if err != nil {
		t.Skipf("oversized fixture unavailable: %v", err)
	}
	if _, err := AverageHash(data); !errors.Is(err, ErrUnprocessable) {
		t.Fatalf("over-limit image error = %v, want ErrUnprocessable", err)
	}
}

func BenchmarkPerceptualBlock(b *testing.B) {
	grid := make([]byte, perceptualGridSize*perceptualGridSize)
	for i := range grid {
		grid[i] = byte(i)
	}
	b.ReportAllocs()
	for b.Loop() {
		perceptualBlock(grid)
	}
}
