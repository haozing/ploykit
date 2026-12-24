package videoapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/webx"
)

// Component variant publication (remediation plan Task 5 Step 3, reworked
// after delivery audits R-01 and R-02 — both reproduced on real PostgreSQL).
//
// Two rules this file exists to keep:
//
//   - a variant row may only say `published` when every artifact and binding
//     it names is written, readable and verified. The row therefore ALWAYS
//     lands as draft, the objects are written and read back, and only a
//     guarded transition (SourceRepository.ReviewAndPublish) ever moves it.
//     The old order — publish, then write the objects — let a storage failure
//     leave a published variant whose objects never existed, and the replay
//     that should have repaired them was refused by the verdict guard (every
//     replay regenerates the report's createdAt, which the old byte-level
//     comparison read as "a different verdict"). The same identity then stayed
//     unusable forever.
//
//   - nothing publishes without a LOOK. A compile produces the evidence
//     (a standalone preview photographed into a contact sheet and a motion
//     strip) and leaves the row draft; only SubmitVisualReview — a human or
//     Agent conclusion bound to exactly that evidence by a digest — publishes.
//     The old path published on a pure schema aggregate ("AUTOMATED_PASS"),
//     in production without any reviewer wired: variants shipped that no one,
//     human or machine, had ever seen.

// isFinalStatus reports whether a variant row already carries a verdict that
// is never overwritten (published / rejected).
func isFinalStatus(status string) bool {
	return status == VariantStatusPublished || status == VariantStatusRejected
}

// CreateVariant runs the author-time compile pipeline for one
// source × style × viewport × fps (plan Task 5 Step 3):
//
//  1. tenancy — the acting principal's workspace must equal the source's
//     (a source row is workspace-scoped; compiling it into another
//     workspace's storage would be a tenant boundary violation);
//  2. identity — the persisted identity is ALWAYS the Go side's own
//     DeriveVariant result, computed from the content BEFORE anything else. A
//     row that already carries a final verdict for this identity takes the
//     REPLAY lane: the stored verdict is reused as-is and only the storage
//     objects are verified — and repaired from a fresh compile when they are
//     missing or damaged. Intact objects mean no compile at all;
//  3. compile — through the ComponentCompiler port, cross-checked against the
//     Go identity (the compiler never defines identity) and against its own
//     hash twin;
//  4. automated review — schema, capability and lineage checks against the
//     stored source identity and the finalized artifact fields;
//  5. persistence — under the identity's lock: source first (content-
//     addressed upsert; the FIRST row wins and its stored ID is adopted), then
//     the variant row — landed AS DRAFT, never in its final state. Both
//     artifact lanes refuse BEFORE any DB write when the storage port is not
//     wired (P1-01: a variant whose artifact cannot be stored must not even
//     look created);
//  6. artifacts — the bundle/manifest (or IR snapshot/manifest) pair is
//     written under the content-derived keys and READ BACK AND VERIFIED
//     (raw + semantic hashes, manifest identity, event snapshot, tenant
//     bindings) before anything else happens;
//  7. evidence (delivery audit R-02) — the persisted variant is photographed
//     standalone through the evidence reviewer (contact sheet + motion strip
//     under video/<ws>/review/variants/<hash>/); the report carries the
//     images and the digest that binds a conclusion to them;
//  8. verdict — an automated FAIL is recorded first and rejects the row (a
//     FAIL needs no evidence and no storage outage can leave it looking
//     reviewable; its artifacts are still written for diagnostics). An
//     evidence failure rejects too. Everything else STAYS DRAFT awaiting its
//     visual review: a compile never publishes;
//  9. audit — once per state change: the row's creation (including the
//     failure paths after the insert — the draft row is real), and the
//     transitions an existing row makes (draft → published / rejected).
//
// A failure anywhere before step 8 leaves a DRAFT row (idempotent to retry:
// the same content reuses the row, re-writes the objects, re-collects the
// evidence). The response object is always the row AS STORED.
func (s *ComponentService) CreateVariant(ctx context.Context, p *webx.Principal,
	source ComponentSource, style StyleProfile, viewport Viewport, fps int) (*ComponentVariant, error) {
	return s.createVariant(ctx, p, source, style, viewport, fps)
}

