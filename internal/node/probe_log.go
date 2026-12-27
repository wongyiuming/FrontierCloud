package node

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/logsafe"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

// A control request can carry a credential or challenge in its URL. Do not
// retain the original error, even in an unwrap chain.
type controlFailure struct{ message, category string }

func (e *controlFailure) Error() string    { return e.message }
func (e *controlFailure) LogClass() string { return e.category }

func networkCause(err error) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var header tls.RecordHeaderError
	var neterr net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &neterr) && neterr.Timeout():
		return "timeout"
	case errors.As(err, &dns):
		return "dns"
	case errors.As(err, &cert), errors.As(err, &header):
		return "tls"
	default:
		return "connection"
	}
}
func classifyControlFailure(err error) error {
	return &controlFailure{"node control HTTPS request failed", networkCause(err)}
}
func controlStatusFailure(status int) error {
	reason := "protocol"
	switch {
	case status == http.StatusTooManyRequests:
		reason = "rate_limited"
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		reason = "permission"
	case status >= 500:
		reason = "unavailable"
	}
	return &controlFailure{fmt.Sprintf("node control HTTP %d", status), reason}
}

type probeFailure struct {
	reason   string
	attempts int
}

// Run calls this after joining the workers. Keep only currently failing
// relationships. Repeated probes still update health and transport state.
func reportProbes(logger *slog.Logger, prior map[string]probeFailure, relations []store.Relationship, results []error) map[string]probeFailure {
	next := make(map[string]probeFailure)
	for i, r := range relations {
		old := prior[r.ID]
		err := results[i]
		if err == nil {
			if old.attempts > 0 {
				logger.Info("node control probe recovered", "relationship_id", r.ID, "direction", r.Direction, "mode", r.Mode, "failed_attempts", old.attempts)
			}
			continue
		}
		reason := logsafe.ErrorType(err)
		if errors.Is(err, ErrCapability) {
			reason = "protocol"
		}
		next[r.ID] = probeFailure{reason, old.attempts + 1}
		if old.reason != reason {
			logger.Warn("node control probe failed", "relationship_id", r.ID, "direction", r.Direction, "mode", r.Mode, "error_type", reason, "failed_attempts", old.attempts+1)
		}
	}
	return next
}
