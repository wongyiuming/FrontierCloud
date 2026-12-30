//go:build linux

package hostsecurity

import (
	"context"
	"errors"
	"net/netip"
	"sync/atomic"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/portpolicy"
)

var ErrExposureUnknown = errors.New("host port exposure is unavailable")
var ErrDetectorBusy = errors.New("host port detector is at capacity")

// PortDetector connects kernel observations to an authenticated recorder.
// It must run on the observed host and its recorder must enforce the existing
// IP whitelist and ban transaction. It never applies firewall rules itself.
type PortDetector struct {
	monitor    *ExposureMonitor
	dedup      *AttemptDeduplicator
	refresh    func(context.Context) (Exposure, error)
	trusted    func(context.Context, netip.Addr) (bool, error)
	record     func(context.Context, netip.Addr, uint16) error
	udpSampler *UDPSampler
	recordUDP  func(context.Context, UDPProbe) error
	udpDropped atomic.Uint64
	now        func() time.Time
	serial     chan struct{}
}

func NewPortDetector(monitor *ExposureMonitor, dedup *AttemptDeduplicator, refresh func(context.Context) (Exposure, error), trusted func(context.Context, netip.Addr) (bool, error), record func(context.Context, netip.Addr, uint16) error, udpSampler *UDPSampler, recordUDP func(context.Context, UDPProbe) error) *PortDetector {
	if monitor == nil || dedup == nil || refresh == nil || trusted == nil || record == nil || (udpSampler == nil) != (recordUDP == nil) {
		return nil
	}
	return &PortDetector{monitor: monitor, dedup: dedup, refresh: refresh, trusted: trusted, record: record, udpSampler: udpSampler, recordUDP: recordUDP, now: time.Now, serial: make(chan struct{}, 1)}
}

// DroppedUDPSamples is an aggregate counter; no spoofable addresses are kept.
func (d *PortDetector) DroppedUDPSamples() uint64 {
	if d == nil {
		return 0
	}
	return d.udpDropped.Load()
}

// A packet can queue behind a failed periodic reconciliation. Recheck health
// inside the serialized refresh so a listener read alone cannot re-enable it.
func (d *PortDetector) recheck(ctx context.Context) (Exposure, error) {
	if d.monitor.Status(d.now()).State != "healthy" {
		return Exposure{}, ErrExposureUnknown
	}
	return d.refresh(ctx)
}

// Observe processes an inbound kernel observation. A fresh complete exposure
// read is required immediately before recording an illegal-port attempt, so a
// newly opened port is not banned using an outdated snapshot. At most one such
// read can run at once; callers must bound their queue and context lifetime.
func (d *PortDetector) Observe(ctx context.Context, packet NFLogPacket) error {
	if d == nil || ctx == nil || packet.InputInterface == 0 {
		return ErrExposureUnknown
	}
	attempt, ok := ParseInitialSYN(packet.Payload)
	if !ok {
		return d.observeUnverifiedUDP(ctx, packet.Payload)
	}
	if attempt.Destination.Port() == portpolicy.PublicHTTPS {
		return nil
	}
	source := attempt.Source.Addr().Unmap()
	if source.IsLoopback() || source.IsUnspecified() || source.IsMulticast() {
		return nil
	}
	now := d.now()
	if published, known := d.monitor.Published(now, "tcp", attempt.Destination.Addr(), attempt.Destination.Port()); !known {
		return ErrExposureUnknown
	} else if published {
		return nil
	}
	// Trusted-node checks must use a bounded local snapshot, not a Master
	// request on the packet-processing path.
	exempt, err := d.trusted(ctx, source)
	if err != nil {
		return err
	}
	if exempt {
		return nil
	}
	select {
	case d.serial <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-d.serial }()
	if err := d.monitor.refresh(ctx, d.now, d.recheck); err != nil {
		return ErrExposureUnknown
	}
	if published, known := d.monitor.Published(d.now(), "tcp", attempt.Destination.Addr(), attempt.Destination.Port()); !known {
		return ErrExposureUnknown
	} else if published {
		return nil
	}
	accepted, saturated := d.dedup.Accept(attempt, d.now())
	if saturated {
		return ErrDetectorBusy
	}
	if !accepted {
		return nil
	}
	// Keep the fingerprint on an ambiguous commit error: retrying the same
	// packet might otherwise count a committed first attempt twice and ban an
	// innocent address. A later distinct attempt can still be processed.
	return d.record(ctx, source, attempt.Destination.Port())
}

// observeUnverifiedUDP has no path to the TCP strike recorder. Its callback
// must store the sampled observation as unverified and may not impose a ban.
func (d *PortDetector) observeUnverifiedUDP(ctx context.Context, payload []byte) error {
	if d.udpSampler == nil {
		return nil
	}
	probe, ok := ParseUnverifiedUDP(payload)
	if !ok || probe.Source.Addr().IsLoopback() {
		return nil
	}
	if published, known := d.monitor.Published(d.now(), "udp", probe.Destination.Addr(), probe.Destination.Port()); !known {
		return ErrExposureUnknown
	} else if published {
		return nil
	}
	if d.udpSampler.Accept(probe.Source.Addr(), d.now()) != UDPSampled {
		d.udpDropped.Add(1)
		return nil
	}
	exempt, err := d.trusted(ctx, probe.Source.Addr())
	if err != nil {
		return err
	}
	if exempt {
		return nil
	}
	select {
	case d.serial <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-d.serial }()
	if err := d.monitor.refresh(ctx, d.now, d.recheck); err != nil {
		return ErrExposureUnknown
	}
	if published, known := d.monitor.Published(d.now(), "udp", probe.Destination.Addr(), probe.Destination.Port()); !known {
		return ErrExposureUnknown
	} else if published {
		return nil
	}
	return d.recordUDP(ctx, probe)
}
