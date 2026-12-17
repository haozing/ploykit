package mcpx

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

type observerFunc func(ctx context.Context, call ToolCall)

func (f observerFunc) ToolCalled(ctx context.Context, call ToolCall) { f(ctx, call) }

// TestNotifyObserverUsesLiveBoundedContext proves the observer invocation
// path hands implementations a non-canceled context with a deadline even when
// the request context was already canceled or past its deadline, while
// context values stay visible.
func TestNotifyObserverUsesLiveBoundedContext(t *testing.T) {
	type ctxKey struct{}
	cases := []struct {
		name string
		make func() (context.Context, context.CancelFunc)
	}{
		{
			name: "canceled request context",
			make: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.WithValue(context.Background(), ctxKey{}, "req-1"))
				cancel()
				return ctx, cancel
			},
		},
		{
			name: "expired request deadline",
			make: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithDeadline(context.WithValue(context.Background(), ctxKey{}, "req-1"), time.Now().Add(-time.Second))
				return ctx, cancel
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reqCtx, cancel := tc.make()
			defer cancel()
			if tc.name == "expired request deadline" {
				<-reqCtx.Done()
			} else {
				<-reqCtx.Done()
			}

			var (
				calls    int
				gotErr   error
				deadline time.Time
				hasDL    bool
				val      any
				gotCall  ToolCall
			)
			notifyObserver(reqCtx, observerFunc(func(ctx context.Context, call ToolCall) {
				calls++
				gotErr = ctx.Err()
				deadline, hasDL = ctx.Deadline()
				val = ctx.Value(ctxKey{})
				gotCall = call
			}), ToolCall{Tool: "video_render", Outcome: OutcomeCancelled, RequestID: "req-1"})

			assert.Equal(t, 1, calls, "observer must still be invoked and record the call")
			assert.NoError(t, gotErr, "observer context must not inherit cancellation")
			assert.True(t, hasDL, "observer context must carry a bounded deadline")
			assert.False(t, deadline.IsZero())
			assert.Equal(t, "req-1", val, "context values must survive WithoutCancel")
			assert.Equal(t, "video_render", gotCall.Tool)
		})
	}
}
