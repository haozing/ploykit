package videoapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image/png"
	"sort"
	"strings"
	"time"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// Visual publication gate (delivery audit R-02 / R-15).
//
// Two halves, both required before a variant row may say `published`:
//
//   - the AUTOMATED verdict (RequirePublishable): FAIL refuses, WARN needs a
//     written override reason;
//   - the VISUAL verdict (ReviewAllowsPublish): non-empty evidence bound to
//     the report by a digest AND a passing human/Agent conclusion on exactly
//     that evidence. Nothing overrides a missing or failing visual verdict —
//     an override reason only ever accepts an automated WARN.
//
// ReviewAllowsPublish is structural (no I/O) so both repositories (the
// PostgreSQL adapter and the test double) enforce the same rule at the one
// place the status changes; ComponentService.SubmitVisualReview adds the
// byte-level half (VerifyEvidence: the images must still be readable,
// decodable and this tenant's) before it asks for the transition.
//
// Before this gate a clean compile published on the strength of a pure
// schema aggregate ("AUTOMATED_PASS") and no pixel was ever looked at — in
// production no reviewer was even wired (delivery audit R-02).

// VisualVerdict is one human/Agent conclusion on a report's evidence.
type VisualVerdict struct {
	// Decision is pass or fail — a conclusion is never "warn".
	Decision ReviewStatus `json:"decision"`
	// Note says what was seen. Required: a conclusion without an observation
	// is not a review.
	Note string `json:"note"`
	// Reviewer is who concluded: VisualReviewerHuman or VisualReviewerAgent.
	Reviewer string `json:"reviewer"`
	// Actor is the concluding user's id (for an agent: the principal it acts
	// for — the audit trail names a person either way).
	Actor string `json:"actor"`
	// EvidenceDigest is the digest of the evidence the conclusion was drawn
	// from; it must equal the report's, or the conclusion describes images
	// that are no longer the ones on the row.
	EvidenceDigest string    `json:"evidenceDigest"`
	At             time.Time `json:"at"`
}

const (
	VisualReviewerHuman = "human"
	VisualReviewerAgent = "agent"
)

// Review evidence keys: video/<ws>/review/<kind>/<id>/<name>.png with kind in
// variants | projects | renders. The layout is what AssetService.CanAccessKey
// authorizes (the owning row must exist in the caller's workspace) and what
// VerifyEvidence enforces (an image must sit under ITS subject's prefix —
// one variant's evidence can never vouch for another).
const (
	EvidenceKindVariant = "variants"
	EvidenceKindProject = "projects"
	EvidenceKindRender  = "renders"

	evidenceSegment       = "review/"
	maxEvidenceImageBytes = 16 << 20
)

// ReviewEvidencePrefix is the tenant-scoped storage prefix of one subject's
// evidence (every image of that subject lives directly under it).
func ReviewEvidencePrefix(workspaceID, kind, id string) string {
	return "video/" + workspaceID + "/" + evidenceSegment + kind + "/" + id + "/"
}

// ReviewEvidenceKey is the tenant-scoped storage key of one evidence image.
func ReviewEvidenceKey(workspaceID, kind, id, name string) string {
	return ReviewEvidencePrefix(workspaceID, kind, id) + name + ".png"
}

// EvidenceOwner decomposes a review evidence key into its owning workspace,
// kind and subject id. ok=false for keys outside the evidence layout.
func EvidenceOwner(key string) (workspaceID, kind, id string, ok bool) {
	rest, isVideo := strings.CutPrefix(key, "video/")
	if !isVideo {
		return "", "", "", false
	}
	ws, tail, hasTail := strings.Cut(rest, "/")
	if !hasTail {
		return "", "", "", false
	}
	tail, isReview := strings.CutPrefix(tail, evidenceSegment)
	if !isReview {
		return "", "", "", false
	}
	owner, tail, hasTail := strings.Cut(tail, "/")
	if !hasTail {
		return "", "", "", false
	}
	subject, name, hasName := strings.Cut(tail, "/")
	if !hasName || !strings.HasSuffix(name, ".png") || ws == "" || owner == "" || subject == "" {
		return "", "", "", false
	}
	return ws, owner, subject, true
}

