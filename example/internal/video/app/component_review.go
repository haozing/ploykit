package videoapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/haozing/ploykit/platform/webx"
)

// The visual review lane (delivery audit R-02): the ONLY way a variant row
// becomes `published`. A compile leaves the row draft with its evidence on
// the report (component_publish.go); a human or an Agent looks at that
// evidence and submits a conclusion bound to it by digest.

// maxReviewNoteRunes caps the written observation (a note is required; a
// dissertation is not).
const maxReviewNoteRunes = 2000

// VisualReviewInput is what a human/Agent submits after looking at the
// evidence. Every field is validated in normalize.
type VisualReviewInput struct {
	// Decision is "pass" or "fail" — a conclusion is never "warn".
	Decision string `json:"decision"`
	// Note says what was seen (required).
	Note string `json:"note"`
	// EvidenceDigest is the digest of the evidence the conclusion was drawn
	// from (the compile response / variant detail carry it). A conclusion on
	// other evidence is stale and is refused.
	EvidenceDigest string `json:"evidenceDigest"`
	// OverrideReason accepts an AUTOMATED warn (required when the automated
	// verdict is warn and the decision is pass). It never overrides a failing
	// automated verdict, a failing visual conclusion or missing evidence.
	OverrideReason string `json:"overrideReason"`
	// Reviewer is who concluded: "human" (the default) or "agent".
	Reviewer string `json:"reviewer"`
}

// normalize validates the input and applies its defaults.
func (in VisualReviewInput) normalize() (VisualReviewInput, error) {
	in.Decision = strings.TrimSpace(strings.ToLower(in.Decision))
	in.Note = strings.TrimSpace(in.Note)
	in.EvidenceDigest = strings.ToLower(strings.TrimSpace(in.EvidenceDigest))
	in.OverrideReason = strings.TrimSpace(in.OverrideReason)
	in.Reviewer = strings.TrimSpace(strings.ToLower(in.Reviewer))
	if in.Reviewer == "" {
		in.Reviewer = VisualReviewerHuman
	}
	if in.Decision != string(ReviewPass) && in.Decision != string(ReviewFail) {
		return in, webx.NewError(400, "E_VIDEO_REVIEW_INVALID", "decision must be pass or fail")
	}
	if in.Note == "" {
		return in, webx.NewError(400, "E_VIDEO_REVIEW_INVALID", "note is required: say what the evidence shows")
	}
	if utf8.RuneCountInString(in.Note) > maxReviewNoteRunes {
		return in, webx.NewError(400, "E_VIDEO_REVIEW_INVALID", fmt.Sprintf("note must stay within %d characters", maxReviewNoteRunes))
	}
	if in.Reviewer != VisualReviewerHuman && in.Reviewer != VisualReviewerAgent {
		return in, webx.NewError(400, "E_VIDEO_REVIEW_INVALID", "reviewer must be human or agent")
	}
	// The digest itself is validated once the row is known to carry evidence
	// at all: "there is nothing to look at" is the more useful answer for a
	// row without evidence than "your digest is missing".
	return in, nil
}

// ErrVariantAlreadyReviewed refuses a second visual conclusion: a final
// review is never overwritten (fix and recompile instead).
var ErrVariantAlreadyReviewed = webx.NewError(409, "E_VIDEO_VARIANT_REVIEWED",
	"variant already carries a final review; a verdict is never overwritten (fix the component and compile again)")

