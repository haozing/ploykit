package videoapp

import (
	"context"
	"sync"
)

// renderCancels carries a per-render context cancel for IN-FLIGHT renders
// (freefilm P1-12). The render worker registers one under the render's id
// when it picks the job up; CancelRegisteredRender fires it so the capture/
// encode pipeline stops instead of finishing into a discarded render. A
// queued render has no entry yet — the row CAS in CancelByUser already
// stopped it at the queue.
var renderCancels sync.Map // renderID (string) -> context.CancelFunc

// RegisterRenderCancel wires a cancel for an in-flight render.
func RegisterRenderCancel(renderID string, cancel context.CancelFunc) {
	renderCancels.Store(renderID, cancel)
}

// CancelRegisteredRender fires and forgets a registered cancel; reports
// whether one existed.
func CancelRegisteredRender(renderID string) bool {
	v, ok := renderCancels.LoadAndDelete(renderID)
	if !ok {
		return false
	}
	v.(context.CancelFunc)()
	return true
}
