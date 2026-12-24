package videomcp

// Visual review MCP face (delivery audit R-02): an Agent walks the same loop
// the Studio page offers a human — read the variant, LOOK at its evidence,
// conclude bound to the evidence digest. HTTP and MCP drive the same
// ComponentService methods, so both surfaces run the same gates.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

type variantIn struct {
	VariantID   string `json:"variant_id" jsonschema:"component variant id (from video_compile_component / video_list_components)"`
	WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs"`
}

// registerComponentReviewTools is called from RegisterTools.
func registerComponentReviewTools(s *mcp.Server, deps Deps) {
	mcpAdd(s, "video_get_component",
		"Read one component variant as stored: status, the review report (automated checks, evidence image keys, evidence_digest, any visual conclusion) and the artifact identity. "+
			"A compile leaves a variant `draft` even when every automated check passes — nothing publishes until a human or Agent LOOKS at the evidence and concludes (video_component_evidence → video_review_component). "+
			"`published` means that conclusion landed; `rejected` is final (fix the component and compile again).",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, in variantIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.Components == nil {
				return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component service not wired")
			}
			variant, err := deps.Components.GetVariant(ctx, p, in.VariantID)
			if err != nil {
				return nil, err
			}
			return variantView(variant), nil
		})

	mcpAdd(s, "video_component_evidence",
		"LOOK at a component variant before publishing it: returns the evidence images a visual conclusion must be drawn from — the contact sheet (key frames side by side), the motion strip (the whole span downscaled, to see whether anything moves) and the key frames — as PNG base64, plus the evidence_digest to submit with the conclusion. "+
			"The images are the author-time standalone preview of the variant itself; nothing here depends on embedding it in a project. "+
			"E_VIDEO_REVIEW_EVIDENCE_MISSING means no evidence exists yet (capture bridge was offline at compile time, or the variant predates the gate): call video_refresh_component_evidence, then look again.",
		ScopeRead, func(ctx context.Context, _ *mcp.CallToolRequest, in variantIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.Components == nil {
				return nil, videoappNotConfigured()
			}
			images, err := deps.Components.VariantEvidence(ctx, p, in.VariantID)
			if err != nil {
				return nil, err
			}
			variant, err := deps.Components.GetVariant(ctx, p, in.VariantID)
			if err != nil {
				return nil, err
			}
			out := []map[string]any{}
			for _, img := range images {
				out = append(out, map[string]any{
					"name":       img.Name,
					"key":        img.Key,
					"sha256":     img.SHA256,
					"png_base64": base64.StdEncoding.EncodeToString(img.PNG),
				})
			}
			view := variantView(variant)
			return map[string]any{
				"variant_id":      variant.ID,
				"status":          variant.Status,
				"evidence_digest": view["evidence_digest"],
				"visual_review":   view["visual_review"],
				"awaiting_review": view["awaiting_review"],
				"images":          out,
				"how_to_conclude": "call video_review_component with decision pass|fail, a note on what you saw, and this evidence_digest",
			}, nil
		})

	mcpAdd(s, "video_refresh_component_evidence",
		"(Re)collect the visual evidence of a component variant that is not finally reviewed — a draft compiled while the capture bridge was offline, or a variant published before the visual gate (unusable until someone looks). "+
			"Photographs the standalone preview (contact sheet + motion strip + key frames) and replaces the report's evidence; a conclusion drawn on older evidence is then stale. "+
			"A variant with a final visual review is immutable: E_VIDEO_VARIANT_REVIEWED. Runs the capture bridge.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in variantIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.Components == nil {
				return nil, videoapp.ErrNotConfigured
			}
			variant, err := deps.Components.RefreshEvidence(ctx, p, in.VariantID)
			if err != nil {
				return nil, err
			}
			return variantView(variant), nil
		})

	mcpAdd(s, "video_review_component",
		"Submit the visual conclusion on a component variant — the ONLY way a variant becomes `published`. "+
			"Look first (video_component_evidence) and pass back its evidence_digest: a conclusion drawn on other evidence is stale (E_VIDEO_REVIEW_EVIDENCE_STALE). "+
			"A pass also re-verifies the variant's whole artifact set in storage (bundle, manifest, asset and font bindings): E_VIDEO_VARIANT_ARTIFACTS_UNAVAILABLE means one of them went missing or was replaced after the evidence was taken — recompile the same content (the repair keeps the evidence binding) and review again. "+
			"decision=pass publishes when the automated verdict is pass; when it is warn, override_reason must say why the degradation is accepted (it is persisted next to the report). "+
			"decision=fail rejects the variant for good, with your note on the report. A FAIL cannot be talked away: neither a missing bridge nor an override publishes without evidence and a look. "+
			"Submit the same conclusion twice and the second call is a no-op replay.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in reviewComponentIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.Components == nil {
				return nil, videoapp.ErrNotConfigured
			}
			variant, err := deps.Components.SubmitVisualReview(ctx, p, in.VariantID, videoapp.VisualReviewInput{
				Decision:       in.Decision,
				Note:           in.Note,
				EvidenceDigest: in.EvidenceDigest,
				OverrideReason: in.OverrideReason,
				Reviewer:       videoapp.VisualReviewerAgent,
			})
			if err != nil {
				return nil, reviewFailure(err, variant)
			}
			return variantView(variant), nil
		})
}

