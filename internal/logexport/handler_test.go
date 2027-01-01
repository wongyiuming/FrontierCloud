package logexport

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"math"
	"strings"
	"testing"
	"time"
)

func TestHandlerRequestCompleted(t *testing.T) {
	var local bytes.Buffer
	var events []Event
	h := Handler(slog.NewJSONHandler(&local, nil), func(e Event) { events = append(events, e) })
	logger := slog.New(h)
	logger.Debug("below local level")
	logger.Info("request_completed", "method", "GET", "path", "/api/v1/media/master-direct/:resource",
		"status", 206, "duration_ms", 1.25, "client_ip", "private IP", "request_id", "private ID",
		"trace_id", "private trace", "authorization", "private key")
	if len(events) != 1 || events[0].Time.IsZero() {
		t.Fatalf("unexpected events: %+v", events)
	}
	want := Event{Time: events[0].Time, Level: slog.LevelInfo, Component: "web", Message: "request_completed",
		Method: "GET", Route: "/api/v1/media/master-direct/:resource", Status: 206, DurationMS: 1.25}
	if events[0] != want || !strings.Contains(local.String(), "private key") {
		t.Fatalf("unexpected projection or local record: %+v %s", events[0], local.String())
	}
}

func TestHandlerRedaction(t *testing.T) {
	var got Event
	logger := slog.New(Handler(slog.NewJSONHandler(io.Discard, nil), func(e Event) { got = e }))
	for _, tc := range []struct {
		message, path, category, wantMessage, wantRoute, wantCategory string
	}{
		{"request failed", "/internal/v1/media/secret?key=secret", "permission", "request failed", "/internal/v1/*", "permission"},
		{"request panic", "/secret", "secret", "request panic", "/unmatched", ""},
		{"request_completed", "/api/v1/media/admin/secret", "secret", "request_completed", "/api/v1/media/admin/*", ""},
		{"FrontierCloud stopped", "/secret", "timeout", "FrontierCloud stopped", "", "timeout"},
		{"FrontierCloud Go runtime started", "/secret", "", "FrontierCloud Go runtime started", "", ""},
		{"FrontierCloud ingress recovery only", "/secret", "", "FrontierCloud ingress recovery only", "", ""},
		{"unknown secret message", "/secret", "secret", "runtime diagnostic", "", ""},
	} {
		logger.Error(tc.message, "path", tc.path, "address", "secret", "component", "secret",
			"error_type", tc.category, "error", errors.New("secret"), "status", 999,
			"method", "secret", "duration_ms", math.Inf(1), slog.Group("nested", "status", 200))
		want := Event{Time: got.Time, Level: slog.LevelError, Component: "web", Message: tc.wantMessage,
			Route: tc.wantRoute, ErrorType: tc.wantCategory}
		if tc.message == "request_completed" {
			want.Method = "OTHER"
		}
		if got != want {
			t.Errorf("%s: unexpected event %+v", tc.message, got)
		}
	}
}

func TestHandlerDerivedLoggersKeepLocalSemantics(t *testing.T) {
	var local, direct bytes.Buffer
	var events []Event
	root := Handler(slog.NewJSONHandler(&local, nil), func(e Event) { events = append(events, e) })
	log := func(h slog.Handler) {
		t.Helper()
		child := h.WithAttrs([]slog.Attr{slog.String("method", "HEAD")}).WithGroup("nested").
			WithAttrs([]slog.Attr{slog.String("method", "DELETE"), slog.String("cookie", "private")})
		r := slog.NewRecord(time.Unix(123, 0), slog.LevelInfo, "request_completed", 0)
		r.Add("status", 204)
		for _, handler := range []slog.Handler{child, h.WithGroup("")} {
			if err := handler.Handle(t.Context(), r); err != nil {
				t.Fatal(err)
			}
		}
	}
	log(root)
	log(slog.NewJSONHandler(&direct, nil))
	if local.String() != direct.String() {
		t.Fatalf("local output changed: %s vs %s", local.String(), direct.String())
	}
	if len(events) != 2 || events[0].Method != "HEAD" || events[0].Status != 0 ||
		events[1].Method != "" || events[1].Status != 204 {
		t.Fatalf("nested or sibling attributes leaked: %+v", events)
	}
}

type countedValue int

func (v *countedValue) LogValue() slog.Value {
	*v += 1
	return slog.StringValue("GET")
}