// SubmitVisualReview records a human/Agent conclusion on a variant's
// evidence and applies it:
//
//   - decision pass + automated pass → published;
//   - decision pass + automated warn → published only with an override
//     reason (persisted next to the report);
//   - decision fail → rejected, with the note on the report.
//
// Under the identity's lock, in this order: a passing conclusion first
// re-verifies the row's whole artifact set (delivery audit r3, T3-01) — the
// compile lane verified it before the evidence was photographed, but the
// objects can vanish or be substituted afterwards, and evidence cannot vouch
// for what every consumer loads; then the evidence is re-verified from
// storage (non-empty, under this variant's tenant prefix, readable,
// decodable, hashing to the recorded bytes) and the submitted digest must
// equal the row's — a conclusion drawn on images that are no longer the
// row's is stale (409); then the guarded transition. A row that was
// published before this gate existed (no visual verdict on its report) is
// reviewable here too: it is unusable until a passing conclusion lands.
//
// That lock is per process. Between two service instances the database
// decides whose conclusion lands (delivery audit r3, T3-02): the transition
// is one conditional statement, and a statement that matches nothing is
// classified by the repository — the same conclusion: the stored row
// (replay); another conclusion: 409 already reviewed; evidence refreshed
// underneath: 409 stale — and the audit record of the transition is written
// exactly once, by the call whose statement matched.
func (s *ComponentService) SubmitVisualReview(ctx context.Context, p *webx.Principal,
	variantID string, in VisualReviewInput) (*ComponentVariant, error) {
	if p == nil || p.WorkspaceID == "" {
		return nil, ErrForbidden
	}
	if s.repo == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component review: variant repository not wired")
	}
	if s.store == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component review: storage port not wired")
	}
	in, err := in.normalize()
	if err != nil {
		return nil, err
	}
	first, err := s.repo.Variant(ctx, p.WorkspaceID, variantID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, ErrVariantNotFound
		}
		return nil, fmt.Errorf("visual review: load variant: %w", err)
	}

	// The whole transition runs under the identity's lock (the compile lane
	// refreshes the same row's report under it).
	release := s.locks.acquire(first.WorkspaceID + "/" + first.VariantHash)
	defer release()

	v, err := s.repo.VariantByHash(ctx, p.WorkspaceID, first.VariantHash)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, ErrVariantNotFound
		}
		return nil, fmt.Errorf("visual review: reload variant: %w", err)
	}
	preGateRow := v.Status == VariantStatusPublished && !v.VisuallyVerified()
	switch {
	case v.Status == VariantStatusDraft, preGateRow:
	default:
		// A final review is immutable — except the idempotent replay of the
		// very same conclusion (same decision, note, reviewer and digest): a
		// double submission, or concurrent reviewers agreeing, returns the
		// stored row instead of reading as a conflict.
		if sameConclusion(v.Review, in) {
			return v, reviewOutcome(v)
		}
		return nil, ErrVariantAlreadyReviewed
	}

	var report ReviewReport
	if len(v.Review) > 0 {
		if err := json.Unmarshal(v.Review, &report); err != nil {
			return nil, fmt.Errorf("visual review: variant %s review report unreadable: %w", v.VariantHash, err)
		}
	}

	if len(report.Images) == 0 {
		// Nothing has been looked at because there is nothing to look at. The
		// evidence is collected by its own step (RefreshEvidence) so the
		// reviewer sees it BEFORE concluding — a conclusion may never be the
		// thing that brings its own evidence into existence.
		return nil, ErrReviewEvidenceMissing
	}

	// Artifact gate (delivery audit r3, T3-01). The compile lane verifies the
	// artifact set before the evidence is photographed; nothing re-checked it
	// between the evidence and the publication, so a bundle or manifest
	// deleted after the evidence was taken still published. The evidence says
	// what the pixels looked like — it cannot vouch for the objects Replace,
	// SceneSpec lowering and the catalog load. A PASS therefore re-reads and
	// verifies the whole set (bundle / IR snapshot, manifest / sidecar, every
	// tenant binding) under the same identity lock, before the transition.
	// A FAIL needs none of it: rejecting is the safe terminal state either
	// way, and a broken component must not stay reviewable because its
	// storage is.
	if in.Decision == string(ReviewPass) {
		if err := s.verifyArtifacts(ctx, v); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrVariantArtifactsUnavailable, err)
		}
	}

	// Byte-level gate: the evidence must be whole and it must be what the
	// reviewer says they looked at.
	probe := *v
	probe.Review = mustMarshalReview(&report)
	if err := VerifyEvidence(ctx, s.store, &probe); err != nil {
		return nil, err
	}
	if report.EvidenceDigest == "" {
		return nil, ErrReviewEvidenceMissing
	}
	if !isHexSHA256(in.EvidenceDigest) {
		return nil, webx.NewError(400, "E_VIDEO_REVIEW_INVALID", "evidenceDigest is required (the digest of the evidence being reviewed)")
	}
	if in.EvidenceDigest != report.EvidenceDigest {
		return nil, ErrReviewEvidenceStale
	}

	report.Visual = &VisualVerdict{
		Decision:       ReviewStatus(in.Decision),
		Note:           in.Note,
		Reviewer:       in.Reviewer,
		Actor:          p.UserID,
		EvidenceDigest: report.EvidenceDigest,
		At:             time.Now(),
	}
	review := mustMarshalReview(&report)
	meta := map[string]any{
		"reviewer": in.Reviewer, "note": in.Note, "evidenceDigest": report.EvidenceDigest,
		"reviewStatus": string(report.Status), "preGateRow": preGateRow,
	}
	if in.Decision == string(ReviewFail) {
		final, applied, terr := s.transition(ctx, v.WorkspaceID, v.VariantHash, VariantStatusRejected, review, "")
		if terr != nil {
			return s.transitionRefused(ctx, v, in, terr)
		}
		if applied {
			s.recordReview(ctx, p, final, AuditComponentVariantRejected, meta)
		}
		return final, ErrVariantReviewFailed
	}
	if err := RequirePublishable(&report, in.OverrideReason); err != nil {
		return nil, webx.NewError(422, "E_VIDEO_REVIEW_OVERRIDE_REQUIRED", err.Error())
	}
	final, applied, terr := s.transition(ctx, v.WorkspaceID, v.VariantHash, VariantStatusPublished, review, in.OverrideReason)
	if terr != nil {
		return s.transitionRefused(ctx, v, in, terr)
	}
	meta["overrideReason"] = in.OverrideReason
	if applied {
		s.recordReview(ctx, p, final, AuditComponentVariantPublished, meta)
	}
	return final, nil
}

