package logexport

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	logsv1 "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestExporterConfiguration(t *testing.T) {
	if e, err := Start("", "", "invalid", "", "", nil); e != nil || err != nil {
		t.Fatal("disabled export must not read credentials")
	}
	dir := t.TempDir()
	for _, endpoint := range []string{
		"http://localhost", "https:///logs", "https://private@localhost/logs",
		"https://localhost/?private", "https://localhost/?", "https://localhost/#private", "https://localhost/#",
	} {
		e, err := Start(endpoint, dir, "", "master", "", slog.Default())
		if e != nil {
			e.Close(nil)
		}
		if e != nil || err == nil || strings.Contains(err.Error(), "private") {
			t.Error("unsafe endpoint accepted or disclosed")
		}
	}
	if e, err := Start("https://localhost/logs", dir, "private=%XX", "master", "", slog.Default()); e != nil || err == nil || strings.Contains(err.Error(), "private") {
		t.Error("bad credentials accepted or disclosed")
	}
}

func TestExporterHeaders(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "otlp_logs_headers")
	const encoded = "authorization=Bearer%20a+b%2Bc%3D%2C%25, X-Test=%2520"
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, inline := range []string{encoded, ""} {
		if inline == "" {
			write(encoded + "\r\n")
		}
		h, err := headers(dir, inline)
		if err != nil || h.Get("Authorization") != "Bearer a+b+c=,%" || h.Get("X-Test") != "%20" {
			t.Error("credentials must be percent-decoded exactly once and preserve literal plus")
		}
	}
	if _, err := headers(dir, encoded); err == nil {
		t.Error("ambiguous credential sources accepted")
	}
	limit := "X=" + strings.Repeat("a", 8192-2)
	write(limit)
	if _, err := headers(dir, ""); err != nil {
		t.Fatal("valid header file at limit rejected")
	}
	for _, invalid := range []string{"", " \r\n", limit + "x"} {
		write(invalid)
		if _, err := headers(dir, ""); err == nil {
			t.Error("empty or oversized header file accepted")
		}
	}
	for _, invalid := range []string{
		limit + "x", "Missing", "X=", "X=1,x=2", "X=%0D%0AInjected:1", "Bad Name=v",
		"Host=x", "Content-Type=x", "Transfer-Encoding=x", "Connection=x", "Proxy-Authorization=x",
	} {
		if _, err := parseHeaders(invalid); err == nil {
			t.Error("invalid inline headers accepted")
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "other")
	if err := os.WriteFile(target, []byte(encoded), 0600); err != nil {
		t.Fatal(err)
	}
	if os.Symlink(target, path) == nil {
		if _, err := headers(dir, ""); err == nil {
			t.Error("linked credential file accepted")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := headers(dir, ""); err == nil {
		t.Error("non-regular credential file accepted")
	}
}

// Start supplies the real policy. Stop its worker before using a separate
// client that trusts only the loopback server's test certificate.
func testReceiver(t *testing.T, handle http.HandlerFunc) *Exporter {
	t.Helper()
	server := httptest.NewTLSServer(handle)
	t.Cleanup(server.Close)
	e, err := Start(server.URL+"/v1/logs", t.TempDir(), "Authorization=Bearer%20fixture", "master", "", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	e.Close(nil)
	client := *e.client
	client.Transport = server.Client().Transport
	return &Exporter{endpoint: e.endpoint, headers: e.headers, role: e.role, client: &client, local: e.local,
		queue: e.queue, stop: make(chan struct{}), done: make(chan struct{})}
}

func receivedRecords(t *testing.T, r *http.Request) []*logsv1.LogRecord {
	t.Helper()
	if r.TLS == nil || r.Method != http.MethodPost || r.URL.Path != "/v1/logs" ||
		r.Header.Get("Content-Type") != "application/x-protobuf" || r.Header.Get("Authorization") != "Bearer fixture" {
		t.Error("incorrect OTLP request")
	}
	data, err := io.ReadAll(r.Body)
	var logs logsv1.LogsData
	if err != nil || proto.Unmarshal(data, &logs) != nil || len(logs.ResourceLogs) != 1 ||
		len(logs.ResourceLogs[0].ScopeLogs) != 1 || strings.Contains(string(data), "Bearer fixture") {
		t.Error("invalid OTLP message or embedded credentials")
		return nil
	}
	return logs.ResourceLogs[0].ScopeLogs[0].LogRecords
}

func TestExporterPartialSuccess(t *testing.T) {
	var calls atomic.Int32
	e := testReceiver(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		records := receivedRecords(t, r)
		if len(records) != 2 || records[0].Body.GetStringValue() != "request_completed" || records[1].Body.GetStringValue() != "request failed" {
			t.Error("unexpected OTLP batch")
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.Write([]byte{10, 2, 8, 1}) // partial_success.rejected_log_records = 1
	})
	e.flush(t.Context(), []Event{{Component: "nginx", Message: "request_completed"}, {Component: "web", Message: "request failed"}}, true)
	if calls.Load() != 1 || e.rejected != 1 || e.lastFailure != "partial_success" {
		t.Fatal("partial success must count only rejected records and never replay")
	}
}

func TestExporterResponses(t *testing.T) {
	// Valid unknown protobuf fields distinguish the response size limit from parse errors.
	atLimit := protowire.AppendBytes([]byte{18}, make([]byte, (64<<10)-4))
	for _, tc := range []struct {
		status  int
		body    []byte
		dropped int
		retry   bool
	}{
		{200, nil, 0, false}, {200, atLimit, 0, false}, {200, append(atLimit, 24, 1), 2, false},
		{200, []byte{10}, 2, false}, {200, []byte{10, 2, 8, 3}, 2, false},
		{307, nil, 2, false}, {401, nil, 2, false}, {500, nil, 2, false},
		{429, nil, 2, true}, {502, nil, 2, true}, {503, nil, 2, true}, {504, nil, 2, true},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			e := testReceiver(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/logs" {
					t.Errorf("redirect followed, authorization present = %t", r.Header.Get("Authorization") != "")
					return
				}
				if tc.status == 307 {
					w.Header().Set("Location", "/redirect")
				}
				w.WriteHeader(tc.status)
				w.Write(tc.body)
			})
			if n, retry, _ := e.post(t.Context(), []byte{10, 0}, 2); n != tc.dropped || retry != tc.retry {
				t.Errorf("got (%d, %v), want (%d, %v)", n, retry, tc.dropped, tc.retry)
			}
		})
	}
}

