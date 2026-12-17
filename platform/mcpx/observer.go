package mcpx

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/platform/webx"
)

// Tool outcomes recorded by Observer. Keep the set small and bounded — these
// values become analytics dimensions / log fields.
const (
	OutcomeOK        = "ok"
	OutcomeError     = "error"
	OutcomeTimeout   = "timeout"
	OutcomeCancelled = "cancelled"
)

// ToolCall is the bounded observation emitted for every instrumented MCP tool
// invocation. It deliberately carries no tool arguments or result payloads:
// those can contain secrets or user content and are not needed for funnel
// analytics or troubleshooting.
type ToolCall struct {
	Tool            string
	Outcome         string
	Duration        time.Duration
	PrincipalSource string
	UserID          string
	WorkspaceID     string
	RequestID       string
	ErrorCode       string
}

// Observer receives one ToolCall per instrumented invocation. Implementations
// must be safe for concurrent use and should return quickly; platform/mcpx
// never makes analytics or logging decisions itself (the composition root
// adapts this port — see docs/adr/0021).
//
// AddTool invokes Observer synchronously with a context derived via
// context.WithoutCancel + observerTimeout (2s): context values (principal,
// request id) survive while a client cancellation or the request deadline no
// longer aborts the observation write. Synchronous execution keeps events
// ordered and complete before the tool response returns and avoids unbounded
// background goroutines; the tradeoff is that tool latency includes one
// bounded observation write (typically a single INSERT; worst case 2s).
type Observer interface {
	ToolCalled(ctx context.Context, call ToolCall)
}

// observerTimeout bounds the synchronous observation call so a slow analytics
// store cannot hold a tool response longer than this (deliberate tradeoff
// documented on Observer).
const observerTimeout = 2 * time.Second

// CodedError lets a tool wrapper attach a stable error code to an error that
// is not a *webx.Error (for example a package-local scope-denied sentinel).
// The observer reads it through errors.As.
type CodedError struct {
	Code string
	Err  error
}

func (e *CodedError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *CodedError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func (e *CodedError) ToolErrorCode() string {
	if e == nil {
		return ""
	}
	return e.Code
}

// observers maps a *mcp.Server to its mount's Observer. Tool registration
// helpers only receive *mcp.Server (the SDK registration signature), so the
// mount publishes the observer here before running its register callback.
var observers sync.Map

// AddTool is the observed twin of mcp.AddTool. It keeps the SDK's typed
// handler contract and records one ToolCall through the observer attached to
// the mount that owns s. When no observer is configured it delegates directly
// to mcp.AddTool with zero overhead beyond one call.
func AddTool[In, Out any](s *mcp.Server, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	obs := observerFor(s)
	if obs == nil {
		mcp.AddTool(s, t, h)
		return
	}
	mcp.AddTool(s, t, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		start := time.Now()
		res, out, err := h(ctx, req, in)
		call := ToolCall{
			Tool:     t.Name,
			Duration: time.Since(start),
		}
		if p := webx.PrincipalFrom(ctx); p != nil {
			call.PrincipalSource = string(p.Source)
			call.UserID = p.UserID
			call.WorkspaceID = p.WorkspaceID
		}
		call.RequestID = webx.RequestIDFromCtx(ctx)
		outcome, code := classifyOutcome(ctx, err)
		if err == nil && res != nil && res.IsError {
			if outcome == OutcomeOK {
				outcome = OutcomeError
			}
			if code == "" {
				code = structuredErrorCode(res.StructuredContent)
			}
		}
		call.Outcome, call.ErrorCode = outcome, code
		notifyObserver(ctx, obs, call)
		return res, out, err
	})
}

// notifyObserver invokes the observer synchronously on a live bounded context
// derived from the request context (WithoutCancel keeps principal/request-id
// values while dropping client cancellation/deadline; the timeout bounds how
// long a slow store can delay the tool response).
func notifyObserver(ctx context.Context, obs Observer, call ToolCall) {
	obsCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), observerTimeout)
	defer cancel()
	obs.ToolCalled(obsCtx, call)
}

func observerFor(s *mcp.Server) Observer {
	if s == nil {
		return nil
	}
	v, ok := observers.Load(s)
	if !ok {
		return nil
	}
	obs, _ := v.(Observer)
	return obs
}

func classifyOutcome(ctx context.Context, err error) (outcome, code string) {
	if err == nil {
		if ctxErr := ctx.Err(); errors.Is(ctxErr, context.DeadlineExceeded) {
			return OutcomeTimeout, "E_TIMEOUT"
		} else if ctxErr != nil {
			return OutcomeCancelled, "E_CANCELLED"
		}
		return OutcomeOK, ""
	}
	var we *webx.Error
	if errors.As(err, &we) {
		code = we.Code
	}
	var ce interface{ ToolErrorCode() string }
	if code == "" && errors.As(err, &ce) {
		code = ce.ToolErrorCode()
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		if code == "" {
			code = "E_TIMEOUT"
		}
		return OutcomeTimeout, code
	}
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		if code == "" {
			code = "E_CANCELLED"
		}
		return OutcomeCancelled, code
	}
	return OutcomeError, code
}

func structuredErrorCode(sc any) string {
	switch v := sc.(type) {
	case *ToolError:
		if v != nil {
			return v.Code
		}
	case ToolError:
		return v.Code
	case map[string]any:
		if s, ok := v["code"].(string); ok {
			return s
		}
	case map[string]string:
		return v["code"]
	}
	return ""
}
