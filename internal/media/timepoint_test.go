package media

import (
	"errors"
	"testing"
	"time"
)

func TestParseTimePoint(t *testing.T) {
	cases := map[string]time.Duration{
		"0s":           0,
		"255ms":        255 * time.Millisecond,
		"2h5m3s.255ms": (2*time.Hour + 5*time.Minute + 3*time.Second + 255*time.Millisecond),
		"2h5m3s255ms":  (2*time.Hour + 5*time.Minute + 3*time.Second + 255*time.Millisecond),
		"1.5h":         90 * time.Minute,
		"1h30m":        90 * time.Minute,
		"1m0.001s":     60*time.Second + time.Millisecond,
		"1.001s":       1001 * time.Millisecond,
	}
	for text, want := range cases {
		got, err := ParseTimePoint(text)
		if err != nil {
			t.Errorf("ParseTimePoint(%q): %v", text, err)
			continue
		}
		if got != want {
			t.Errorf("ParseTimePoint(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestParseTimePointRejectsInvalid(t *testing.T) {
	for _, text := range []string{
		"", "1", "1d", "1h2h", "2m1h", "1s2m", "1s.255ms.1ms", "-1s",
		"1.2345s", "1h 2m", ".5s", "1ms2s", "999999999999999999999999999h",
	} {
		if _, err := ParseTimePoint(text); !errors.Is(err, ErrInvalidTimePoint) {
			t.Errorf("ParseTimePoint(%q) error = %v, want ErrInvalidTimePoint", text, err)
		}
	}
}
