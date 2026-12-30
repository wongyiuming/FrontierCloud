//go:build linux

package hostsecurity

import (
	"bytes"
	"context"
	"errors"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/portpolicy"
	"io"
	"log/slog"
	"os"
	"time"
)

// PolicyState reflects the last complete refresh from the authoritative
// source. Status reads must not wait behind a stalled firewall command.
func (f *Firewall) PolicyState(now time.Time) string {
	if f == nil {
		return "unavailable"
	}
	applied := f.policyApplied.Load()
	if applied == nil || now.Before(*applied) || f.protection() == nil {
		return "unavailable"
	}
	if now.Sub(*applied) > 30*time.Second {
		return "stale"
	}
	return "healthy"
}

// RunEdgePolicy polls the mounted directory rather than the file inode: the
// Master publishes by rename. Keep the last applied bytes so local deadlines
// still run while a replacement is missing or incomplete.
func (f *Firewall) RunEdgePolicy(ctx context.Context, directory *os.Root, interval time.Duration) error {
	if f == nil || ctx == nil || directory == nil || interval <= 0 {
		return errors.New("invalid host policy configuration")
	}
	f.policyApplied.Store(nil)
	defer f.policyApplied.Store(nil)
	if err := f.Ensure(ctx); err != nil {
		return err
	}
	var previous []byte
	var lastRules portpolicy.Rules
	var degraded bool
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		next, err := readEdgePolicy(directory)
		now := time.Now()
		if err == nil {
			var rules portpolicy.Rules
			rules, err = portpolicy.Read(directory, portpolicy.File)
			if err == nil {
				err = f.reconcileSnapshot(ctx, bytes.NewReader(next), now, rules)
			}
			if err == nil {
				lastRules = rules
			}
		}
		if err == nil {
			previous = next
			applied := time.Now()
			f.policyApplied.Store(&applied)
		} else {
			// Even a successful fallback only maintains the previous policy.
			// An unknown self-address set must leave both chains untouched.
			f.policyApplied.Store(nil)
			if previous != nil && ctx.Err() == nil && !errors.Is(err, errSelfIPsUnavailable) {
				retryErr := f.reconcileSnapshot(ctx, bytes.NewReader(previous), now, lastRules)
				if retryErr != nil && !errors.Is(retryErr, errSelfIPsUnavailable) {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					return errors.Join(err, retryErr)
				}
			}
		}
		if !degraded && err != nil && ctx.Err() == nil {
			slog.Warn("Host IP policy refresh unavailable")
		} else if degraded && err == nil {
			slog.Info("Host IP policy refresh recovered")
		}
		degraded = err != nil
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return ctx.Err()
}

func readEdgePolicy(directory *os.Root) ([]byte, error) {
	const name = "active-bans.tsv"
	const limit = 1 << 20
	info, err := directory.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("invalid host IP policy file")
	}
	file, err := directory.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if len(data) > limit {
		return nil, errors.New("host IP policy exceeds size limit")
	}
	return data, err
}
