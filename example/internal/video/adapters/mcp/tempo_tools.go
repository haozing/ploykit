package videomcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

type analyzeTempoIn struct {
	ProjectID string `json:"project_id" jsonschema:"project id"`
	// Track names the audio to analyze; empty means bgm.
	Track           string `json:"track,omitempty" jsonschema:"audio track to analyze: voice or bgm (default bgm)"`
	Adopt           bool   `json:"adopt,omitempty" jsonschema:"write the estimate into the project's IR (requires expected_version); false = return the draft only"`
	ExpectedVersion *int   `json:"expected_version,omitempty" jsonschema:"optimistic-lock version — required when adopt is true"`
	WorkspaceID     string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs"`
}

// registerAnalyzeTempoTool is called from RegisterTools (delivery audit
// R-11): the beat-analysis lane's agent face.
func registerAnalyzeTempoTool(s *mcp.Server, deps Deps) {
	mcpAdd(s, "video_analyze_tempo",
		"Estimate a beat map (TempoMap) from one of a project's audio tracks through the optional analyzer — the local energy-v1 estimator or the remote provider, whichever the host wired. "+
			"The result is a DRAFT: Estimated=true, AnalysisMode named, Confidence in [0,1], and Truncated=true when only the head of a longer track was analyzed (later tempo changes are then unknown — set them by hand). "+
			"Without adopt the project is untouched: read the draft, correct it, and put it into a SceneSpec's beats or the IR yourself. "+
			"With adopt=true (and expected_version) the estimate is written into the project's IR.Tempo; a synced project then reads custom until the spec is adopted. "+
			"A review always WARNs on an estimated map — verify the downbeat by ear before publishing. "+
			"E_BEAT_ANALYSIS_UNAVAILABLE means no analyzer is configured (CAPX_FFMPEG_PATH / VIDEO_BEAT_ANALYSIS_URL); the manual beat map needs none.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in analyzeTempoIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.Svc == nil {
				return nil, webx.NewError(503, "E_NOT_CONFIGURED", "project service not wired")
			}
			if in.ProjectID == "" {
				return nil, webx.NewError(400, "E_VIDEO_IR_INVALID", "project_id is required")
			}
			if in.Adopt && in.ExpectedVersion == nil {
				return nil, webx.NewError(400, "E_VIDEO_IR_INVALID", "expected_version is required when adopt is true")
			}
			track := in.Track
			if track == "" {
				track = videoapp.AudioTrackBGM
			}
			out, err := deps.Svc.AnalyzeTempo(ctx, p, in.ProjectID, track, in.Adopt, in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			return out, nil
		})
}
