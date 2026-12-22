package media

import (
	"math"
	"testing"
)

func TestDisplaySizeUsesSampleAspectRatioBeforeRotation(t *testing.T) {
	cases := []struct {
		name                  string
		width, height, rot    int
		sar                   float64
		wantWidth, wantHeight int
	}{
		{"anamorphic", 1440, 1080, 0, 4.0 / 3.0, 1920, 1080},
		{"anamorphic rotated", 1440, 1080, 90, 4.0 / 3.0, 1080, 1920},
		{"landscape rotated", 1920, 1080, 90, 1, 1080, 1920},
		{"180 degrees", 1920, 1080, 180, 1, 1920, 1080},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := probeInfo{Width: tc.width, Height: tc.height, Rotation: tc.rot, SampleAspectRatio: tc.sar}
			width, height := info.displaySize()
			if width != tc.wantWidth || height != tc.wantHeight {
				t.Fatalf("displaySize = %dx%d, want %dx%d", width, height, tc.wantWidth, tc.wantHeight)
			}
		})
	}
}

func TestParseFrameRateUsesAverageRational(t *testing.T) {
	cases := []struct {
		raw  string
		want float64
		ok   bool
	}{
		{"60000/1001", 60000.0 / 1001.0, true},
		{"25/1", 25, true},
		{"30", 30, true},
		{"0/0", 0, false},
		{"0/1", 0, false},
		{"1/0", 0, false},
		{"", 0, false},
		{"N/A", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseFrameRate(tc.raw)
		if ok != tc.ok {
			t.Errorf("parseFrameRate(%q) ok = %v, want %v", tc.raw, ok, tc.ok)
			continue
		}
		if ok && math.Abs(got-tc.want) > 1e-12 {
			t.Errorf("parseFrameRate(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}
