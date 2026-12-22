package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"hiromuraki.dev/content-service/media/internal/logging"
)

type mediaAccessLog struct {
	Service    string   `json:"service"`
	Timestamp  string   `json:"timestamp"`
	Message    string   `json:"msg"`
	ClientIP   string   `json:"client_ip"`
	Method     string   `json:"method"`
	Path       string   `json:"path"`
	Status     int      `json:"status"`
	DurationMS *float64 `json:"duration_ms"`
}

func TestAccessLogHasTimestampAndClientIPButSkipsLivez(t *testing.T) {
	s := newTestServer(t, []string{"http://example.test"}, "", "")
	var buf bytes.Buffer
	s.logger = logging.New(&buf, "media-service")

	s.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/livez", nil))
	if buf.Len() != 0 {
		t.Fatalf("livez was logged: %s", buf.String())
	}

	req := httptest.NewRequest(http.MethodGet, "/does-not-exist", nil)
	req.RemoteAddr = "203.0.113.9:1234"
	s.ServeHTTP(httptest.NewRecorder(), req)

	var record mediaAccessLog
	if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
		t.Fatalf("access log is not JSON: %v\n%s", err, buf.String())
	}
	if record.Service != "media-service" || record.Message != "request" {
		t.Fatalf("record = %#v", record)
	}
	if record.ClientIP != "203.0.113.9" || record.Method != http.MethodGet || record.Path != "/does-not-exist" || record.Status != http.StatusNotFound {
		t.Fatalf("record = %#v", record)
	}
	if record.DurationMS == nil {
		t.Fatal("duration_ms is missing")
	}
	if _, err := time.Parse(time.RFC3339Nano, record.Timestamp); err != nil {
		t.Fatalf("timestamp = %q: %v", record.Timestamp, err)
	}
}
