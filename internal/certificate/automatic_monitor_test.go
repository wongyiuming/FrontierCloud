package certificate

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestTransitionLogsRotationAndRecoveryWithoutRepeatingPolls(t *testing.T) {
	var log bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&log, nil))
	active := View{Enabled: true, ControllerRunning: true, State: "ACTIVE", Fingerprint: "PRIVATE", Hostname: "PRIVATE", ServingMatches: true, HTTPSReady: true}
	stale := active
	stale.State = "DEGRADED"
	stale.ServingMatches = false
	stale.LastError = "serving_edge_pending"
	reportTransition(logger, View{}, stale)
	reportTransition(logger, stale, stale)
	reportTransition(logger, stale, active)
	rotated := active
	rotated.Fingerprint = "PRIVATE2"
	reportTransition(logger, active, rotated)
	got := log.String()
	if strings.Count(got, "automatic TLS status changed") != 3 || strings.Count(got, "serving_edge_pending") != 1 || strings.Contains(got, "PRIVATE") {
		t.Fatal(got)
	}
}
