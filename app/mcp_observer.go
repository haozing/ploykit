package app

import (
	"context"
	"log/slog"
	"time"

	analyticsapp "github.com/haozing/ploykit/analytics/app"
	"github.com/haozing/ploykit/platform/mcpx"
)

// mcpToolCalledEvent is the analytics event type for observed MCP tool
// invocations. The payload is intentionally a fixed whitelist: it carries no
// tool arguments or result bodies (see ADR 0021).
const mcpToolCalledEvent = "mcp_tool_called"

// mcpObserverWriteTimeout bounds the synchronous analytics write. The
// observer is called after a tool finishes; if the client already cancelled
// (or the request deadline expired) the original ctx would abort the INSERT
// and drop the funnel event. Deriving a fresh bounded context with
// context.WithoutCancel keeps the write alive without letting a stuck store
// hold the tool response indefinitely (synchronous delivery preserves event
// order and needs no background goroutine).
const mcpObserverWriteTimeout = 2 * time.Second

// mcpObserver adapts the platform/mcpx Observer port to the analytics domain
// (platform/mcpx cannot import analytics). Funnel metrics come from analytics
// events; the structured log line is a separate troubleshooting channel and
// never substitutes for the event.
type mcpObserver struct {
	track *analyticsapp.TrackService
	log   *slog.Logger
}

func newMCPObserver(track *analyticsapp.TrackService, log *slog.Logger) mcpx.Observer {
	if track == nil && log == nil {
		return nil
	}
	return &mcpObserver{track: track, log: log}
}

func (o *mcpObserver) ToolCalled(ctx context.Context, call mcpx.ToolCall) {
	payload := map[string]any{
		"tool":             call.Tool,
		"outcome":          call.Outcome,
		"duration_ms":      call.Duration.Milliseconds(),
		"principal_source": call.PrincipalSource,
		"request_id":       call.RequestID,
		"error_code":       call.ErrorCode,
	}
	if o.track != nil {
		trackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mcpObserverWriteTimeout)
		err := o.track.Track(trackCtx, analyticsapp.Event{
			WorkspaceID: call.WorkspaceID,
			UserID:      call.UserID,
			Type:        mcpToolCalledEvent,
			EntityType:  "mcp_tool",
			Payload:     payload,
		})
		cancel()
		if err != nil && o.log != nil {
			o.log.Warn("mcp observer: analytics event rejected",
				"tool", call.Tool, "outcome", call.Outcome, "err", err)
		}
	}
	if o.log != nil {
		o.log.Debug("mcp tool called",
			"tool", call.Tool,
			"outcome", call.Outcome,
			"duration_ms", call.Duration.Milliseconds(),
			"principal_source", call.PrincipalSource,
			"user_id", call.UserID,
			"workspace_id", call.WorkspaceID,
			"request_id", call.RequestID,
			"error_code", call.ErrorCode,
		)
	}
}
