package videomcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/mcpx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	videoapp "myproduct/internal/video/app"
)

func TestRenderTaskViewHelpers(t *testing.T) {
	assert.Equal(t, "queued", renderStage(videoapp.RenderQueued))
	assert.Equal(t, "rendering", renderStage(videoapp.RenderRunning))
	assert.Equal(t, "completed", renderStage(videoapp.RenderSucceeded))
	assert.Equal(t, "failed", renderStage(videoapp.RenderFailed))
	assert.Equal(t, "interrupted", renderStage(videoapp.RenderInterrupted))

	assert.Equal(t, 2, renderPollAfterSeconds(videoapp.RenderQueued))
	assert.Equal(t, 2, renderPollAfterSeconds(videoapp.RenderRunning))
	assert.Equal(t, 0, renderPollAfterSeconds(videoapp.RenderSucceeded))
	assert.True(t, renderRetryable(videoapp.RenderFailed))
	assert.True(t, renderRetryable(videoapp.RenderInterrupted))
	assert.False(t, renderRetryable(videoapp.RenderSucceeded))
}

func decodeToolError(t *testing.T, res *mcp.CallToolResult) mcpx.ToolError {
	t.Helper()
	require.NotNil(t, res)
	require.True(t, res.IsError)
	require.NotEmpty(t, res.Content)
	txt, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	var te mcpx.ToolError
	require.NoError(t, json.Unmarshal([]byte(txt.Text), &te))
	return te
}

func TestRenderTaskViewFields(t *testing.T) {
	now := time.Now().UTC()
	r := &videoapp.Render{ID: "r1", Status: videoapp.RenderRunning, FramesDone: 10, FramesTotal: 40, UpdatedAt: now}
	out := renderTaskViewFields(r)
	assert.Equal(t, "r1", out["id"])
	assert.Equal(t, "rendering", out["stage"])
	assert.Equal(t, 10, out["current"])
	assert.Equal(t, 40, out["total"])
	assert.Equal(t, 25, out["progress_percent"])
	assert.Equal(t, 2, out["poll_after_seconds"])
	assert.False(t, out["retryable"].(bool))
	assert.Equal(t, now, out["updated_at"])
	assert.NotContains(t, out, "result_reuse_hint")

	done := renderTaskViewFields(&videoapp.Render{ID: "r2", Status: videoapp.RenderSucceeded, FramesDone: 40, FramesTotal: 40})
	assert.Equal(t, "completed", done["stage"])
	assert.Equal(t, 100, done["progress_percent"])
	assert.Equal(t, 0, done["poll_after_seconds"])
	assert.Contains(t, done, "result_reuse_hint")

	failed := renderTaskViewFields(&videoapp.Render{ID: "r3", Status: videoapp.RenderFailed, FramesDone: 3, FramesTotal: 40, Error: "boom"})
	assert.Equal(t, "failed", failed["stage"])
	assert.True(t, failed["retryable"].(bool))
	assert.Equal(t, "internal tool error", failed["error"], "raw pipeline error must be sanitized")
	safe := renderTaskViewFields(&videoapp.Render{ID: "r4", Status: videoapp.RenderFailed, Error: "E_VIDEO_IR_INVALID: bad field"})
	assert.Equal(t, "E_VIDEO_IR_INVALID: bad field", safe["error"])
}

func TestVideoToolErrorResultMapping(t *testing.T) {
	te := decodeToolError(t, videoToolErrorResult(webx.NewQuotaExceeded("quota exhausted")))
	assert.Equal(t, webx.CodeQuotaExceeded, te.Code)
	assert.False(t, te.Retryable)
	assert.Equal(t, "buy_credit_pack_or_upgrade_plan", te.NextAction)

	te = decodeToolError(t, videoToolErrorResult(webx.NewRateLimitedRetry("slow down", 2*time.Second)))
	assert.Equal(t, webx.CodeRateLimited, te.Code)
	assert.True(t, te.Retryable)
	assert.Equal(t, 2, te.RetryAfterSeconds)

	te = decodeToolError(t, videoToolErrorResult(fmt.Errorf("%w: missing permission", ErrScopeDenied)))
	assert.Equal(t, webx.CodeForbidden, te.Code)
	assert.False(t, te.Retryable)

	te = decodeToolError(t, videoToolErrorResult(errors.New(`ERROR: relation "secret_table" does not exist (SQLSTATE 42P01)`)))
	assert.Equal(t, "E_INTERNAL", te.Code)
	assert.Equal(t, "internal tool error", te.Message)
	assert.False(t, te.Retryable)
	assert.Nil(t, videoToolErrorResult(nil))
}

// failingStore returns a fake Postgres-flavoured error from every Open call so
// the full MCP transport path (handler → node loader → store) is exercised
// with an untyped infrastructure error.
type failingStore struct{}