func TestHandlerLeavesLazyValuesAndErrorsToLocal(t *testing.T) {
	var buffer bytes.Buffer
	var method countedValue
	var got Event
	h := Handler(slog.NewTextHandler(io.MultiWriter(&buffer, failingWriter{}), nil), func(e Event) { got = e })
	r := slog.NewRecord(time.Now(), slog.LevelInfo, "request_completed", 0)
	r.Add("method", &method, "status", 200)
	if err := h.Handle(t.Context(), r); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("lost local error: %v", err)
	}
	if method != 1 || got.Method != "" || got.Status != 200 || !strings.Contains(buffer.String(), "method=GET") {
		t.Fatalf("unexpected lazy value evaluation: count=%d event=%+v local=%s", method, got, buffer.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrShortWrite }

func TestHandlerInterruption(t *testing.T) {
	var got Event
	logger := slog.New(Handler(slog.NewJSONHandler(io.Discard, nil), func(e Event) { got = e }))
	for _, message := range []string{"request_interrupted", "public ingress response interrupted"} {
		logger.Warn(message, "method", "GET", "path", "/internal/v1/media/:object", "status", 206, "response_bytes", 13, "range_requested", true, "error_type", "upstream_read", "range", "private")
		want := Event{Time: got.Time, Component: "web", Level: slog.LevelWarn, Message: message, Method: "GET", Route: "/internal/v1/media/:object", Status: 206, ResponseBytes: 13, RangeRequested: true, ErrorType: "upstream_read"}
		if got != want {
			t.Fatalf("unexpected interruption %+v", got)
		}
	}
}

func TestHandlerOperationalDiagnostics(t *testing.T) {
	var got Event
	logger := slog.New(Handler(slog.NewJSONHandler(io.Discard, nil), func(e Event) { got = e }))
	logger.Warn("account deletion deferred", "error_type", "recording_usage_mismatch", "user_id", "PRIVATE")
	if got.Message != "account deletion deferred" || got.ErrorType != "recording_usage_mismatch" || strings.Contains(logRecord(got).String(), "PRIVATE") {
		t.Fatal("missing or unsafe account cleanup diagnostic", got)
	}
	logger.Warn("automatic TLS status changed", "error_type", "serving_edge_pending", "stage", "DEGRADED", "hostname", "PRIVATE")
	if got.Stage != "DEGRADED" || got.ErrorType != "serving_edge_pending" || strings.Contains(logRecord(got).String(), "PRIVATE") {
		t.Fatal("missing or unsafe TLS diagnostic", got)
	}
	for _, reason := range []string{"connection", "dns", "tls", "protocol", "unavailable", "rate_limited", "conflict"} {
		logger.Warn("node control probe failed", "error_type", reason, "direction", "downstream", "mode", "Direct", "relationship_id", "PRIVATE", "url", "PRIVATE")
		record := logRecord(got)
		attrs := wireAttrs(t, record.Attributes)
		if record.Body.GetStringValue() != "node control probe failed" || attrs["frontiercloud.direction"].GetStringValue() != "downstream" || attrs["frontiercloud.mode"].GetStringValue() != "Direct" || attrs["error.type"].GetStringValue() != reason || strings.Contains(record.String(), "PRIVATE") {
			t.Fatalf("unexpected control projection %+v", record)
		}
	}
	for _, message := range []string{"Storage host IP policy sync recovered", "node control probe recovered", "admin audit write failed", "upload stage cleanup deferred", "recording expiry deferred", "IP edge policy publication deferred"} {
		logger.Warn(message, "direction", "PRIVATE", "mode", "PRIVATE", "error_type", "PRIVATE", "stage", "PRIVATE", "cause", "PRIVATE", "action", "PRIVATE")
		if got.Message != message || strings.Contains(logRecord(got).String(), "PRIVATE") {
			t.Fatalf("lost or unsafe diagnostic %+v", got)
		}
	}
	logger.Warn("public ingress upstream failed", "stage", "dial", "cause", "refused", "address", "PRIVATE")
	if got.ErrorType != "refused" || wireAttrs(t, logRecord(got).Attributes)["frontiercloud.stage"].GetStringValue() != "dial" {
		t.Fatalf("missing ingress failure category %+v", got)
	}
	for _, path := range []string{"/api/v1/media/catalog/media", "/api/v1/media/playback", "/internal/v1/heartbeat", "/internal/v1/host-ip-policy", "/internal/v1/host-port-observation", "/internal/v1/certificate"} {
		if safeRoute(path) != path || strings.Contains(safeRoute(path+"?key=PRIVATE"), "PRIVATE") {
			t.Fatal(path)
		}
	}
}

func TestOperationalCountersStayOnTheirEvents(t *testing.T) {
	var got Event
	logger := slog.New(Handler(slog.NewJSONHandler(io.Discard, nil), func(e Event) { got = e }))
	for _, tc := range []struct {
		message, key    string
		value           any
		probes, dropped int64
	}{
		{"node control probe failed", "failed_attempts", 1, 1, 0},
		{"node control probe recovered", "failed_attempts", 113, 113, 0},
		{"peer revocation acknowledged", "failed_attempts", 8, 8, 0},
		{"Host observation delivery failed", "count", 2, 0, 2},
		{"Host observation receiver disconnected", "dropped", 5, 0, 5},
		{"Host observation delivery recovered", "dropped", 6, 0, 6},
		{"Host observation delivery recovered", "failed_attempts", 31, 0, 0},
		{"node control probe recovered", "failed_attempts", "PRIVATE", 0, 0},
		{"request_completed", "count", 12345, 0, 0},
		{"Host observation delivery failed", "count", -1, 0, 0},
	} {
		logger.Info(tc.message, tc.key, tc.value, "relationship_id", "PRIVATE")
		record := logRecord(got)
		attrs := wireAttrs(t, record.Attributes)
		if record.Body.GetStringValue() != tc.message || attrs["frontiercloud.failed_attempts"].GetIntValue() != tc.probes || attrs["frontiercloud.dropped"].GetIntValue() != tc.dropped || strings.Contains(record.String(), "PRIVATE") {
			t.Fatalf("unsafe control counters: %+v", record)
		}
	}
}
