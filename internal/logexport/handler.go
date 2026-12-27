package logexport

import (
	"context"
	"log/slog"
	"strings"
	"time"
)

// Event is a closed set of public diagnostics. Never retain the original
// record, arbitrary attributes, or the request context in an export queue.
type Event struct {
	Time           time.Time
	Level          slog.Level
	Message        string
	Component      string
	Method         string
	Route          string
	Status         int
	DurationMS     float64
	ErrorType      string
	ResponseBytes  int64
	RangeRequested bool
}

// Handler keeps local logging authoritative for level filtering and errors.
// emit must be nonblocking and safe for concurrent use.
func Handler(local slog.Handler, emit func(Event)) slog.Handler {
	if emit == nil {
		return local
	}
	return handler{Handler: local, emit: emit}
}

type handler struct {
	slog.Handler
	emit    func(Event)
	fields  Event
	grouped bool
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	// The local handler takes ownership of attrs. Extract only typed,
	// top-level values first, without evaluating LogValuers a second time.
	if !h.grouped {
		for _, attr := range attrs {
			h.fields.read(attr)
		}
	}
	h.Handler = h.Handler.WithAttrs(attrs)
	return h
}

func (h handler) WithGroup(name string) slog.Handler {
	h.Handler = h.Handler.WithGroup(name)
	h.grouped = h.grouped || name != ""
	return h
}

func (h handler) Handle(ctx context.Context, r slog.Record) error {
	err := h.Handler.Handle(ctx, r)
	if !h.grouped {
		r.Attrs(h.fields.read)
	}
	e := Event{Time: r.Time, Level: r.Level, Component: "web", Message: r.Message, ErrorType: h.fields.ErrorType}
	switch r.Message {
	case "request_completed", "request_interrupted", "public ingress response interrupted":
		e.ResponseBytes, e.RangeRequested = h.fields.ResponseBytes, h.fields.RangeRequested
		e.Method, e.Route, e.Status, e.DurationMS = h.fields.Method, h.fields.Route, h.fields.Status, h.fields.DurationMS
	case "request failed", "request panic":
		e.Route = h.fields.Route
	case "FrontierCloud Go runtime started", "FrontierCloud stopped", "FrontierCloud ingress recovery only",
		"automatic TLS operation failed", "automatic Nginx TLS deployment pending",
		"public ingress upstream failed", "public media authorization failed", "verified media read interrupted":
	default:
		e.Message = "runtime diagnostic"
	}
	h.emit(e)
	return err
}

func (e *Event) read(a slog.Attr) bool {
	v := a.Value
	switch v.Kind() {
	case slog.KindString:
		switch a.Key {
		case "method":
			switch v.String() {
			case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE", "CONNECT":
				// Detach the method from net/http's complete request line.
				e.Method = strings.Clone(v.String())
			default:
				e.Method = "OTHER"
			}
		case "path":
			e.Route = safeRoute(v.String())
		case "error_type":
			switch v.String() {
			case "none", "cancelled", "timeout", "not_found", "permission", "already_exists", "internal",
				"connection_closed", "aborted", "short_body", "upstream_read", "downstream_write":
				e.ErrorType = v.String()
			}
		}
	case slog.KindBool:
		if a.Key == "range_requested" {
			e.RangeRequested = v.Bool()
		}
	case slog.KindInt64:
		if a.Key == "response_bytes" && v.Int64() >= 0 {
			e.ResponseBytes = v.Int64()
		}
		if a.Key == "status" && v.Int64() >= 100 && v.Int64() <= 599 {
			e.Status = int(v.Int64())
		}
	case slog.KindFloat64:
		const maxMS = float64(1<<63-1) / float64(time.Millisecond)
		if a.Key == "duration_ms" && v.Float64() >= 0 && v.Float64() <= maxMS {
			e.DurationMS = v.Float64()
		}
	}
	return true
}

// Keep common Gin templates intact. Collapse all other paths into fixed
// families even if a caller accidentally supplies a raw URL or capability.
func safeRoute(path string) string {
	switch path {
	case "/", "/health", "/health/live", "/health/ready", "/api/v1/health", "/metrics",
		"/api/v1/media/stream", "/api/v1/media/music/category", "/api/v1/media/metadata",
		"/api/v1/media/master-direct/:resource", "/internal/v1/media/:object", "/internal/v1/recordings/:recording":
		return path
	}
	for _, family := range [...]string{"/api/v1/media/admin/*", "/api/v1/media/*", "/api/v1/karaoke/*", "/internal/v1/*", "/static/*"} {
		if strings.HasPrefix(path, strings.TrimSuffix(family, "*")) {
			return family
		}
	}
	return "/unmatched"
}
