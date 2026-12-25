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

// RunEdgePolicy polls the mounted directory rather than the file inode: the
// Master publishes by rename. Keep the last applied bytes so local deadlines
// still run while a replacement is missing or incomplete.
func (f *Firewall) RunEdgePolicy(ctx context.Context, directory *os.Root, interval time.Duration) error {
	if f == nil || ctx == nil || directory == nil || interval <= 0 {
		return errors.New("invalid host policy configuration")
	}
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
		} else if previous != nil && ctx.Err() == nil {
			if retryErr := f.reconcileSnapshot(ctx, bytes.NewReader(previous), now, lastRules); retryErr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return errors.Join(err, retryErr)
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
