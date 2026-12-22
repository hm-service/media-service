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
func Orientation(data []byte) int {
	tags, ok := exifTags(data)
	if !ok {
		return 1
	}
	for _, tag := range tags {
		if tag.TagName != "Orientation" {
			continue
		}
		if value, ok := exifUint(tag.Value); ok && value >= 1 && value <= 8 {
			return int(value)
		}
	}
	return 1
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
		if out, ok := exifRationals(value); ok {
			return out
		}
	case []exifcommon.SignedRational:
		if out, ok := exifSignedRationals(value); ok {
			return out
		}
	case uint16:
		return value
	case uint32:
		return value
	case uint64:
		return value
	case int8:
		return value
	case int16:
		return value
	case int32:
		return value
	case int64:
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

func exifRationals(values []exifcommon.Rational) (any, bool) {
	out := make([]float64, len(values))
	for i, value := range values {
		if value.Denominator == 0 {
			return nil, false
		}
		out[i] = float64(value.Numerator) / float64(value.Denominator)
	}
	if len(out) == 1 {
		return out[0], true
	}
	return out, true
}

func exifSignedRationals(values []exifcommon.SignedRational) (any, bool) {
	out := make([]float64, len(values))
	for i, value := range values {
		if value.Denominator == 0 {
			return nil, false
		}
		out[i] = float64(value.Numerator) / float64(value.Denominator)
	}
	if len(out) == 1 {
		return out[0], true
	}
	return out, true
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
