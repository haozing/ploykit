package videoapp

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// Unified component catalog (remediation plan Task 12): native registry,
// tovideo node definitions and free-scene sources read through ONE entry
// shape — with HONEST availability. The audit's rule is absolute: a variant
// is "supported" only when a verified compiled artifact exists for it; a
// Catalog declaration alone is never proof. Availability is therefore
// variant-row-driven (DB truth), and capability rejections come from the
// variant's recorded requirement set (video-frame-sampling / video-playback
// are declared non-goals and always unavailable).
//
// Delivery audit P2-02: two truths the first cut missed are now part of the
// verdict —
//   - DECLARATIONS: the catalog aggregates the declared definition surface
//     (native six-pack + tovideo node pack + free-scene sources) through the
//     injected definitions func, so a public definition with no compiled
//     variant yet is VISIBLE as unavailable ("no verified variant compiled
//     yet") instead of absent. The composition root owns the declaration
//     list; this package cannot import the template/TS registries itself.
//   - FULL AVAILABILITY TRUTH: the row's recorded review report participates
//     (fail ⇒ unavailable with the failing reasons; warn ⇒ available but
//     flagged), and the artifact manifest key must actually OPEN in storage
//     (lazy probe, one Open per otherwise-usable variant — never a full byte
//     pull). A published row whose artifact keys are missing or whose
//     manifest is unreadable is unavailable with the reason, not "supported".
//
// PreviewKey stays empty in this task: contact sheets / motion strips are
// the Task 15 review lane's evidence objects.

// CatalogEntry is the unified per-component catalog row (plan's
// ComponentCatalogEntry).
type CatalogEntry struct {
	Definition ComponentDefinition `json:"definition"`
	Available  bool                `json:"available"`
	Reason     string              `json:"reason,omitempty"`
	Variants   []VariantSummary    `json:"variants"`
	PreviewKey string              `json:"previewKey,omitempty"`
}

// VariantSummary is the per-variant availability line.
type VariantSummary struct {
	// VariantID is the ROW id — what replace/review endpoints take. The
	// catalog used to publish only the hash, so the Studio page could show a
	// variant but not select it (delivery audit r3, T3-10: the author had to
	// hand-copy an id from elsewhere).
	VariantID   string   `json:"variantId,omitempty"`
	VariantHash string   `json:"variantHash"`
	Style       string   `json:"style"`
	Viewport    Viewport `json:"viewport"`
	FPS         int      `json:"fps"`
	Available   bool     `json:"available"`
	Reason      string   `json:"reason,omitempty"`
	// ReviewStatus (P2-02): the AUTOMATED verdict recorded on the variant
	// row's review report (pass|warn|fail), present whenever the row carries
	// a parseable report. A WARN line is available but flagged here (and in
	// Reason when an accepted-risk override shipped it).
	ReviewStatus string `json:"reviewStatus,omitempty"`
	// VisualReview (delivery audit R-02): the human/Agent conclusion on the
	// evidence — "pass" or "fail" once somebody looked, empty while the
	// variant still awaits its visual review (a draft) or predates the gate
	// (a published row that was never looked at is NOT available).
	VisualReview string `json:"visualReview,omitempty"`
	// ReviewOverrideReason is the accepted-risk reason a WARN was published
	// under, verbatim from the row (so a catalog card can show WHY).
	ReviewOverrideReason string `json:"reviewOverrideReason,omitempty"`
}

// CatalogVariantRow is one listing row: the variant JOINed with its source's
// definition identity (DefinitionRef/Kind live on ComponentSource, not the
// variant row).
type CatalogVariantRow struct {
	Variant       ComponentVariant
	DefinitionRef string
	Kind          ComponentKind
}

// SourceRepositoryList is the listing surface the catalog needs beyond the
// T4 read contract (optional capability: repositories may not list).
type SourceRepositoryList interface {
	ListVariants(ctx context.Context, wsID string) ([]CatalogVariantRow, error)
}

// ComponentCataloger builds the catalog for one workspace. definitions
// supplies the declared Definitions (the composition root's aggregation of
// the native template six-pack, the tovideo node pack and the free-scene
// sources); nil = definitions only from variant rows. store (optional, via
// WithStore) enables the lazy storage-integrity probe.
type ComponentCataloger struct {
	repo        SourceRepository
	listable    SourceRepositoryList
	definitions func() []ComponentDefinition
	store       storagex.Store
}

// NewComponentCataloger assembles the catalog surface.
func NewComponentCataloger(repo SourceRepository,
	definitions func() []ComponentDefinition) *ComponentCataloger {
	c := &ComponentCataloger{repo: repo, definitions: definitions}
	if l, ok := repo.(SourceRepositoryList); ok {
		c.listable = l
	}
	return c
}

