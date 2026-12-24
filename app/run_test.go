package app

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/logx"
	"github.com/haozing/ploykit/platform/workers"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	return addr
}

func TestRunServeFailureStopsWorkersPromptly(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()

	out := &syncBuffer{}
	log := logx.New(logx.Options{Level: "info", Format: "text", Writer: out})
	w := workers.NewWorkers(log)
	w.SetDrainBudget("slow", 30*time.Second)
	ctxDone := make(chan struct{})
	w.AddFunc("slow", func(ctx context.Context) error {
		<-ctx.Done()
		close(ctxDone)
		return nil
	})

	a := &App{
		cfg:     Config{Addr: ln.Addr().String(), DevCode: "000000"},
		log:     log,
		workers: w,
		handler: http.NotFoundHandler(),
	}

	start := time.Now()
	err = a.Run(context.Background())
	require.Error(t, err, "bind failure must surface as a serve error")
	assert.Contains(t, err.Error(), "serve:")
	assert.Less(t, time.Since(start), 2*time.Second,
		"serve failure must cancel workers instead of waiting out the 30s drain budget")
	select {
	case <-ctxDone:
	default:
		t.Fatal("worker context was not canceled on serve failure")
	}
}

func TestRunGracefulShutdown(t *testing.T) {
	addr := freeAddr(t)
	out := &syncBuffer{}
	log := logx.New(logx.Options{Level: "info", Format: "text", Writer: out})
	w := workers.NewWorkers(log)

	a := &App{
		cfg:     Config{Addr: addr, DevCode: "000000"},
		log:     log,
		workers: w,
		mux:     nil,
		handler: http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			_, _ = rw.Write([]byte("ok"))
		}),
	}

	hooked := false
	a.OnShutdown(func(ctx context.Context) error {
		hooked = true
		return nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()

	// Wait for the listening log line that the reference app emits before bind.
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(out.String(), "listening") {
		if time.Now().After(deadline) {
			t.Fatalf("Run did not log listening; log:\n%s", out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Wait until the server is actually answering.
	client := &http.Client{Timeout: 200 * time.Millisecond}
	serving := false
	for time.Now().Before(deadline) {
		resp, err := client.Get("http://" + addr + "/")
		if err == nil {
			_ = resp.Body.Close()
			serving = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.True(t, serving, "server did not start serving")

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after context cancellation")
	}
	assert.True(t, hooked, "OnShutdown hook must run")
	assert.Contains(t, out.String(), "bye")
}
