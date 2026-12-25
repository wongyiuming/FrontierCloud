package observation

import (
	"errors"
	"net/netip"
	"testing"
	"time"
)

func TestObservationProbeSessions(t *testing.T) {
	var sessions probeSessions
	ip := netip.MustParseAddr("192.0.2.10")
	start := time.Unix(10, 0)
	id, err := sessions.issue(ip, "a", start)
	if err != nil {
		t.Fatal(err)
	}
	unexpected := func(netip.Addr) error { t.Fatal("unexpected persistence"); return nil }
	if sessions.consume(id, "b", start, start, unexpected) == nil {
		t.Fatal("wrong node accepted")
	}
	if sessions.consume(id, "a", start.Add(-time.Second), start, unexpected) == nil {
		t.Fatal("observation before issuance accepted")
	}
	if sessions.consume(id, "a", start.Add(time.Second), start, unexpected) == nil {
		t.Fatal("future observation accepted")
	}
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	failure := errors.New("write failed")
	go func() {
		done <- sessions.consume(id, "a", start, start, func(netip.Addr) error {
			close(started)
			<-release
			return failure
		})
	}()
	<-started
	duplicate := sessions.consume(id, "a", start, start, func(netip.Addr) error { return nil })
	close(release)
	if !errors.Is(<-done, failure) || duplicate == nil {
		t.Fatal("concurrent write or lost persistence error")
	}
	if err := sessions.consume(id, "a", start, start, func(got netip.Addr) error {
		if got != ip {
			t.Fatalf("wrong HTTP peer %v", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if sessions.consume(id, "a", start, start, unexpected) == nil {
		t.Fatal("replay accepted")
	}
	id, err = sessions.issue(ip, "a", start)
	if err != nil {
		t.Fatal(err)
	}
	if sessions.consume(id, "a", start, start.Add(5*time.Second), unexpected) == nil {
		t.Fatal("expired session accepted")
	}
}
