package httpapi

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"strconv"
	"unicode/utf8"
)

const maxSourceURLLength = 8192

func sourceFromQuery(q url.Values) (string, error) {
	encoded, ok := singleQuery(q, "src")
	if !ok || encoded == "" {
		return "", &problemError{status: http.StatusBadRequest, key: "error.request.param_required", args: []any{"src"}}
	}
	return decodeSource(encoded)
}

func queryInt(q url.Values, name string, min, max int) (int, error) {
	raw, ok := singleQuery(q, name)
	if !ok || raw == "" {
		return 0, &problemError{status: http.StatusBadRequest, key: "error.request.param_required", args: []any{name}}
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < min || n > max {
		return 0, &problemError{status: http.StatusBadRequest, key: "error.request.param_range", args: []any{name, min, max}}
	}
	return n, nil
}

func singleQuery(q url.Values, name string) (string, bool) {
	values, ok := q[name]
	if !ok || len(values) != 1 {
		return "", false
	}
	return values[0], true
}

func decodeSource(encoded string) (string, error) {
	if len(encoded) == 0 {
		return "", &problemError{status: http.StatusBadRequest, key: "error.request.param_required", args: []any{"src"}}
	}
	for i := 0; i < len(encoded); i++ {
		c := encoded[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
			continue
		}
		return "", &problemError{status: http.StatusBadRequest, key: "error.request.src_encoding"}
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return "", &problemError{status: http.StatusBadRequest, key: "error.request.src_encoding"}
	}
	if len(decoded) == 0 || len(decoded) > maxSourceURLLength || !utf8.Valid(decoded) {
		return "", &problemError{status: http.StatusBadRequest, key: "error.request.src_url_length", args: []any{maxSourceURLLength}}
	}
	return string(decoded), nil
}
