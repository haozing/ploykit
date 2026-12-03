package videoapp

import (
	"context"
	"sync"
)

// CancelRegistry carries the per-render context cancels for IN-FLIGHT renders
// (freefilm P1-12, made an explicit instance by remediation plan Task 17):
// the render worker registers one under the render's id when it picks the job
// up; the canceler fires it so the capture/encode pipeline stops instead of
// finishing into a discarded render. A queued render has no entry yet — the
// row CAS in the canceler already stopped it at the queue.
//
// One instance is created at the composition root and injected into BOTH the
// worker and the canceler (DB CAS is the cross-instance truth; the in-process
// registry only accelerates the stop). There is no package-level state: tests
// construct their own registry.
type CancelRegistry struct {
	mu      sync.Mutex
	cancels map[string]context.CancelFunc
}

// NewCancelRegistry creates an empty registry (plan Task 17 wiring point).
func NewCancelRegistry() *CancelRegistry {
	return &CancelRegistry{cancels: map[string]context.CancelFunc{}}
}

// Register wires a cancel for an in-flight render (worker-side).
func (r *CancelRegistry) Register(renderID string, cancel context.CancelFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancels == nil {
		r.cancels = map[string]context.CancelFunc{}
	}
	r.cancels[renderID] = cancel
}

// Cancel fires and forgets a registered cancel; reports whether one existed
// (canceler-side / the worker's own defer).
func (r *CancelRegistry) Cancel(renderID string) bool {
	r.mu.Lock()
	cancel, ok := r.cancels[renderID]
	if ok {
		delete(r.cancels, renderID)
	}
	r.mu.Unlock()
	if !ok {
		return false
	}
	cancel()
	return true
}
