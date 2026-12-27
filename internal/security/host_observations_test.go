package security

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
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
		done <- receiveHostObservations(t.Context(), reader, func(_ context.Context, _ string, _ netip.Addr, port uint16) error {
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
