//go:build linux

package hostsecurity

import (
	"context"
	"errors"
	"time"
)

// RunCapture maintains the kernel exclusions and consumes observations on the
// host where the ban projection was installed. A failed discovery disables
// classification; the next complete refresh can restore it.
func (d *PortDetector) RunCapture(ctx context.Context, rules *CaptureRules, interval time.Duration) (result error) {
	if d == nil || ctx == nil || rules == nil || interval <= 0 || interval >= d.monitor.maxAge {
		return errors.New("invalid host capture runtime")
	}
	if err := rules.Ensure(ctx); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		result = errors.Join(result, rules.disable(cleanup))
	}()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	read := func(ctx context.Context) (Exposure, error) {
		e, err := d.refresh(ctx)
		if err == nil {
			err = rules.Reconcile(ctx, e)
		}
		return e, err
	}
	// Avoid processing queued observations against an earlier run's snapshot.
	d.monitor.Update(d.now(), Exposure{}, ErrExposureUnknown)
	done := make(chan error, 2)
	// Only a bound NFLOG consumer and a fully reconciled snapshot can make
	// capture healthy. A failed bind must leave the monitor unavailable.
	bound := make(chan struct{})
	go func() {
		select {
		case <-bound:
			done <- d.monitor.Run(ctx, interval, read)
		case <-ctx.Done():
			done <- ctx.Err()
		}
	}()
	go func() {
		done <- consumeNFLog(ctx, rules.group, func() { close(bound) }, func(packet NFLogPacket) error {
			err := d.Observe(ctx, packet)
			if errors.Is(err, ErrExposureUnknown) || errors.Is(err, ErrDetectorBusy) {
				return nil
			}
			return err
		})
	}()
	first := <-done
	stop()
	d.monitor.Update(d.now(), Exposure{}, context.Canceled)
	second := <-done
	return errors.Join(first, second)
}

// Leave only the ownership marker in each capture chain. Existing sanctions
// and rules managed by other services are outside this collector's lifecycle.
func (c *CaptureRules) disable(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initialized = false
	var errs error
	for _, family := range []string{"iptables", "ip6tables"} {
		if _, err := captureListing(ctx, family); err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		marker := "-A " + captureChain + " -m comment --comment " + captureMarker + " -j RETURN"
		errs = errors.Join(errs, captureRestore(ctx, family+"-restore", []string{marker}))
	}
	return errs
}
