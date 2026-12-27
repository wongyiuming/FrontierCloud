package security

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestFailedDeliveryDoesNotDisconnectObservationSocket(t *testing.T) {
	reader, writer := net.Pipe()
	defer reader.Close()
	defer writer.Close()
	deadline := time.Now().Add(2 * time.Second)
	reader.SetDeadline(deadline)
	writer.SetDeadline(deadline)
	var ports []uint16
	done := make(chan error, 1)
	go func() {
		defer reader.Close()
		var delivery observationDelivery
		done <- delivery.receive(t.Context(), reader, func(_ context.Context, _ string, _ netip.Addr, port uint16) error {
			ports = append(ports, port)
			if len(ports) == 1 {
				return context.DeadlineExceeded
			}
			return nil
		})
	}()
	for _, message := range []string{
		`{"source":"198.51.100.15","protocol":"tcp","port":1001}`,
		`{"source":"198.51.100.15","protocol":"tcp","port":1002}`,
	} {
		if _, err := io.WriteString(writer, message); err != nil {
			t.Fatal(err)
		}
	}
	writer.Close()
	if err := <-done; !errors.Is(err, io.EOF) || len(ports) != 2 || ports[0] != 1001 || ports[1] != 1002 {
		t.Fatal(err, ports)
	}
}

func TestObservationDeliveryAccountingSurvivesReconnect(t *testing.T) {
	var log bytes.Buffer
	old := slog.Default()
	defer slog.SetDefault(old)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	var delivery observationDelivery
	calls := 0
	record := func(context.Context, string, netip.Addr, uint16) error {
		calls++
		if calls <= 3 {
			return context.DeadlineExceeded
		}
		return nil
	}
	for range 2 {
		reader, writer := net.Pipe()
		deadline := time.Now().Add(2 * time.Second)
		reader.SetDeadline(deadline)
		writer.SetDeadline(deadline)
		done := make(chan error, 1)
		go func() {
			defer reader.Close()
			done <- delivery.receive(t.Context(), reader, record)
		}()
		for range 2 {
			if _, err := io.WriteString(writer, `{"source":"198.51.100.15","protocol":"tcp","port":1001}`); err != nil {
				writer.Close()
				t.Fatal(err)
			}
		}
		writer.Close()
		if err := <-done; !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
	}
	output := log.String()
	if calls != 4 || delivery.dropped != 0 || strings.Count(output, "Host observation delivery failed") != 1 ||
		strings.Count(output, "Host observation delivery recovered") != 1 || !strings.Contains(output, `"dropped":3`) || strings.Contains(output, "198.51.100.15") {
		t.Fatalf("unexpected delivery accounting across reconnects: %s", output)
	}
}
