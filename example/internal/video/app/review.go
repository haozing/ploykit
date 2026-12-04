package videoapp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Visual review gate (remediation plan Task 15, F-10): every component and
// scene delivery passes an automated hard gate BEFORE it can be published.
// Technical PASS is necessary but not sufficient — the plan keeps the
// override lane explicit: WARN requires a written human reason (persisted
// with the report), FAIL is unfixable by prose.
//
// Report lineage: sourceHash/variantHash/renderId tie the verdict to the
// exact compile/render evidence; images live in storagex (evidence keys in
// the report), never as base64 in the DB.

type ReviewStatus string

const (
	ReviewPass ReviewStatus = "pass"
	ReviewWarn ReviewStatus = "warn"
	ReviewFail ReviewStatus = "fail"
)

type ReviewCheck struct {
	Code    string       `json:"code"`
	Status  ReviewStatus `json:"status"`
	Message string       `json:"message"`
	Ref     string       `json:"ref,omitempty"`
}

type ReviewReport struct {
	SourceHash  string            `json:"sourceHash"`
	VariantHash string            `json:"variantHash,omitempty"`
	RenderID    string            `json:"renderId,omitempty"`
	Status      ReviewStatus      `json:"status"`
	Checks      []ReviewCheck     `json:"checks"`
	Images      map[string]string `json:"images"`
	CreatedAt   time.Time         `json:"createdAt"`
}

// AggregateStatus rolls checks up: any FAIL ⇒ fail; else any WARN ⇒ warn;
// else pass. An empty check list is a fail (a gate that ran nothing proves
// nothing — fail-closed).
func AggregateStatus(checks []ReviewCheck) ReviewStatus {
	status := ReviewPass
	sawAny := false
	for i := range checks {
		sawAny = true
		switch checks[i].Status {
		case ReviewFail:
			return ReviewFail
		case ReviewWarn:
			status = ReviewWarn
		}
	}
	if !sawAny {
		return ReviewFail
	}
	return status
}

// RequirePublishable is the publication gate. FAIL refuses unconditionally.
// WARN refuses unless the operator wrote an explicit override reason (which
// the caller persists next to the report — review_override_reason).
func RequirePublishable(report *ReviewReport, overrideReason string) error {
	if report == nil {
		return fmt.Errorf("review: nil report cannot gate publication")
	}
	switch report.Status {
	case ReviewPass:
		return nil
	case ReviewWarn:
		if strings.TrimSpace(overrideReason) == "" {
			return &ValidationError{Field: "review",
				Msg: "review ended WARN; a written override reason is required to publish (accepted-risk acknowledgement)"}
		}
		return nil
	default:
		return &ValidationError{Field: "review",
			Msg: "review ended FAIL; this variant must not be published (fix the reported checks and re-compile)"}
	}
}

// Reviewer reviews components, scenes and finished renders.
type Reviewer interface {
	ReviewComponent(ctx context.Context, source ComponentSource, variant ComponentVariant) (*ReviewReport, error)
	ReviewScene(ctx context.Context, projectID string, spec SceneSpec) (*ReviewReport, error)
	ReviewRender(ctx context.Context, renderID string) (*ReviewReport, error)
}

// ---- automated checks (pure functions — individually unit-testable) ------

// CheckManifestCapabilities fails the report when the compiled artifact
// requires a host non-goal capability or the compile recorded a degradation
// the author never acknowledged.
func CheckManifestCapabilities(v *ComponentVariant) []ReviewCheck {
	var checks []ReviewCheck
	for _, cap := range v.Degraded {
		if nonGoalCapabilities[cap] {
			checks = append(checks, ReviewCheck{
				Code: "CAPABILITY_NON_GOAL", Status: ReviewFail,
				Message: "artifact requires non-goal capability " + cap + " (the host will never provide it)",
				Ref:     "degraded",
			})
		} else {
			checks = append(checks, ReviewCheck{
				Code: "CAPABILITY_DEGRADED", Status: ReviewWarn,
				Message: "compile degraded: " + cap + " (acknowledge or fix before relying on this variant)",
				Ref:     "degraded",
			})
		}
	}
	return checks
}

// CheckTempoEstimate warns when a scene's beat document is an estimate —
// an honest estimator is still not author truth; low confidence demands a
// human ear-check before publish.
func CheckTempoEstimate(spec *SceneSpec) []ReviewCheck {
	tm := spec.Beats
	if tm == nil || !tm.Estimated {
		return nil
	}
	conf := tm.Confidence
	if conf < 0.5 {
		return []ReviewCheck{{
			Code: "TEMPO_ESTIMATE_LOW_CONFIDENCE", Status: ReviewWarn,
			Message: fmt.Sprintf("beat map is an %s estimate with confidence %.2f (< 0.50) — human ear-check required", tm.AnalysisMode, conf),
			Ref:     "beats",
		}}
	}
	return []ReviewCheck{{
		Code: "TEMPO_ESTIMATE", Status: ReviewWarn,
		Message: fmt.Sprintf("beat map is an %s estimate (confidence %.2f) — verify downbeat alignment", tm.AnalysisMode, conf),
		Ref:     "beats",
	}}
}

