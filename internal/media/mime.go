// Package media implements content sniffing, image processing and video frame extraction.
package media

import (
	"bytes"
	"mime"
	"path/filepath"
	"strings"
)

// DefaultContentType is used when neither the bytes nor the file name reveal a type.
const DefaultContentType = "application/octet-stream"

// asfHeaderGUID is the ASF Header Object GUID; ASF/WMV files start with it.
var asfHeaderGUID = []byte{0x30, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11, 0xA6, 0xD9, 0x00, 0xAA, 0x00, 0x62, 0xCE, 0x6C}

// Class is the coarse media classification used to pick a thumbnail strategy.
type Class int

const (
	ClassUnknown Class = iota
	ClassImage
	ClassVideo
	ClassAudio
)

var imageTypes = map[string]struct{}{
	"image/jpeg": {}, "image/jpg": {}, "image/png": {}, "image/gif": {},
	"image/bmp": {}, "image/webp": {}, "image/tiff": {}, "image/svg+xml": {},
	"image/x-icon": {}, "image/vnd.microsoft.icon": {},
}

var videoTypes = map[string]struct{}{
	"video/mp4": {}, "video/mpeg": {}, "video/mp2t": {}, "video/quicktime": {}, "video/x-msvideo": {},
	"video/x-ms-wmv": {}, "video/webm": {}, "video/ogg": {}, "video/3gpp": {},
	"video/x-flv": {}, "video/x-matroska": {}, "video/x-m4v": {},
}

var audioTypes = map[string]struct{}{
	"audio/mpeg": {}, "audio/mp3": {}, "audio/mp4": {}, "audio/x-m4a": {}, "audio/aac": {},
	"audio/wav": {}, "audio/x-wav": {}, "audio/flac": {}, "audio/x-flac": {},
	"audio/ogg": {}, "audio/opus": {}, "audio/webm": {}, "audio/midi": {},
}

// ClassOf returns the coarse media class for a MIME type (parameters allowed).
func ClassOf(contentType string) Class {
	if i := strings.IndexByte(contentType, ';'); i >= 0 {
		contentType = contentType[:i]
	}
	t := strings.ToLower(strings.TrimSpace(contentType))
	switch {
	case isMember(imageTypes, t):
		return ClassImage
	case isMember(videoTypes, t):
		return ClassVideo
	case isMember(audioTypes, t):
		return ClassAudio
	default:
		return ClassUnknown
	}
}

func isMember(set map[string]struct{}, v string) bool {
	_, ok := set[v]
	return ok
}

// Sniff identifies a MIME type from the leading bytes of a file. An empty string
// means the type could not be determined.
const SniffLength = 512

func Sniff(head []byte) string {
	if len(head) == 0 {
		return ""
	}
	if len(head) > SniffLength {
		head = head[:SniffLength]
	}
	if t := sniffLocal(head); t != "" {
		return t
	}
	return sniffSignatures(head)
}

func sniffLocal(h []byte) string {
	if len(h) >= 12 && string(h[:4]) == "RIFF" {
		switch string(h[8:12]) {
		case "WEBP":
			return "image/webp"
		case "WAVE":
			return "audio/wav"
		case "AVI ":
			return "video/x-msvideo"
		}
	}
	if len(h) >= 4 && bytes.Equal(h[:4], []byte{0x1A, 0x45, 0xDF, 0xA3}) {
		area := h
		if len(area) > 64 {
			area = area[:64]
		}
		if bytes.Contains(area, []byte("webm")) {
			return "video/webm"
		}
		return "video/x-matroska"
	}
	if bytes.HasPrefix(h, []byte("FLV\x01")) {
		return "video/x-flv"
	}
	if bytes.HasPrefix(h, asfHeaderGUID) {
		return "video/x-ms-wmv"
	}
	if len(h) >= 4 && h[0] == 0 && h[1] == 0 && h[2] == 1 && (h[3] == 0xBA || h[3] == 0xB3) {
		return "video/mpeg"
	}
	if len(h) >= 376 && h[0] == 0x47 && h[188] == 0x47 {
		return "video/mp2t"
	}
	if bytes.HasPrefix(h, []byte("OggS")) {
		if bytes.Contains(h, []byte("\x80theora")) {
			return "video/ogg"
		}
		return "audio/ogg"
	}
	if bytes.HasPrefix(h, []byte("fLaC")) {
		return "audio/flac"
	}
	if len(h) >= 2 && h[0] == 0x1F && h[1] == 0x8B {
		return "application/gzip"
	}
	if bytes.HasPrefix(h, []byte("PK\x03\x04")) || bytes.HasPrefix(h, []byte("PK\x05\x06")) {
		return "application/zip"
	}
	if bytes.HasPrefix(h, []byte{0x37, 0x7A, 0xBC, 0xAF, 0x27, 0x1C}) {
		return "application/x-7z-compressed"
	}
	if bytes.HasPrefix(h, []byte("Rar!\x1A\x07\x01\x00")) || bytes.HasPrefix(h, []byte("Rar!\x1A\x07\x00")) {
		return "application/vnd.rar"
	}
	return ""
}