type reviewComponentIn struct {
	VariantID      string `json:"variant_id" jsonschema:"component variant id being reviewed"`
	Decision       string `json:"decision" jsonschema:"pass or fail — a conclusion is never warn"`
	Note           string `json:"note" jsonschema:"what the evidence shows (required — a conclusion without an observation is not a review)"`
	EvidenceDigest string `json:"evidence_digest" jsonschema:"the evidence_digest returned by video_component_evidence for THIS variant"`
	OverrideReason string `json:"override_reason,omitempty" jsonschema:"required when the automated verdict is warn and decision is pass: why the degradation is accepted"`
	WorkspaceID    string `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs"`
}

func videoappNotConfigured() error {
	return webx.NewError(503, "E_NOT_CONFIGURED", "component service not wired")
}

// variantView is the agent-facing shape of a stored variant: the row plus the
// review facts an agent acts on (digest to bind a conclusion to, whether a
// look is still owed, and what to do next).
func variantView(v *videoapp.ComponentVariant) map[string]any {
	var report videoapp.ReviewReport
	_ = json.Unmarshal(v.Review, &report)
	visual := ""
	if report.Visual != nil {
		visual = string(report.Visual.Decision)
	}
	awaiting := v.Status == videoapp.VariantStatusDraft && report.Status != videoapp.ReviewFail
	next := ""
	switch {
	case v.Status == videoapp.VariantStatusDraft && len(report.Images) == 0:
		next = "no evidence yet: call video_refresh_component_evidence (needs the capture bridge), then look"
	case v.Status == videoapp.VariantStatusDraft:
		next = "look at the evidence (video_component_evidence), then conclude (video_review_component with this evidence_digest)"
	case v.Status == videoapp.VariantStatusPublished && visual == "":
		next = "published before the visual gate: refresh its evidence (video_refresh_component_evidence), look, then review — it is unusable until then"
	case v.Status == videoapp.VariantStatusPublished:
		next = "published: embed it (video_embed_node / video_replace_component / a SceneSpec component instance)"
	default:
		next = "rejected (final): fix the component and compile again"
	}
	return map[string]any{
		"variant":         v,
		"status":          v.Status,
		"review_status":   string(report.Status),
		"evidence_digest": report.EvidenceDigest,
		"visual_review":   visual,
		"awaiting_review": awaiting,
		"evidence_images": report.Images,
		"next":            next,
	}
}

// reviewFailure turns a review-lane error into the message an agent can act
// on: a FAIL carries the failing checks (the report's own words).
func reviewFailure(err error, variant *videoapp.ComponentVariant) error {
	if err == nil {
		return nil
	}
	if !errors.Is(err, videoapp.ErrVariantReviewFailed) || variant == nil {
		return err
	}
	var report videoapp.ReviewReport
	_ = json.Unmarshal(variant.Review, &report)
	var reasons []string
	for _, c := range report.Checks {
		if c.Status == videoapp.ReviewFail {
			reasons = append(reasons, c.Code+": "+c.Message)
		}
	}
	if report.Visual != nil && report.Visual.Decision == videoapp.ReviewFail {
		reasons = append(reasons, "visual review: "+report.Visual.Note)
	}
	msg := "the review ended FAIL; the variant is persisted as rejected"
	if len(reasons) > 0 {
		msg += " — " + strings.Join(reasons, "; ")
	}
	return fmt.Errorf("%w (%s)", err, msg)
}
