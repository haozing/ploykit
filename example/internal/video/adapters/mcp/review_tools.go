package videomcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/platform/webx"
)

// Advisory scene / render review tools (delivery audit r3, T3-13).
//
// The component review loop (video_component_evidence → video_review_component)
// gates PUBLICATION; these tools are the advisory siblings: they photograph
// the project's lowered IR or a finished render's encoded MP4, persist the
// report with its provenance, and read the newest one back. Nothing here
// blocks recompose or render — an agent asks, looks, and decides.

type reviewSceneIn struct {
	ProjectID   string `json:"project_id" jsonschema:"project id"`
	WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs"`
}

func registerReviewSceneTools(s *mcp.Server, deps Deps) {
	mcpAdd(s, "video_review_scene",
		"Generate an ADVISORY review of the project's CURRENT lowered IR: automated ground checks plus a real contact sheet captured through "+
			"the browser bridge. The report is persisted (tenant, project version, source hash, evidence keys + sha256) and returned. "+
			"This is not a publish gate — recompose never consults it; it is how an author or agent LOOKS at a scene and keeps the evidence. "+
			"Read the newest report back with video_get_scene_review.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in reviewSceneIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.Svc == nil {
				return nil, webx.NewError(503, "E_NOT_CONFIGURED", "project service not wired")
			}
			return deps.Svc.ReviewSceneNow(ctx, p, in.ProjectID)
		})

	mcpAdd(s, "video_get_scene_review",
		"Read the newest persisted ADVISORY scene review of a project (404 E_VIDEO_REVIEW_NOT_FOUND when none was generated). "+
			"The report carries the reviewer checks, evidence images (tenant-scoped storage keys + sha256) and the evidence digest bound to the bytes.",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, in reviewSceneIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.Svc == nil {
				return nil, webx.NewError(503, "E_NOT_CONFIGURED", "project service not wired")
			}
			return deps.Svc.LatestSceneReview(ctx, p, in.ProjectID)
		})
}

type reviewRenderIn struct {
	RenderID    string `json:"render_id" jsonschema:"render id"`
	WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs"`
}

func registerReviewRenderTools(s *mcp.Server, deps Deps) {
	mcpAdd(s, "video_review_render",
		"Generate an ADVISORY review of a SUCCEEDED render: early/middle/late frames are extracted from the encoded MP4, verified decodable and "+
			"non-blank, and stored as tenant-scoped evidence. The report is persisted with its provenance and returned. "+
			"This is not a publish gate — it is how an author verifies the finished output. "+
			"Read the newest report back with video_get_render_review.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in reviewRenderIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.Svc == nil {
				return nil, webx.NewError(503, "E_NOT_CONFIGURED", "project service not wired")
			}
			return deps.Svc.ReviewRenderNow(ctx, p, in.RenderID)
		})

	mcpAdd(s, "video_get_render_review",
		"Read the newest persisted ADVISORY render review (404 E_VIDEO_REVIEW_NOT_FOUND when none was generated). "+
			"Only a succeeded render can be reviewed (E_VIDEO_RENDER_NOT_SUCCEEDED otherwise).",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, in reviewRenderIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.Svc == nil {
				return nil, webx.NewError(503, "E_NOT_CONFIGURED", "project service not wired")
			}
			return deps.Svc.LatestRenderReview(ctx, p, in.RenderID)
		})
}
