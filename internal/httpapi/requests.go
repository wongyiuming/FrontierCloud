package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
)

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
var tracePattern = regexp.MustCompile(`^00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}$`)

func smallStrictJSON(c *gin.Context, dst any) bool {
	return strictJSON(c, dst, 8192)
}

func strictJSON(c *gin.Context, dst any, maxBytes int64) bool {
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil {
		return false
	}
	var tail any
	return decoder.Decode(&tail) == io.EOF
}

// loggedRoute never persists a client-supplied path or wildcard value. Gin's
// matched route is registration-time text; unmatched paths have one label.
func loggedRoute(c *gin.Context) string {
	if route := c.FullPath(); route != "" {
		return route
	}
	return "/unmatched"
}

func requests(resolver *network.Resolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		identity := resolver.Resolve(c.Request)
		id, err := randomUUID()
		if err != nil {
			detail(c, 500, "Internal server error")
			c.Abort()
			return
		}
		id = strings.ReplaceAll(id, "-", "")
		trace := id
		if supplied := c.GetHeader("X-Request-ID"); identity.FromTrustedProxy && requestIDPattern.MatchString(supplied) {
			id = supplied
		}
		if match := tracePattern.FindStringSubmatch(c.GetHeader("Traceparent")); identity.FromTrustedProxy && match != nil && match[1] != strings.Repeat("0", 32) && match[2] != strings.Repeat("0", 16) {
			trace = match[1]
		}
		c.Set("request_id", id)
		c.Set("trace_id", trace)
		c.Header("X-Request-ID", id)
		c.Header("X-Audit-Trace-ID", trace)
		// A streamed response can abort after committing a 200/206. Keep
		// net/http's abort semantics and record the original status separately.
		// Handlers may install and release a child context during a normal
		// transfer. Only the incoming request represents the client lifetime.
		requestCtx := c.Request.Context()
		returned := false
		defer func() {
			level, reason := transferOutcome(requestCtx, c, returned)
			status := c.Writer.Status()
			if reason == "" && status < 400 {
				switch c.Request.URL.Path {
				case "/health", "/health/live", "/health/ready", "/api/v1/health", "/metrics":
					return
				}
			}
			message := "request_completed"
			var failure slog.Attr
			if reason != "" {
				message = "request_interrupted"
				failure = slog.String("error_type", reason)
			}
			if status >= 500 {
				level = slog.LevelError
			}
			slog.LogAttrs(requestCtx, level, message,
				slog.String("method", metricMethod(c.Request.Method)), slog.String("path", loggedRoute(c)),
				slog.Int("status", status), slog.Float64("duration_ms", float64(time.Since(started).Microseconds())/1000),
				slog.Int("response_bytes", max(0, c.Writer.Size())), slog.Bool("range_requested", c.GetHeader("Range") != ""),
				slog.String("client_ip", identity.IP), slog.String("request_id", id), slog.String("trace_id", trace), failure)
		}()
		c.Next()
		returned = true
	}
}

func transferOutcome(requestCtx context.Context, c *gin.Context, returned bool) (slog.Level, string) {
	if c.IsAborted() && c.GetBool("request_connection_closed") {
		return slog.LevelInfo, "connection_closed"
	}
	// ServeContent does not return its copy error. Only compare the length
	// of an actual GET body sent by Web. Edge offload has its own byte count.
	short := false
	status := c.Writer.Status()
	if returned && c.Request.Method == http.MethodGet && (status == http.StatusOK || status == http.StatusPartialContent) {
		h := c.Writer.Header()
		if length := h.Get("Content-Length"); length != "" && h.Get("X-Accel-Redirect") == "" {
			if n, err := strconv.ParseInt(length, 10, 64); err == nil {
				// A late disconnect cannot undo a complete write by Web.
				written := int64(max(0, c.Writer.Size()))
				if n == written {
					return slog.LevelInfo, ""
				}
				short = n > written
			}
		}
	}
	switch requestCtx.Err() {
	case context.Canceled:
		return slog.LevelInfo, "cancelled"
	case context.DeadlineExceeded:
		return slog.LevelWarn, "timeout"
	}
	if !returned {
		return slog.LevelWarn, "aborted"
	}
	if short {
		return slog.LevelWarn, "short_body"
	}
	return slog.LevelInfo, ""
}
