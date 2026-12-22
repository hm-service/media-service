// Package logging builds the service's structured JSON logger.
package logging

import (
	"io"
	"log/slog"
)

// New returns a JSON logger writing to w. Every record has service and
// timestamp fields; the default slog time key is renamed to timestamp.
func New(w io.Writer, service string) *slog.Logger {
	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, attr slog.Attr) slog.Attr {
			if len(groups) == 0 && attr.Key == slog.TimeKey {
				attr.Key = "timestamp"
			}
			return attr
		},
	})
	return slog.New(handler).With("service", service)
}
