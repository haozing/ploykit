package videomcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

// replaceComponentIn is video_replace_component's input. Restore selects the
// audited rollback (RestoreVariant, audit action video.component.restored)
// instead of the forward replace (video.component.replaced); both run the
// identical service-side gates (published variant, same workspace, node
// element exists, optimistic expectedVersion, viewport/fps agreement) inside
// one project Mutate transaction.
type replaceComponentIn struct {
	ProjectID       string `json:"project_id" jsonschema:"project id"`
	ElementID       string `json:"element_id" jsonschema:"element id of the embedded node element to re-point (from video_list_elements)"`
	VariantID       string `json:"variant_id" jsonschema:"target component variant id (published node-bundle variants only — draft/rejected are diagnostics-only)"`
	ExpectedVersion *int   `json:"expected_version,omitempty" jsonschema:"optimistic-lock version"`
	Restore         bool   `json:"restore,omitempty" jsonschema:"true = restore a previously replaced variant (audited rollback video.component.restored) instead of a forward replace"`
	WorkspaceID     string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs"`
}

// registerReplaceComponentTool is called from RegisterTools (remediation plan
// Task 6 Step 2: the MCP face of Replace/RestoreVariant). HTTP and MCP hit
// the same ComponentService method, so both surfaces run the same gates.
func registerReplaceComponentTool(s *mcp.Server, deps Deps) {
	mcpAdd(s, "video_replace_component",
		"Swap the compiled variant behind one embedded node element (or roll it back). The element keeps its placement — id, x/y, size, at_frame/at_beat window and host transform survive — while the package identity (bundle key/hash, sourceId/variantId lineage, public event windows, frameCount/fps/viewport) is refreshed from the target variant row. "+
			"Only published node-bundle variants can be embedded: draft/rejected variants are diagnostics-only, go-ir snapshots go through SceneSpec lowering, and a foreign tenant's variant id is indistinguishable from a nonexistent one. "+
			"A variant compiled for a different viewport or fps is refused — changing the aspect ratio or timing is a SceneSpec recompile, not a swap. "+
			"The previous variant is only unbound, never deleted: pass restore=true (with the old variant id) to roll back, audited as video.component.restored. "+
			"Stale expected_version aborts with E_VIDEO_VERSION_CONFLICT — nothing is overwritten.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in replaceComponentIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.Components == nil {
				return nil, videoapp.ErrNotConfigured
			}
			apply := deps.Components.Replace
			if in.Restore {
				apply = deps.Components.RestoreVariant
			}
			version, err := apply(ctx, p, in.ProjectID, in.ElementID, in.VariantID, in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			out := map[string]any{
				"version":    version,
				"element_id": in.ElementID,
				"variant_id": in.VariantID,
			}
			if in.Restore {
				out["restored"] = true
			}
			return out, nil
		})
}
