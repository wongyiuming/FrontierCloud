//go:build linux

package hostsecurity

import (
	"context"
	"encoding/binary"
	"errors"
	"net/netip"
	"testing"
	"time"
)

func detectorPacket(sequence uint32) NFLogPacket {
	data := make([]byte, 40)
	data[0], data[9] = 0x45, 6
	binary.BigEndian.PutUint16(data[2:4], uint16(len(data)))
	copy(data[12:16], []byte{192, 0, 2, 3})
	copy(data[16:20], []byte{198, 51, 100, 1})
	binary.BigEndian.PutUint16(data[20:22], 1234)
	binary.BigEndian.PutUint16(data[22:24], 22)
	binary.BigEndian.PutUint32(data[24:28], sequence)
	data[32], data[33] = 0x50, 2
	return NFLogPacket{InputInterface: 7, Payload: data}
}

func TestHTTPSConnectionDoesNotRequireLiveListener(t *testing.T) {
	d := NewPortDetector(NewExposureMonitor(time.Minute), NewAttemptDeduplicator(time.Minute, 10),
		func(context.Context) (Exposure, error) { t.Fatal("unexpected refresh"); return Exposure{}, nil },
		func(context.Context, netip.Addr) (bool, error) { t.Fatal("unexpected trust check"); return false, nil },
		func(context.Context, netip.Addr, uint16) error { t.Fatal("unexpected strike"); return nil }, nil, nil)
	for _, seq := range []uint32{1, 2} {
		p := detectorPacket(seq)
		binary.BigEndian.PutUint16(p.Payload[22:24], 443)
		if err := d.Observe(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPortDetectorRechecksExposureAndDeduplicates(t *testing.T) {
	ctx, now := context.Background(), time.Unix(1000, 0)
	monitor := NewExposureMonitor(time.Minute)
	monitor.Update(now, Exposure{}, nil)
	current := Exposure{listeners: []Listener{{Protocol: "tcp", Address: netip.IPv4Unspecified(), Port: 22}}}
	var records int
	d := NewPortDetector(monitor, NewAttemptDeduplicator(time.Minute, 10),
		func(context.Context) (Exposure, error) { return current, nil },
		func(context.Context, netip.Addr) (bool, error) { return false, nil },
		func(context.Context, netip.Addr, uint16) error { records++; return nil }, nil, nil)
	d.now = func() time.Time { return now }
	if err := d.Observe(ctx, detectorPacket(1)); err != nil || records != 0 {
		t.Fatalf("newly opened port counted: records=%d err=%v", records, err)
	}
	current = Exposure{}
	monitor.Update(now, current, nil)
	for _, seq := range []uint32{1, 1, 2} {
		if err := d.Observe(ctx, detectorPacket(seq)); err != nil {
			t.Fatal(err)
		}
	}
	if records != 2 {
		t.Fatalf("distinct attempts after retransmission: %d", records)
	}
	udp := detectorPacket(3)
	udp.Payload[9] = 17
	if err := d.Observe(ctx, udp); err != nil || records != 2 {
		t.Fatalf("untrusted UDP caused a strike: records=%d err=%v", records, err)
	}
	d.refresh = func(context.Context) (Exposure, error) { return Exposure{}, errors.New("discovery failed") }
	if err := d.Observe(ctx, detectorPacket(4)); !errors.Is(err, ErrExposureUnknown) || records != 2 {
		t.Fatalf("discovery failure classified a packet: records=%d err=%v", records, err)
	}
	if _, known := monitor.Published(now, "tcp", netip.MustParseAddr("198.51.100.1"), 22); known {
		t.Fatal("failed refresh did not disable enforcement")
	}
}

func TestPacketRecheckCannotRecoverFailedCapture(t *testing.T) {
	now := time.Unix(1000, 0)
	monitor := NewExposureMonitor(time.Minute)
	monitor.Update(now, Exposure{}, nil)
	reads, records := 0, 0
	fail := true
	d := NewPortDetector(monitor, NewAttemptDeduplicator(time.Minute, 10),
		func(context.Context) (Exposure, error) { reads++; return Exposure{}, nil },
		func(context.Context, netip.Addr) (bool, error) {
			// Reconciliation finished between the initial lookup and the recheck.
			if fail {
				monitor.Update(now, Exposure{}, errors.New("capture update failed"))
			}
			return false, nil
		},
		func(context.Context, netip.Addr, uint16) error { records++; return nil }, nil, nil)
	d.now = func() time.Time { return now }
	if err := d.Observe(context.Background(), detectorPacket(1)); !errors.Is(err, ErrExposureUnknown) {
		t.Fatalf("packet while capture unavailable: %v", err)
	}
	if reads != 0 || records != 0 || monitor.Status(now).State != "unavailable" {
		t.Fatal("a packet re-enabled failed capture")
	}
	fail = false
	monitor.Update(now, Exposure{}, nil)
	if err := d.Observe(context.Background(), detectorPacket(2)); err != nil || reads != 1 || records != 1 {
		t.Fatalf("after periodic recovery: reads=%d records=%d err=%v", reads, records, err)
	}
}

func TestPortDetectorDoesNotRetryAmbiguousRecordedAttempt(t *testing.T) {
	now := time.Unix(1000, 0)
	monitor := NewExposureMonitor(time.Minute)
	monitor.Update(now, Exposure{}, nil)
	var calls int
	d := NewPortDetector(monitor, NewAttemptDeduplicator(time.Minute, 10),
		func(context.Context) (Exposure, error) { return Exposure{}, nil },
		func(context.Context, netip.Addr) (bool, error) { return false, nil },
		func(context.Context, netip.Addr, uint16) error { calls++; return errors.New("ambiguous commit") }, nil, nil)
	d.now = func() time.Time { return now }
	if err := d.Observe(context.Background(), detectorPacket(1)); err == nil {
		t.Fatal("recorder error ignored")
	}
	if err := d.Observe(context.Background(), detectorPacket(1)); err != nil || calls != 1 {
		t.Fatalf("ambiguous attempt counted twice: calls=%d err=%v", calls, err)
	}
}

func TestPortDetectorSamplesUDPWithoutTCPStrike(t *testing.T) {
	now := time.Unix(1000, 0)
	monitor := NewExposureMonitor(time.Minute)
	monitor.Update(now, Exposure{}, nil)
	var strikes, observations int
	d := NewPortDetector(monitor, NewAttemptDeduplicator(time.Minute, 10),
		func(context.Context) (Exposure, error) { return Exposure{}, nil },
		func(context.Context, netip.Addr) (bool, error) { return false, nil },
		func(context.Context, netip.Addr, uint16) error { strikes++; return nil },
		NewUDPSampler(time.Minute, time.Second, 10),
		func(_ context.Context, probe UDPProbe) error {
			if probe.Destination.Port() != 53 {
				t.Fatal("unexpected UDP destination")
			}
			observations++
			return nil
		})
	d.now = func() time.Time { return now }
	packet := make([]byte, 28)
	packet[0], packet[9] = 0x45, 17
	binary.BigEndian.PutUint16(packet[2:4], uint16(len(packet)))
	copy(packet[12:16], []byte{192, 0, 2, 3})
	copy(packet[16:20], []byte{198, 51, 100, 1})
	binary.BigEndian.PutUint16(packet[20:22], 1234)
	binary.BigEndian.PutUint16(packet[22:24], 53)
	binary.BigEndian.PutUint16(packet[24:26], 8)
	for range 2 {
		if err := d.Observe(context.Background(), NFLogPacket{InputInterface: 7, Payload: packet}); err != nil {
			t.Fatal(err)
		}
	}
	if strikes != 0 || observations != 1 || d.DroppedUDPSamples() != 1 {
		t.Fatalf("UDP handling: strikes=%d observations=%d dropped=%d", strikes, observations, d.DroppedUDPSamples())
	}
}
