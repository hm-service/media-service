package media

import (
	"encoding/base64"
	"fmt"
	"math"
	"strings"

	"github.com/dsoprea/go-exif/v3"
	exifcommon "github.com/dsoprea/go-exif/v3/common"
)

// exifTags extracts and parses the EXIF blob carried by an image. go-exif finds
// the TIFF header in JPEG APP1, PNG eXIf, WebP EXIF and TIFF files alike.
func exifTags(data []byte) (tags []exif.ExifTag, ok bool) {
	defer func() {
		if recover() != nil {
			tags, ok = nil, false
		}
	}()

	raw, err := exif.SearchAndExtractExif(data)
	if err != nil {
		return nil, false
	}
	tags, _, err = exif.GetFlatExifData(raw, nil)
	if err != nil {
		return nil, false
	}
	return tags, true
}

// Orientation reads the EXIF orientation (1..8) from the image metadata. It
// returns 1 when orientation is absent, invalid, or cannot be parsed.
func Orientation(data []byte) (orientation int) {
	// Unlike GetFlatExifData, Visit does not format every value or retain
	// raw copies of unrelated tags. Only materialize the orientation.
	defer func() {
		if recover() != nil {
			orientation = 1
		}
	}()
	raw, err := exif.SearchAndExtractExif(data)
	if err != nil {
		return 1
	}
	mapping, err := exifcommon.NewIfdMappingWithStandard()
	if err != nil {
		return 1
	}
	visit := func(entry *exif.IfdTagEntry) error {
		if orientation != 0 || entry.TagName() != "Orientation" {
			return nil
		}
		value, err := entry.Value()
		if err != nil {
			return err
		}
		if n, ok := exifUint(value); ok && n >= 1 && n <= 8 {
			orientation = int(n)
		}
		return nil
	}
	_, _, err = exif.Visit(exifcommon.IfdStandardIfdIdentity, mapping, exif.NewTagIndex(), raw, visit, nil)
	if err != nil || orientation == 0 {
		return 1
	}
	return orientation
}

// ImageEXIF returns the image's EXIF tags as a dictionary keyed by standard tag
// names. Non-finite or zero-denominator rationals and vendor-defined values fall
// back to go-exif's formatted text. A valid image without readable EXIF returns
// an empty dictionary.
func ImageEXIF(data []byte) (map[string]any, error) {
	if len(data) > MaxImageFileSize {
		return nil, ErrUnprocessable
	}
	if _, _, err := imageConfig(data); err != nil {
		return nil, ErrUnprocessable
	}

	result := make(map[string]any)
	tags, ok := exifTags(data)
	if !ok {
		return result, nil
	}
	for _, tag := range tags {
		if tag.ChildIfdPath != "" {
			continue // Pointer tags are structural, not metadata.
		}
		name := exifKey(result, tag)
		result[name] = exifValue(tag)
	}
	return result, nil
}

func exifKey(out map[string]any, tag exif.ExifTag) string {
	name := tag.TagName
	if name == "" {
		name = fmt.Sprintf("Tag0x%04X", tag.TagId)
	}
	if _, exists := out[name]; !exists {
		return name
	}
	return tag.IfdPath + "/" + name
}

func exifValue(tag exif.ExifTag) any {
	switch value := tag.Value.(type) {
	case nil:
		return nil
	case string:
		return strings.TrimRight(value, "\x00")
	case []byte:
		if tag.TagTypeName == "BYTE" {
			return exifSlice(value)
		}
		return base64.StdEncoding.EncodeToString(value)
	case []uint16:
		return exifSlice(value)
	case []uint32:
		return exifSlice(value)
	case []uint64:
		return exifSlice(value)
	case []int8:
		return exifSlice(value)
	case []int16:
		return exifSlice(value)
	case []int32:
		return exifSlice(value)
	case []int64:
		return exifSlice(value)
	case []float32:
		if exifFiniteFloats(value) {
			return exifSlice(value)
		}
	case []float64:
		if exifFiniteFloats(value) {
			return exifSlice(value)
		}
	case []exifcommon.Rational:
		return exifRationals(value, tag.Formatted, func(r exifcommon.Rational) (uint32, uint32) { return r.Numerator, r.Denominator })
	case []exifcommon.SignedRational:
		return exifRationals(value, tag.Formatted, func(r exifcommon.SignedRational) (int32, int32) { return r.Numerator, r.Denominator })
	case uint16, uint32, uint64, int8, int16, int32, int64:
		return value
	case float32:
		if exifFinite(float64(value)) {
			return value
		}
	case float64:
		if exifFinite(value) {
			return value
		}
	}
	return tag.Formatted
}

func exifSlice[T any](values []T) any {
	if len(values) == 1 {
		return values[0]
	}
	return values
}

func exifRationals[T any, N int32 | uint32](values []T, fallback string, parts func(T) (N, N)) any {
	out := make([]float64, len(values))
	for i, v := range values {
		n, d := parts(v)
		if d == 0 {
			return fallback
		}
		out[i] = float64(n) / float64(d)
	}
	return exifSlice(out)
}

func exifUint(value any) (uint64, bool) {
	switch value := value.(type) {
	case []uint16:
		if len(value) == 1 {
			return uint64(value[0]), true
		}
	case []uint32:
		if len(value) == 1 {
			return uint64(value[0]), true
		}
	case []uint64:
		if len(value) == 1 {
			return value[0], true
		}
	case uint16:
		return uint64(value), true
	case uint32:
		return uint64(value), true
	case uint64:
		return value, true
	}
	return 0, false
}

func exifFinite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func exifFiniteFloats[T ~float32 | ~float64](values []T) bool {
	for _, value := range values {
		if !exifFinite(float64(value)) {
			return false
		}
	}
	return true
}