func (failingStore) Put(context.Context, string, string, io.Reader) (storagex.Object, error) {
	return storagex.Object{}, errors.New(`ERROR: relation "secret_table" does not exist`)
}
func (failingStore) Open(context.Context, string) (io.ReadCloser, storagex.Object, error) {
	return nil, storagex.Object{}, errors.New(`ERROR: relation "secret_table" does not exist (SQLSTATE 42P01)`)
}
func (failingStore) List(context.Context, string) ([]storagex.Object, error) {
	return nil, errors.New(`ERROR: relation "secret_table" does not exist`)
}
func (failingStore) Delete(context.Context, string) error {
	return errors.New(`ERROR: relation "secret_table" does not exist`)
}
func (failingStore) DeleteMulti(context.Context, ...string) error {
	return errors.New(`ERROR: relation "secret_table" does not exist`)
}
func (failingStore) URL(string) string { return "" }
func (failingStore) Presign(context.Context, string, time.Duration) (string, error) {
	return "", errors.New(`ERROR: relation "secret_table" does not exist`)
}

// TestVideoToolUnknownErrorSanitizedTransport drives a real MCP server+client
// over in-memory transports: the handler reaches an untyped storage error
// containing fake SQL identifiers and the client must receive the structured
// E_INTERNAL envelope with none of the sensitive substrings.
func TestVideoToolUnknownErrorSanitizedTransport(t *testing.T) {
	deps := Deps{
		Svc:   videoapp.NewProjectService(nil, videoapp.Ports{}, nil),
		Store: failingStore{},
	}
	res := runToolViaTransport(t, deps, "video_embed_node", map[string]any{
		"project_id":   "00000000-0000-0000-0000-000000000001",
		"manifest_key": "video/ws1/nodes/secret_table.manifest.json",
		"at_frame":     0,
	}, ScopeWrite)
	require.NotNil(t, res)
	require.True(t, res.IsError)
	text := resultText(t, res)
	assert.NotContains(t, text, "secret_table", "SQL identifier must not leak")
	assert.NotContains(t, text, "relation", "relation name must not leak")
	assert.NotContains(t, text, "SQLSTATE", "driver error must not leak")
	assert.NotContains(t, text, "manifest.json", "storage key must not leak")
	var te mcpx.ToolError
	require.NoError(t, json.Unmarshal([]byte(text), &te), "tool result must be a structured ToolError JSON: %s", text)
	assert.Equal(t, "E_INTERNAL", te.Code)
	assert.Equal(t, "internal tool error", te.Message)
	assert.False(t, te.Retryable)
}

// TestVideoToolValidationErrorStructuredTransport verifies adapter validation
// errors survive as explicit E_VALIDATION with the actionable message.
func TestVideoToolValidationErrorStructuredTransport(t *testing.T) {
	deps := Deps{Svc: videoapp.NewProjectService(nil, videoapp.Ports{}, nil)}
	res := runToolViaTransport(t, deps, "video_set_script", map[string]any{
		"project_id": "00000000-0000-0000-0000-000000000001",
		"script":     "   ",
	}, ScopeWrite)
	require.NotNil(t, res)
	require.True(t, res.IsError)
	te := decodeToolError(t, res)
	assert.Equal(t, webx.CodeValidation, te.Code)
	assert.Contains(t, te.Message, "script is required")
	assert.Contains(t, te.Message, "word table")
	assert.False(t, te.Retryable)
}

func TestRenderTerminalErrSanitizesRecordedDetail(t *testing.T) {
	unsafe := renderTerminalErr(&videoapp.Render{
		ID: "r1", Status: videoapp.RenderFailed,
		Error: `put output: open /var/tmp/video/r1.mp4 failed: relation "secret_table" does not exist`,
	}, "proj-1")
	require.Error(t, unsafe)
	assert.NotContains(t, unsafe.Error(), "secret_table")
	assert.NotContains(t, unsafe.Error(), "/var/tmp")
	assert.Contains(t, unsafe.Error(), "internal tool error")
	te := decodeToolError(t, videoToolErrorResult(unsafe))
	assert.Equal(t, "E_INTERNAL", te.Code)
	assert.False(t, te.Retryable)

	safe := renderTerminalErr(&videoapp.Render{
		ID: "r2", Status: videoapp.RenderFailed,
		Error: "E_VIDEO_IR_INVALID: elements[0].x is required",
	}, "proj-1")
	require.Error(t, safe)
	te = decodeToolError(t, videoToolErrorResult(safe))
	assert.Equal(t, "E_VIDEO_IR_INVALID", te.Code)
	assert.Contains(t, te.Message, "elements[0].x is required")
	assert.False(t, te.Retryable)
}
