package videomcp

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

// Agent authoring face (remediation plan Task 13): the semantic channel —
// video_plan_scene composes from a SceneSpec (agents NEVER hand-write pixel
// IR), and video_freeze_scene freezes a free-form SVG through the sanitizer
// (arbitrary scripts and external references are structurally refused).
// The raw-IR channel stays available as the expert escape hatch; this tool
// returns the project's sourceStatus so an agent knows when the expert
// channel has diverged.

type planSceneIn struct {
	ProjectID string `json:"project_id" jsonschema:"project id"`
	// Scene is a JSON STRING carrying the SceneSpec document (the MCP input
	// schema type system: a raw object would need a full typed schema; the
	// string form keeps the tool surface stable while the spec evolves).
	Scene           string `json:"scene" jsonschema:"SceneSpec document as a JSON string (meta/elements/components/style/beats)"`
	ExpectedVersion *int   `json:"expected_version,omitempty" jsonschema:"optimistic-lock version"`
	WorkspaceID     string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs"`
}

// registerPlanSceneTool is called from RegisterTools (Task 13 Step 2).
func registerPlanSceneTool(s *mcp.Server, deps Deps) {
	mcpAdd(s, "video_plan_scene",
		"Compose a video project from a SEMANTIC SceneSpec — the primary authoring channel for agents. "+
			"The spec carries meta (fps/width/height/duration), elements (image/text/shape with id/type/role/content/placement — content is the presentation bag, placement the geometry), optional components (published variant embeds), a style profile and a beat map. "+
			"The service lowers the spec into a fresh IR and stores BOTH (spec = author truth, IR = render truth): re-skins recompile instead of overwriting, manual placement edits survive, and the three-state source machine (legacy/synced/custom) keeps expert-mode IR edits from being silently overwritten (custom recompose answers E_SCENE_SOURCE_CONFLICT until adopt). "+
			"Roles (title/body/label/data/background/accent/muted/decoration) receive style tokens for UNSET fields only — explicit content always wins.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in planSceneIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.Svc == nil {
				return nil, webx.NewError(503, "E_NOT_CONFIGURED", "project service not wired")
			}
			if !deps.Svc.ComponentsV2On() {
				return nil, webx.NewError(503, "E_FEATURE_DISABLED",
					"scene authoring is gated behind VIDEO_COMPONENTS_V2 (plan §23.1)")
			}
			if in.Scene == "" {
				return nil, webx.NewError(400, "E_VIDEO_IR_INVALID", "scene is required")
			}
			spec, err := videoapp.ParseSceneSpec(json.RawMessage(in.Scene))
			if err != nil {
				return nil, err
			}
			ir, err := deps.Svc.RecomposeScene(ctx, p, in.ProjectID, spec, in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"ir":            ir,
				"source_status": string(videoapp.SourceSynced),
				"source_hash":   spec.Hash(),
			}, nil
		})
}

type freezeSceneIn struct {
	Name        string  `json:"name" jsonschema:"component definition name (becomes definitionRef name@1)"`
	SVG         string  `json:"svg" jsonschema:"the free-form SVG document to freeze (scripts, event handlers and external references are structurally refused)"`
	ViewportW   float64 `json:"viewport_w" jsonschema:"authoring viewport width"`
	ViewportH   float64 `json:"viewport_h" jsonschema:"authoring viewport height"`
	FrameCount  int     `json:"frame_count" jsonschema:"timeline length in frames"`
	FPS         int     `json:"fps" jsonschema:"output sampling fps"`
	WorkspaceID string  `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs"`
}

// registerFreezeSceneTool is called from RegisterTools.
func registerFreezeSceneTool(s *mcp.Server, deps Deps) {
	mcpAdd(s, "video_freeze_scene",
		"Freeze a free-form SVG into an immutable component variant through the free-scene sanitizer — the CONTROLLED free-visual channel. "+
			"Scripts, event handlers, external references and undeclared capabilities are structurally refused (the sanitizer compiles, it never executes). "+
			"Free visuals are not restylable sources: if the visual needs long-term maintenance or theming, build a Definition instead (see the trusted-pack workflow). "+
			"The frozen artifact enters the same ComponentSource/Variant pipeline: draft status, review gate, variantHash identity. "+
			"The dynamic compiler lane needs TOVIDEO_COMPILER_* wired; without it the tool answers E_COMPONENT_COMPILER_UNAVAILABLE.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in freezeSceneIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.Components == nil {
				return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component service not wired")
			}
			if in.SVG == "" || in.Name == "" || in.ViewportW <= 0 || in.ViewportH <= 0 || in.FrameCount <= 0 || in.FPS <= 0 {
				return nil, webx.NewError(400, "E_VIDEO_IR_INVALID",
					"name, svg, viewport_w/h, frame_count and fps are required")
			}
			// Build a free-scene ComponentSource whose inputs carry the SVG;
			// the compile lane (T5) routes kind=free-scene through the
			// sanitizer — scripts/external refs die there (compileComponent's
			// FREE_SCENE_REJECTED lane).
			source := videoapp.ComponentSource{
				WorkspaceID:   p.WorkspaceID,
				DefinitionRef: in.Name + "@1",
				Kind:          videoapp.ComponentFreeScene,
				Inputs:        mustJSON(map[string]any{"svg": in.SVG, "frameCount": in.FrameCount}),
				Context:       videoapp.SourceContext{AlgorithmSetVersion: "default"},
			}
			variant, err := deps.Components.CreateVariantParsed(ctx, p, source,
				videoapp.StyleProfile{}, videoapp.Viewport{Width: in.ViewportW, Height: in.ViewportH}, in.FPS)
			if err != nil {
				return nil, reviewFailure(err, variant)
			}
			return variantView(variant), nil
		})
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // map[string]any of plain values: unreachable
	}
	return b
}