// WithStore installs the storage port for the lazy artifact-integrity probe
// (P2-02): every otherwise-usable variant's manifest key must OPEN in
// storage, or the line flips unavailable with the reason. Nil (never wired)
// keeps the probe off — key PRESENCE on the row is still enforced.
func (c *ComponentCataloger) WithStore(store storagex.Store) *ComponentCataloger {
	c.store = store
	return c
}

// Catalog builds the unified entry list: declared definitions joined with
// their verified variant rows. Unavailable entries carry a human-readable
// reason; variant rows whose definition vanished still surface (orphaned
// variants are visible, not hidden).
func (c *ComponentCataloger) Catalog(ctx context.Context, wsID string) ([]CatalogEntry, error) {
	if c == nil || c.repo == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component catalog: variant repository not wired")
	}
	byRef := map[string]*CatalogEntry{}
	if c.definitions != nil {
		for _, d := range c.definitions() {
			byRef[d.Ref] = &CatalogEntry{Definition: d}
		}
	}
	rows, err := c.listVariants(ctx, wsID)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		v := &rows[i].Variant
		entry := byRef[rows[i].DefinitionRef]
		if entry == nil {
			entry = &CatalogEntry{Definition: ComponentDefinition{Ref: rows[i].DefinitionRef, Kind: rows[i].Kind}}
			byRef[rows[i].DefinitionRef] = entry
		}
		entry.Variants = append(entry.Variants, c.summarizeRow(ctx, v))
	}
	// Availability roll-up + declared-but-never-compiled reasons.
	for ref, entry := range byRef {
		_ = ref
		if entry.Available {
			continue
		}
		for i := range entry.Variants {
			if entry.Variants[i].Available {
				entry.Available = true
				break
			}
		}
		if !entry.Available && entry.Reason == "" {
			if len(entry.Variants) > 0 {
				entry.Reason = entry.Variants[0].Reason
			} else {
				entry.Reason = "no verified variant compiled yet"
			}
		}
	}
	out := make([]CatalogEntry, 0, len(byRef))
	for _, entry := range byRef {
		out = append(out, *entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Definition.Ref < out[j].Definition.Ref })
	return out, nil
}

// listVariants enumerates the workspace's variant rows (list capability
// optional: without it the catalog renders declared definitions only).
func (c *ComponentCataloger) listVariants(ctx context.Context, wsID string) ([]CatalogVariantRow, error) {
	if c.listable != nil {
		return c.listable.ListVariants(ctx, wsID)
	}
	return nil, nil
}

// summarizeRow renders one variant row as an availability line, then applies
// the storage-integrity truth on top (P2-02). The probe is lazy and narrow:
// only an otherwise-usable line pays two Opens — its manifest and its bundle
// (the IR snapshot for go-ir) — and draft / rejected / non-goal /
// review-failed lines never touch storage, so a large workspace costs no
// N×full-byte pull. Presence only: the bytes are verified where they are
// loaded (Replace, SceneSpec lowering) and before a visual PASS publishes
// (delivery audit r3, T3-01 — external storage damage cannot be undone by a
// database transaction, so the catalog reports what is still there).
func (c *ComponentCataloger) summarizeRow(ctx context.Context, v *ComponentVariant) VariantSummary {
	s := summarizeVariant(v)
	if !s.Available {
		return s
	}
	// 缺 artifact: a published row without an artifact key has nothing to
	// embed — that is row-level truth, checkable without a store.
	if v.ManifestKey == "" || v.BundleKey == "" {
		s.Available = false
		s.Reason = "variant carries no compiled artifact key"
		return s
	}
	if c.store == nil {
		return s
	}
	if err := openArtifactKey(ctx, c.store, v.ManifestKey); err != nil {
		s.Available = false
		s.Reason = "artifact manifest unreadable in storage: " + err.Error()
		return s
	}
	if err := openArtifactKey(ctx, c.store, v.BundleKey); err != nil {
		s.Available = false
		s.Reason = "artifact bundle unreadable in storage: " + err.Error()
	}
	return s
}

// openArtifactKey verifies one artifact key is openable in storage —
// presence truth without pulling bytes (the audit's anti-N+1 rule: the probe
// stops at Open; content is Replace/ingest's contract).
func openArtifactKey(ctx context.Context, store storagex.Store, key string) error {
	rc, _, err := store.Open(ctx, key)
	if err != nil {
		return err
	}
	return rc.Close()
}

