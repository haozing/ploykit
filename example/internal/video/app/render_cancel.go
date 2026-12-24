package videoapp

import (
	"context"
	"sync"
)

// RenderCancelEntry identifies one registration so the owner can unregister
// it without affecting a replacement entry.
type RenderCancelEntry struct {
	cancel context.CancelFunc
}

// CancelRegistry carries the per-render context cancels for IN-FLIGHT renders
// (freefilm P1-12, made an explicit instance by remediation plan Task 17):
// the render worker registers one under the render's id when it picks the job
// up; the canceler fires it so the capture/encode pipeline stops instead of
// finishing into a discarded render. A queued render has no entry yet — the
// row CAS in the canceler already stopped it at the queue.
//
// One instance is created at the composition root and injected into BOTH the
// worker and the canceler (DB CAS is the cross-instance truth; the in-process
// registry only accelerates the stop). Registrations keep an opaque entry so
// a stale attempt's deferred cleanup can never remove or fire a newer
// attempt's handle for the same render id. There is no package-level state:
// tests construct their own registry.
type CancelRegistry struct {
	mu      sync.Mutex
	entries map[string]*RenderCancelEntry
}

// NewCancelRegistry creates an empty registry (plan Task 17 wiring point).
func NewCancelRegistry() *CancelRegistry {
	return &CancelRegistry{entries: map[string]*RenderCancelEntry{}}
}

// Register wires a cancel for an in-flight render (worker-side) and returns
// its registration handle. When another attempt already holds a handle for
// the same render id (at-least-once redelivery / rescue overlap), the old
// handle is fired before being replaced so the stale attempt stops instead
// of continuing un-cancellable.
func (r *CancelRegistry) Register(renderID string, cancel context.CancelFunc) *RenderCancelEntry {
	r.mu.Lock()
	if r.entries == nil {
		r.entries = map[string]*RenderCancelEntry{}
	}
	entry := &RenderCancelEntry{cancel: cancel}
	prev := r.entries[renderID]
	r.entries[renderID] = entry
	r.mu.Unlock()
	if prev != nil && prev.cancel != nil {
		prev.cancel()
	}
	return entry
}

// Unregister removes this attempt's registration WITHOUT firing it (the
// worker already has its own defer cancel for its context). A newer attempt's
// registration under the same id is left untouched.
func (r *CancelRegistry) Unregister(renderID string, entry *RenderCancelEntry) {
	if entry == nil {
		return
	}
	r.mu.Lock()
	if r.entries[renderID] == entry {
		delete(r.entries, renderID)
	}
	r.mu.Unlock()
}

// Cancel fires and forgets a registered cancel; reports whether one existed
// (canceler-side / the worker's own defer).
func (r *CancelRegistry) Cancel(renderID string) bool {
	r.mu.Lock()
	entry, ok := r.entries[renderID]
	if ok {
		delete(r.entries, renderID)
	}
	r.mu.Unlock()
	if !ok || entry == nil || entry.cancel == nil {
		return false
	}
	entry.cancel()
	return true
}