func (s *ComponentService) createVariant(ctx context.Context, p *webx.Principal,
	source ComponentSource, style StyleProfile, viewport Viewport, fps int) (*ComponentVariant, error) {
	if p == nil || p.WorkspaceID == "" {
		return nil, ErrForbidden
	}
	if source.WorkspaceID != p.WorkspaceID {
		// Do not echo the foreign workspace id back; the shared sentinel
		// keeps the denial indistinguishable from any other 403.
		return nil, ErrForbidden
	}
	if s.compiler == nil {
		return nil, fmt.Errorf("%w (no compiler wired)", errComponentCompilerUnavailable())
	}
	if s.repo == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component compile: variant repository not wired")
	}
	if viewport.Width > MaxCanvasDim || viewport.Height > MaxCanvasDim ||
		viewport.Width*viewport.Height > MaxCanvasPixels {
		return nil, renderParamInvalid("viewport",
			fmt.Sprintf("viewport must stay within %dx%d and %d pixels", MaxCanvasDim, MaxCanvasDim, MaxCanvasPixels))
	}

	// 2. Identity: recomputed HERE. Whatever the caller or the compiler
	// reports, the persisted hashes come from the Go formulas — the caller's
	// sourceHash is never trusted as identity (DeriveVariant keeps a non-empty
	// hash, so a client that edits `inputs` but resends a stored source JSON
	// would otherwise land a row whose sourceHash points at ANOTHER source
	// while its sourceId points at the real one).
	derivedSource := source
	if err := derivedSource.ComputeSourceHash(); err != nil {
		return nil, fmt.Errorf("create variant: source hash: %w", err)
	}
	derived, err := DeriveVariant(derivedSource, style, viewport, fps)
	if err != nil {
		return nil, fmt.Errorf("create variant: %w", err)
	}

	// Replay lane: a row that already carries a final verdict for this
	// identity keeps that verdict — only its objects are verified/repaired.
	existing, err := s.repo.VariantByHash(ctx, derived.WorkspaceID, derived.VariantHash)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("create variant: lookup existing variant: %w", err)
	}
	if err == nil && isFinalStatus(existing.Status) {
		return s.replayFinalVariant(ctx, existing, source, style, viewport, fps)
	}

	// 3. Compile. The adapter has already run the Go identity derivation and
	// cross-checked the CLI verdict; this service verifies once more (trust
	// but verify at the persistence boundary too).
	compiled, err := s.compiler.Compile(ctx, source, style, viewport, fps)
	if err != nil {
		return nil, err
	}
	if compiled.SourceHash != "" && compiled.SourceHash != derived.SourceHash {
		return nil, fmt.Errorf("create variant: compiler sourceHash %s disagrees with the Go identity %s",
			compiled.SourceHash, derived.SourceHash)
	}
	if compiled.VariantHash != "" && compiled.VariantHash != derived.VariantHash {
		return nil, fmt.Errorf("create variant: compiler variantHash %s disagrees with the Go identity %s",
			compiled.VariantHash, derived.VariantHash)
	}
	if compiled.ArtifactKind != derived.ArtifactKind {
		return nil, fmt.Errorf("create variant: compiler artifactKind %q disagrees with the derived lane %q",
			compiled.ArtifactKind, derived.ArtifactKind)
	}

	// A variant whose storage port is missing can never become a usable
	// artifact — refuse BEFORE any DB write instead of creating a
	// plausible-looking row that Replace/Catalog/SceneSpec all reject
	// downstream ("created but unusable" was the audit's finding, P1-01;
	// P1-02 extends the gate to go-ir: its pair lands in storagex too).
	if s.store == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED",
			"component compile: storage port not wired; artifacts cannot be persisted")
	}

	// Artifact fields from the verified compile. node-bundle: the keys derive
	// from the verified bundle hash. go-ir: DeriveVariant derived the keys;
	// its hash twin is REQUIRED — bundleHash = the snapshot's semantic
	// canonical-JSON hash, bundleBytesSha256 = its raw-byte sha256 (the same
	// pair verifyVariantArtifact re-checks on import); a compile that arrives
	// without it is refused, never persisted hash-less. Both twins are
	// re-verified HERE as well: the adapter checks them, but the persistence
	// boundary never trusts a hash it did not recompute.
	switch derived.ArtifactKind {
	case ArtifactKindNodeBundle:
		if !isHexSHA256(compiled.BundleHash) || !isHexSHA256(compiled.BundleSHA256) {
			return nil, fmt.Errorf("create variant: node-bundle compile carried no artifact hash twin (bundleHash/bundleBytesSha256)")
		}
		if raw := nodeSHA256Hex(compiled.BundleBytes); raw != compiled.BundleSHA256 {
			return nil, fmt.Errorf("create variant: bundle raw sha256 %s disagrees with the compile's %s", raw, compiled.BundleSHA256)
		}
		semantic, herr := SemanticBundleHash(compiled.BundleBytes)
		if herr != nil {
			return nil, fmt.Errorf("create variant: bundle is not a valid artifact document: %w", herr)
		}
		if semantic != compiled.BundleHash {
			return nil, fmt.Errorf("create variant: bundle semantic hash %s disagrees with the compile's %s", semantic, compiled.BundleHash)
		}
		if len(compiled.ManifestBytes) == 0 {
			return nil, fmt.Errorf("create variant: node-bundle compile carried no manifest document")
		}
		manifestKey, bundleKey := NodeBundleKeys(derived.WorkspaceID, compiled.BundleHash)
		derived.BundleHash = compiled.BundleHash
		derived.BundleBytesSHA256 = compiled.BundleSHA256
		derived.ManifestKey = manifestKey
		derived.BundleKey = bundleKey
	default: // ArtifactKindGoIR — the only other lane DeriveVariant emits.
		if len(compiled.IRSnapshot) == 0 {
			return nil, fmt.Errorf("create variant: the go-ir compile carried no IR snapshot")
		}
		if !isHexSHA256(compiled.BundleHash) || !isHexSHA256(compiled.BundleSHA256) {
			return nil, fmt.Errorf("create variant: go-ir compile carried no snapshot hash twin (bundleHash/bundleBytesSha256)")
		}
		semantic, herr := SemanticBundleHash(compiled.IRSnapshot)
		if herr != nil {
			return nil, fmt.Errorf("create variant: IR snapshot is not valid JSON: %w", herr)
		}
		if semantic != compiled.BundleHash {
			return nil, fmt.Errorf("create variant: IR snapshot semantic hash %s disagrees with the compile's %s", semantic, compiled.BundleHash)
		}
		if raw := nodeSHA256Hex(compiled.IRSnapshot); raw != compiled.BundleSHA256 {
			return nil, fmt.Errorf("create variant: IR snapshot raw sha256 %s disagrees with the compile's %s", raw, compiled.BundleSHA256)
		}
		derived.IRSnapshot = compiled.IRSnapshot
		derived.BundleHash = compiled.BundleHash
		derived.BundleBytesSHA256 = compiled.BundleSHA256
	}
	derived.Events = compiled.Events
	if derived.Events == nil {
		derived.Events = map[string]NodeEventWindow{}
	}
	derived.Degraded = compiled.Degraded
	// P1-03: the compile lane's tenant bindings ride the variant row — the
	// truth Replace/SceneSpec lowering copy into NodeRefs. They are validated
	// against this workspace's boundary below (the row-shape Validate that
	// runs once the source identity is resolved), so a malformed binding
	// never persists, not even into a draft row.
	derived.Assets = compiled.Assets
	derived.Fonts = compiled.Fonts

	// 4. Automated review against the STORED source identity (the row's hash
	// — an omitted caller sourceHash must not read as broken lineage).
	stored := derivedSource
	automated := &ReviewReport{
		SourceHash:  stored.SourceHash,
		VariantHash: derived.VariantHash,
		Status:      AggregateStatus(AggregateChecks(stored, derived, nil, nil)),
		Checks:      AggregateChecks(stored, derived, nil, nil),
		Images:      map[string]string{},
		CreatedAt:   time.Now(),
	}
	// A compile without an evidence reviewer can produce no evidence, so it
	// can never pass the visual gate. Said out loud on the report (the row
	// would otherwise sit draft with no explanation).
	if s.reviewer == nil {
		automated.Checks = append(automated.Checks, ReviewCheck{
			Code: "VISUAL_EVIDENCE_UNAVAILABLE", Status: ReviewWarn,
			Message: "visual evidence reviewer is not wired: this variant cannot be published until one is (recompile where the capture bridge is available)",
			Ref:     "evidence",
		})
		automated.Status = AggregateStatus(automated.Checks)
	}
	derived.Review = mustMarshalReview(automated)

	// 5. persist — serialized per identity. The compile and the reviews run
	// outside the lock where they are slow; everything that changes the row,
	// its objects and the audit trail runs under the identity's lock, so
	// concurrent compiles of ONE content cannot interleave: whoever holds the
	// lock re-reads the row first and acts on what is actually stored.
	release := s.locks.acquire(derived.WorkspaceID + "/" + derived.VariantHash)
	defer release()

	current, err := s.repo.VariantByHash(ctx, derived.WorkspaceID, derived.VariantHash)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("create variant: lookup existing variant: %w", err)
	}
	if err == nil && isFinalStatus(current.Status) {
		// A concurrent compile of this identity finished while this call was
		// compiling: keep the stored verdict and only make sure the objects
		// are whole (the compile in hand is reused — no second compiler run).
		return s.finishReplay(ctx, current, compiled)
	}

	// Source row first (content-addressed, idempotent; adopt the stored ID),
	// then the variant row — AS DRAFT.
	if err := s.repo.PutSource(ctx, &stored); err != nil {
		return nil, fmt.Errorf("create variant: put source: %w", err)
	}
	derived.SourceID = stored.ID
	// P1-03: the row-shape gate (now including the tenant binding lists —
	// shape + tenant prefix + unique ids) runs BEFORE the first variant-row
	// write, so a compile lane that produced a malformed binding fails the
	// compile instead of persisting a poisoned row.
	if err := derived.Validate(); err != nil {
		return nil, fmt.Errorf("create variant: compiled variant invalid: %w", err)
	}

	// The row never lands in a final state (delivery audit R-01): it is
	// inserted as draft carrying the automated report, and only a guarded
	// transition below moves it. A replay keeps the first row (PutVariant
	// never touches status/review on replay).
	derived.Status = VariantStatusDraft
	derived.ReviewOverrideReason = "" // the visual review writes the reason
	// The row's id is minted HERE. The store's insert is `ON CONFLICT DO
	// NOTHING`, so the row keeps whichever id the FIRST insert brought:
	// "this call created the row" is a fact the database states back (the
	// stored id is ours or it is not), never a read another instance can
	// invalidate — two instances compiling one content both used to read
	// "not found" and both audited a creation (delivery audit r3, T3-02).
	proposedID := ids.NewV7().String()
	derived.ID = proposedID
	if err := s.repo.PutVariant(ctx, &derived); err != nil {
		return nil, fmt.Errorf("create variant: put variant: %w", err)
	}
	row, err := s.repo.VariantByHash(ctx, derived.WorkspaceID, derived.VariantHash)
	if err != nil {
		return nil, fmt.Errorf("create variant: reload variant: %w", err)
	}
	createdNew := row.ID == proposedID

	// 8 (FAIL first): an automated FAIL needs no artifacts, so its rejection
	// is recorded before any storage work — a storage outage can never leave
	// a FAIL looking reviewable. The artifacts are still written for
	// diagnostics.
	if automated.Status == ReviewFail {
		final, terr := s.repo.ReviewAndPublish(ctx, derived.WorkspaceID, derived.VariantHash,
			VariantStatusRejected, derived.Review, "")
		if terr != nil {
			s.recordLifecycle(ctx, p, row, row, automated, createdNew)
			return nil, fmt.Errorf("create variant: reject: %w", terr)
		}
		s.recordLifecycle(ctx, p, row, final, automated, createdNew)
		if aerr := s.persistArtifacts(ctx, final, compiled); aerr != nil {
			return final, fmt.Errorf("%w (artifacts not persisted: %v)", ErrVariantReviewFailed, aerr)
		}
		return final, ErrVariantReviewFailed
	}

	if !createdNew && rowCarriesEvidence(row) {
		// The row already carries this identity's evidence (a concurrent
		// compile, or an earlier run): it is reviewable as it stands — the
		// images a reviewer may be looking at right now are NOT replaced
		// under them. Re-verify the objects (the same bytes) and return the
		// row; damaged objects still take the repair lane. This sits AFTER
		// the FAIL check on purpose: a compile that fails is never softened
		// by evidence collected earlier.
		if verr := s.verifyArtifacts(ctx, row); verr == nil {
			return row, nil
		}
		return s.finishReplay(ctx, row, compiled)
	}

	// 6. The artifacts must exist and VERIFY — the evidence is photographed
	// from them, so nothing is reviewed before this point. A storage failure
	// here surfaces as an error with the row still draft; the next replay of
	// the same content re-writes the objects and continues.
	if err := s.persistArtifacts(ctx, row, compiled); err != nil {
		s.recordLifecycle(ctx, p, row, row, automated, createdNew)
		return nil, fmt.Errorf("create variant: %w", err)
	}

	// 7. Evidence: photograph the persisted variant. A reviewer failure fails
	// the compile (fail-closed, never a silent thinning) with the row left
	// draft and its artifacts whole.
	if s.reviewer != nil {
		evidence, rerr := s.reviewer.ReviewComponent(ctx, derived.WorkspaceID, row)
		if rerr != nil {
			s.recordLifecycle(ctx, p, row, row, automated, createdNew)
			return nil, fmt.Errorf("create variant: visual evidence review: %w", rerr)
		}
		if evidence == nil {
			s.recordLifecycle(ctx, p, row, row, automated, createdNew)
			return nil, fmt.Errorf("create variant: visual evidence review returned no report")
		}
		evidence.SourceHash, evidence.VariantHash = stored.SourceHash, derived.VariantHash
		if evidence.Images == nil {
			evidence.Images = map[string]string{}
		}
		automated = evidence
		derived.Review = mustMarshalReview(automated)
	}

	// An evidence failure (undecodable sheet, failed capture) is a FAIL on
	// the report: the row is rejected like any automated FAIL.
	if automated.Status == ReviewFail {
		final, terr := s.repo.ReviewAndPublish(ctx, derived.WorkspaceID, derived.VariantHash,
			VariantStatusRejected, derived.Review, "")
		if terr != nil {
			s.recordLifecycle(ctx, p, row, row, automated, createdNew)
			return nil, fmt.Errorf("create variant: reject: %w", terr)
		}
		s.recordLifecycle(ctx, p, row, final, automated, createdNew)
		return final, ErrVariantReviewFailed
	}

	// Everything else STAYS DRAFT (delivery audit R-02): the report on the
	// row now carries the evidence; publishing is SubmitVisualReview's job.
	final, err := s.repo.ReviewAndPublish(ctx, derived.WorkspaceID, derived.VariantHash,
		VariantStatusDraft, derived.Review, "")
	if err != nil {
		s.recordLifecycle(ctx, p, row, row, automated, createdNew)
		return nil, fmt.Errorf("create variant: record evidence: %w", err)
	}
	s.recordLifecycle(ctx, p, row, final, automated, createdNew)
	return final, nil
}

