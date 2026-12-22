package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
)

const jsonMediaType = "application/json; charset=utf-8"

func writeJSONResult(w http.ResponseWriter, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	writeJSONResponse(w, body)
	return nil
}

func writeBinaryResponse(w http.ResponseWriter, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func writeJSONResponse(w http.ResponseWriter, body []byte) {
	writeBinaryResponse(w, jsonMediaType, body)
}
