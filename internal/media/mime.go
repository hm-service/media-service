// Package media implements content sniffing, image processing and video frame extraction.
package media

import (
	"bytes"
	"mime"
	"path/filepath"
	"strings"

	"github.com/gabriel-vasile/mimetype"
)

// DefaultContentType is used when neither the bytes nor the file name reveal a type.
const DefaultContentType = "application/octet-stream"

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

// SniffLength is shared by the HTTP prefix reader and local media checks.
const SniffLength = 512

// Sniff returns an empty string for unknown data and text so the caller
// can still apply the explicit fileName fallback.
func Sniff(head []byte) string {
	h := head[:min(len(head), SniffLength)]
	if len(h) == 0 {
		return ""
	}
	// MPEG-TS has no single magic number. Check two packet boundaries.
	if len(h) >= 376 && h[0] == 0x47 && h[188] == 0x47 && !bytes.HasPrefix(h, []byte("GIF8")) {
		return "video/mp2t"
	}
	if bytes.HasPrefix(h, []byte("OggS")) {
		if bytes.Contains(h, []byte("\x80theora")) {
			return "video/ogg"
		}
		return "audio/ogg"
	}
	detected := mimetype.Detect(h)
	// Map container subtypes and aliases to the service's stable MIME values.
	for m := detected; m != nil; m = m.Parent() {
		typ, _, _ := strings.Cut(m.String(), ";")
		switch typ {
		case "application/octet-stream", "text/plain":
			return ""
		case "video/matroska":
			return "video/x-matroska"
		case "video/x-ms-asf":
			return "video/x-ms-wmv"
		case "image/apng":
			return "image/png"
		case "image/vnd.microsoft.icon":
			return "image/x-icon"
		case "audio/x-m4a":
			return "audio/mp4"
		case "image/heif":
			return "image/heic"
		}
		if ClassOf(typ) != ClassUnknown || typ == "image/avif" || typ == "image/heic" {
			return typ
		}
		switch typ {
		case "application/pdf", "application/zip", "application/gzip", "application/x-7z-compressed", "application/vnd.rar":
			return typ
		}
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
