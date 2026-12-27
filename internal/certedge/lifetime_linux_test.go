package certedge

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/filelease"
)

func TestWatchSignalsOnlyWhileEdgeRuns(t *testing.T) {
	e := edgeFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.Watch(ctx)
	}()
	running := func() bool {
		volume, err := os.Open(e.published)
		if err != nil {
			t.Fatal(err)
		}
		release, err := filelease.Try(volume, false)
		if err == nil {
			release()
			return false
		}
		if !errors.Is(err, filelease.ErrBusy) {
			t.Fatal(err)
		}
		return true
	}
	deadline := time.Now().Add(2 * time.Second)
	for !running() {
		if time.Now().After(deadline) {
			t.Fatal("edge did not publish its lifetime")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if running() {
		t.Fatal("edge left stale presence after stopping")
	}
}
