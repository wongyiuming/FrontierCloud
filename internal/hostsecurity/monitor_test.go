//go:build linux

package hostsecurity

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"
)

func TestExposureRefreshDoesNotOverlapOrBlockCancelledObserver(t *testing.T) {
	m := NewExposureMonitor(time.Minute)
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- m.refresh(context.Background(), time.Now, func(context.Context) (Exposure, error) {
			close(started)
			<-release
			return Exposure{}, nil
		})
	}()
	<-started
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := m.refresh(ctx, time.Now, func(context.Context) (Exposure, error) {
		t.Fatal("overlapping discovery")
		return Exposure{}, nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting for in-flight discovery: %v", err)
	}
	select {
	case <-done:
		t.Fatal("original discovery stopped")
	default:
	}
}

func TestExposureMonitorFailsOpenOnFailureAndStaleness(t *testing.T) {
	m := NewExposureMonitor(time.Minute)
	now := time.Unix(1000, 0)
	address := netip.MustParseAddr("198.51.100.3")
	if _, known := m.Published(now, "tcp", address, 22); known {
		t.Fatal("missing snapshot classified a port")
	}
	snapshot := Exposure{listeners: []Listener{{Protocol: "tcp", Address: netip.IPv4Unspecified(), Port: 443}}}
	m.Update(now, snapshot, nil)
	if published, known := m.Published(now, "tcp", address, 443); !known || !published {
		t.Fatal("published listener not recognized")
	}
	if published, known := m.Published(now, "tcp", address, 22); !known || published {
		t.Fatal("unpublished listener not recognized")
	}
	if _, known := m.Published(now.Add(time.Minute+time.Second), "tcp", address, 22); known {
		t.Fatal("stale snapshot used for enforcement")
	}
	if got := m.Status(now.Add(time.Minute + time.Second)); got.State != "stale" {
		t.Fatalf("stale status = %+v", got)
	}
	m.Update(now.Add(time.Second), Exposure{}, errors.New("Docker unavailable"))
	if _, known := m.Published(now.Add(2*time.Second), "tcp", address, 22); known {
		t.Fatal("failed detection used for enforcement")
	}
	if got := m.Status(now.Add(2 * time.Second)); got.State != "unavailable" || !got.LastSuccess.Equal(now) || !got.LastAttempt.Equal(now.Add(time.Second)) {
		t.Fatalf("failure status = %+v", got)
	}
	m.Update(now.Add(3*time.Second), snapshot, nil)
	if published, known := m.Published(now.Add(3*time.Second), "tcp", address, 443); !known || !published {
		t.Fatal("successful refresh did not restore detection")
	}
}

func TestExposureMonitorDoesNotGuessIPv6OnlyState(t *testing.T) {
	m := NewExposureMonitor(time.Minute)
	now := time.Unix(1000, 0)
	address := netip.MustParseAddr("198.51.100.3")
	listener := Listener{Protocol: "tcp", Address: netip.IPv6Unspecified(), Port: 443}
	m.Update(now, Exposure{listeners: []Listener{listener}}, nil)
	if _, known := m.Published(now, "tcp", address, 443); known {
		t.Fatal("unknown IPV6_V6ONLY state was guessed")
	}
	m.Update(now, Exposure{listeners: []Listener{listener, {Protocol: "tcp", Address: netip.IPv4Unspecified(), Port: 443}}}, nil)
	if published, known := m.Published(now, "tcp", address, 443); !known || !published {
		t.Fatal("explicit IPv4 publication was not recognized")
	}
}

func TestExposureMonitorRefreshesAndStopsSafely(t *testing.T) {
	m := NewExposureMonitor(time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	var calls int
	go func() {
		done <- m.Run(ctx, 10*time.Millisecond, func(context.Context) (Exposure, error) {
			calls++
			if calls == 1 {
				return Exposure{listeners: []Listener{{Protocol: "tcp", Address: netip.IPv4Unspecified(), Port: 443}}}, nil
			}
			return Exposure{listeners: []Listener{{Protocol: "tcp", Address: netip.IPv4Unspecified(), Port: 8080}}}, nil
		})
	}()
	deadline := time.Now().Add(time.Second)
	address := netip.MustParseAddr("198.51.100.3")
	for {
		if published, known := m.Published(time.Now(), "tcp", address, 8080); known && published {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("updated listener was not observed")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("monitor stop: %v", err)
	}
	if _, known := m.Published(time.Now(), "tcp", address, 8080); known {
		t.Fatal("stopped monitor remained enforceable")
	}
}
