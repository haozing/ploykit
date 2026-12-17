package mcpx_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/mcpx"
	"github.com/haozing/ploykit/platform/webx"
)

func TestToolErrorFrom(t *testing.T) {
	t.Run("rate limited retryable with retry-after", func(t *testing.T) {
		te := mcpx.ToolErrorFrom(webx.NewRateLimitedRetry("slow down", 1500*time.Millisecond))
		require.NotNil(t, te)
		assert.Equal(t, webx.CodeRateLimited, te.Code)
		assert.True(t, te.Retryable)
		assert.Equal(t, 2, te.RetryAfterSeconds)
		assert.Empty(t, te.NextAction)
	})

	t.Run("503 retryable", func(t *testing.T) {
		te := mcpx.ToolErrorFrom(webx.NewError(503, "E_UNAVAILABLE", "temporarily unavailable"))
		require.NotNil(t, te)
		assert.True(t, te.Retryable)
	})

	t.Run("quota exhausted non-retryable with next action", func(t *testing.T) {
		te := mcpx.ToolErrorFrom(webx.NewQuotaExceeded("quota exhausted"))
		require.NotNil(t, te)
		assert.Equal(t, webx.CodeQuotaExceeded, te.Code)
		assert.False(t, te.Retryable)
		assert.Equal(t, "buy_credit_pack_or_upgrade_plan", te.NextAction)
	})

	t.Run("deadline and cancel", func(t *testing.T) {
		te := mcpx.ToolErrorFrom(context.DeadlineExceeded)
		require.NotNil(t, te)
		assert.Equal(t, "E_TIMEOUT", te.Code)
		assert.True(t, te.Retryable)

		te = mcpx.ToolErrorFrom(context.Canceled)
		require.NotNil(t, te)
		assert.Equal(t, "E_CANCELLED", te.Code)
		assert.False(t, te.Retryable)
	})

	t.Run("unknown errors sanitized", func(t *testing.T) {
		te := mcpx.ToolErrorFrom(errors.New(`ERROR: relation "secret_table" does not exist`))
		require.NotNil(t, te)
		assert.Equal(t, "E_INTERNAL", te.Code)
		assert.Equal(t, "internal tool error", te.Message)
		assert.False(t, te.Retryable)

		te = mcpx.ToolErrorFrom(nil)
		assert.Nil(t, te)
	})
}

func TestToolErrorResultSerializesStructuredPayload(t *testing.T) {
	res := mcpx.ToolErrorResult(webx.NewRateLimitedRetry("slow down", 2*time.Second))
	require.NotNil(t, res)
	assert.True(t, res.IsError)
	require.Len(t, res.Content, 1)
	txt, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	var decoded mcpx.ToolError
	require.NoError(t, json.Unmarshal([]byte(txt.Text), &decoded))
	assert.Equal(t, webx.CodeRateLimited, decoded.Code)
	assert.True(t, decoded.Retryable)
	assert.Equal(t, 2, decoded.RetryAfterSeconds)
	assert.NotNil(t, res.StructuredContent)
}

func TestToolErrorResultRealTransport(t *testing.T) {
	enabled := true
	m := mcpx.NewMount(mcpx.Config{Enabled: &enabled}, func(s *mcp.Server) {
		mcpx.AddTool(s, &mcp.Tool{Name: "rate_limited", Description: "429"},
			func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
				return mcpx.ToolErrorResult(webx.NewRateLimitedRetry("slow down", 2*time.Second)), nil, nil
			})
		mcpx.AddTool(s, &mcp.Tool{Name: "quota", Description: "402"},
			func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
				return mcpx.ToolErrorResult(webx.NewQuotaExceeded("out of quota")), nil, nil
			})
	})
	srv := httptest.NewServer(m.Handler())
	defer srv.Close()

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
	require.NoError(t, err)
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "rate_limited", Arguments: map[string]any{}})
	require.NoError(t, err)
	require.True(t, res.IsError)
	raw, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	var rl mcpx.ToolError
	require.NoError(t, json.Unmarshal(raw, &rl))
	assert.Equal(t, webx.CodeRateLimited, rl.Code)
	assert.True(t, rl.Retryable)
	assert.Equal(t, 2, rl.RetryAfterSeconds)

	res, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "quota", Arguments: map[string]any{}})
	require.NoError(t, err)
	require.True(t, res.IsError)
	raw, err = json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	var qe mcpx.ToolError
	require.NoError(t, json.Unmarshal(raw, &qe))
	assert.Equal(t, webx.CodeQuotaExceeded, qe.Code)
	assert.False(t, qe.Retryable)
	assert.Equal(t, "buy_credit_pack_or_upgrade_plan", qe.NextAction)
}

func TestTaskErrorFrom(t *testing.T) {
	te := mcpx.TaskErrorFrom(webx.NewQuotaExceeded("out of quota"))
	require.NotNil(t, te)
	assert.Equal(t, webx.CodeQuotaExceeded, te.Code)
	assert.False(t, te.Retryable)
	assert.Nil(t, mcpx.TaskErrorFrom(nil))
}
