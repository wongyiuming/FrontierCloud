package hostsecurity

import (
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestUDPSamplerBoundsSpoofableObservations(t *testing.T) {
	s := NewUDPSampler(time.Minute, time.Second, 2)
	now := time.Unix(1000, 0)
	a := netip.MustParseAddr("192.0.2.1")
	b := netip.MustParseAddr("2001:db8::1")
	c := netip.MustParseAddr("192.0.2.3")
	if got := s.Accept(a, now); got != UDPSampled {
		t.Fatal(got)
	}
	if got := s.Accept(netip.MustParseAddr("::ffff:192.0.2.1"), now.Add(2*time.Second)); got != UDPSourceLimited {
		t.Fatal("mapped address bypassed source limit", got)
	}
	if got := s.Accept(b, now.Add(500*time.Millisecond)); got != UDPGlobalLimited {
		t.Fatal("global bound not applied", got)
	}
	if got := s.Accept(b, now.Add(time.Second)); got != UDPSampled {
		t.Fatal(got)
	}
	if got := s.Accept(c, now.Add(2*time.Second)); got != UDPCapacity {
		t.Fatal("capacity not enforced", got)
	}
	if got := s.Accept(c, now.Add(2*time.Minute)); got != UDPSampled {
		t.Fatal("expired entries not reclaimed", got)
	}
	if got := s.Accept(netip.MustParseAddr("127.0.0.1"), now.Add(3*time.Minute)); got != UDPInvalid {
		t.Fatal("loopback accepted", got)
	}
}

func TestUDPSamplerConcurrentFloodIsBounded(t *testing.T) {
	s := NewUDPSampler(time.Minute, time.Second, 128)
	now := time.Unix(1000, 0)
	var accepted atomic.Int64
	var workers sync.WaitGroup
	for i := range 64 {
		workers.Go(func() {
			address := netip.AddrFrom4([4]byte{192, 0, 2, byte(i + 1)})
			if s.Accept(address, now) == UDPSampled {
				accepted.Add(1)
			}
		})
	}
	workers.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("global sampling limit admitted %d packets", accepted.Load())
	}
}
