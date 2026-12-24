package mcpx_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/mcpx"
	"github.com/haozing/ploykit/platform/webx"
)

type recordingObserver struct {
	mu    sync.Mutex
	calls []mcpx.ToolCall
}

func (o *recordingObserver) ToolCalled(_ context.Context, call mcpx.ToolCall) {
	o.mu.Lock()
	o.calls = append(o.calls, call)
	o.mu.Unlock()
}

func (o *recordingObserver) snapshot() []mcpx.ToolCall {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]mcpx.ToolCall, len(o.calls))
	copy(out, o.calls)
	return out
}

func TestObserverRecordsBoundedToolCalls(t *testing.T) {
	obs := &recordingObserver{}
	enabled := true
	m := mcpx.NewMount(mcpx.Config{Enabled: &enabled, Observer: obs}, func(s *mcp.Server) {
		type echoIn struct {
			Message string `json:"message" jsonschema:"text to echo"`
		}
		mcpx.AddTool(s, &mcp.Tool{Name: "echo", Description: "echo"},
			func(_ context.Context, _ *mcp.CallToolRequest, in echoIn) (*mcp.CallToolResult, map[string]string, error) {
				return nil, map[string]string{"echo": in.Message}, nil
			})
		mcpx.AddTool(s, &mcp.Tool{Name: "fail", Description: "fail"},
			func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
				return nil, nil, webx.NewRateLimitedRetry("slow down", 3*time.Second)
			})
	})
	srv := httptest.NewServer(webx.RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := webx.WithPrincipal(r.Context(), &webx.Principal{
			UserID:      "user-1",
			WorkspaceID: "ws-1",
			Source:      webx.SourcePAT,
		})
		m.Handler().ServeHTTP(w, r.WithContext(ctx))
	})))
	defer srv.Close()

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
	require.NoError(t, err)
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"message": "secret-payload"}})
	require.NoError(t, err)
	require.False(t, res.IsError)

	failRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "fail", Arguments: map[string]any{}})
	require.NoError(t, err)
	require.True(t, failRes.IsError)

	require.Eventually(t, func() bool { return len(obs.snapshot()) == 2 }, 2*time.Second, 10*time.Millisecond)
	calls := obs.snapshot()

	okCall := calls[0]
	assert.Equal(t, "echo", okCall.Tool)
	assert.Equal(t, mcpx.OutcomeOK, okCall.Outcome)
	assert.Equal(t, "pat", okCall.PrincipalSource)
	assert.Equal(t, "user-1", okCall.UserID)
	assert.Equal(t, "ws-1", okCall.WorkspaceID)
	assert.NotEmpty(t, okCall.RequestID)
	assert.GreaterOrEqual(t, okCall.Duration, time.Duration(0))

	// The observation has no argument/result fields at all; assert the JSON
	// projection carries neither the secret argument nor the echo output.
	b, err := json.Marshal(okCall)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "secret-payload")
	assert.NotContains(t, string(b), "message")

	errCall := calls[1]
	assert.Equal(t, "fail", errCall.Tool)
	assert.Equal(t, mcpx.OutcomeError, errCall.Outcome)
	assert.Equal(t, webx.CodeRateLimited, errCall.ErrorCode)
}

func TestObserverRecordsToolErrorResultAndCodedError(t *testing.T) {
	obs := &recordingObserver{}
	enabled := true
	m := mcpx.NewMount(mcpx.Config{Enabled: &enabled, Observer: obs}, func(s *mcp.Server) {
		mcpx.AddTool(s, &mcp.Tool{Name: "quota_result", Description: "quota"},
			func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
				return mcpx.ToolErrorResult(webx.NewQuotaExceeded("out of quota")), nil, nil
			})
		mcpx.AddTool(s, &mcp.Tool{Name: "scope_error", Description: "scope"},
			func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
				return nil, nil, &mcpx.CodedError{Code: webx.CodeForbidden, Err: errors.New("scope denied")}
			})
	})
	srv := httptest.NewServer(m.Handler())
	defer srv.Close()

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
	require.NoError(t, err)
	defer session.Close()
	_, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "quota_result", Arguments: map[string]any{}})
	require.NoError(t, err)
	_, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "scope_error", Arguments: map[string]any{}})
	require.NoError(t, err)

	require.Eventually(t, func() bool { return len(obs.snapshot()) == 2 }, 2*time.Second, 10*time.Millisecond)
	calls := obs.snapshot()
	assert.Equal(t, mcpx.OutcomeError, calls[0].Outcome)
	assert.Equal(t, webx.CodeQuotaExceeded, calls[0].ErrorCode)
	assert.Equal(t, mcpx.OutcomeError, calls[1].Outcome)
	assert.Equal(t, webx.CodeForbidden, calls[1].ErrorCode)
}