// rowCarriesEvidence reports whether a stored row's report already names its
// evidence images (a concurrent compile collected them).
func rowCarriesEvidence(v *ComponentVariant) bool {
	if v == nil || len(v.Review) == 0 {
		return false
	}
	var r ReviewReport
	if err := json.Unmarshal(v.Review, &r); err != nil {
		return false
	}
	return len(r.Images) > 0
}

// replayFinalVariant is the replay lane of createVariant for a row that
// already carries a final verdict (published / rejected). The stored verdict
// is immutable and is reused as-is; only the storage objects are looked at:
//
//   - intact → the stored row is returned WITHOUT compiling (the identity is
//     Go-derived, so the row addressed by it IS this content's row);
//   - missing or damaged → the content is recompiled FOR ITS BYTES and the
//     objects are re-written under the same content-addressed keys (delivery
//     audit R-01: "a retry only repairs the objects and reuses the stored
//     review"). The recompiled bytes must agree with the row's recorded
//     identity or nothing is overwritten.
//
// A rejected row always answers ErrVariantReviewFailed — repair problems on
// a diagnostics-only artifact are not the caller's concern.
func (s *ComponentService) replayFinalVariant(ctx context.Context, existing *ComponentVariant,
	source ComponentSource, style StyleProfile, viewport Viewport, fps int) (*ComponentVariant, error) {
	if verr := s.verifyArtifacts(ctx, existing); verr == nil {
		return existing, reviewOutcome(existing)
	}
	compiled, err := s.compiler.Compile(ctx, source, style, viewport, fps)
	if err != nil {
		return finishOrRepairError(existing, fmt.Errorf("create variant: repair artifacts of variant %s: %w", existing.VariantHash, err))
	}
	if compiled.VariantHash != "" && compiled.VariantHash != existing.VariantHash {
		return finishOrRepairError(existing, fmt.Errorf(
			"create variant: recompile of variant %s reported identity %s — the compiler is not deterministic; stored objects left untouched",
			existing.VariantHash, compiled.VariantHash))
	}
	if compiled.ArtifactKind != existing.ArtifactKind {
		return finishOrRepairError(existing, fmt.Errorf(
			"create variant: recompile of variant %s reported artifact kind %q, the row carries %q",
			existing.VariantHash, compiled.ArtifactKind, existing.ArtifactKind))
	}
	// The repair writes this identity's objects: take the same lock the
	// persistence section holds so the two never interleave.
	release := s.locks.acquire(existing.WorkspaceID + "/" + existing.VariantHash)
	defer release()
	return s.finishReplay(ctx, existing, compiled)
}

