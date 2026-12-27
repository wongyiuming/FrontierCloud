package logexport

import (
	"errors"
	"log/slog"
	"math"
	"unicode/utf8"

	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	logsv1 "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcev1 "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func stringValue(s string) *commonv1.AnyValue {
	return &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: s}}
}

func textAttr(key, value string) *commonv1.KeyValue {
	return &commonv1.KeyValue{Key: key, Value: stringValue(value)}
}

func intAttr(key string, value int64) *commonv1.KeyValue {
	return &commonv1.KeyValue{Key: key, Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_IntValue{IntValue: value}}}
}

func marshalBatch(events []Event, role, instance string) ([]byte, error) {
	attrs := []*commonv1.KeyValue{
		textAttr("service.name", "frontiercloud"),
		textAttr("frontiercloud.role", role),
	}
	if instance != "" {
		attrs = append(attrs, textAttr("service.instance.id", instance))
	}
	records := make([]*logsv1.LogRecord, len(events))
	for i, event := range events {
		records[i] = logRecord(event)
	}
	// LogsData and ExportLogsServiceRequest both encode resource_logs as
	// repeated field 1. Using LogsData avoids the collector's gRPC stubs.
	return proto.Marshal(&logsv1.LogsData{ResourceLogs: []*logsv1.ResourceLogs{{
		Resource: &resourcev1.Resource{Attributes: attrs},
		ScopeLogs: []*logsv1.ScopeLogs{{
			Scope:      &commonv1.InstrumentationScope{Name: "frontiercloud"},
			LogRecords: records,
		}},
	}}})
}

func logRecord(event Event) *logsv1.LogRecord {
	attrs := []*commonv1.KeyValue{textAttr("component", event.Component)}
	if event.Method != "" {
		attrs = append(attrs, textAttr("http.request.method", event.Method))
	}
	if event.Route != "" {
		attrs = append(attrs, textAttr("http.route", event.Route))
	}
	if event.Status != 0 {
		attrs = append(attrs, intAttr("http.response.status_code", int64(event.Status)))
	}
	if event.Status != 0 || event.DurationMS != 0 {
		attrs = append(attrs, &commonv1.KeyValue{Key: "duration_ms", Value: &commonv1.AnyValue{
			Value: &commonv1.AnyValue_DoubleValue{DoubleValue: event.DurationMS},
		}})
	}
	if event.Status != 0 {
		attrs = append(attrs, intAttr("http.response.body.size", event.ResponseBytes), &commonv1.KeyValue{Key: "frontiercloud.range_requested", Value: &commonv1.AnyValue{
			Value: &commonv1.AnyValue_BoolValue{BoolValue: event.RangeRequested},
		}})
	}
	if event.FailedAttempts > 0 {
		attrs = append(attrs, intAttr("frontiercloud.failed_attempts", event.FailedAttempts))
	}
	if event.Dropped > 0 {
		attrs = append(attrs, intAttr("frontiercloud.dropped", event.Dropped))
	}
	if event.Direction != "" {
		attrs = append(attrs, textAttr("frontiercloud.direction", event.Direction))
	}
	if event.Mode != "" {
		attrs = append(attrs, textAttr("frontiercloud.mode", event.Mode))
	}
	if event.Stage != "" {
		attrs = append(attrs, textAttr("frontiercloud.stage", event.Stage))
	}
	if event.ErrorType != "" {
		attrs = append(attrs, textAttr("error.type", event.ErrorType))
	}
	// slog and OTLP use the same four-step severity bands, with INFO at
	// 0 and 9 respectively. Clamp custom levels before adding the offset.
	const info = slog.Level(logsv1.SeverityNumber_SEVERITY_NUMBER_INFO)
	const lowest = slog.Level(logsv1.SeverityNumber_SEVERITY_NUMBER_TRACE) - info
	const highest = slog.Level(logsv1.SeverityNumber_SEVERITY_NUMBER_FATAL4) - info
	level := min(max(event.Level, lowest), highest)
	return &logsv1.LogRecord{
		TimeUnixNano:   uint64(max(event.Time.UnixNano(), 0)),
		SeverityNumber: logsv1.SeverityNumber(level + info),
		SeverityText:   event.Level.String(),
		Body:           stringValue(event.Message),
		Attributes:     attrs,
	}
}

var errInvalidResponse = errors.New("invalid OTLP log response")

// partialRejected reads ExportLogsServiceResponse.partial_success (field 1).
// An empty protobuf response means full success. Never echo collector text.
func partialRejected(data []byte) (int64, error) {
	var rejected int64
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 || !num.IsValid() {
			return 0, errInvalidResponse
		}
		data = data[n:]
		if num == 1 {
			partial, m := protowire.ConsumeBytes(data)
			if typ != protowire.BytesType || m < 0 || !readPartialSuccess(partial, &rejected) {
				return 0, errInvalidResponse
			}
			n = m
		} else {
			n = protowire.ConsumeFieldValue(num, typ, data)
			if n < 0 {
				return 0, errInvalidResponse
			}
		}
		data = data[n:]
	}
	return rejected, nil
}

func readPartialSuccess(data []byte, rejected *int64) bool {
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 || !num.IsValid() {
			return false
		}
		data = data[n:]
		switch num {
		case 1: // rejected_log_records
			count, m := protowire.ConsumeVarint(data)
			if typ != protowire.VarintType || m < 0 || count > math.MaxInt64 {
				return false
			}
			*rejected = int64(count)
			n = m
		case 2: // error_message
			message, m := protowire.ConsumeBytes(data)
			if typ != protowire.BytesType || m < 0 || !utf8.Valid(message) {
				return false
			}
			n = m
		default:
			n = protowire.ConsumeFieldValue(num, typ, data)
			if n < 0 {
				return false
			}
		}
		data = data[n:]
	}
	return true
}