func TestObserverNilIsZeroOverhead(t *testing.T) {
	enabled := true
	m := mcpx.NewMount(mcpx.Config{Enabled: &enabled}, func(s *mcp.Server) {
		type in struct{}
		mcpx.AddTool(s, &mcp.Tool{Name: "ping", Description: "ping"},
			func(_ context.Context, _ *mcp.CallToolRequest, _ in) (*mcp.CallToolResult, string, error) {
				return nil, "pong", nil
			})
	})
	require.NotNil(t, m.Server())
}

func TestClassifyTimeoutOutcome(t *testing.T) {
	obs := &recordingObserver{}
	enabled := true
	m := mcpx.NewMount(mcpx.Config{Enabled: &enabled, Observer: obs}, func(s *mcp.Server) {
		mcpx.AddTool(s, &mcp.Tool{Name: "slow", Description: "slow"},
			func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
				return nil, nil, context.DeadlineExceeded
			})
	})
	srv := httptest.NewServer(m.Handler())
	defer srv.Close()

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
	require.NoError(t, err)
	defer session.Close()
	_, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "slow", Arguments: map[string]any{}})
	require.NoError(t, err)

	require.Eventually(t, func() bool { return len(obs.snapshot()) == 1 }, 2*time.Second, 10*time.Millisecond)
	call := obs.snapshot()[0]
	assert.Equal(t, mcpx.OutcomeTimeout, call.Outcome)
	assert.Equal(t, "E_TIMEOUT", call.ErrorCode)
}

func TestAddToolRecoversHandlerPanicWithoutObserver(t *testing.T) {
	enabled := true
	m := mcpx.NewMount(mcpx.Config{Enabled: &enabled}, func(s *mcp.Server) {
		type in struct{}
		mcpx.AddTool(s, &mcp.Tool{Name: "boom", Description: "boom"},
			func(_ context.Context, _ *mcp.CallToolRequest, _ in) (*mcp.CallToolResult, any, error) {
				panic("handler exploded with secret details")
			})
		mcpx.AddTool(s, &mcp.Tool{Name: "ping", Description: "ping"},
			func(_ context.Context, _ *mcp.CallToolRequest, _ in) (*mcp.CallToolResult, any, error) {
				return nil, "pong", nil
			})
	})
	srv := httptest.NewServer(m.Handler())
	defer srv.Close()

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
	require.NoError(t, err)
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "boom", Arguments: map[string]any{}})
	require.NoError(t, err, "a handler panic must surface as a tool error, not a dead server")
	require.True(t, res.IsError)
	if te, ok := res.StructuredContent.(*mcpx.ToolError); ok {
		assert.Equal(t, webx.CodeInternal, te.Code)
	}
	b, _ := json.Marshal(res.StructuredContent)
	assert.NotContains(t, string(b), "secret details", "panic value must not reach the caller")

	// The server is still alive and serves subsequent calls.
	okRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "ping", Arguments: map[string]any{}})
	require.NoError(t, err)
	assert.False(t, okRes.IsError)
}

type panicObserver struct{}

func (panicObserver) ToolCalled(context.Context, mcpx.ToolCall) { panic("observer exploded") }

func TestAddToolRecoversHandlerPanicWithObserver(t *testing.T) {
	obs := &recordingObserver{}
	enabled := true
	m := mcpx.NewMount(mcpx.Config{Enabled: &enabled, Observer: obs}, func(s *mcp.Server) {
		mcpx.AddTool(s, &mcp.Tool{Name: "boom", Description: "boom"},
			func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
				panic("boom")
			})
	})
	srv := httptest.NewServer(m.Handler())
	defer srv.Close()

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
	require.NoError(t, err)
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "boom", Arguments: map[string]any{}})
	require.NoError(t, err)
	require.True(t, res.IsError)

	require.Eventually(t, func() bool { return len(obs.snapshot()) == 1 }, 2*time.Second, 10*time.Millisecond)
	call := obs.snapshot()[0]
	assert.Equal(t, mcpx.OutcomeError, call.Outcome)
	assert.Equal(t, webx.CodeInternal, call.ErrorCode)
}

func TestObserverPanicIsContained(t *testing.T) {
	panicObs := panicObserver{}
	enabled := true
	m := mcpx.NewMount(mcpx.Config{Enabled: &enabled, Observer: panicObs}, func(s *mcp.Server) {
		mcpx.AddTool(s, &mcp.Tool{Name: "ping", Description: "ping"},
			func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
				return nil, "pong", nil
			})
	})
	srv := httptest.NewServer(m.Handler())
	defer srv.Close()

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
	require.NoError(t, err)
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "ping", Arguments: map[string]any{}})
	require.NoError(t, err, "observer panic must not fail or crash the tool call")
	assert.False(t, res.IsError)
	require.GreaterOrEqual(t, len(res.Content), 1)
	txt, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	assert.Contains(t, txt.Text, "pong")
}
