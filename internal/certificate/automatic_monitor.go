package certificate

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// Read-only observations are cached independently of heartbeat/media work.
// Losing the controller does not shut down a valid HTTPS serving process.
type AutomaticMonitor struct {
	mu     sync.Mutex
	client Client
	view   View
}

func NewAutomaticMonitor(client Client, host string, enabled bool) *AutomaticMonitor {
	state := "PENDING"
	if !enabled {
		state = "DISABLED"
	}
	return &AutomaticMonitor{client: client, view: View{Hostname: host, Enabled: enabled, Managed: enabled, Mode: "automatic", AutoRenew: enabled, State: state}}
}
func (m *AutomaticMonitor) Status() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.view
	v.SAN = append([]string(nil), v.SAN...)
	return v
}
func (m *AutomaticMonitor) Control(ctx context.Context, r Request) (View, error) {
	if r.Action == "download" && !r.Enabled {
		return m.client.Control(ctx, r)
	}
	if r.Action != "status" || r.Enabled {
		return View{}, errors.New("certificate management is automatic and read-only")
	}
	v, e := m.client.Control(ctx, r)
	m.mu.Lock()
	defer m.mu.Unlock()
	if e == nil {
		m.view = v
	} else {
		m.view.ControllerRunning = false
		m.view.LastError = "controller_unavailable"
		m.view.HTTPSReady = false
		m.view.ServingMatches = false
		if m.view.Enabled {
			m.view.State = "DEGRADED"
		}
	}
	return m.view, e
}
func (m *AutomaticMonitor) Run(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	var prior View
	for {
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		view, _ := m.Control(c, Request{Action: "status"})
		cancel()
		if ctx.Err() == nil {
			reportTransition(slog.Default(), prior, view)
			prior = view
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Report changes, including rotations that finish between two polls. Never
// attach the certificate, subject, fingerprint, path or raw controller error.
func reportTransition(logger *slog.Logger, old, current View) {
	if !current.Enabled || old.State == current.State && old.LastError == current.LastError &&
		old.HTTPSReady == current.HTTPSReady && old.ServingMatches == current.ServingMatches &&
		old.Fingerprint == current.Fingerprint && old.ControllerRunning == current.ControllerRunning {
		return
	}
	level := slog.LevelInfo
	switch current.State {
	case "FAILED":
		level = slog.LevelError
	case "DEGRADED":
		level = slog.LevelWarn
	}
	logger.Log(context.Background(), level, "automatic TLS status changed",
		"stage", current.State, "error_type", current.LastError,
		"https_ready", current.HTTPSReady, "serving_matches", current.ServingMatches,
		"controller_running", current.ControllerRunning)
}