func sniffSignatures(h []byte) string {
	switch {
	case len(h) >= 3 && h[0] == 0xFF && h[1] == 0xD8 && h[2] == 0xFF:
		return "image/jpeg"
	case bytes.HasPrefix(h, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return "image/png"
	case bytes.HasPrefix(h, []byte("GIF87a")) || bytes.HasPrefix(h, []byte("GIF89a")):
		return "image/gif"
	case bytes.HasPrefix(h, []byte("BM")):
		return "image/bmp"
	case bytes.HasPrefix(h, []byte{0x49, 0x49, 0x2A, 0x00}) || bytes.HasPrefix(h, []byte{0x4D, 0x4D, 0x00, 0x2A}):
		return "image/tiff"
	case bytes.HasPrefix(h, []byte{0x00, 0x00, 0x01, 0x00}):
		return "image/x-icon"
	}

	// ISO base media file format: a "ftyp" box starts at offset 4.
	if len(h) >= 12 && string(h[4:8]) == "ftyp" {
		brand := string(h[8:12])
		switch {
		case brand == "qt  ":
			return "video/quicktime"
		case strings.HasPrefix(brand, "3gp"):
			return "video/3gpp"
		case brand == "M4A ":
			return "audio/mp4"
		case brand == "M4V ":
			return "video/x-m4v"
		case brand == "avif" || brand == "avis":
			return "image/avif"
		case brand == "heic" || brand == "heix" || brand == "mif1":
			return "image/heic"
		default:
			return "video/mp4"
		}
	}

	if bytes.HasPrefix(h, []byte("ID3")) || (len(h) >= 2 && h[0] == 0xFF && (h[1]&0xE0) == 0xE0) {
		return "audio/mpeg"
	}
	if bytes.HasPrefix(h, []byte("\x89PNG")) {
		return "image/png"
	}
	return ""
}

var extensionTypes = map[string]string{
	".txt": "text/plain", ".text": "text/plain", ".log": "text/plain",
	".md": "text/markdown", ".csv": "text/csv", ".html": "text/html", ".htm": "text/html",
	".css": "text/css", ".js": "text/javascript", ".mjs": "text/javascript",
	".json": "application/json", ".xml": "application/xml", ".yaml": "application/yaml", ".yml": "application/yaml",
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif",
	".webp": "image/webp", ".bmp": "image/bmp", ".tif": "image/tiff", ".tiff": "image/tiff",
	".svg": "image/svg+xml", ".ico": "image/x-icon",
	".mp4": "video/mp4", ".m4v": "video/x-m4v", ".mov": "video/quicktime", ".webm": "video/webm",
	".mkv": "video/x-matroska", ".avi": "video/x-msvideo", ".mpg": "video/mpeg", ".mpeg": "video/mpeg",
	".3gp": "video/3gpp", ".flv": "video/x-flv", ".wmv": "video/x-ms-wmv", ".ogv": "video/ogg",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".flac": "audio/flac", ".ogg": "audio/ogg",
	".opus": "audio/opus", ".aac": "audio/aac", ".m4a": "audio/mp4", ".mid": "audio/midi",
	".pdf": "application/pdf", ".zip": "application/zip", ".gz": "application/gzip",
	".7z": "application/x-7z-compressed", ".rar": "application/vnd.rar",
	".bin": DefaultContentType,
}

// FromExtension infers a MIME type from a file name's extension. An empty string
// means the extension is absent or unknown.
func FromExtension(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(name))
	if t, ok := extensionTypes[ext]; ok {
		return t
	}
	if ext == "" {
		return ""
	}
	if t := mime.TypeByExtension(ext); t != "" {
		if i := strings.IndexByte(t, ';'); i >= 0 {
			t = t[:i]
		}
		t = strings.TrimSpace(strings.ToLower(t))
		switch t {
		case "audio/mp3":
			return "audio/mpeg"
		case "audio/x-flac":
			return "audio/flac"
		case "image/vnd.microsoft.icon":
			return "image/x-icon"
		}
		return t
	}
	return ""
}
