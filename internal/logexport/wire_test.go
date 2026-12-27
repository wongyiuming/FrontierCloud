package logexport

import (
	"log/slog"
	"math"
	"testing"
	"time"

	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	logsv1 "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func wireAttrs(t *testing.T, attrs []*commonv1.KeyValue) map[string]*commonv1.AnyValue {
	t.Helper()
	values := make(map[string]*commonv1.AnyValue)
	for _, attr := range attrs {
		if _, exists := values[attr.Key]; exists || attr.Value == nil {
			t.Fatalf("invalid or duplicate attribute %q", attr.Key)
		}
		values[attr.Key] = attr.Value
	}
	return values
}

func TestMarshalBatch(t *testing.T) {
	at := time.Unix(1700000000, 123456789)
	events := []Event{
		{Component: "web", Message: "FrontierCloud stopped", Level: slog.LevelInfo, Time: at},
		{Component: "nginx", Message: "request_completed", Level: slog.LevelError, Time: at.Add(time.Second),
			Method: "GET", Route: "/health", Status: 504, DurationMS: 250.25, ErrorType: "timeout", ResponseBytes: 123, RangeRequested: true},
	}
	for _, instance := range []string{"", "test-node"} {
		data, err := marshalBatch(events, "master", instance)
		if err != nil {
			t.Fatal(err)
		}
		var batch logsv1.LogsData
		if err := proto.Unmarshal(data, &batch); err != nil {
			t.Fatal(err)
		}
		if len(batch.ResourceLogs) != 1 || len(batch.ResourceLogs[0].ScopeLogs) != 1 {
			t.Fatal("expected one resource and scope")
		}
		resource := batch.ResourceLogs[0]
		attrs := wireAttrs(t, resource.Resource.Attributes)
		id, present := attrs["service.instance.id"]
		if attrs["service.name"].GetStringValue() != "frontiercloud" || attrs["frontiercloud.role"].GetStringValue() != "master" ||
			present != (instance != "") || id.GetStringValue() != instance {
			t.Fatalf("unexpected resource attributes: %v", attrs)
		}

		records := resource.ScopeLogs[0].LogRecords
		if len(records) != len(events) {
			t.Fatalf("got %d records", len(records))
		}
		for i, record := range records {
			if record.TimeUnixNano != uint64(events[i].Time.UnixNano()) || record.Body.GetStringValue() != events[i].Message ||
				record.SeverityText != events[i].Level.String() {
				t.Fatalf("unexpected record %d: %v", i, record)
			}
		}
		runtime := wireAttrs(t, records[0].Attributes)
		if len(runtime) != 1 || runtime["component"].GetStringValue() != "web" {
			t.Fatalf("unexpected runtime attributes: %v", runtime)
		}
		request := wireAttrs(t, records[1].Attributes)
		if len(request) != 8 || request["http.response.body.size"].GetIntValue() != 123 || !request["frontiercloud.range_requested"].GetBoolValue() || request["component"].GetStringValue() != "nginx" || request["http.request.method"].GetStringValue() != "GET" ||
			request["http.route"].GetStringValue() != "/health" || request["http.response.status_code"].GetIntValue() != 504 ||
			request["duration_ms"].GetDoubleValue() != 250.25 || request["error.type"].GetStringValue() != "timeout" {
			t.Fatalf("unexpected request attributes: %v", request)
		}
	}
}

func TestWireSeverity(t *testing.T) {
	for level, want := range map[slog.Level]logsv1.SeverityNumber{
		-20:             logsv1.SeverityNumber_SEVERITY_NUMBER_TRACE,
		slog.LevelDebug: logsv1.SeverityNumber_SEVERITY_NUMBER_DEBUG,
		slog.LevelInfo:  logsv1.SeverityNumber_SEVERITY_NUMBER_INFO,
		slog.LevelWarn:  logsv1.SeverityNumber_SEVERITY_NUMBER_WARN,
		slog.LevelError: logsv1.SeverityNumber_SEVERITY_NUMBER_ERROR,
		12:              logsv1.SeverityNumber_SEVERITY_NUMBER_FATAL,
		30:              logsv1.SeverityNumber_SEVERITY_NUMBER_FATAL4,
	} {
		if got := logRecord(Event{Level: level}).SeverityNumber; got != want {
			t.Errorf("%s severity = %v, want %v", level, got, want)
		}
	}
}

func TestPartialRejected(t *testing.T) {
	wrap := func(partial []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, 1, protowire.BytesType), partial)
	}
	warning := protowire.AppendString(protowire.AppendTag(nil, 2, protowire.BytesType), "private collector text")
	count := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 300)
	unknown := protowire.AppendFixed32(protowire.AppendTag(nil, 7, protowire.Fixed32Type), 12)
	for _, test := range []struct {
		data []byte
		want int64
	}{
		{nil, 0},
		{wrap(nil), 0},
		{wrap(warning), 0},
		{wrap(count), 300},
		{append(unknown, wrap(append(append(count, unknown...), warning...))...), 300},
	} {
		if got, err := partialRejected(test.data); err != nil || got != test.want {
			t.Errorf("got (%d, %v), want (%d, nil)", got, err, test.want)
		}
	}
	for i, data := range [][]byte{
		{0}, {8, 1}, {10, 3, 8, 1}, {24, 0x80},
		wrap([]byte{0}), wrap([]byte{10, 0}), wrap([]byte{8, 0x80}),
		wrap(protowire.AppendVarint([]byte{8}, math.MaxUint64)),
		wrap([]byte{16, 1}), wrap([]byte{18, 1, 0xff}), wrap([]byte{24, 0x80}),
		wrap(append(warning, 8)), append(wrap(count), 0),
	} {
		if got, err := partialRejected(data); got != 0 || err != errInvalidResponse {
			t.Errorf("malformed response %d must fail with a fixed, data-free error", i)
		}
	}
}
