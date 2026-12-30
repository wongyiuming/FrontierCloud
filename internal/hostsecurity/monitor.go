//go:build linux

package hostsecurity

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"time"
)

// ExposureMonitor makes failed or stale discovery explicitly unavailable for
// enforcement. The previous observation is retained only for diagnostics.
type ExposureMonitor struct {
	discovery chan struct{}
	changes   chan struct{}
	mu        sync.RWMutex
	maxAge    time.Duration
	last      Exposure
	checked   time.Time
	attempt   time.Time
	healthy   bool
}

// Serialize periodic discovery and packet-triggered rechecks. A slow older
// read must never overwrite a newer snapshot after a port has opened.
func (m *ExposureMonitor) refresh(ctx context.Context, now func() time.Time, read func(context.Context) (Exposure, error)) error {
	select {
	case m.discovery <- struct{}{}:
		defer func() { <-m.discovery }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	exposure, err := read(ctx)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	m.Update(now(), exposure, err)
	return err
}

// DetectionStatus is safe to show to an administrator; it contains no raw
// Docker errors, paths or host credentials.
type DetectionStatus struct {
	State       string    `json:"state"`
	LastAttempt time.Time `json:"last_attempt"`
	LastSuccess time.Time `json:"last_success"`
}

func NewExposureMonitor(maxAge time.Duration) *ExposureMonitor {
	if maxAge <= 0 {
		return nil
	}
	return &ExposureMonitor{maxAge: maxAge, discovery: make(chan struct{}, 1), changes: make(chan struct{}, 1)}
}

// Changes wakes the status publisher on health transitions. The publisher
// reads the latest state, so transitions can coalesce without blocking capture.
func (m *ExposureMonitor) Changes() <-chan struct{} { return m.changes }

// Update receives a complete host-and-Docker snapshot. An incomplete read
// must be supplied as err and immediately disables port enforcement.
func (m *ExposureMonitor) Update(now time.Time, exposure Exposure, err error) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.attempt = now
	wasHealthy := m.healthy
	m.healthy = err == nil && !now.IsZero()
	if m.healthy {
		m.last = Exposure{listeners: append([]Listener(nil), exposure.listeners...)}
		m.checked = now
	}
	if m.healthy != wasHealthy {
		select {
		case m.changes <- struct{}{}:
		default:
		}
	}
}

// Status distinguishes a failed refresh from a previously successful but
// stale snapshot. Neither state is usable for enforcement.
func (m *ExposureMonitor) Status(now time.Time) DetectionStatus {
	if m == nil {
		return DetectionStatus{State: "unavailable"}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := DetectionStatus{State: "unavailable", LastAttempt: m.attempt, LastSuccess: m.checked}
	if !m.healthy || m.checked.IsZero() || now.IsZero() || now.Before(m.checked) {
		return result
	}
	if now.Sub(m.checked) > m.maxAge {
		result.State = "stale"
	} else {
		result.State = "healthy"
	}
	return result
}

// Run refreshes without restarting the business service. An error immediately
// disables classification until a later complete refresh succeeds.
func (m *ExposureMonitor) Run(ctx context.Context, interval time.Duration, read func(context.Context) (Exposure, error)) error {
	if m == nil || ctx == nil || read == nil || interval <= 0 || interval >= m.maxAge {
		return errors.New("invalid exposure monitor configuration")
	}
	refresh := func() {
		readCtx, cancel := context.WithTimeout(ctx, interval)
		_ = m.refresh(readCtx, time.Now, read)
		cancel()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	defer func() { m.Update(time.Now(), Exposure{}, context.Canceled) }()
	refresh()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			refresh()
		}
	}
}

// Published reports whether an address is published and whether the answer
// is safe to use. Unknown must never be interpreted as an illegal port.
func (m *ExposureMonitor) Published(now time.Time, protocol string, address netip.Addr, port uint16) (published, known bool) {
	if m == nil || now.IsZero() || !address.IsValid() || port == 0 || protocol != "tcp" && protocol != "udp" {
		return false, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	age := now.Sub(m.checked)
	if !m.healthy || m.checked.IsZero() || age < 0 || age > m.maxAge {
		return false, false
	}
	return m.last.Published(protocol, address, port)
}
