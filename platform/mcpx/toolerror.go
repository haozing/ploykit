package mcpx

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/platform/webx"
)

// TaskView is the uniform polling contract for agent-triggered long-running
// work (video renders, imports, etc.). Products may add fields via Result,
// but the progress/backoff signals stay stable so an agent can poll the same
// way across every tool.
type TaskView struct {
	ID               string     `json:"id"`
	Status           string     `json:"status"` // queued|running|succeeded|failed|interrupted|cancelled
	Stage            string     `json:"stage,omitempty"`
	Current          int        `json:"current,omitempty"`
	Total            int        `json:"total,omitempty"`
	ProgressPercent  int        `json:"progress_percent,omitempty"`
	UpdatedAt        time.Time  `json:"updated_at"`
	PollAfterSeconds int        `json:"poll_after_seconds,omitempty"`
	Retryable        bool       `json:"retryable"`
	Result           any        `json:"result,omitempty"`
	Error            *TaskError `json:"error,omitempty"`
	ResultReuseHint  string     `json:"result_reuse_hint,omitempty"`
}

// TaskError is the structured failure carried by TaskView.Error.
type TaskError struct {
	Code              string `json:"code"`
	Message           string `json:"message"`
	Retryable         bool   `json:"retryable"`
	RetryAfterSeconds int    `json:"retry_after_seconds,omitempty"`
}

// ToolError is the stable MCP tool error payload. It is intentionally
// independent of webx.Error (which has no generic details/retryable fields):
// handlers and app adapters translate domain errors into this shape so an
// agent can tell "wait and retry" apart from "buy more quota".
type ToolError struct {
	Code              string         `json:"code"`
	Message           string         `json:"message"`
	Retryable         bool           `json:"retryable"`
	RetryAfterSeconds int            `json:"retry_after_seconds,omitempty"`
	Details           map[string]any `json:"details,omitempty"`
	NextAction        string         `json:"next_action,omitempty"`
}

func (e *ToolError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// ToolErrorFrom translates domain/transport errors into the MCP tool error
// contract:
//   - 429 / 503 (rate limit / temporarily unavailable): retryable with a wait
//     hint when webx.Error carries RetryAfter;
//   - quota exhausted: non-retryable, carrying a next_action so agents stop
//     retry loops and point the caller at purchasing/upgrading;
//   - deadline/cancel: classified explicitly;
//   - unknown errors: sanitized E_INTERNAL (never leaks SQL/stack text).
func ToolErrorFrom(err error) *ToolError {
	if err == nil {
		return nil
	}
	var existing *ToolError
	if errors.As(err, &existing) && existing != nil {
		return existing
	}
	var we *webx.Error
	if errors.As(err, &we) {
		te := &ToolError{Code: we.Code, Message: we.Message}
		if te.Code == "" {
			te.Code = "E_ERROR"
		}
		if we.RetryAfter > 0 {
			secs := int(math.Ceil(we.RetryAfter.Seconds()))
			if secs < 1 {
				secs = 1
			}
			te.RetryAfterSeconds = secs
		}
		switch {
		case we.Status == 429 || we.Status == 503:
			te.Retryable = true
		case we.Status == 402 || we.Code == webx.CodeQuotaExceeded:
			te.Retryable = false
			te.NextAction = "buy_credit_pack_or_upgrade_plan"
		}
		return te
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &ToolError{Code: "E_TIMEOUT", Message: "request timed out", Retryable: true}
	}
	if errors.Is(err, context.Canceled) {
		return &ToolError{Code: "E_CANCELLED", Message: "request cancelled", Retryable: false}
	}
	return &ToolError{Code: "E_INTERNAL", Message: "internal tool error", Retryable: false}
}

// TaskErrorFrom derives the TaskView error projection from a tool/domain
// error using the same classification rules as ToolErrorFrom.
func TaskErrorFrom(err error) *TaskError {
	te := ToolErrorFrom(err)
	if te == nil {
		return nil
	}
	return &TaskError{
		Code:              te.Code,
		Message:           te.Message,
		Retryable:         te.Retryable,
		RetryAfterSeconds: te.RetryAfterSeconds,
	}
}

// ToolErrorResult packs a ToolError as an MCP tool error result (IsError) so
// the caller sees structured retry guidance instead of a bare error string.
//
// It must be paired with Out = any and a nil interface value on error
// (`return mcpx.ToolErrorResult(err), nil, nil`). With a concrete Out (or a
// pointer Out, even nil), the MCP SDK replaces StructuredContent with the
// marshaled zero value of Out (and may fail schema validation), dropping the
// *ToolError payload.
func ToolErrorResult(err error) *mcp.CallToolResult {
	te := ToolErrorFrom(err)
	b, marshalErr := json.Marshal(te)
	if marshalErr != nil {
		// Details was not serializable (chan, func, NaN, …): fall back to a
		// minimal payload rather than emitting an empty text body.
		te.Details = nil
		b, _ = json.Marshal(te)
	}
	return &mcp.CallToolResult{
		IsError:           true,
		Content:           []mcp.Content{&mcp.TextContent{Text: string(b)}},
		StructuredContent: te,
	}
}