// EvidenceDigestOf binds a set of evidence objects to a verdict: sha256 over
// the sorted "name\nkey\nsha256\n" records. Identical bytes under identical
// names and keys digest identically (a deterministic capture replays to the
// same digest); any substitution, rename or re-key changes it. hashes carries
// each image's sha256 by name (a missing hash contributes an empty one).
func EvidenceDigestOf(images, hashes map[string]string) string {
	names := make([]string, 0, len(images))
	for name := range images {
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		fmt.Fprintf(h, "%s\n%s\n%s\n", name, images[name], hashes[name])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ReviewAllowsPublish is the structural publication gate: the automated
// verdict must be pass or warn, the report must carry at least one evidence
// image, a passing human/Agent conclusion, and that conclusion must be bound
// to the report's own evidence digest. It returns a descriptive error for
// everything that refuses.
func ReviewAllowsPublish(raw json.RawMessage) error {
	if len(raw) == 0 {
		return fmt.Errorf("review report missing: nobody has reviewed this variant")
	}
	var r ReviewReport
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("review report unreadable: %w", err)
	}
	switch r.Status {
	case ReviewPass, ReviewWarn:
	default:
		return fmt.Errorf("automated review ended %q; a failing variant cannot be published", r.Status)
	}
	if len(r.Images) == 0 {
		return fmt.Errorf("review carries no visual evidence: nothing has been looked at")
	}
	if r.Visual == nil || r.Visual.Decision != ReviewPass {
		return fmt.Errorf("no passing human/agent visual conclusion on the evidence")
	}
	if r.EvidenceDigest == "" || r.Visual.EvidenceDigest != r.EvidenceDigest {
		return fmt.Errorf("the visual conclusion is not bound to the report's evidence digest")
	}
	return nil
}

// ReviewHasVisual reports whether a report carries a human/Agent conclusion.
func ReviewHasVisual(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var r ReviewReport
	return json.Unmarshal(raw, &r) == nil && r.Visual != nil
}

// ReviewConclusionDigest is the evidence a review transition CLAIMS the row
// still carries: the report's own digest when it carries a visual conclusion
// (the conclusion was drawn on exactly that evidence), and "" when it carries
// none (the compile lane's automated verdicts claim nothing). A transition
// with a claim is applied only to a row still on that evidence — the
// repository's conditional statement pins it (delivery audit r3, T3-02).
func ReviewConclusionDigest(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var r ReviewReport
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", err
	}
	if r.Visual == nil {
		return "", nil
	}
	return r.EvidenceDigest, nil
}

// ClassifyReviewMiss explains a review transition that matched no row —
// against the row as it is stored NOW. Both repositories (the PostgreSQL
// adapter and the service doubles) answer a lost race through this one
// function, so they can never fork on what it means (delivery audit r3,
// T3-02):
//
//   - the row carries this very verdict → the stored row, no error: the
//     idempotent replay (ReviewVerdictEqual — timestamps are not verdict);
//   - it carries another final verdict, sits in another terminal state, or
//     the replay claims an override reason the row was published without →
//     ErrReviewVerdictConflict;
//   - it is still unreviewed (draft, or published without a conclusion) but
//     its report moved → ErrReviewReportChanged: an evidence refresh landed
//     between the caller's read and its statement.
func ClassifyReviewMiss(review json.RawMessage, stored *ComponentVariant,
	status, overrideReason string) (*ComponentVariant, error) {
	if stored == nil {
		return nil, ErrNotFound
	}
	if ReviewHasVisual(stored.Review) {
		// The replay is "same TARGET and same verdict": a conclusion is never
		// reinterpreted as another status (a row a PASS published is not
		// rejected by resending that PASS with another target).
		if stored.Status == status && ReviewVerdictEqual(review, stored.Review) {
			if status == VariantStatusPublished && overrideReason != "" && stored.ReviewOverrideReason == "" {
				return nil, fmt.Errorf("%w: variant %s was published without the override reason this call claims",
					ErrReviewVerdictConflict, stored.VariantHash)
			}
			return stored, nil
		}
		return nil, fmt.Errorf("%w: variant %s already carries a different review verdict", ErrReviewVerdictConflict, stored.VariantHash)
	}
	if stored.Status != VariantStatusDraft && stored.Status != VariantStatusPublished {
		return nil, fmt.Errorf("%w: variant %s is %s and carries no visual conclusion to match against",
			ErrReviewVerdictConflict, stored.VariantHash, stored.Status)
	}
	return nil, fmt.Errorf("%w: variant %s is %s without a conclusion — its evidence was refreshed while this review was recorded",
		ErrReviewReportChanged, stored.VariantHash, stored.Status)
}

