package kubernetes

import (
	"context"
	"testing"
	"time"
)

func TestRepeatedEnableRetainsRuntimeAndDisableStopsItsWorkers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := New()
	p.ctx, p.cancelCtx = ctx, cancel
	workerStopped := make(chan struct{})
	go func() { <-ctx.Done(); close(workerStopped) }()
	// A second enable must not migrate/reconstruct services or create an orphan
	// context. Nil DB is deliberate: an active runtime needs no reinitialization.
	if err := p.Enable(nil); err != nil {
		t.Fatal(err)
	}
	if p.ctx != ctx || !p.runtimeEnabled() {
		t.Fatal("repeated enable replaced active runtime")
	}
	if err := p.Disable(nil); err != nil {
		t.Fatal(err)
	}
	if p.runtimeEnabled() {
		t.Fatal("disabled runtime still active")
	}
	select {
	case <-workerStopped:
	case <-time.After(time.Second):
		t.Fatal("worker survived disable")
	}
	if err := p.Disable(nil); err != nil {
		t.Fatal("repeat disable must be safe")
	}
}