// transition asks the repository for one review transition and reports
// whether THIS call's statement moved the row — through
// ReviewTransitionRepository when the repository states it (PostgreSQL does),
// and as "it did not fail" otherwise.
func (s *ComponentService) transition(ctx context.Context, workspaceID, variantHash, status string,
	review json.RawMessage, overrideReason string) (*ComponentVariant, bool, error) {
	if rt, ok := s.repo.(ReviewTransitionRepository); ok {
		return rt.ReviewAndPublishApplied(ctx, workspaceID, variantHash, status, review, overrideReason)
	}
	row, err := s.repo.ReviewAndPublish(ctx, workspaceID, variantHash, status, review, overrideReason)
	return row, err == nil, err
}

// transitionRefused answers a conditional transition that matched no row
// (delivery audit r3, T3-02): the repository never overwrites, it reports
// what the row holds now. The evidence was refreshed under the conclusion →
// stale (look again); another reviewer's conclusion landed first → already
// reviewed — unless it is the very same conclusion, which is the idempotent
// replay. Two service instances share no lock: this is the only place the
// second one learns it lost the race.
func (s *ComponentService) transitionRefused(ctx context.Context, v *ComponentVariant,
	in VisualReviewInput, terr error) (*ComponentVariant, error) {
	switch {
	case errors.Is(terr, ErrReviewReportChanged):
		return nil, ErrReviewEvidenceStale
	case errors.Is(terr, ErrReviewVerdictConflict):
		current, rerr := s.repo.VariantByHash(ctx, v.WorkspaceID, v.VariantHash)
		if rerr == nil && sameConclusion(current.Review, in) {
			return current, reviewOutcome(current)
		}
		return nil, ErrVariantAlreadyReviewed
	default:
		return nil, fmt.Errorf("visual review: record conclusion: %w", terr)
	}
}

// sameConclusion reports whether a stored report already carries exactly
// the conclusion being submitted (decision, note, reviewer, digest). The
// conclusion's timestamp is not part of it.
func sameConclusion(stored json.RawMessage, in VisualReviewInput) bool {
	if len(stored) == 0 {
		return false
	}
	var r ReviewReport
	if err := json.Unmarshal(stored, &r); err != nil || r.Visual == nil {
		return false
	}
	return r.Visual.Decision == ReviewStatus(in.Decision) && r.Visual.Note == in.Note &&
		r.Visual.Reviewer == in.Reviewer && r.Visual.EvidenceDigest == in.EvidenceDigest
}