// ReviewAutomatedEqual reports whether two reports carry the same AUTOMATED
// verdict — status, checks and lineage. The pre-gate annotation lane (a
// published row that predates the visual gate takes the review that ADDS
// evidence and a conclusion) accepts a new report only under this equality:
// the conclusion must be about the same automated verdict the row shipped
// with, never a different one smuggled in behind it.
func ReviewAutomatedEqual(a, b json.RawMessage) bool {
	ra, oka := reviewVerdictOf(a)
	rb, okb := reviewVerdictOf(b)
	if !oka || !okb {
		return false
	}
	ra.CreatedAt, rb.CreatedAt = time.Time{}, time.Time{}
	ra.Visual, rb.Visual = nil, nil
	ra.Images, rb.Images = nil, nil
	ra.ImageHashes, rb.ImageHashes = nil, nil
	ra.EvidenceDigest, rb.EvidenceDigest = "", ""
	ba, errA := json.Marshal(ra)
	bb, errB := json.Marshal(rb)
	return errA == nil && errB == nil && bytes.Equal(ba, bb)
}

// VisuallyVerified reports whether the row's stored report satisfies the
// visual publication gate. It is the ONE predicate the embed gates (Replace,
// SceneSpec lowering, auto-lookup) and the catalog share: a published row
// without it predates the gate and is not usable until a visual review lands.
func (v *ComponentVariant) VisuallyVerified() bool {
	if v == nil || v.Status != VariantStatusPublished {
		return false
	}
	return ReviewAllowsPublish(v.Review) == nil
}

// ErrVariantNotVisuallyVerified is the embed-gate refusal for a published row
// that never passed the visual review (pre-gate rows): distinct from
// ErrVariantNotEmbeddable so the caller learns the remedy.
var ErrVariantNotVisuallyVerified = webx.NewError(400, "E_VIDEO_VARIANT_NOT_REVIEWED",
	"variant was published without a visual review; submit one (video_review_component / POST .../review) to make it usable")

// ErrReviewEvidenceMissing / ErrReviewEvidenceStale are the visual-review
// submission refusals: no evidence to look at, or a conclusion drawn on
// evidence that is no longer the row's.
var (
	ErrReviewEvidenceMissing = webx.NewError(422, "E_VIDEO_REVIEW_EVIDENCE_MISSING",
		"variant carries no reviewable visual evidence; recompile it where the capture bridge is available")
	ErrReviewEvidenceStale = webx.NewError(409, "E_VIDEO_REVIEW_EVIDENCE_STALE",
		"evidence_digest does not match the variant's current evidence; look at the current images and review again")
)

