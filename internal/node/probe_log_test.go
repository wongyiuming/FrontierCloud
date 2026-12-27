package node

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"testing"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/logsafe"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

func TestControlFailureCategoriesDoNotRetainURLs(t *testing.T) {
	for _, tc := range []struct {
		e    error
		want string
	}{
		{context.Canceled, "cancelled"}, {context.DeadlineExceeded, "timeout"},
		{&net.DNSError{Name: "PRIVATE"}, "dns"}, {&tls.CertificateVerificationError{Err: errors.New("PRIVATE")}, "tls"},
		{errors.New("PRIVATE"), "connection"},
	} {
		raw := &url.Error{Op: "Get", URL: "https://PRIVATE", Err: tc.e}
		err := classifyControlFailure(raw)
		if logsafe.ErrorType(err) != tc.want || strings.Contains(err.Error(), "PRIVATE") || errors.Unwrap(err) != nil {
			t.Fatal(tc.want, err)
		}
	}
	for code, cause := range map[int]string{403: "permission", 429: "rate_limited", 503: "unavailable", 422: "protocol"} {
		if got := logsafe.ErrorType(controlStatusFailure(code)); got != cause {
			t.Fatal(code, got)
		}
	}
}

func TestControlProbeReportsTransitionsPerRelationship(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	relations := []store.Relationship{{ID: "A", State: "active", Direction: "downstream", Mode: "Relay"}, {ID: "B", State: "active"}}
	var previous map[string]probeFailure
	for _, a := range []error{controlStatusFailure(503), controlStatusFailure(503), ErrRemoteConflict, nil, nil} {
		previous = reportProbes(logger, previous, relations, []error{a, ErrCapability})
	}
	raw := buf.String()
	if strings.Count(raw, "probe failed") != 3 || strings.Count(raw, "probe recovered") != 1 || !strings.Contains(raw, `"failed_attempts":3`) || len(previous) != 1 || previous["B"].attempts != 5 {
		t.Fatal(raw)
	}
	if len(reportProbes(logger, previous, nil, nil)) != 0 {
		t.Fatal("removed relationship retained")
	}
}

func TestProbeRecoveryRequiresAnActiveRelationship(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	var prior map[string]probeFailure
	report := func(state string, err error) {
		relations := []store.Relationship{{ID: "A", State: state, Direction: "downstream", Mode: "Direct"}}
		prior = reportProbes(logger, prior, relations, []error{err})
	}
	// An expired pairing can be locally revoked before the peer answers.
	report("pending", ErrCapability)
	report("pending", nil)
	report("revoked", ErrCapability)
	report("revoked", nil)
	if raw := buf.String(); strings.Contains(raw, "probe recovered") || strings.Count(raw, "probe failed") != 2 ||
		strings.Count(raw, "peer revocation acknowledged") != 1 || strings.Contains(raw, `"failed_attempts":2`) || len(prior) != 0 {
		t.Fatalf("pair timeout or revocation mistaken for a heartbeat: %s", raw)
	}
	// A successful pending transition only becomes unambiguous when the
	// next active heartbeat succeeds.
	buf.Reset()
	report("pending", ErrCapability)
	report("pending", nil)
	if strings.Contains(buf.String(), "probe recovered") {
		t.Fatal("reported recovery without an active heartbeat")
	}
	report("active", nil)
	report("active", nil)
	if strings.Count(buf.String(), "probe recovered") != 1 || len(prior) != 0 {
		t.Fatal("active recovery not reported exactly once", buf.String())
	}
}
