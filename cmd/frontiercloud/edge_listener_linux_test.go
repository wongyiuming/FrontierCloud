package main

import (
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/filelease"
)

func TestPrivateEdgeListenerLifecycle(t *testing.T) {
	dir, err := os.MkdirTemp("", "fc-socket-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "web.sock")
	// Model a killed Web process, which cannot unlink on shutdown.
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: path})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	stale.Close()
	for range 2 {
		l, err := listenEdgeSocket(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0660 || info.Mode()&os.ModeSocket == 0 {
			t.Fatal("unexpected socket permissions", err)
		}
		if _, err := listenEdgeSocket(path); !errors.Is(err, filelease.ErrBusy) {
			t.Fatal("second writer must leave the socket intact", err)
		}
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/health/ready" || r.Header.Get("X-Real-IP") != "127.0.0.1" || r.Header.Get("X-Forwarded-Proto") != "" {
				t.Error("unexpected readiness request")
			}
		})}
		done := make(chan error, 1)
		go func() { done <- server.Serve(l) }()
		response, err := edgeHealthResponse(&http.Client{Timeout: 3 * time.Second}, path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		server.Close()
		if response.StatusCode != 200 || !errors.Is(<-done, http.ErrServerClosed) {
			t.Fatal("edge HTTP healthcheck or shutdown failed")
		}
		if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("socket survived clean shutdown", err)
		}
	}
	if err := os.WriteFile(path, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := listenEdgeSocket(path); err == nil {
		t.Fatal("unexpected regular file accepted")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "preserve" {
		t.Fatal("unexpected file was changed", err)
	}
}
