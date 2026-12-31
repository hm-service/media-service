package httpapi

import (
	"encoding/json"
	"maps"
	"strings"
)

//go:generate go run ../../cmd/functionsgen -out functions.json

// Inputs are query parameters except for x (path) and body (raw bytes).
type functionInputSpec struct {
	Type           string `json:"type"`
	Required       bool   `json:"required"`
	Default        *int   `json:"default,omitempty"`
	DescriptionKey string `json:"descriptionKey,omitempty"`
}

type functionOutputSpec struct {
	ContentType string            `json:"contentType"`
	Fields      map[string]string `json:"fields,omitempty"`
}

type functionSpec struct {
	Name           string                       `json:"name"`
	DescriptionKey string                       `json:"descriptionKey"`
	Method         string                       `json:"method"`
	Path           string                       `json:"path"`
	Input          map[string]functionInputSpec `json:"input"`
	Output         functionOutputSpec           `json:"output"`
}

type functionsDocument struct {
	Functions []functionSpec `json:"functions"`
}

// functionsCatalog is the single source for the embedded functions.json. Run
// go generate ./internal/httpapi after editing it.
func functionsCatalog() functionsDocument {
	fileName := functionInputSpec{Type: "string", DescriptionKey: "function.input.file_name.description"}
	src := functionInputSpec{
		Type: "string", Required: true, DescriptionKey: "function.input.src.description",
	}
	width := functionInputSpec{Type: "integer", Required: true}
	height := functionInputSpec{Type: "integer", Required: true}
	quality := functionInputSpec{Type: "integer", Required: false, Default: intPointer(80)}
	x := functionInputSpec{
		Type: "string", Required: true, DescriptionKey: "function.input.x.description",
	}

	doc := functionsDocument{Functions: []functionSpec{
		{
			Name: "image.phash", DescriptionKey: "function.image.phash.description",
			Method: "GET", Path: "/image/perceptual-hash",
			Input:  map[string]functionInputSpec{"src": src},
			Output: functionOutputSpec{ContentType: "application/json", Fields: map[string]string{"src": "string", "perceptualHash": "string"}},
		},
		{
			Name: "image.ahash", DescriptionKey: "function.image.ahash.description",
			Method: "GET", Path: "/image/average-hash",
			Input:  map[string]functionInputSpec{"src": src},
			Output: functionOutputSpec{ContentType: "application/json", Fields: map[string]string{"src": "string", "averageHash": "string"}},
		},
		{
			Name: "image.dhash", DescriptionKey: "function.image.dhash.description",
			Method: "GET", Path: "/image/difference-hash",
			Input:  map[string]functionInputSpec{"src": src},
			Output: functionOutputSpec{ContentType: "application/json", Fields: map[string]string{"src": "string", "differenceHash": "string"}},
		},
		{
			Name: "image.thumbnail", DescriptionKey: "function.image.thumbnail.description",
			Method: "GET", Path: "/image/thumbnail",
			Input: map[string]functionInputSpec{
				"src": src, "width": width, "height": height, "quality": quality,
			},
			Output: functionOutputSpec{ContentType: "image/webp"},
		},
		{
			Name: "image.exif", DescriptionKey: "function.image.exif.description",
			Method: "GET", Path: "/image/exif",
			Input:  map[string]functionInputSpec{"src": src},
			Output: functionOutputSpec{ContentType: "application/json", Fields: map[string]string{"src": "string", "exif": "object"}},
		},
		{
			Name: "image.dimensions", DescriptionKey: "function.image.dimensions.description",
			Method: "GET", Path: "/image/dimensions",
			Input:  map[string]functionInputSpec{"src": src},
			Output: functionOutputSpec{ContentType: "application/json", Fields: map[string]string{"src": "string", "width": "integer", "height": "integer"}},
		},
		{
			Name: "video.thumbnail", DescriptionKey: "function.video.thumbnail.description",
			Method: "GET", Path: "/video/thumbnail",
			Input: map[string]functionInputSpec{
				"src": src, "width": width, "height": height, "quality": quality,
			},
			Output: functionOutputSpec{ContentType: "image/webp"},
		},
		{
			Name: "video.dimensions", DescriptionKey: "function.video.dimensions.description",
			Method: "GET", Path: "/video/dimensions",
			Input:  map[string]functionInputSpec{"src": src},
			Output: functionOutputSpec{ContentType: "application/json", Fields: map[string]string{"src": "string", "width": "integer", "height": "integer"}},
		},
		{
			Name: "video.duration", DescriptionKey: "function.video.duration.description",
			Method: "GET", Path: "/video/duration",
			Input:  map[string]functionInputSpec{"src": src},
			Output: functionOutputSpec{ContentType: "application/json", Fields: map[string]string{"src": "string", "duration": "number"}},
		},
		{
			Name: "video.framerate", DescriptionKey: "function.video.framerate.description",
			Method: "GET", Path: "/video/framerate",
			Input:  map[string]functionInputSpec{"src": src},
			Output: functionOutputSpec{ContentType: "application/json", Fields: map[string]string{"src": "string", "framerate": "number"}},
		},
		{
			Name: "video.frames.{x}", DescriptionKey: "function.video.frames.description",
			Method: "GET", Path: "/video/frames/{x}",
			Input:  map[string]functionInputSpec{"src": src, "x": x},
			Output: functionOutputSpec{ContentType: "image/png"},
		},
		{
			Name: "video.poster", DescriptionKey: "function.video.poster.description",
			Method: "GET", Path: "/video/poster",
			Input:  map[string]functionInputSpec{"src": src},
			Output: functionOutputSpec{ContentType: "image/*"},
		},
		{
			Name: "file.type", DescriptionKey: "function.file.type.description",
			Method: "GET", Path: "/file/type",
			Input: map[string]functionInputSpec{
				"src":      src,
				"fileName": fileName,
			},
			Output: functionOutputSpec{ContentType: "application/json", Fields: map[string]string{"src": "string", "contentType": "string"}},
		},
		{
			Name: "file.type.prefix", DescriptionKey: "function.file.type.description",
			Method: "POST", Path: "/file/type",
			Input: map[string]functionInputSpec{
				"body":     {Type: "binary", Required: true, DescriptionKey: "function.input.prefix.description"},
				"fileName": fileName,
			},
			Output: functionOutputSpec{ContentType: "application/json", Fields: map[string]string{"contentType": "string"}},
		},
		{
			Name: "file.sha256", DescriptionKey: "function.file.sha256.description",
			Method: "GET", Path: "/file/sha256",
			Input:  map[string]functionInputSpec{"src": src},
			Output: functionOutputSpec{ContentType: "application/json", Fields: map[string]string{"src": "string", "sha256": "string"}},
		},
		{
			Name: "file.sha512", DescriptionKey: "function.file.sha512.description",
			Method: "GET", Path: "/file/sha512",
			Input:  map[string]functionInputSpec{"src": src},
			Output: functionOutputSpec{ContentType: "application/json", Fields: map[string]string{"src": "string", "sha512": "string"}},
		},
		{
			Name: "file.md5", DescriptionKey: "function.file.md5.description",
			Method: "GET", Path: "/file/md5",
			Input:  map[string]functionInputSpec{"src": src},
			Output: functionOutputSpec{ContentType: "application/json", Fields: map[string]string{"src": "string", "md5": "string"}},
		},
	}}
	// Derive binary image variants from the GET contract, including thumbnail options.
	for _, fn := range doc.Functions {
		if fn.Method != "GET" || !strings.HasPrefix(fn.Path, "/image/") {
			continue
		}
		fn.Method = "POST"
		fn.Name += ".body"
		fn.Input = maps.Clone(fn.Input)
		delete(fn.Input, "src")
		fn.Input["body"] = functionInputSpec{Type: "binary", Required: true, DescriptionKey: "function.input.image.description"}
		fn.Output.Fields = maps.Clone(fn.Output.Fields)
		delete(fn.Output.Fields, "src")
		doc.Functions = append(doc.Functions, fn)
	}
	return doc
}

func intPointer(v int) *int { return &v }

// CatalogJSON returns the generated function catalog, including its final
// newline. cmd/functionsgen writes this byte-for-byte into functions.json.
func CatalogJSON() ([]byte, error) {
	body, err := json.MarshalIndent(functionsCatalog(), "", "  ")
	if err != nil {
		return nil, err
	}
	return append(body, '\n'), nil
}
