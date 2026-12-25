package hostsecurity

import (
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAttemptDeduplicatorRetriesCapacityAndExpiry(t *testing.T) {
	d := NewAttemptDeduplicator(time.Minute, 2)
	now := time.Unix(1000, 0)
	a := TCPAttempt{Source: netip.MustParseAddrPort("192.0.2.7:1234"), Destination: netip.MustParseAddrPort("198.51.100.2:22"), Sequence: 42}
	if accepted, saturated := d.Accept(a, now); !accepted || saturated {
		t.Fatal("first SYN was not accepted")
	}
	if accepted, saturated := d.Accept(a, now.Add(time.Second)); accepted || saturated {
		t.Fatal("SYN retransmission counted as a new attempt")
	}
	b := a
	b.Sequence++
	if accepted, saturated := d.Accept(b, now.Add(time.Second)); !accepted || saturated {
		t.Fatal("independent SYN was not accepted")
	}
	c := a
	c.Source = netip.MustParseAddrPort("192.0.2.8:1234")
	if accepted, saturated := d.Accept(c, now.Add(2*time.Second)); accepted || !saturated {
		t.Fatal("capacity exhaustion was not reported")
	}
	if accepted, saturated := d.Accept(c, now.Add(2*time.Minute)); !accepted || saturated {
		t.Fatal("expired entries were not reclaimed")
	}
}

func TestAttemptDeduplicatorConcurrentCopiesCountOnce(t *testing.T) {
	d := NewAttemptDeduplicator(time.Minute, 32)
	attempt := TCPAttempt{Source: netip.MustParseAddrPort("[2001:db8::7]:1234"), Destination: netip.MustParseAddrPort("[2001:db8::2]:22"), Sequence: 42}
	now := time.Unix(1000, 0)
	var accepted atomic.Int64
	var workers sync.WaitGroup
	for range 64 {
		workers.Go(func() {
			if ok, _ := d.Accept(attempt, now); ok {
				accepted.Add(1)
			}
		})
	}
	workers.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("duplicate observations accepted: %d", accepted.Load())
	}
}

func TestAttemptDeduplicatorUnmapsAndRejectsInvalid(t *testing.T) {
	d := NewAttemptDeduplicator(time.Minute, 4)
	now := time.Unix(1000, 0)
	a := TCPAttempt{Source: netip.MustParseAddrPort("192.0.2.7:1234"), Destination: netip.MustParseAddrPort("198.51.100.2:22"), Sequence: 42}
	if accepted, _ := d.Accept(a, now); !accepted {
		t.Fatal("first address rejected")
	}
	a.Source = netip.MustParseAddrPort("[::ffff:192.0.2.7]:1234")
	if accepted, _ := d.Accept(a, now); accepted {
		t.Fatal("mapped source bypassed deduplication")
	}
	a.Source = netip.MustParseAddrPort("[2001:db8::1]:1234")
	if accepted, _ := d.Accept(a, now); accepted {
		t.Fatal("mixed address families accepted")
	}
}
