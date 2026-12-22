package logging

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestNewSetsTimestampAndService(t *testing.T) {
	var buf bytes.Buffer
	logger := New(&buf, "test-service")
	logger.Info("server started", "addr", "127.0.0.1:8080")

	var record map[string]any
	if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
		t.Fatalf("log line is not JSON: %v\n%s", err, buf.String())
	}
	if _, exists := record["time"]; exists {
		t.Fatal("default slog time key should be renamed")
	}
	timestamp, ok := record["timestamp"].(string)
	if !ok {
		t.Fatalf("timestamp = %#v", record["timestamp"])
	}
	if _, err := time.Parse(time.RFC3339Nano, timestamp); err != nil {
		t.Fatalf("timestamp %q is not RFC 3339: %v", timestamp, err)
	}
	if record["service"] != "test-service" {
		t.Fatalf("service = %#v", record["service"])
	}
	if record["msg"] != "server started" || record["addr"] != "127.0.0.1:8080" {
		t.Fatalf("record = %#v", record)
	}
}
