// Package logsafe provides bounded error categories without recording paths,
// credential-bearing URLs or other text carried by an underlying error.
package logsafe

import (
	"context"
	"errors"
	"os"
)

// A transport may discard sensitive error detail before returning to
// callers. Keep only the closed set of safe diagnostics across that boundary.
type classified interface{ LogClass() string }

func ErrorType(err error) string {
	switch {
	case err == nil:
		return "none"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, os.ErrNotExist):
		return "not_found"
	case errors.Is(err, os.ErrPermission):
		return "permission"
	case errors.Is(err, os.ErrExist):
		return "already_exists"
	}
	var safe classified
	if errors.As(err, &safe) {
		switch reason := safe.LogClass(); reason {
		case "connection", "dns", "tls", "protocol", "unavailable", "rate_limited", "conflict", "timeout", "cancelled", "not_found", "permission":
			return reason
		}
	}
	return "internal"
}
