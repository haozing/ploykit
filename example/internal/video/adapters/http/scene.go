package videohttp

import (
	"encoding/json"
	"net/http"

	"github.com/haozing/ploykit/platform/webx"
	videoapp "myproduct/internal/video/app"
)

// Scene authoring surface (remediation plan Task 10). Both routes share the
// VIDEO_COMPONENTS_V2 rollout gate (plan §23.1: default off until the
// acceptance run flips it) and the standard video:write chain.
func sceneGateOff() error {
	return webx.NewError(503, "E_FEATURE_DISABLED",
		"scene authoring is gated behind VIDEO_COMPONENTS_V2 (plan §23.1)")
}

// handleRecomposeScene is POST /api/video/projects/{id}/scene: lower the
// posted SceneSpec into a fresh IR and persist spec+IR atomically (shared
// with the Task 13 MCP tool video_plan_scene). Body: {scene, expected_version}.
func (d Deps) handleRecomposeScene(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if !d.Svc.ComponentsV2On() {
		webx.WriteErr(w, sceneGateOff())
		return
	}
	var in struct {
		Scene           json.RawMessage `json:"scene"`
		ExpectedVersion *int            `json:"expected_version"`
	}
	if !webx.DecodeJSON(w, r, &in) {
		return
	}
	if len(in.Scene) == 0 {
		webx.ErrValidation(w, "scene is required")
		return
	}
	spec, err := videoapp.ParseSceneSpec(in.Scene)
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	ir, err := d.Svc.RecomposeScene(r.Context(), p, r.PathValue("id"), spec, in.ExpectedVersion)
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{
		"ir":            ir,
		"source_status": string(videoapp.SourceSynced),
	})
}

// handleAdoptScene is POST /api/video/projects/{id}/scene/adopt: capture the
// CURRENT IR as the author truth (the sanctioned way out of legacy/custom).
// Body: {expected_version?}.
func (d Deps) handleAdoptScene(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if !d.Svc.ComponentsV2On() {
		webx.WriteErr(w, sceneGateOff())
		return
	}
	var in struct {
		ExpectedVersion *int `json:"expected_version"`
	}
	if !webx.DecodeJSON(w, r, &in) {
		return
	}
	spec, err := d.Svc.AdoptScene(r.Context(), p, r.PathValue("id"), in.ExpectedVersion)
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{"scene": spec})
}