// summarizeVariant renders one variant row as an availability line from the
// row's own truth: lifecycle status, recorded capability degradations and —
// since P2-02 — the review report the publish chain persisted. Storage and
// artifact-key integrity are layered on by summarizeRow (they need ctx/store).
func summarizeVariant(v *ComponentVariant) VariantSummary {
	s := VariantSummary{
		VariantID:   v.ID,
		VariantHash: v.VariantHash,
		Viewport:    v.Viewport,
		FPS:         v.FPS,
	}
	if v.Style.Name != "" {
		s.Style = v.Style.Name
	} else if h := v.Style.Hash(); len(h) >= 8 {
		s.Style = h[:8]
	}
	// The row's recorded review verdict is truth the catalog must surface in
	// every branch (P2-02): a FAIL blocks availability wherever the row
	// stands; a WARN on a published line stays available but flagged.
	review, failReasons, hasReview := reviewVerdict(v.Review)
	if hasReview {
		s.ReviewStatus = string(review)
	}
	if visual := reviewVisualVerdict(v.Review); visual != "" {
		s.VisualReview = visual
	}
	s.ReviewOverrideReason = strings.TrimSpace(v.ReviewOverrideReason)
	switch {
	case v.Status != VariantStatusPublished:
		s.Reason = "variant is " + string(v.Status) + "; only published variants are usable"
		if review == ReviewFail {
			s.Reason += "; " + reviewFailReason(failReasons)
		}
	case unavailableCapabilityReason(v) != "":
		// Non-goal capabilities are the host's absolute veto: never
		// available, regardless of the review verdict.
		s.Reason = unavailableCapabilityReason(v)
	case review == ReviewFail:
		s.Reason = reviewFailReason(failReasons)
	case !v.VisuallyVerified():
		// Delivery audit R-02: a published row nobody ever looked at (it
		// predates the visual gate) is not usable by default. The remedy is
		// a visual review on its evidence — the row becomes available the
		// moment a passing conclusion lands.
		s.Reason = "published without a visual review; submit one to make it usable"
	default:
		s.Available = true
		if review == ReviewWarn {
			if override := strings.TrimSpace(v.ReviewOverrideReason); override != "" {
				s.Reason = "published on an accepted review warn (override: " + override + ")"
			} else {
				s.Reason = "review warn recorded on the published variant"
			}
		}
	}
	return s
}

// reviewFailReason renders the review-failure truth: the verdict plus the
// failing checks' own messages (评审原因), so the catalog answers WHY without
// opening the full report.
func reviewFailReason(failReasons string) string {
	if failReasons == "" {
		return "review verdict fail"
	}
	return "review verdict fail: " + failReasons
}

// reviewVerdict extracts the recorded review truth from a variant row: the
// verdict status and the failing checks' messages ("" when none). ok=false
// when the row carries no report at all (legacy rows pre-date Task 15). A
// report that cannot be PARSED is itself a failure — it must never read as
// green, so it comes back as ReviewFail fail-closed.
func reviewVerdict(raw json.RawMessage) (status ReviewStatus, failReasons string, ok bool) {
	if len(raw) == 0 {
		return "", "", false
	}
	var report ReviewReport
	if err := json.Unmarshal(raw, &report); err != nil {
		return ReviewFail, "review report unreadable (" + err.Error() + ")", true
	}
	if report.Status == "" {
		return "", "", false
	}
	var msgs []string
	for i := range report.Checks {
		if report.Checks[i].Status == ReviewFail && report.Checks[i].Message != "" {
			msgs = append(msgs, report.Checks[i].Message)
		}
	}
	if len(msgs) > 0 {
		failReasons = strings.Join(msgs, "; ")
	}
	return report.Status, failReasons, true
}

// reviewVisualVerdict reads the human/Agent conclusion off a variant row's
// report: "pass" or "fail" once a conclusion is recorded, "" otherwise (and
// for an absent or unparsable report — nothing was concluded).
func reviewVisualVerdict(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var report ReviewReport
	if err := json.Unmarshal(raw, &report); err != nil || report.Visual == nil {
		return ""
	}
	return string(report.Visual.Decision)
}

// nonGoalCapabilities are the host's declared non-goals (plan Global
// Constraints): an artifact requiring them is NEVER available, regardless of
// its review status. The compile lane records them in Degraded.
var nonGoalCapabilities = map[string]bool{
	"video-frame-sampling": true,
	"video-playback":       true,
}

// unavailableCapabilityReason inspects the variant's recorded requirement
// set. Empty string = no capability objection.
func unavailableCapabilityReason(v *ComponentVariant) string {
	for _, cap := range v.Degraded {
		if nonGoalCapabilities[cap] {
			return "requires non-goal capability " + cap
		}
	}
	return ""
}
