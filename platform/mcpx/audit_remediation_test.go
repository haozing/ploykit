package mcpx_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/mcpx"
	"github.com/haozing/ploykit/platform/webx"
)

func TestMcpx_ToolTimeoutCancelsTool(t *testing.T) {
	enabled := true
	var canceled bool
	m := mcpx.NewMount(mcpx.Config{Enabled: &enabled, ToolTimeout: 50 * time.Millisecond}, func(s *mcp.Server) {
		mcpx.AddTool(s, &mcp.Tool{Name: "slow", Description: "slow"}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			select {
			case <-ctx.Done():
				canceled = true
				return mcpx.ToolErrorResult(webx.NewError(504, webx.CodeTimeout, "request timed out")), nil, nil
			case <-time.After(2 * time.Second):
				return nil, "too late", nil
			}
		})
	})
	defer m.Close()
	srv := httptest.NewServer(m.Handler())
	defer srv.Close()

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
	require.NoError(t, err)
	defer session.Close()

	start := time.Now()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "slow", Arguments: map[string]any{}})
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 1500*time.Millisecond)
	assert.True(t, canceled)
	assert.True(t, res.IsError)
}

func TestMcpx_CrossOriginProtectionRejectsForeignOrigin(t *testing.T) {
	enabled := true
	m := mcpx.NewMount(mcpx.Config{Enabled: &enabled}, nil)
	srv := httptest.NewServer(m.Handler())
	defer srv.Close()

	req, err := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}

func TestMcpx_MaxRequestBodyBytesEnforced(t *testing.T) {
	enabled := true
	m := mcpx.NewMount(mcpx.Config{Enabled: &enabled, MaxRequestBodyBytes: 32}, nil)
	srv := httptest.NewServer(m.Handler())
	defer srv.Close()

	big := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"` + strings.Repeat("x", 2048) + `"}}}`
	req, err := http.NewRequest(http.MethodPost, srv.URL, bytes.NewReader([]byte(big)))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	assert.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)
}

func TestMcpx_ToolErrorResultUnserializableDetails(t *testing.T) {
	err := webx.NewError(http.StatusBadRequest, "E_BAD", "bad")
	te := &mcpx.ToolError{Code: "E_BAD", Message: "bad", Details: map[string]any{"bad": make(chan int)}}
	_ = err
	res := mcpx.ToolErrorResult(te)
	require.True(t, res.IsError)
	require.Len(t, res.Content, 1)
	txt := res.Content[0].(*mcp.TextContent).Text
	assert.Contains(t, txt, "E_BAD")
	assert.NotEmpty(t, txt)
}

func TestMcpx_CloseIsSafe(t *testing.T) {
	enabled := true
	m := mcpx.NewMount(mcpx.Config{Enabled: &enabled, Observer: &recordingObserver{}}, nil)
	m.Close()
	m.Close()
	disabled := mcpx.NewMount(mcpx.Config{}, nil)
	disabled.Close()
}