// ErrVariantArtifactsUnavailable is the visual-review refusal for a row whose
// artifact set no longer verifies in storage (delivery audit r3, T3-01).
// Evidence images vouch for pixels, not for the objects every consumer loads:
// a bundle, manifest, IR snapshot, sidecar or tenant binding that is missing
// or was substituted after the evidence was taken must not publish. The
// remedy is a recompile of the same content — it repairs the objects for
// their bytes and leaves the evidence binding alone.
var ErrVariantArtifactsUnavailable = webx.NewError(409, "E_VIDEO_VARIANT_ARTIFACTS_UNAVAILABLE",
	"variant artifacts are missing or damaged in storage; recompile this variant (same source, style, viewport and fps) to repair them, then review again")

// ErrReviewVisualFailed is the sentinel a visual FAIL answers with (the row
// is persisted as rejected — the conclusion and its note are on the report).
var ErrReviewVisualFailed = webx.NewError(422, "E_VIDEO_VARIANT_REVIEW_FAILED",
	"visual review failed; the variant is persisted as rejected (see its review report)")

// EvidenceImage is one evidence object with its bytes (what the review
// surfaces hand to a human or an Agent to look at).
type EvidenceImage struct {
	Name   string
	Key    string
	SHA256 string
	PNG    []byte
}

// LoadEvidence is the byte-level half of the gate for one variant's report:
// every image must sit under THIS variant's review prefix, be readable and
// decode as a PNG, hash to the recorded sha256, and the whole set must digest
// to the report's EvidenceDigest. It returns the verified images (the review
// surfaces serve exactly what was verified). An empty image set is missing
// evidence.
func LoadEvidence(ctx context.Context, store storagex.Store, v *ComponentVariant) ([]EvidenceImage, error) {
	if store == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component review: storage port not wired")
	}
	var r ReviewReport
	if len(v.Review) > 0 {
		if err := json.Unmarshal(v.Review, &r); err != nil {
			return nil, fmt.Errorf("variant %s review report unreadable: %w", v.VariantHash, err)
		}
	}
	if len(r.Images) == 0 {
		return nil, ErrReviewEvidenceMissing
	}
	prefix := "video/" + v.WorkspaceID + "/" + evidenceSegment + EvidenceKindVariant + "/" + v.VariantHash + "/"
	names := make([]string, 0, len(r.Images))
	for name := range r.Images {
		names = append(names, name)
	}
	sort.Strings(names)
	hashes := map[string]string{}
	images := make([]EvidenceImage, 0, len(names))
	for _, name := range names {
		key := r.Images[name]
		if !strings.HasPrefix(key, prefix) {
			return nil, fmt.Errorf("evidence image %q is stored at %s, outside this variant's review prefix %s", name, key, prefix)
		}
		pngBytes, err := readStoreObject(ctx, store, key, maxEvidenceImageBytes)
		if err != nil {
			return nil, fmt.Errorf("evidence image %q unreadable: %w", name, err)
		}
		img, err := png.Decode(bytes.NewReader(pngBytes))
		if err != nil {
			return nil, fmt.Errorf("evidence image %q is not a decodable PNG: %w", name, err)
		}
		if img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
			return nil, fmt.Errorf("evidence image %q decodes to an empty bitmap", name)
		}
		sum := sha256.Sum256(pngBytes)
		hashes[name] = hex.EncodeToString(sum[:])
		images = append(images, EvidenceImage{Name: name, Key: key, SHA256: hashes[name], PNG: pngBytes})
	}
	for name, recorded := range r.ImageHashes {
		if recorded != "" && hashes[name] != recorded {
			return nil, fmt.Errorf("evidence image %q no longer hashes to the recorded bytes", name)
		}
	}
	if r.EvidenceDigest == "" || EvidenceDigestOf(r.Images, hashes) != r.EvidenceDigest {
		return nil, ErrReviewEvidenceStale
	}
	return images, nil
}

// VerifyEvidence is LoadEvidence without the bytes — the pre-publish check.
func VerifyEvidence(ctx context.Context, store storagex.Store, v *ComponentVariant) error {
	_, err := LoadEvidence(ctx, store, v)
	return err
}