// finishReplay repairs one final row's objects from an already-verified
// compile and returns the stored row with its review outcome. The caller
// holds the identity's lock.
func (s *ComponentService) finishReplay(ctx context.Context, row *ComponentVariant,
	compiled *CompiledVariant) (*ComponentVariant, error) {
	if err := s.persistArtifacts(ctx, row, compiled); err != nil {
		return finishOrRepairError(row, fmt.Errorf("create variant: repair artifacts of variant %s: %w", row.VariantHash, err))
	}
	return row, reviewOutcome(row)
}

// reviewOutcome is the sentinel a rejected row answers with.
func reviewOutcome(v *ComponentVariant) error {
	if v.Status == VariantStatusRejected {
		return ErrVariantReviewFailed
	}
	return nil
}

// finishOrRepairError pairs a final row with the error its repair produced —
// a rejected row still answers the review sentinel, a published row surfaces
// the repair failure (the caller must know the variant is unusable).
func finishOrRepairError(v *ComponentVariant, err error) (*ComponentVariant, error) {
	if v.Status == VariantStatusRejected {
		return v, fmt.Errorf("%w (artifact repair failed: %v)", ErrVariantReviewFailed, err)
	}
	return nil, err
}

// recordLifecycle writes the audit trail of one createVariant call: the
// created record when this call inserted the row — on the success path AND
// on a failure path after the insert (the draft row is real and visible in
// the catalog, so its creation is on record) — and the published / rejected
// record when a replay moved an EXISTING draft row to a final status (the
// override lane, or a re-review that turned a held WARN into a FAIL). A pure
// no-op replay changes nothing and records nothing. The caller holds the
// identity's lock, so "before was draft, after is final" means THIS call
// performed the transition.
func (s *ComponentService) recordLifecycle(ctx context.Context, p *webx.Principal,
	before, final *ComponentVariant, report *ReviewReport, createdNew bool) {
	if s.audit == nil {
		return
	}
	meta := map[string]any{
		"sourceHash":   final.SourceHash,
		"variantHash":  final.VariantHash,
		"artifactKind": final.ArtifactKind,
		"bundleHash":   final.BundleHash,
		"status":       final.Status,
		"degraded":     strings.Join(final.Degraded, ","),
		"reviewStatus": string(report.Status),
	}
	action := ""
	switch {
	case createdNew:
		action = AuditComponentVariantCreated
	case before.Status == VariantStatusDraft && final.Status == VariantStatusPublished:
		action = AuditComponentVariantPublished
		meta["overrideReason"] = final.ReviewOverrideReason
	case before.Status == VariantStatusDraft && final.Status == VariantStatusRejected:
		action = AuditComponentVariantRejected
	default:
		return
	}
	s.audit.Record(ctx, &p.WorkspaceID, p.UserID, action,
		"video_component_variant", final.VariantHash, meta)
}

