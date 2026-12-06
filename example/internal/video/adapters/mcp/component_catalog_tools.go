package videomcp

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

// Component catalog MCP face (remediation plan Task 12 / F-11): agents read
// the same honest availability the HTTP catalog serves. Compile rides the
// HTTP-shared CreateVariantParsed.

type listComponentsIn struct {
	WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs"`
}

// registerComponentCatalogTool is called from RegisterTools.
func registerComponentCatalogTool(s *mcp.Server, deps Deps) {
	mcpAdd(s, "video_list_components",
		"List the unified component catalog: every declared component (native templates, tovideo node definitions, free-scene sources) with its HONEST per-variant availability. "+
			"Availability is variant-row truth — only published variants whose artifacts require no host non-goal capability (video-frame-sampling / video-playback) are available; everything else carries a reason (draft/rejected status, missing compile, capability rejection). "+
			"Feed the variant ids into video_embed_node / video_replace_component; never fabricate one.",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, in listComponentsIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.ComponentCatalog == nil {
				return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component catalog not wired")
			}
			entries, err := deps.ComponentCatalog.Catalog(ctx, p.WorkspaceID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"items": entries}, nil
		})
}

// compileComponentIn carries the two author documents as JSON OBJECTS. They
// used to be json.RawMessage, which the jsonschema library types as
// "null|array of integer" — so the real transport's argument validation
// rejected every object an Agent sent and the tool was unusable over MCP
// (the same catch-22 addEffectIn.Params documents; found by the real-
// transport visual-gate acceptance). The handler marshals them back to the
// RawMessage the shared ParseCompileInput takes.
type compileComponentIn struct {
	Source      map[string]any `json:"source" jsonschema:"ComponentSource document as a JSON OBJECT (definitionRef/kind/inputs/context; workspaceId must be the acting workspace's)"`
	Style       map[string]any `json:"style" jsonschema:"StyleProfile document as a JSON OBJECT (name/version/node mapping/tokens)"`
	ViewportW   float64        `json:"viewport_w" jsonschema:"authoring viewport width (e.g. 1080)"`
	ViewportH   float64        `json:"viewport_h" jsonschema:"authoring viewport height (e.g. 1920)"`
	FPS         int            `json:"fps" jsonschema:"output sampling fps (18/20/24/25/30/50/60)"`
	WorkspaceID string         `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs"`
}

// registerCompileComponentTool is called from RegisterTools.
func registerCompileComponentTool(s *mcp.Server, deps Deps) {
	mcpAdd(s, "video_compile_component",
		"Compile one ComponentSource × Style × Viewport × FPS into an immutable, recompilable variant. "+
			"A compile NEVER publishes: the variant lands `draft` with its visual evidence on the report (contact sheet + motion strip of its standalone preview). Look at it (video_component_evidence) and conclude (video_review_component) to publish; a FAIL is rejected on the spot with the failing checks in the error. "+
			"Compilation happens ONLY here (author time); renders consume the stored artifact. Same inputs always yield the same variantHash; a different style/viewport/fps yields a new variant while the sourceHash stays put. "+
			"The dynamic compiler lane needs TOVIDEO_COMPILER_* wired; without it the tool answers E_COMPONENT_COMPILER_UNAVAILABLE and precompiled imports keep working.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in compileComponentIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.Components == nil {
				return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component service not wired")
			}
			if in.Source == nil || in.Style == nil {
				return nil, webx.NewError(400, "E_VIDEO_IR_INVALID", "source and style are required JSON objects")
			}
			sourceRaw, err := json.Marshal(in.Source)
			if err != nil {
				return nil, err
			}
			styleRaw, err := json.Marshal(in.Style)
			if err != nil {
				return nil, err
			}
			source, style, viewport, err := videoapp.ParseCompileInput(sourceRaw, styleRaw, in.ViewportW, in.ViewportH)
			if err != nil {
				return nil, err
			}
			variant, err := deps.Components.CreateVariantParsed(ctx, p, source, style, viewport, in.FPS)
			if err != nil {
				return nil, reviewFailure(err, variant)
			}
			return variantView(variant), nil
		})
}
