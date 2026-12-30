//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Read the watcher's own report. A fresh inventory from a separate process
// says nothing about capture or the attached web consumer.
func healthcheck(requirePolicy bool) error {
	return checkReport(filepath.Join(statusDir, "status.json"), time.Now(), requirePolicy)
}

func checkReport(path string, now time.Time, requirePolicy bool) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var report hostReport
	if json.Unmarshal(raw, &report) != nil || report.Checked.IsZero() || report.Checked.After(now) || now.Sub(report.Checked) > 30*time.Second {
		return errors.New("no current host monitor report")
	}
	if report.State != "healthy" || len(report.SelfIPs) == 0 || report.CaptureState != "healthy" {
		return errors.New("host discovery, capture or web receiver unavailable")
	}
	if requirePolicy && report.PolicyState != "healthy" {
		return errors.New("host firewall policy has not synchronized")
	}
	return nil
}