// identityLocks is a ref-counted set of per-key mutexes: an entry lives
// exactly as long as holders reference it, so the map never grows with the
// number of identities a process has compiled.
type identityLocks struct {
	mu      sync.Mutex
	entries map[string]*identityLock
}

type identityLock struct {
	mu   sync.Mutex
	refs int
}

// acquire takes the lock for key and returns its release function (safe to
// call more than once). Waiting is not context-aware on purpose: a holder
// only runs database writes and object I/O (never the compiler), so the wait
// is bounded by those; a cancelled context then fails fast on its first
// store call.
func (l *identityLocks) acquire(key string) (release func()) {
	l.mu.Lock()
	if l.entries == nil {
		l.entries = map[string]*identityLock{}
	}
	e := l.entries[key]
	if e == nil {
		e = &identityLock{}
		l.entries[key] = e
	}
	e.refs++
	l.mu.Unlock()

	e.mu.Lock()
	var once sync.Once
	return func() {
		once.Do(func() {
			e.mu.Unlock()
			l.mu.Lock()
			e.refs--
			if e.refs == 0 {
				delete(l.entries, key)
			}
			l.mu.Unlock()
		})
	}
}

// persistArtifacts writes one variant's artifact pair into storage and
// verifies it by reading it back (delivery audit R-01: "published" must mean
// every required artifact and binding is readable and verifiable). The
// compiled bytes must agree with the row's recorded identity — on the repair
// lane they come from a fresh compile of the same content, so a disagreement
// means the compiler is not deterministic and the stored objects are NOT
// touched. Idempotent: the keys are content-addressed, so a replay writes the
// same bytes.
func (s *ComponentService) persistArtifacts(ctx context.Context, v *ComponentVariant,
	compiled *CompiledVariant) error {
	if s.store == nil {
		return webx.NewError(503, "E_NOT_CONFIGURED",
			"component compile: storage port not wired; artifacts cannot be persisted")
	}
	var bundleBytes, manifestBytes []byte
	switch v.ArtifactKind {
	case ArtifactKindNodeBundle:
		if raw := nodeSHA256Hex(compiled.BundleBytes); raw != v.BundleBytesSHA256 {
			return fmt.Errorf("compiled bundle sha256 %s disagrees with variant %s (%s); stored objects left untouched",
				raw, v.VariantHash, v.BundleBytesSHA256)
		}
		semantic, err := SemanticBundleHash(compiled.BundleBytes)
		if err != nil || semantic != v.BundleHash {
			return fmt.Errorf("compiled bundle semantic hash %s disagrees with variant %s (%s); stored objects left untouched",
				semantic, v.VariantHash, v.BundleHash)
		}
		if len(compiled.ManifestBytes) == 0 {
			return fmt.Errorf("compiled variant %s carries no manifest document", v.VariantHash)
		}
		bundleBytes, manifestBytes = compiled.BundleBytes, compiled.ManifestBytes
	case ArtifactKindGoIR:
		if raw := nodeSHA256Hex(compiled.IRSnapshot); raw != v.BundleBytesSHA256 {
			return fmt.Errorf("compiled IR snapshot sha256 %s disagrees with variant %s (%s); stored objects left untouched",
				raw, v.VariantHash, v.BundleBytesSHA256)
		}
		bundleBytes = compiled.IRSnapshot
		manifestBytes = compiled.ManifestBytes
		if len(manifestBytes) == 0 {
			// A compiler lane that skipped the sidecar still gets a coherent
			// manifest from the verified row (never a missing document at the
			// manifest key — export and lowering open it).
			manifestBytes = mustMarshalVariantManifest(*v)
		}
	default:
		return fmt.Errorf("variant %s has unknown artifact kind %q", v.VariantHash, v.ArtifactKind)
	}
	if _, err := s.store.Put(ctx, v.BundleKey, "application/json", bytes.NewReader(bundleBytes)); err != nil {
		return fmt.Errorf("store %s artifact: %w", v.ArtifactKind, err)
	}
	if _, err := s.store.Put(ctx, v.ManifestKey, "application/json", bytes.NewReader(manifestBytes)); err != nil {
		return fmt.Errorf("store manifest: %w", err)
	}
	return s.verifyArtifacts(ctx, v)
}

