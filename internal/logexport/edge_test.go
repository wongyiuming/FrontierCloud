package logexport

import (
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/filelease"
)

const syslogHeader = "<190>Jan  4 00:00:01 fcedge: "

func TestEdgeAccessFields(t *testing.T) {
	for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE", "CONNECT", "OTHER"} {
		event, ok := edgeEvent(syslogHeader + method + " /api/v1/media/* 206 1.003 1234 1 1")
		if !ok || event.Time.IsZero() || event.Level != slog.LevelInfo || event.Component != "nginx" ||
			event.Message != "request_completed" || event.Route != "/api/v1/media/*" ||
			event.ResponseBytes != 1234 || !event.RangeRequested || event.Method != method || event.Status != 206 || event.DurationMS != 1003 || event.ErrorType != "" {
			t.Fatalf("unexpected edge event: %+v", event)
		}
	}
	if _, ok := edgeEvent("GET /other 200 0.000 0 0 1"); ok {
		t.Fatal("missing syslog tag accepted")
	}
	for _, invalid := range []string{
		"SECRET /other 200 0.000", "GET /api/v1/media/private 200 0.000",
		"GET /other?token=private 200 0.000", "GET /other 200 0.000 private",
		"GET /other 200", "GET /other 099 0.000", "GET /other 600 0.000",
		"GET /other 200 -1.000", "GET /other 200 NaN", "GET /other 200 1e2",
		"GET /other 200 0.0001", "GET /other 200 99999999999999.000",
	} {
		if _, ok := edgeEvent(syslogHeader + invalid + " 0 0 1"); ok {
			t.Fatalf("accepted invalid packet %q", invalid)
		}
	}
}

func TestEdgeTransferOutcome(t *testing.T) {
	for _, tc := range []struct {
		line, message, reason string
		level                 slog.Level
	}{
		{"206 1.000 1 1 0", "request_interrupted", "incomplete", slog.LevelInfo},
		{"499 0.001 0 0 0", "request_interrupted", "cancelled", slog.LevelInfo},
		{"502 0.004 0 0 1", "request_completed", "", slog.LevelError},
		{"200 0.004 0 0 1", "request_completed", "", slog.LevelInfo},
	} {
		got, ok := edgeEvent(syslogHeader + "GET /api/v1/media/stream " + tc.line)
		if !ok || got.Message != tc.message || got.ErrorType != tc.reason || got.Level != tc.level {
			t.Errorf("edge projection of %q: %+v", tc.line, got)
		}
	}
	for _, fields := range []string{"", "-1 0 0", "0 2 1", "1 0 SECRET", "1 1 1 SECRET", "1 1", "9223372036854775808 1 1"} {
		if _, ok := edgeEvent(syslogHeader + "GET /other 200 0.000 " + fields); ok {
			t.Errorf("accepted invalid fields %q", fields)
		}
	}
}

func TestEdgeSocketLifetime(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Compose edge requires Unix datagram sockets")
	}
	path := filepath.Join(t.TempDir(), "log.sock")
	addr := &net.UnixAddr{Name: path, Net: "unixgram"}
	stale, err := net.ListenUnixgram("unixgram", addr)
	if err != nil {
		t.Fatal(err)
	}
	stale.Close()
	events := make(chan Event, 4)
	emit := func(e Event) { events <- e }
	stop, err := ListenEdge(path, emit)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if info, err := os.Lstat(path); err != nil || info.Mode().Perm() != 0660 || info.Mode()&os.ModeSocket == 0 {
		t.Fatal("unexpected log socket mode", info, err)
	}
	if closeOther, err := ListenEdge(path, emit); !errors.Is(err, filelease.ErrBusy) {
		if closeOther != nil {
			closeOther()
		}
		t.Fatal("concurrent listener did not respect the lease", err)
	}
	client, err := net.DialUnix("unixgram", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	// Truncating the oversized packet at the buffer boundary would leave a
	// valid event. Reject the whole packet before parsing it.
	first := syslogHeader + "GET /other 200 0.000 0 0 1"
	for _, packet := range []string{
		strings.Repeat("x", 129-len(first)) + first + " trailing data",
		syslogHeader + "GET /private 200 0.001 0 0 1",
		syslogHeader + "POST /internal/v1/media/* 502 0.007 7 0 1",
	} {
		if _, err = client.Write([]byte(packet)); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case e := <-events:
		if e.Method != "POST" || e.Route != "/internal/v1/media/*" || e.Status != 502 || e.DurationMS != 7 {
			t.Fatalf("unexpected socket event: %+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event from the live listener")
	}
	stop()
	if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("socket left behind", err)
	}
	restart, err := ListenEdge(path, emit)
	if err != nil {
		t.Fatal(err)
	}
	defer restart()
	stop()
	if _, err = os.Lstat(path); err != nil {
		t.Fatal("previous cleanup removed the new socket", err)
	}
}

func TestEdgeRefusesUnexpectedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.sock")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if stop, err := ListenEdge(path, func(Event) {}); err == nil {
		stop()
		t.Fatal("regular file replaced with socket")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatal("unexpected file removed or modified", err)
	}
}
