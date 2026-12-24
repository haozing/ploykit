package workers

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakePruner struct {
	mu       sync.Mutex
	calls    int
	batches  []int64
	err      error
	batchArg int
	ttlArgs  [2]time.Duration
	called   chan struct{}
}

func (f *fakePruner) DeleteAged(_ context.Context, archivedTTL, readTTL time.Duration, batch int) (int64, error) {
	f.mu.Lock()
	f.calls++
	idx := f.calls - 1
	f.batchArg = batch
	f.ttlArgs = [2]time.Duration{archivedTTL, readTTL}
	err := f.err
	var n int64
	if idx < len(f.batches) {
		n = f.batches[idx]
	} else if len(f.batches) > 0 {
		n = f.batches[len(f.batches)-1]
	}
	ch := f.called
	f.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	if err != nil {
		return 0, err
	}
	return n, nil
}

func (f *fakePruner) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func silentLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestRetentionWorkerRoundDrainsBacklog(t *testing.T) {
	f := &fakePruner{batches: []int64{100, 100, 37}}
	w := &RetentionWorker{Repo: f, Batch: 100, Log: silentLogger()}

	require.NoError(t, w.round(context.Background()))
	assert.Equal(t, 3, f.callCount(), "round must keep calling DeleteAged until a short batch")
	assert.Equal(t, 100, f.batchArg)
}

func TestRetentionWorkerRoundStopsAtMaxBatches(t *testing.T) {
	f := &fakePruner{batches: []int64{10}} // always a full batch
	w := &RetentionWorker{Repo: f, Batch: 10, Log: silentLogger()}

	require.NoError(t, w.round(context.Background()))
	assert.Equal(t, maxBatchesPerRetentionRound, f.callCount(), "a huge backlog must not pin one round forever")
}

func TestRetentionWorkerRoundReturnsError(t *testing.T) {
	boom := errors.New("db down")
	f := &fakePruner{err: boom}
	w := &RetentionWorker{Repo: f, Batch: 100, Log: silentLogger()}

	err := w.round(context.Background())
	require.ErrorIs(t, err, boom)
	assert.Equal(t, 1, f.callCount())
}

func TestRetentionWorkerRoundAppliesDefaults(t *testing.T) {
	f := &fakePruner{batches: []int64{0}}
	w := &RetentionWorker{Repo: f, Log: silentLogger()}

	require.NoError(t, w.round(context.Background()))
	assert.Equal(t, defaultRetentionBatch, f.batchArg)
	assert.Equal(t, defaultArchivedTTL, f.ttlArgs[0])
	assert.Equal(t, defaultReadTTL, f.ttlArgs[1])
}

func TestRetentionWorkerRunSweepsImmediatelyAndStopsOnCancel(t *testing.T) {
	called := make(chan struct{}, 1)
	f := &fakePruner{batches: []int64{0}, called: called}
	w := &RetentionWorker{Repo: f, Every: time.Hour, Log: silentLogger()}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()

	select {
	case <-called:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("Run did not sweep immediately on startup")
	}
	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop after context cancellation")
	}
}

func TestRetentionWorkerRunLogsRoundErrorsAndContinues(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	called := make(chan struct{}, 1)
	f := &fakePruner{err: errors.New("permission denied"), called: called}
	w := &RetentionWorker{Repo: f, Every: time.Hour, Log: log}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()

	select {
	case <-called:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("Run did not call DeleteAged")
	}
	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop after context cancellation")
	}
	assert.Contains(t, buf.String(), "worker round failed")
	assert.Contains(t, buf.String(), "permission denied")
}