// verifyArtifacts reads one variant's artifact pair back out of storage and
// checks it against the row's recorded identity — the gate a row must pass
// before it may leave draft, and the probe the replay lane uses to decide
// whether the objects need repair:
//
//   - the keys are the content-addressed shapes of the row's own lane;
//   - the bundle / IR snapshot bytes hash to the recorded raw AND semantic
//     hashes (a substituted object fails closed);
//   - the manifest is the strict artifact document (node-bundle: the v9
//     manifest with the row's hashes, consumer profile, viewport, frame rate
//     and PUBLIC event windows — the same gates Replace applies; go-ir: the
//     variant manifest sidecar naming the row's identity twin);
//   - every tenant asset/font binding names an object that exists and hashes
//     to its recorded sha256.
//
// A zero-binding variant passes the binding leg (nothing to verify).
func (s *ComponentService) verifyArtifacts(ctx context.Context, v *ComponentVariant) error {
	if s.store == nil {
		return webx.NewError(503, "E_NOT_CONFIGURED", "component artifacts: storage port not wired")
	}
	if !isHexSHA256(v.BundleHash) || !isHexSHA256(v.BundleBytesSHA256) {
		return fmt.Errorf("variant %s carries no artifact hash twin (bundleHash/bundleBytesSha256)", v.VariantHash)
	}
	switch v.ArtifactKind {
	case ArtifactKindNodeBundle:
		manifestKey, bundleKey := NodeBundleKeys(v.WorkspaceID, v.BundleHash)
		if v.ManifestKey != manifestKey || v.BundleKey != bundleKey {
			return fmt.Errorf("variant %s keys %s/%s disagree with the derived node-bundle keys %s/%s",
				v.VariantHash, v.ManifestKey, v.BundleKey, manifestKey, bundleKey)
		}
		manifest, err := loadManifestKey(ctx, s.store, v.ManifestKey)
		if err != nil {
			return fmt.Errorf("variant %s manifest unreadable: %w", v.VariantHash, err)
		}
		if manifest.BundleHash != v.BundleHash || manifest.BundleBytesSHA256 != v.BundleBytesSHA256 {
			return fmt.Errorf("variant %s manifest hashes disagree with the row", v.VariantHash)
		}
		if manifest.ConsumerProfile != NodeConsumerProfileV9 {
			return fmt.Errorf("variant %s manifest consumer profile %q disagrees with the row's %q",
				v.VariantHash, manifest.ConsumerProfile, NodeConsumerProfileV9)
		}
		if !nodeEventsMatchManifest(v.Events, manifest.Events) {
			return fmt.Errorf("variant %s event snapshot disagrees with its manifest", v.VariantHash)
		}
		if manifest.Viewport.Width <= 0 || manifest.Viewport.Height <= 0 ||
			manifest.FrameRate.Numerator <= 0 || manifest.FrameRate.Denominator != 1 {
			return fmt.Errorf("variant %s manifest has an invalid viewport/frameRate", v.VariantHash)
		}
		bundleBytes, err := readStoreObject(ctx, s.store, v.BundleKey, maxNodeBundleBytes)
		if err != nil {
			return fmt.Errorf("variant %s bundle unreadable: %w", v.VariantHash, err)
		}
		if raw := nodeSHA256Hex(bundleBytes); raw != v.BundleBytesSHA256 {
			return fmt.Errorf("variant %s bundle raw sha256 %s disagrees with the row's %s", v.VariantHash, raw, v.BundleBytesSHA256)
		}
		semantic, err := SemanticBundleHash(bundleBytes)
		if err != nil {
			return fmt.Errorf("variant %s bundle is not a valid artifact document: %w", v.VariantHash, err)
		}
		if semantic != v.BundleHash {
			return fmt.Errorf("variant %s bundle semantic hash %s disagrees with the row's %s", v.VariantHash, semantic, v.BundleHash)
		}
	case ArtifactKindGoIR:
		irKey, manifestKey := GoIRVariantKeys(v.WorkspaceID, v.VariantHash)
		if v.BundleKey != irKey || v.ManifestKey != manifestKey {
			return fmt.Errorf("variant %s keys %s/%s disagree with the derived go-ir keys %s/%s",
				v.VariantHash, v.BundleKey, v.ManifestKey, irKey, manifestKey)
		}
		snapshot, err := readStoreObject(ctx, s.store, v.BundleKey, goIRSnapshotCap)
		if err != nil {
			return fmt.Errorf("variant %s IR snapshot unreadable: %w", v.VariantHash, err)
		}
		if raw := nodeSHA256Hex(snapshot); raw != v.BundleBytesSHA256 {
			return fmt.Errorf("variant %s IR snapshot raw sha256 %s disagrees with the row's %s", v.VariantHash, raw, v.BundleBytesSHA256)
		}
		semantic, err := SemanticBundleHash(snapshot)
		if err != nil {
			return fmt.Errorf("variant %s IR snapshot is not valid JSON: %w", v.VariantHash, err)
		}
		if semantic != v.BundleHash {
			return fmt.Errorf("variant %s IR snapshot semantic hash %s disagrees with the row's %s", v.VariantHash, semantic, v.BundleHash)
		}
		manifestBytes, err := readStoreObject(ctx, s.store, v.ManifestKey, maxImportManifestBytes)
		if err != nil {
			return fmt.Errorf("variant %s variant manifest unreadable: %w", v.VariantHash, err)
		}
		var manifest ComponentVariantManifest
		if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
			return fmt.Errorf("variant %s variant manifest is not a ComponentVariantManifest: %w", v.VariantHash, err)
		}
		if manifest.ArtifactKind != ArtifactKindGoIR || manifest.VariantHash != v.VariantHash ||
			manifest.BundleHash != v.BundleHash || manifest.BundleBytesSHA256 != v.BundleBytesSHA256 {
			return fmt.Errorf("variant %s variant manifest disagrees with the row's identity", v.VariantHash)
		}
		// The snapshot renders under the row's viewport/frame rate; a sidecar
		// that names another one describes a different artifact.
		if manifest.Viewport != v.Viewport || manifest.FPS != v.FPS {
			return fmt.Errorf("variant %s variant manifest viewport/frame rate disagrees with the row's", v.VariantHash)
		}
	default:
		return fmt.Errorf("variant %s has unknown artifact kind %q", v.VariantHash, v.ArtifactKind)
	}
	// Tenant bindings: every key must exist in this workspace's storage and
	// hash to the recorded sha256 (the same gate Replace applies).
	if err := verifyVariantBindings(ctx, s.store, v); err != nil {
		return fmt.Errorf("variant %s bindings fail verification: %w", v.VariantHash, err)
	}
	return nil
}
