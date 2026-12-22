package media

import (
	"errors"
	"math"
	"math/big"
	"regexp"
	"time"
)

// ErrInvalidTimePoint marks a timestamp that is not in the supported
// hour/minute/second/millisecond form.
var ErrInvalidTimePoint = errors.New("media: invalid video time point")

var (
	timePointUnitPattern = regexp.MustCompile(`^([0-9]+)(?:\.([0-9]+))?(ms|h|m|s)`)
	// A dot after the seconds unit (2h5m3s.255ms) is treated as a separator,
	// not as a decimal point.
	secondsDotMilliseconds = regexp.MustCompile(`s\.([0-9]+)ms`)
)

type timePointUnit struct {
	order  int
	millis int64
}

var timePointUnits = map[string]timePointUnit{
	"h":  {order: 0, millis: 60 * 60 * 1000},
	"m":  {order: 1, millis: 60 * 1000},
	"s":  {order: 2, millis: 1000},
	"ms": {order: 3, millis: 1},
}

// ParseTimePoint parses a non-negative point in a video. Units are h, m, s and
// ms, in that order, and may be omitted; decimal fractions are accepted when
// they resolve to whole milliseconds. At least one unit is required.
func ParseTimePoint(text string) (time.Duration, error) {
	text = secondsDotMilliseconds.ReplaceAllString(text, "s${1}ms")
	if text == "" {
		return 0, ErrInvalidTimePoint
	}

	total := new(big.Int)
	lastOrder := -1
	for len(text) > 0 {
		parts := timePointUnitPattern.FindStringSubmatch(text)
		if parts == nil {
			return 0, ErrInvalidTimePoint
		}
		unit, ok := timePointUnits[parts[3]]
		if !ok || unit.order <= lastOrder {
			return 0, ErrInvalidTimePoint
		}
		lastOrder = unit.order

		whole, ok := new(big.Int).SetString(parts[1], 10)
		if !ok {
			return 0, ErrInvalidTimePoint
		}
		part := new(big.Int).Mul(whole, big.NewInt(unit.millis))
		if fraction := parts[2]; fraction != "" {
			numerator, ok := new(big.Int).SetString(fraction, 10)
			if !ok {
				return 0, ErrInvalidTimePoint
			}
			numerator.Mul(numerator, big.NewInt(unit.millis))
			denominator := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(len(fraction))), nil)
			quotient, remainder := new(big.Int).QuoRem(numerator, denominator, new(big.Int))
			if remainder.Sign() != 0 {
				return 0, ErrInvalidTimePoint
			}
			part.Add(part, quotient)
		}
		total.Add(total, part)
		text = text[len(parts[0]):]
	}

	maxMillis := big.NewInt(math.MaxInt64 / int64(time.Millisecond))
	if total.Cmp(maxMillis) > 0 {
		return 0, ErrInvalidTimePoint
	}
	return time.Duration(total.Int64()) * time.Millisecond, nil
}
