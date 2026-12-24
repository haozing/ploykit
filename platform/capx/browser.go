package capx

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/chromedp/chromedp"
)

// browserInstance is one warm headless browser process. Renders check it out
// of the runtime pool, run their whole job on a fresh tab, and hand it back;
// frames never start processes.
//
// ctx is the chromedp context that HOLDS the browser (it carries the Browser
// value after the launcher's first Run). Every render tab derives from it, so
// tabs reuse the warm process instead of silently spawning their own Chrome —
// deriving from a bare allocator context makes every NewContext start a new
// browser, and the launch-deadline ctx would kill the warm instance 20s after
// it entered the pool (delivery-audit-video-studio §4 P9).
type browserInstance struct {
	ctx    context.Context // browser-holding chromedp context; cancel stops the process
	cancel context.CancelFunc
	mu     sync.Mutex // serializes jobs on this instance
}

// close terminates the browser process. Idempotent.
func (b *browserInstance) close() {
	if b == nil || b.cancel == nil {
		return
	}
	b.cancel()
}

// defaultLauncher starts one headless Chrome-family instance with chromedp's
// ExecAllocator and waits until the browser is up (first Run forces
// allocation, bounded by cfg.LaunchTimeout and abortable via the caller's
// ctx).
//
// Lifecycle split (audit §4 P9): the launch timeout bounds ONLY the startup
// probe. The instance lives on a deadline-free chain — a warm instance must
// not die sitting in the pool, and a minutes-long render must not inherit
// the launch deadline.
func defaultLauncher(ctx context.Context, rt *Runtime) (*browserInstance, error) {
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(rt.chromePath),
		// Determinism-relevant flags beyond chromedp's defaults:
		// fixed color profile and a fresh temporary profile per instance
		// (already chromedp default) keep rasterization reproducible.
		chromedp.Flag("force-color-profile", "srgb"),
		chromedp.Flag("disable-gpu", true),
	)
	// The allocator and browser-holding contexts are deliberately NOT derived
	// from the caller's ctx: a warm instance outlives the render that triggered
	// its launch. Caller cancellation aborts only the startup probe below.
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), opts...)

	// Browser-holding context: the first Run below allocates the browser on
	// THIS context, so it carries the Browser value; render tabs derive from
	// it (chromedp.NewContext(inst.ctx)) and reuse the warm process instead of
	// allocating their own. Its cancellation kills the browser, so alive()
	// also observes a dead process through ctx.Err().
	browserCtx, browserCancel := chromedp.NewContext(allocCtx)

	// Startup probe: the probe runs in a goroutine so the launch timeout and
	// the caller's cancellation can abort it. Canceling browserCtx/allocCtx
	// kills the half-started browser process (exec.CommandContext is bound to
	// browserCtx).
	launchDone := make(chan error, 1)
	go func() {
		_, err := chromedp.Run(browserCtx, chromedp.Func(func(_ context.Context, _ *chromedp.Target) error {
			return nil
		}))
		launchDone <- err
	}()

	timer := time.NewTimer(rt.cfg.LaunchTimeout)
	defer timer.Stop()
	select {
	case runErr := <-launchDone:
		if runErr != nil {
			browserCancel()
			allocCancel()
			return nil, fmt.Errorf("capx: launch chrome: %w", runErr)
		}
	case <-timer.C:
		// Abort the probe and wait until the launcher goroutine has unwound
		// and the half-started process is gone before returning the slot.
		browserCancel()
		allocCancel()
		<-launchDone
		return nil, fmt.Errorf("capx: launch chrome: not ready within %s", rt.cfg.LaunchTimeout)
	case <-ctx.Done():
		browserCancel()
		allocCancel()
		<-launchDone
		return nil, fmt.Errorf("capx: launch chrome: %w", ctx.Err())
	}

	// close cancels the browser and reclaims the allocator: browserCancel
	// stops the browser context (and kills the process bound to it), then
	// allocCancel waits for the allocator to finish reaping it.
	return &browserInstance{ctx: browserCtx, cancel: func() {
		browserCancel()
		allocCancel()
	}}, nil
}

// alive reports whether the browser behind this instance is still usable.
// chromedp cancels the browser-holding context when the process dies, so a
// cancelled ctx is the signal that this instance must not be handed to
// another job. Nil-safe (a zero instance reads as dead).
func (b *browserInstance) alive() bool {
	if b == nil || b.ctx == nil {
		return false
	}
	return b.ctx.Err() == nil
}
