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

type compileComponentIn struct {
	Source      json.RawMessage `json:"source" jsonschema:"ComponentSource document (definitionRef/kind/inputs/context)"`
	Style       json.RawMessage `json:"style" jsonschema:"StyleProfile document (name/version/node mapping/tokens)"`
	ViewportW   float64         `json:"viewport_w" jsonschema:"authoring viewport width (e.g. 1080)"`
	ViewportH   float64         `json:"viewport_h" jsonschema:"authoring viewport height (e.g. 1920)"`
	FPS         int             `json:"fps" jsonschema:"output sampling fps (18/20/24/25/30/50/60)"`
	WorkspaceID string          `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs"`
}

// registerCompileComponentTool is called from RegisterTools.
func registerCompileComponentTool(s *mcp.Server, deps Deps) {
	mcpAdd(s, "video_compile_component",
		"Compile one ComponentSource × Style × Viewport × FPS into an immutable, recompilable variant (draft status — the review gate publishes it). "+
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
			source, style, viewport, err := videoapp.ParseCompileInput(in.Source, in.Style, in.ViewportW, in.ViewportH)
			if err != nil {
				return nil, err
			}
			variant, err := deps.Components.CreateVariantParsed(ctx, p, source, style, viewport, in.FPS)
			if err != nil {
				return nil, err
			}
			return variant, nil
		})
}
