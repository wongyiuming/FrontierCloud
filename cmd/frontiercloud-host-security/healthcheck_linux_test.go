//go:build linux

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHealthcheckUsesWatcherReport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	now := time.Now().UTC()
	if checkReport(path, now, true) == nil {
		t.Fatal("no report")
	}
	for _, tc := range []struct {
		name, state, capture string
		age                  time.Duration
		ok                   bool
	}{
		{"inventory alone", "healthy", "", 0, false},
		{"unavailable", "unavailable", "healthy", 0, false},
		{"disconnected", "healthy", "unavailable", 0, false},
		{"capture stale", "healthy", "stale", 0, false},
		{"expired", "healthy", "healthy", 30*time.Second + 1, false},
		{"future", "healthy", "healthy", -time.Second, false},
		{"current", "healthy", "healthy", 30 * time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := hostReport{PolicyState: "healthy", State: tc.state, CaptureState: tc.capture, Checked: now.Add(-tc.age), SelfIPs: []string{"192.0.2.5"}}
			raw, err := json.Marshal(status)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			if err = checkReport(path, now, true); (err == nil) != tc.ok {
				t.Fatalf("health error: %v", err)
			}
		})
	}
}

func TestUnpairedStorageRequiresCaptureButHasNoMasterPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	now := time.Now().UTC()
	status := hostReport{State: "healthy", CaptureState: "healthy", PolicyState: "unavailable", Checked: now, SelfIPs: []string{"192.0.2.35"}}
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkReport(path, now, false); err != nil {
		t.Fatal(err)
	}
	if checkReport(path, now, true) == nil {
		t.Fatal("missing policy passed post-pairing check")
	}
}
