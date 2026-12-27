package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
)

func TestRequestAndErrorLogsDoNotPersistClientPaths(t *testing.T) {
	var log bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	resolver, err := network.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(requests(resolver))
	router.GET("/media/*path", func(c *gin.Context) {
		internalError(c, &os.PathError{Op: "open", Path: "SECRET_FILE_NAME", Err: os.ErrNotExist})
	})
	for _, path := range []string{"/media/SECRET_FILE_NAME?token=SECRET_TOKEN", "/SECRET_FILE_NAME?token=SECRET_TOKEN"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	}
	server := NewWithResolver(func(context.Context) error { return nil }, nil, resolver)
	server.GET("/panic/*path", func(*gin.Context) { panic("SECRET_FILE_NAME SECRET_TOKEN") })
	panicResult := httptest.NewRecorder()
	server.ServeHTTP(panicResult, httptest.NewRequest(http.MethodGet, "/panic/SECRET_FILE_NAME?token=SECRET_TOKEN", nil))
	if panicResult.Code != http.StatusInternalServerError {
		t.Fatal("panic did not produce an error response", panicResult.Code)
	}
	output := log.String()
	if strings.Contains(output, "SECRET_FILE_NAME") || strings.Contains(output, "SECRET_TOKEN") {
		t.Fatal("sensitive request or error appeared in log")
	}
	for _, expected := range []string{`"path":"/media/*path"`, `"path":"/unmatched"`, `"path":"/panic/*path"`, `"msg":"request panic"`, `"error_type":"not_found"`, `"status":500`, `"status":404`} {
		if !strings.Contains(output, expected) {
			t.Fatalf("missing safe diagnostic %s", expected)
		}
	}
}

func TestRequestLogTransferOutcomes(t *testing.T) {
	previous := slog.Default()
	defer slog.SetDefault(previous)
	resolver, err := network.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	router := NewWithResolver(nil, nil, resolver)
	router.Any("/transfer/:case", func(c *gin.Context) {
		c.Header("Content-Length", "9")
		c.Status(http.StatusPartialContent)
		switch c.Param("case") {
		case "complete":
			if c.Request.Method == http.MethodHead {
				return
			}
			_, _ = c.Writer.WriteString("123456789")
		case "short":
			_, _ = c.Writer.WriteString("123")
		case "abort":
			_, _ = c.Writer.WriteString("123")
			panic(http.ErrAbortHandler)
		case "connection":
			panic(syscall.EPIPE)
		case "edge":
			c.Header("X-Accel-Redirect", "/_relay_media/SECRET")
			c.Status(http.StatusOK)
		case "failure":
			c.Status(http.StatusBadGateway)
		}
	})
	for _, tc := range []struct {
		method, target, level, reason string
		status, size                  int
	}{
		{"GET", "complete", "INFO", "", 206, 9},
		{"GET", "short", "WARN", "short_body", 206, 3},
		{"GET", "abort", "WARN", "aborted", 206, 3},
		{"GET", "connection", "INFO", "connection_closed", 206, 0},
		{"GET", "cancel", "INFO", "cancelled", 206, 0},
		{"GET", "edge", "INFO", "", 200, 0},
		{"HEAD", "complete", "INFO", "", 206, 0},
		{"GET", "failure", "ERROR", "", 502, 0},
	} {
		t.Run(tc.method+tc.target, func(t *testing.T) {
			var log bytes.Buffer
			slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
			r := httptest.NewRequest(tc.method, "/transfer/"+tc.target+"?key=SECRET", nil)
			r.Header.Set("Range", "bytes=SECRET")
			if tc.target == "cancel" {
				ctx, cancel := context.WithCancel(r.Context())
				cancel()
				r = r.WithContext(ctx)
			}
			func() {
				defer func() {
					got := recover()
					if tc.target == "abort" && got != http.ErrAbortHandler || tc.target != "abort" && got != nil {
						t.Fatalf("unexpected panic %v", got)
					}
				}()
				router.ServeHTTP(httptest.NewRecorder(), r)
			}()
			var entry struct {
				Level, Msg, Path string
				ErrorType        string `json:"error_type"`
				Status           int
				Bytes            int  `json:"response_bytes"`
				Range            bool `json:"range_requested"`
			}
			message := "request_completed"
			if tc.reason != "" {
				message = "request_interrupted"
			}
			if json.Unmarshal(log.Bytes(), &entry) != nil || entry.Msg != message || entry.Level != tc.level || entry.ErrorType != tc.reason || entry.Status != tc.status || entry.Bytes != tc.size || !entry.Range || entry.Path != "/transfer/:case" || strings.Contains(log.String(), "SECRET") {
				t.Fatalf("unexpected request record %s", log.String())
			}
		})
	}
}
