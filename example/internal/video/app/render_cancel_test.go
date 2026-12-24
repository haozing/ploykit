package videoapp

import (
	"context"
	"sync/atomic"
	"testing"
)

func TestRenderCancel_UnregisterDoesNotAffectNewAttempt(t *testing.T) {
	r := NewCancelRegistry()
	id := "render-test-id"
	var firedA, firedB atomic.Int32
	entryA := r.Register(id, func() { firedA.Add(1) })
	_ = r.Register(id, func() { firedB.Add(1) })
	// Registering B replaces A and fires the stale attempt's cancel.
	if got := firedA.Load(); got != 1 {
		t.Fatalf("old entry should be fired on replacement, fired=%d", got)
	}
	// A's deferred cleanup must not remove or fire B's entry.
	r.Unregister(id, entryA)
	// B is still registered: Cancel fires it exactly once.
	if !r.Cancel(id) {
		t.Fatal("B's registration must survive A's unregister")
	}
	if firedB.Load() != 1 {
		t.Fatalf("B cancel fired=%d, want 1", firedB.Load())
	}
	if r.Cancel(id) {
		t.Fatal("second cancel must find nothing")
	}
}

func TestRenderCancel_OwnerUnregisterThenCancelIsNoop(t *testing.T) {
	r := NewCancelRegistry()
	id := "render-test-owner"
	var fired atomic.Int32
	entry := r.Register(id, func() { fired.Add(1) })
	r.Unregister(id, entry)
	if r.Cancel(id) {
		t.Fatal("unregistered entry must not be canceled")
	}
	if fired.Load() != 0 {
		t.Fatalf("cancel fired=%d, want 0", fired.Load())
	}
}

func TestRenderCancel_NilEntryAndNoEntry(t *testing.T) {
	r := NewCancelRegistry()
	r.Unregister("missing", nil)
	if r.Cancel("missing") {
		t.Fatal("no registration must report false")
	}
	// context.CancelFunc registration still works through a plain cancel.
	ctx, cancel := context.WithCancel(context.Background())
	entry := r.Register("render-ctx", cancel)
	defer r.Unregister("render-ctx", entry)
	if !r.Cancel("render-ctx") {
		t.Fatal("expected registered cancel")
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("cancel did not fire")
	}
}
