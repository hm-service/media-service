package media

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readMediaFixture(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join("..", "..", "..", "data_media_samples", "图像", strings.TrimSuffix(name, filepath.Ext(name)), "_"+filepath.Ext(name))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("fixture unavailable: %v", err)
	}
	return data
}

func TestImageDimensionsAppliesOrientation(t *testing.T) {
	cases := []struct {
		name          string
		width, height int
	}{
		{"07-jpg-500x500-small.jpg", 500, 500},
		{"16-rot-jpg-1920x1080-orient6.jpg", 1080, 1920},
		{"17-rot-jpg-1920x1080-orient8.jpg", 1080, 1920},
		{"18-rot-jpg-1920x1080-orient3.jpg", 1920, 1080},
		{"12-png-1600x1000-exif302.png", 1600, 1000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			width, height, err := ImageDimensions(readMediaFixture(t, tc.name))
			if err != nil {
				t.Fatalf("ImageDimensions: %v", err)
			}
			if width != tc.width || height != tc.height {
				t.Fatalf("dimensions = %dx%d, want %dx%d", width, height, tc.width, tc.height)
			}
		})
	}
}

func TestImageDimensionsDoesNotApplyDecodePixelLimit(t *testing.T) {
	width, height, err := ImageDimensions(readMediaFixture(t, "04-jpg-8000x6000-exif685.jpg"))
	if err != nil {
		t.Fatalf("ImageDimensions: %v", err)
	}
	if width != 8000 || height != 6000 {
		t.Fatalf("dimensions = %dx%d, want 8000x6000", width, height)
	}
}

func TestImageDimensionsRejectsNonImage(t *testing.T) {
	if _, _, err := ImageDimensions([]byte("not an image")); !errors.Is(err, ErrUnprocessable) {
		t.Fatalf("error = %v, want ErrUnprocessable", err)
	}
}

func TestOrientationFromFixtureEXIF(t *testing.T) {
	cases := map[string]int{
		"07-jpg-500x500-small.jpg":         1,
		"12-png-1600x1000-exif302.png":     1,
		"16-rot-jpg-1920x1080-orient6.jpg": 6,
		"17-rot-jpg-1920x1080-orient8.jpg": 8,
		"18-rot-jpg-1920x1080-orient3.jpg": 3,
	}
	for name, want := range cases {
		if got := Orientation(readMediaFixture(t, name)); got != want {
			t.Errorf("%s orientation = %d, want %d", name, got, want)
		}
	}
}

func TestImageEXIFReturnsTagDictionary(t *testing.T) {
	exif, err := ImageEXIF(readMediaFixture(t, "03-jpg-4000x2250-exif685.jpg"))
	if err != nil {
		t.Fatalf("ImageEXIF: %v", err)
	}
	if exif["Make"] != "Xiaomi" || exif["Model"] != "MI 9" {
		t.Fatalf("camera tags = Make %v, Model %v", exif["Make"], exif["Model"])
	}
	if got, ok := exif["FNumber"].(float64); !ok || got != 1.75 {
		t.Fatalf("FNumber = %#v, want float64(1.75)", exif["FNumber"])
	}
	if got, ok := exif["ExposureTime"].(float64); !ok || got != 0.02 {
		t.Fatalf("ExposureTime = %#v, want float64(0.02)", exif["ExposureTime"])
	}
	if exif["Orientation"] != uint16(1) {
		t.Fatalf("Orientation = %#v, want uint16(1)", exif["Orientation"])
	}
	for _, pointer := range []string{"ExifTag", "GPSTag", "InteroperabilityTag"} {
		if _, exists := exif[pointer]; exists {
			t.Errorf("pointer tag %q should not be in the metadata dictionary", pointer)
		}
	}
}

func TestImageEXIFReturnsEmptyDictionaryForImageWithoutEXIF(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	exif, err := ImageEXIF(buf.Bytes())
	if err != nil {
		t.Fatalf("ImageEXIF: %v", err)
	}
	if len(exif) != 0 {
		t.Fatalf("exif = %v, want an empty dictionary", exif)
	}
}

func TestImageEXIFRejectsNonImage(t *testing.T) {
	if _, err := ImageEXIF([]byte("not an image")); !errors.Is(err, ErrUnprocessable) {
		t.Fatalf("error = %v, want ErrUnprocessable", err)
	}
}
