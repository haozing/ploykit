package capx

// In-package tests for the batch-4 regressions (delivery-audit-video-studio
// §4 P9/P10): pool hard-cap semantics touch the unexported acquire seam and
// the unexported browserInstance type, so they live beside the code. The
// odd-dimension validation is exported but kept with its sibling for
// discoverability.

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubRuntime builds an INERT runtime (Enabled=false skips New's probe), then
// flips the flag and stamps stub paths: no real Chrome is ever started.
func stubRuntime(t *testing.T, poolSize int) *Runtime {
	t.Helper()
	disabled := false
	rt, err := New(Config{Enabled: &disabled, PoolSize: poolSize, ChromePath: "chrome-stub", FFMpegPath: "ffmpeg-stub"})
	require.NoError(t, err)
	enabled := true
	rt.cfg.Enabled = &enabled
	rt.chromePath = "chrome-stub"
	rt.ffmpegPath = "ffmpeg-stub"
	return rt
}

func TestPoolHardCap_NeverExceedsPoolSize(t *testing.T) {
	// PoolSize is a hard concurrency cap: with PoolSize slots and N concurrent
	// acquires, at most PoolSize instances are checked out at any time and at
	// most PoolSize launchers run concurrently; warm instances are reused
	// instead of relaunched. Regression for the unbounded launch found by the
	// audit (PoolSize=1 produced 12 browsers).
	const poolSize = 2
	const workers = 8
	rt := stubRuntime(t, poolSize)

	var inUse, peakInUse atomic.Int32
	var launches, activeLaunches, peakLaunches atomic.Int32
	rt.SetLauncherForTest(func(_ context.Context, _ *Runtime) (*browserInstance, error) {
		launches.Add(1)
		active := activeLaunches.Add(1)
		for {
			p := peakLaunches.Load()
			if active <= p || peakLaunches.CompareAndSwap(p, active) {
				break
			}
		}
		// Hold the launch briefly so overlapping launches would be observed.
		time.Sleep(5 * time.Millisecond)
		activeLaunches.Add(-1)
		return NewStubInstance(), nil
	})

	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, release, err := rt.acquire(ctx)
			if err != nil {
				errCh <- err
				return
			}
			n := inUse.Add(1)
			for {
				p := peakInUse.Load()
				if n <= p || peakInUse.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(20 * time.Millisecond) // hold briefly
			inUse.Add(-1)
			release()
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("acquire: %v", err)
	}

	if got := peakInUse.Load(); got > poolSize {
		t.Fatalf("peak checked-out instances = %d, want <= PoolSize (%d)", got, poolSize)
	} else if got < 1 {
		t.Fatalf("peak checked-out instances = %d, want >= 1", got)
	}
	if got := peakLaunches.Load(); got > poolSize {
		t.Fatalf("peak concurrent launches = %d, want <= PoolSize (%d)", got, poolSize)
	}
	if got := launches.Load(); got > poolSize {
		t.Fatalf("launch count = %d, want <= PoolSize (%d): warm instances must be reused", got, poolSize)
	}
}

// TestAcquire_LaunchCancellationKeepsSlotUntilLauncherExits pins the hard cap
// on the cancellation path: a caller that gives up while its launch is in
// flight must not release the PoolSize slot until the launcher goroutine has
// finished (and closed any half-launched instance); otherwise a loop of
// short-timeout callers could pile up unbounded concurrent launches.
func TestAcquire_LaunchCancellationKeepsSlotUntilLauncherExits(t *testing.T) {
	rt := stubRuntime(t, 1)
	defer func() { _ = rt.Close() }()

	launchStarted := make(chan struct{})
	rt.SetLauncherForTest(func(ctx context.Context, _ *Runtime) (*browserInstance, error) {
		close(launchStarted)
		<-ctx.Done()
		// A ctx-aware launcher still needs a moment to tear down its
		// half-started process; the PoolSize token must stay held meanwhile.
		time.Sleep(100 * time.Millisecond)
		return nil, ctx.Err()
	})

	ctx, cancel := context.WithCancel(context.Background())
	acquireDone := make(chan error, 1)
	go func() {
		_, _, err := rt.acquire(ctx)
		acquireDone <- err
	}()
	<-launchStarted
	cancel()

	// While the launcher is still unwinding, the only slot is occupied.
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer shortCancel()
	if _, _, err := rt.acquire(shortCtx); err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second acquire during in-flight launch = %v, want pool-exhausted deadline error", err)
	}
	if err := <-acquireDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled acquire = %v, want context.Canceled", err)
	}

	// Once the launcher has exited, the slot is free again.
	rt.SetLauncherForTest(func(_ context.Context, _ *Runtime) (*browserInstance, error) {
		return NewStubInstance(), nil
	})
	okCtx, okCancel := context.WithTimeout(context.Background(), time.Second)
	defer okCancel()
	if _, release, err := rt.acquire(okCtx); err != nil {
		t.Fatalf("acquire after launcher finished: %v", err)
	} else {
		release()
	}
}

// TestRuntime_CloseRejectsNewAcquires pins Close's lifecycle contract: after
// Close, Available() is false and acquire refuses new work instead of
// launching another browser; an instance checked out before Close is closed
// when released instead of re-entering the pool.
func TestRuntime_CloseRejectsNewAcquires(t *testing.T) {
	rt := stubRuntime(t, 1)
	var launches atomic.Int32
	rt.SetLauncherForTest(func(_ context.Context, _ *Runtime) (*browserInstance, error) {
		launches.Add(1)
		return NewStubInstance(), nil
	})
	inst, release, err := rt.acquire(context.Background())
	require.NoError(t, err)
	require.NotNil(t, inst)

	require.NoError(t, rt.Close())
	if rt.Available() {
		t.Fatal("Available() must be false after Close")
	}
	if _, _, err := rt.acquire(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("acquire after Close = %v, want ErrNotConfigured", err)
	}
	require.NoError(t, rt.Close(), "Close must be idempotent")

	release()
	if got := launches.Load(); got != 1 {
		t.Fatalf("launches after Close = %d, want 1 (no new browser after Close)", got)
	}
	if len(rt.pool) != 0 {
		t.Fatalf("pool holds %d instance(s) after Close, want 0 (checked-out instance must close on release)", len(rt.pool))
	}
}

// TestRuntime_CloseConcurrentWithAcquire exercises Close racing the first
// acquire (the old lazy pool init raced Close's drain); meaningful under
// `go test -race`.
func TestRuntime_CloseConcurrentWithAcquire(t *testing.T) {
	rt := stubRuntime(t, 1)
	rt.SetLauncherForTest(func(_ context.Context, _ *Runtime) (*browserInstance, error) {
		return NewStubInstance(), nil
	})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			if _, release, err := rt.acquire(ctx); err == nil {
				release()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		time.Sleep(time.Millisecond)
		_ = rt.Close()
	}()
	wg.Wait()
}

func TestFrameSpec_OddDimensionsRejected(t *testing.T) {
	// libx264 yuv420p requires even dimensions; the spec rejects odd values
	// upstream so callers fail with a clear message instead of a cryptic
	// ffmpeg error mid-render (audit §4 P10).
	err := (FrameSpec{Width: 1081, Height: 1920, FPS: 30, DurationFrames: 10}).Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "even")
	err = (FrameSpec{Width: 1080, Height: 1921, FPS: 30, DurationFrames: 10}).Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "even")
	require.NoError(t, (FrameSpec{Width: 1080, Height: 1920, FPS: 30, DurationFrames: 10}).Validate())
}
