package audit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

// webxRequestIDCtx builds a ctx that went through the real request-ID
// middleware (the same path production HTTP requests take).
func webxRequestIDCtx(t *testing.T, id string) context.Context {
	t.Helper()
	var got context.Context
	h := webx.RequestIDMiddleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.Context()
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if id != "" {
		req.Header.Set(webx.HeaderRequestID, id)
	}
	h.ServeHTTP(httptest.NewRecorder(), req)
	require.NotNil(t, got)
	return got
}

func TestRecorderRequestID_Sources(t *testing.T) {
	r := NewRecorder(nil, nil)

	t.Run("background ctx has no request id", func(t *testing.T) {
		assert.Nil(t, r.requestID(context.Background()))
	})
	t.Run("webx middleware ctx is read", func(t *testing.T) {
		assert.Equal(t, "req-webx-1", r.requestID(webxRequestIDCtx(t, "req-webx-1")))
	})
	t.Run("explicit WithRequestID overrides middleware", func(t *testing.T) {
		ctx := WithRequestID(webxRequestIDCtx(t, "req-webx-2"), "req-explicit")
		assert.Equal(t, "req-explicit", r.requestID(ctx))
	})
	t.Run("NUL in request id is sanitized", func(t *testing.T) {
		ctx := WithRequestID(context.Background(), "req\x00bad")
		assert.Equal(t, "reqbad", r.requestID(ctx))
	})
}

func TestRecord_UsesWebxRequestIDAndSanitizes(t *testing.T) {
	fake := &captureExecer{}
	r := NewRecorder(nil, nil)
	r.writer = fake
	ctx := webxRequestIDCtx(t, "req-http-1")

	r.Record(ctx, nil, &webx.Principal{UserID: "u1\x00", Email: "a\x00b@test.local", Source: webx.SourceSession},
		"task\x00.created", "task\x00", "t\x001", nil)

	require.Equal(t, 1, fake.calls)
	args := fake.args
	require.Len(t, args, 9)
	assert.Equal(t, "req-http-1", args[7], "request_id must come from webx.RequestIDFromCtx")
	assert.Equal(t, "u1", args[2], "actor_id NUL must be stripped")
	assert.Equal(t, "user", args[1])
	snapshot := args[3].(map[string]any)
	assert.Equal(t, "ab@test.local", snapshot["email"])
	assert.Equal(t, "task.created", args[4])
	assert.Equal(t, "task", args[5])
	assert.Equal(t, "t1", args[6])
}

func TestRecord_SystemActorIDIsNULL(t *testing.T) {
	fake := &captureExecer{}
	r := NewRecorder(nil, nil)
	r.writer = fake

	r.Record(context.Background(), nil, nil, "workspace.provisioned", "workspace", "w1", nil)
	require.Equal(t, 1, fake.calls)
	assert.Nil(t, fake.args[2], "system events must store actor_id NULL, not an empty string")
}