// recordReview writes the audit record of one visual review transition.
func (s *ComponentService) recordReview(ctx context.Context, p *webx.Principal, v *ComponentVariant, action string, meta map[string]any) {
	if s.audit == nil {
		return
	}
	meta["sourceHash"] = v.SourceHash
	meta["variantHash"] = v.VariantHash
	meta["status"] = v.Status
	s.audit.Record(ctx, &p.WorkspaceID, p.UserID, action, "video_component_variant", v.VariantHash, meta)
}

// GetVariant reads one variant by id inside the caller's workspace. A foreign
// id is indistinguishable from a missing one.
func (s *ComponentService) GetVariant(ctx context.Context, p *webx.Principal, variantID string) (*ComponentVariant, error) {
	if p == nil || p.WorkspaceID == "" {
		return nil, ErrForbidden
	}
	if s.repo == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component review: variant repository not wired")
	}
	v, err := s.repo.Variant(ctx, p.WorkspaceID, variantID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, ErrVariantNotFound
		}
		return nil, fmt.Errorf("get variant: %w", err)
	}
	return v, nil
}

// VariantEvidence returns a variant's evidence images, verified (the same
// byte-level gate a visual review passes) — what the review surfaces show to
// a human or hand to an Agent as PNG bytes. Reading evidence requires nothing
// beyond workspace membership: it is the input of the review everyone in the
// workspace may submit.
func (s *ComponentService) VariantEvidence(ctx context.Context, p *webx.Principal, variantID string) ([]EvidenceImage, error) {
	v, err := s.GetVariant(ctx, p, variantID)
	if err != nil {
		return nil, err
	}
	images, err := LoadEvidence(ctx, s.store, v)
	if err != nil {
		return nil, err
	}
	return images, nil
}

// RefreshEvidence re-collects the evidence of a variant that is not finally
// reviewed — a draft (the capture bridge was offline at compile time, or the
// evidence objects vanished) or a pre-gate published row that never had any.
// The row's report is replaced; a conclusion drawn on older evidence is
// stale. A row with a final review is never touched.
func (s *ComponentService) RefreshEvidence(ctx context.Context, p *webx.Principal, variantID string) (*ComponentVariant, error) {
	if p == nil || p.WorkspaceID == "" {
		return nil, ErrForbidden
	}
	if s.repo == nil || s.store == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component review: repository or storage port not wired")
	}
	if s.reviewer == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component review: visual evidence reviewer is not wired")
	}
	first, err := s.repo.Variant(ctx, p.WorkspaceID, variantID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, ErrVariantNotFound
		}
		return nil, fmt.Errorf("refresh evidence: load variant: %w", err)
	}
	release := s.locks.acquire(first.WorkspaceID + "/" + first.VariantHash)
	defer release()
	v, err := s.repo.VariantByHash(ctx, p.WorkspaceID, first.VariantHash)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, ErrVariantNotFound
		}
		return nil, fmt.Errorf("refresh evidence: reload variant: %w", err)
	}
	if v.Status != VariantStatusDraft && !(v.Status == VariantStatusPublished && !v.VisuallyVerified()) {
		return nil, webx.NewError(409, "E_VIDEO_VARIANT_REVIEWED",
			"variant carries a final review; its evidence is immutable (fix the component and compile again)")
	}
	evidence, rerr := s.reviewer.ReviewComponent(ctx, v.WorkspaceID, v)
	if rerr != nil {
		return nil, fmt.Errorf("refresh evidence: %w", rerr)
	}
	if evidence == nil {
		return nil, fmt.Errorf("refresh evidence: reviewer returned no report")
	}
	evidence.SourceHash, evidence.VariantHash = v.SourceHash, v.VariantHash
	final, terr := s.repo.ReviewAndPublish(ctx, v.WorkspaceID, v.VariantHash, VariantStatusDraft, mustMarshalReview(evidence), "")
	if terr != nil {
		return nil, fmt.Errorf("refresh evidence: record: %w", terr)
	}
	return final, nil
}
