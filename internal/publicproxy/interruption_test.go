package publicproxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type failedSink struct{ *httptest.ResponseRecorder }

func (failedSink) Write([]byte) (int, error) { return 0, errors.New("SECRET") }

func TestInterruptedProxyDirection(t *testing.T) {
	previous := slog.Default()
	defer slog.SetDefault(previous)
	for _, tc := range []struct {
		reason, level string
		cancel        bool
		out           http.ResponseWriter
	}{
		{"upstream_read", "WARN", false, httptest.NewRecorder()},
		{"downstream_write", "INFO", false, failedSink{httptest.NewRecorder()}},
		{"cancelled", "INFO", true, httptest.NewRecorder()},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			var log bytes.Buffer
			slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
			r := httptest.NewRequest("GET", "/SECRET?token=SECRET", nil)
			if tc.cancel {
				ctx, cancel := context.WithCancel(r.Context())
				cancel()
				r = r.WithContext(ctx)
			}
			body, source := io.Pipe()
			defer body.Close()
			go func() { _, _ = source.Write([]byte("abc")); _ = source.CloseWithError(errors.New("SECRET")) }()
			defer func() {
				if recover() != http.ErrAbortHandler {
					t.Fatal("lost net/http abort")
				}
				record := log.String()
				if !strings.Contains(record, "error_type="+tc.reason) || !strings.Contains(record, "level="+tc.level) || !strings.Contains(record, "status=206") || strings.Contains(record, "SECRET") {
					t.Fatalf("unexpected transfer record: %q", record)
				}
			}()
			copyProxyBody(tc.out, http.NewResponseController(tc.out), r, 206, body, time.Now())
		})
	}
}
