package videoapp

import (
	"context"

	"github.com/haozing/ploykit/platform/webx"
)

// RenderService owns the render lifecycle surface (remediation plan Task 17):
// submission (SubmitRender), status reads (GetRender/ListRenders) and the
// user-facing cancel. Cancel goes through the RenderCanceler port — the
// implementation (render.NewCanceler) performs the DB CAS and fires the
// injected CancelRegistry — so HTTP and MCP faces call THIS method and never
// import the render package. The composition root wires one RenderService and
// both faces share it.
type RenderService struct {
	cancel RenderCanceler
}

// NewRenderService assembles the render surface. cancel nil = cancel calls
// fail closed (ErrNotConfigured-shaped pool error comes from the unwired
// implementation; here a nil port answers not-cancellable, mirroring the
// "capability absent" posture of every other optional surface).
func NewRenderService(cancel RenderCanceler) *RenderService {
	return &RenderService{cancel: cancel}
}

// Cancel stops a queued/running render on behalf of a workspace member
// (freefilm P1-12): the row CASes to interrupted (quota released through the
// released_at one-shot claim) and the in-flight capture/encode context is
// canceled. Reports whether a live render was stopped — the adapters map
// false to 409 E_VIDEO_RENDER_NOT_CANCELLABLE.
func (s *RenderService) Cancel(ctx context.Context, p *webx.Principal, renderID string) (*Render, error) {
	if s.cancel == nil {
		return nil, ErrRenderNotCancellable
	}
	stopped, err := s.cancel.CancelByUser(ctx, p.WorkspaceID, renderID, p.UserID)
	if err != nil {
		return nil, err
	}
	if !stopped {
		return nil, ErrRenderNotCancellable
	}
	return &Render{ID: renderID, Workspace: p.WorkspaceID, Status: RenderInterrupted}, nil
}