func TestExporterQueueAndShutdown(t *testing.T) {
	var calls, delivered atomic.Int32
	e := testReceiver(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		delivered.Add(int32(len(receivedRecords(t, r))))
		w.WriteHeader(http.StatusOK)
	})
	// Hold the worker back to fill the real queue deterministically.
	filled := make(chan struct{})
	go func() {
		for range 257 {
			e.Emit(Event{Component: "web", Message: "runtime diagnostic"})
		}
		close(filled)
	}()
	select {
	case <-filled:
	case <-time.After(2 * time.Second):
		t.Fatal("Emit blocked on a full queue")
	}
	if len(e.queue) != 256 || e.queueFull.Load() != 1 {
		t.Fatal("overflow must drop the excess event")
	}
	<-e.queue // leave one incomplete batch for the shutdown flush
	ctx, cancel := context.WithCancel(t.Context())
	e.cancel = cancel
	go e.run(ctx)
	e.Close(nil)
	e.Close(nil)
	if len(e.queue) != 0 || calls.Load() != 4 || delivered.Load() != 255 {
		t.Fatalf("shutdown left %d queued, sent %d records in %d batches", len(e.queue), delivered.Load(), calls.Load())
	}
}

func TestExporterTerminalFailure(t *testing.T) {
	var delivered atomic.Int32
	e := testReceiver(t, func(w http.ResponseWriter, r *http.Request) {
		records := receivedRecords(t, r)
		if len(records) != 1 || records[0].Body.GetStringValue() != "FrontierCloud stopped" ||
			records[0].SeverityNumber != logsv1.SeverityNumber_SEVERITY_NUMBER_ERROR {
			t.Error("missing terminal error before shutdown")
			return
		}
		for _, field := range records[0].Attributes {
			if field.Key == "error.type" && field.Value.GetStringValue() == "permission" {
				delivered.Add(1)
			}
		}
		if strings.Contains(records[0].String(), "private-path") {
			t.Error("raw terminal error escaped")
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	e.cancel = cancel
	go e.run(ctx)
	e.Close(&os.PathError{Op: "open", Path: "private-path", Err: os.ErrPermission})
	e.Close(os.ErrPermission)
	if delivered.Load() != 1 {
		t.Fatal("expected one classified error in the final batch")
	}
}

func TestExportDropDiagnostics(t *testing.T) {
	e := testReceiver(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "PRIVATE receiver diagnostic", http.StatusUnauthorized)
	})
	var log bytes.Buffer
	e.local = slog.New(slog.NewTextHandler(&log, nil))
	e.flush(t.Context(), []Event{{Component: "web", Message: "request_completed"}}, true)
	e.queueFull.Add(2)
	e.reportDrops()
	got := log.String()
	if !strings.Contains(got, "count=3 queue_full=2 last_delivery_failure=http_401") || strings.Contains(got, "PRIVATE") || strings.Contains(got, "fixture") || e.rejected != 0 || e.queueFull.Load() != 0 || e.lastFailure != "" {
		t.Fatalf("unsafe or inaccurate delivery diagnostic %q", got)
	}
}

func TestBlockedCollectorNeverBlocksProducers(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var once sync.Once
	var sent atomic.Int32
	e := testReceiver(t, func(w http.ResponseWriter, r *http.Request) {
		sent.Add(int32(len(receivedRecords(t, r))))
		once.Do(func() { close(started) })
		<-release
		w.WriteHeader(http.StatusOK)
	})
	ctx, cancel := context.WithCancel(t.Context())
	e.cancel = cancel
	go e.run(ctx)
	defer e.Close(nil)
	defer unblock()
	for range batchSize {
		e.Emit(Event{Message: "request_completed", Component: "web"})
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no batch in flight")
	}
	filled := make(chan struct{})
	go func() {
		for range 257 {
			e.Emit(Event{Message: "request_completed", Component: "web"})
		}
		close(filled)
	}()
	select {
	case <-filled:
	case <-time.After(time.Second):
		t.Fatal("producer stalled behind the receiver")
	}
	if len(e.queue) != 256 || e.queueFull.Load() != 1 {
		t.Fatal("incorrect queue bound during a stalled delivery")
	}
	unblock()
	e.Close(nil)
	if sent.Load() != batchSize+256 {
		t.Fatalf("unexpected delivery count after recovery: %d", sent.Load())
	}
}