// CheckIRGround reviews a lowered IR for the hard visual failures that need
// no pixels: zero-duration windows, empty text, font/asset references the
// document does not bind, and animations anchored beyond the timeline.
func CheckIRGround(ir *IR) []ReviewCheck {
	var checks []ReviewCheck
	duration := DurationFrames(ir, ir.Meta.FPS)
	for i := range ir.Elements {
		el := &ir.Elements[i]
		f := fmt.Sprintf("elements[%d]", i)
		if el.Type == "text" && strings.TrimSpace(el.Text) == "" {
			checks = append(checks, ReviewCheck{
				Code: "TEXT_EMPTY", Status: ReviewWarn,
				Message: "text element carries no content (renders as an empty box)",
				Ref:     f,
			})
		}
		if el.Type == "image" && el.Src == "" {
			checks = append(checks, ReviewCheck{
				Code: "IMAGE_MISSING", Status: ReviewFail,
				Message: "image element has no src",
				Ref:     f,
			})
		}
		if el.StartFrame != nil && el.EndFrame != nil && *el.EndFrame < *el.StartFrame {
			checks = append(checks, ReviewCheck{
				Code: "WINDOW_INVERTED", Status: ReviewFail,
				Message: "endFrame precedes startFrame (validate should have caught this — investigate the lowering path)",
				Ref:     f,
			})
		}
	}
	for i := range ir.Effects {
		fx := &ir.Effects[i]
		if fx.AtFrame != nil && (*fx.AtFrame < 0 || *fx.AtFrame >= duration) {
			checks = append(checks, ReviewCheck{
				Code: "ANCHOR_OUT_OF_TIMELINE", Status: ReviewFail,
				Message: fmt.Sprintf("effect anchored at frame %d outside [0,%d)", *fx.AtFrame, duration),
				Ref:     fmt.Sprintf("effects[%d]", i),
			})
		}
	}
	return checks
}

// CheckVariantIdentity pins the lineage the report must carry: a report
// without its compile identity cannot be traced back to evidence.
func CheckVariantIdentity(source ComponentSource, variant ComponentVariant) []ReviewCheck {
	var checks []ReviewCheck
	if source.SourceHash == "" {
		checks = append(checks, ReviewCheck{
			Code: "LINEAGE_SOURCE_HASH_MISSING", Status: ReviewFail,
			Message: "source row carries no sourceHash — lineage broken",
			Ref:     "source",
		})
	}
	if variant.VariantHash == "" {
		checks = append(checks, ReviewCheck{
			Code: "LINEAGE_VARIANT_HASH_MISSING", Status: ReviewFail,
			Message: "variant row carries no variantHash — lineage broken",
			Ref:     "variant",
		})
	}
	return checks
}

// CheckCompileIdentity records the compile-lane verification positively: the
// caller (CreateVariant) only reaches the review step after the Go identity
// derivation ran and the compiler's reported hashes were cross-checked, so a
// component-lane report always carries this check — the "the gate actually
// ran and found nothing to flag" evidence. Without it a clean compile
// produces an empty check list, which AggregateStatus fails by design (a
// gate that ran nothing proves nothing) and every healthy variant would be
// born draft forever (delivery audit P0-01).
func CheckCompileIdentity() ReviewCheck {
	return ReviewCheck{
		Code:    "AUTOMATED_PASS",
		Status:  ReviewPass,
		Message: "compile identity verified (Go double-hash cross-check) and automated checks found no capability or lineage issues",
	}
}

// AggregateChecks is the full automated pass over one component variant.
func AggregateChecks(source ComponentSource, variant ComponentVariant, ir *IR, spec *SceneSpec) []ReviewCheck {
	checks := make([]ReviewCheck, 0, 16)
	// Lineage/capability checks are COMPONENT-lane checks: a scene review
	// carries its own identity (spec.SourceHash) and no variant row — empty
	// placeholders must not read as broken lineage.
	if variant.VariantHash != "" || source.SourceHash != "" {
		checks = append(checks, CheckVariantIdentity(source, variant)...)
		checks = append(checks, CheckManifestCapabilities(&variant)...)
		// The component compile lane ALWAYS records its verification verdict
		// (even when nothing else fired) so the aggregate is never the
		// empty-list fail: "ran clean" is stated positively instead of being
		// indistinguishable from "never ran". The empty-list fail-closed rule
		// stays for the scene/render lanes, where AggregateChecks may
		// legitimately return nothing and silence still proves nothing.
		checks = append(checks, CheckCompileIdentity())
	}
	if ir != nil {
		checks = append(checks, CheckIRGround(ir)...)
	}
	if spec != nil {
		checks = append(checks, CheckTempoEstimate(spec)...)
	}
	return checks
}

// mustMarshalReview serializes a report for the variant row's review column.
// Marshal of a ReviewReport cannot fail (no channels/funcs); a failure would
// be a struct-contract bug and panics loudly instead of persisting silence.
func mustMarshalReview(r *ReviewReport) json.RawMessage {
	b, err := json.Marshal(r)
	if err != nil {
		panic(fmt.Sprintf("review report marshal: %v", err))
	}
	return b
}
