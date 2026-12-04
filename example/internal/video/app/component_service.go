package videoapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// Audit actions for the component authoring surface (remediation plan Tasks
// 5 and 6: authoring is an auditable data write, not a render — it consumes
// no render quota).
const (
	// AuditComponentVariantCreated fires once per compiled variant.
	AuditComponentVariantCreated = "video.component.variant.created"
	// AuditComponentReplaced fires when Replace points an embedded node
	// element at a new published variant.
	AuditComponentReplaced = "video.component.replaced"
	// AuditComponentRestored is RestoreVariant's action — the rollback of one
	// replace, recorded under its own name so lineage queries can tell a
	// deliberate rollback from a fresh replacement.
	AuditComponentRestored = "video.component.restored"
)

// ErrVariantNotFound maps the repository's ErrNotFound sentinel onto the
// 404-class surface Replace/RestoreVariant answer with. A foreign tenant's
// variant is indistinguishable from a nonexistent one — that is the point
// (existence erasure, same posture as the file routes).
var ErrVariantNotFound = webx.NewError(404, "E_VIDEO_VARIANT_NOT_FOUND", "component variant not found")

// ErrVariantNotEmbeddable is the status gate: only published variants may be
// embedded into a NodeRef. draft/rejected variants exist for diagnostics
// (compile verification, review lineage) — swapping a live element onto one
// would publish unreviewed pixels, so it is refused with a distinct code.
var ErrVariantNotEmbeddable = webx.NewError(400, "E_VIDEO_VARIANT_NOT_EMBEDDABLE",
	"variant is not published: draft/rejected variants are diagnostics-only and cannot be embedded")

// ErrVariantNotNodeBundle is the lane gate: only node-bundle artifacts are
// embedded into a NodeRef (the fixed browser consumer's contract). A go-ir
// snapshot enters SceneSpec/native lowering (Task 10 — until then the
// CreateVariant go-ir lane refuses upstream); it must never be written into
// an embedded node descriptor.
var ErrVariantNotNodeBundle = webx.NewError(400, "E_VIDEO_VARIANT_NOT_NODE_BUNDLE",
	"only node-bundle artifacts can be embedded into a node element; go-ir snapshots go through SceneSpec/native lowering (remediation Task 10)")

// ComponentCompiler is the author-time compile port (remediation plan Task 5
// Interfaces block). The adapter lives in
// internal/video/adapters/tovideo (the tovideo CLI); tests inject fakes.
// Compilation happens ONLY here — at component/variant creation — never
// inside a render frame (plan Global Constraint).
type ComponentCompiler interface {
	Compile(ctx context.Context, source ComponentSource, style StyleProfile,
		viewport Viewport, fps int) (*CompiledVariant, error)
}

// CompiledVariant is what a compile lane returns: the Go-derived identity
// (source/variant hash, computed by DeriveVariant BEFORE the CLI ran) plus
// the verified artifact bytes and event windows. For the node-bundle lane it
// carries the NodePackage pair; the go-ir lane (Task 10) will carry an
// IRSnapshot instead.
type CompiledVariant struct {
	SourceHash    string
	VariantHash   string
	ArtifactKind  string // node-bundle|go-ir
	BundleHash    string
	BundleSHA256  string
	BundleBytes   []byte
	ManifestBytes []byte
	IRSnapshot    json.RawMessage
	Events        map[string]NodeEventWindow
	Degraded      []string
	// P1-03: the tenant bindings the compile lane produced. Assets maps the
	// artifact's assetIds to workspace storage keys + raw-byte SHA-256; Fonts
	// maps the artifact's font families to registered font objects. Both ride
	// the variant row (1014) so Replace/lowering can rebind from the row
	// instead of the incumbent's hand-carried lists. Nil/empty = the artifact
	// names no external surface (or the lane cannot know one).
	Assets []NodeAssetBinding
	Fonts  []NodeFontBinding
	// Review is the CLI verdict verbatim (Task 15 attaches it as the
	// variant's review lineage).
	Review []byte
}

// ComponentService is the authoring-side entry for component variants
// (remediation plan Task 5). HTTP/MCP faces call CreateVariant; tenancy,
// the compile → double-hash → persist → register → audit flow and the draft
// status all live here. Task 15 adds the review gate at this entry.
//
// Task 6 adds Replace/RestoreVariant: pointing an embedded node element at a
// published variant inside one project Mutate. The mutation runs through the
// ProjectMutator port (satisfied by *ProjectService) so the same FOR UPDATE
// row lock, optimistic version check, full IR Validate and in-tx audit that
// guard every other IR write guard this one too.
type ComponentService struct {
	repo     SourceRepository
	compiler ComponentCompiler
	store    storagex.Store
	audit    Auditor
	projects ProjectMutator
	// reviewer (delivery-audit P0-04): the REAL evidence reviewer — when
	// wired, its report REPLACES the pure-function aggregate in the verdict
	// (real pixels rank above schema checks; a reviewer failure fails the
	// compile). Nil = pure-function gate only (tests / not-yet-wired faces).
	reviewer ComponentReviewer
}

// ComponentReviewer is the evidence-review port the compile lane consults
// (satisfied by *adapters/review.GoReviewer). Kept narrow: the compile lane
// only needs the component verdict.
type ComponentReviewer interface {
	ReviewComponent(ctx context.Context, source ComponentSource, variant ComponentVariant) (*ReviewReport, error)
}

// WithReviewer wires the evidence reviewer (composition root). Nil is
// rejected — wiring an absent reviewer is a bug, not an option.
func (s *ComponentService) WithReviewer(r ComponentReviewer) *ComponentService {
	if r != nil {
		s.reviewer = r
	}
	return s
}

// ProjectMutator is the transactional IR-write port Replace/RestoreVariant
// need from the project domain. *ProjectService satisfies it (Mutate +
// CanAccess); the narrow interface keeps ComponentService free of a concrete
// dependency on the whole ProjectService surface. CanAccess runs BEFORE the
// variant read so the write path's documented first gate is membership
// (403) — a non-member never learns whether a variant id exists.
type ProjectMutator interface {
	Mutate(ctx context.Context, p *webx.Principal, projectID string, expectedVersion *int,
		fn func(ir *IR) error) (int, []AnchorResolution, error)
	CanAccess(ctx context.Context, p *webx.Principal, wsID string) (bool, error)
}

// NewComponentService wires the service. compiler nil = every CreateVariant
// degrades (no dynamic compilation); store nil = node-bundle variants refuse
// at the storage step; audit nil skips the audit record (tests only —
// production wiring always passes one). projects nil = Replace/RestoreVariant
// refuse with E_NOT_CONFIGURED (the faces only wire them where the project
// domain is present).
func NewComponentService(repo SourceRepository, compiler ComponentCompiler,
	store storagex.Store, audit Auditor) *ComponentService {
	return &ComponentService{repo: repo, compiler: compiler, store: store, audit: audit}
}

// WithProjectMutator installs the transactional IR-write dependency (Task 6).
// Returns the receiver for call chaining.
func (s *ComponentService) WithProjectMutator(m ProjectMutator) *ComponentService {
	s.projects = m
	return s
}

// ErrVariantReviewFailed is the gate outcome when the automated review ends
// FAIL: the variant persists as rejected (diagnostics-only) with the report
// recorded on the row — the caller sees the refusal and the why in one place.
var ErrVariantReviewFailed = webx.NewError(422, "E_VIDEO_VARIANT_REVIEW_FAILED",
	"component variant review failed; the variant is persisted as rejected (see its review report)")

// CreateVariant runs the author-time compile pipeline for one
// source × style × viewport × fps (plan Task 5 Step 3):
//
//  1. tenancy — the acting principal's workspace must equal the source's
//     (a source row is workspace-scoped; compiling it into another
//     workspace's storage would be a tenant boundary violation);
//  2. compile — through the ComponentCompiler port (degradations surface as
//     E_COMPONENT_COMPILER_UNAVAILABLE; the go-ir lane refuses until Task 10);
//  3. double-hash verification — the persisted identity is ALWAYS the Go
//     side's own DeriveVariant result, cross-checked against what the
//     compiler reported (the compiler never defines identity);
//  4. review BEFORE persistence — the report (lineage + capability checks +
//     the explicit compile-verification verdict) and the resulting status are
//     fully computed before the first DB write, so the row lands ONCE in its
//     final state: PASS → published, accepted-WARN → published with the
//     override reason persisted, FAIL → rejected, WARN without override →
//     draft. The response object and the database can no longer diverge
//     (delivery audit P0-01: the old order wrote the row first and the
//     verdict after — the DB never saw the final state);
//  5. idempotent persistence — source first (content-addressed upsert; the
//     FIRST row wins and its stored ID is adopted), then the variant row
//     keyed by (workspace, variantHash); replays of the same content reuse
//     the stored rows and ReviewAndPublish's status precondition decides
//     whether the verdict still has to be applied or is already recorded
//     (the returned variant is then re-read from the DB, never reconstructed
//     from memory);
//  6. asset registration — the manifest/bundle pair lands in storagex under
//     the workspace prefix at the content-derived keys (the node-bundle lane
//     refuses BEFORE any DB write when the storage port is not wired — a
//     variant whose artifact cannot be stored must not even look created,
//     delivery audit P1-01);
//  7. audit — one video.component.variant.created record.
func (s *ComponentService) CreateVariant(ctx context.Context, p *webx.Principal,
	source ComponentSource, style StyleProfile, viewport Viewport, fps int) (*ComponentVariant, error) {
	return s.createVariant(ctx, p, source, style, viewport, fps, "")
}

// CreateVariantWithOverride is CreateVariant plus the review override lane:
// a non-empty overrideReason accepts a WARN verdict and publishes with the
// reason persisted on the row (accepted-risk acknowledgement). FAIL ignores
// the reason (prose cannot fix a FAIL). The HTTP/MCP faces may expose it
// behind their own authorization; passing it from a plain compile is an
// explicit operator decision, never a default.
func (s *ComponentService) CreateVariantWithOverride(ctx context.Context, p *webx.Principal,
	source ComponentSource, style StyleProfile, viewport Viewport, fps int, overrideReason string) (*ComponentVariant, error) {
	return s.createVariant(ctx, p, source, style, viewport, fps, overrideReason)
}

func (s *ComponentService) createVariant(ctx context.Context, p *webx.Principal,
	source ComponentSource, style StyleProfile, viewport Viewport, fps int, overrideReason string) (*ComponentVariant, error) {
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
	if viewport.Width > MaxCanvasDim || viewport.Height > MaxCanvasDim ||
		viewport.Width*viewport.Height > MaxCanvasPixels {
		return nil, renderParamInvalid("viewport",
			fmt.Sprintf("viewport must stay within %dx%d and %d pixels", MaxCanvasDim, MaxCanvasDim, MaxCanvasPixels))
	}

	// Compile. The adapter has already run the Go identity derivation and
	// cross-checked the CLI verdict; this service verifies once more (trust
	// but verify at the persistence boundary too).
	compiled, err := s.compiler.Compile(ctx, source, style, viewport, fps)
	if err != nil {
		return nil, err
	}

	// Identity: recompute HERE. Whatever the compiler reported, the persisted
	// hash comes from the Go formulas.
	derived, err := DeriveVariant(source, style, viewport, fps)
	if err != nil {
		return nil, fmt.Errorf("create variant: %w", err)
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

	// P1-01: a node-bundle variant whose storage port is missing can never
	// become an embeddable artifact — refuse BEFORE any DB write instead of
	// creating a plausible-looking row that Replace/Catalog/SceneSpec all
	// reject downstream ("created but unusable" was the audit's finding).
	// P1-02 extends the gate to go-ir: its snapshot + manifest land in
	// storagex too, so a missing storage port is the same refusal.
	if s.store == nil && (derived.ArtifactKind == ArtifactKindNodeBundle || derived.ArtifactKind == ArtifactKindGoIR) {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED",
			"component compile: storage port not wired; artifacts cannot be persisted")
	}

	// Artifact fields from the verified compile (node-bundle lane: the keys
	// derive from the verified bundle hash; go-ir keys were derived by
	// DeriveVariant itself). P1-02: the go-ir lane's hash twin is REQUIRED —
	// bundleHash = the snapshot's semantic canonical-JSON hash,
	// bundleBytesSha256 = its raw-byte sha256 (the same pair
	// verifyVariantArtifact re-checks on import); a compile that arrives
	// without it is refused, never persisted hash-less.
	if derived.ArtifactKind == ArtifactKindNodeBundle {
		manifestKey, bundleKey := NodeBundleKeys(derived.WorkspaceID, compiled.BundleHash)
		derived.BundleHash = compiled.BundleHash
		derived.BundleBytesSHA256 = compiled.BundleSHA256
		derived.ManifestKey = manifestKey
		derived.BundleKey = bundleKey
	} else {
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

	// 4. review BEFORE persistence: checks run against the STORED source
	// identity (the row's hash — an omitted caller sourceHash must not read
	// as broken lineage) and the finalized artifact fields.
	stored := source
	if err := stored.ComputeSourceHash(); err != nil {
		return nil, fmt.Errorf("create variant: stored source hash: %w", err)
	}
	checks := AggregateChecks(stored, derived, nil, nil)
	report := &ReviewReport{
		SourceHash:  stored.SourceHash,
		VariantHash: derived.VariantHash,
		Status:      AggregateStatus(checks),
		Checks:      checks,
		Images:      map[string]string{},
		CreatedAt:   time.Now(),
	}
	// P0-04: the evidence reviewer's verdict REPLACES the pure aggregate
	// when wired — real evidence ranks above schema checks. A reviewer
	// failure fails the compile (fail-closed, never a silent thinning).
	if s.reviewer != nil {
		evidence, rerr := s.reviewer.ReviewComponent(ctx, stored, derived)
		if rerr != nil {
			return nil, fmt.Errorf("create variant: evidence review: %w", rerr)
		}
		report = evidence
	}
	derived.Review = mustMarshalReview(report)
	override := strings.TrimSpace(overrideReason)
	switch report.Status {
	case ReviewPass:
		derived.Status = VariantStatusPublished
	case ReviewWarn:
		if override != "" {
			// Accepted-risk publish: the reason is persisted next to the
			// report so the audit trail carries WHY a warned variant shipped.
			derived.Status = VariantStatusPublished
			derived.ReviewOverrideReason = override
		} else {
			// WARN at compile (degraded capabilities) stays draft: the row
			// records WHY (review column), Replace's published gate keeps
			// diagnostics-only variants out of projects until an override
			// lands through this lane.
			derived.Status = VariantStatusDraft
		}
	default: // ReviewFail — prose cannot fix a FAIL; persist as rejected.
		derived.Status = VariantStatusRejected
	}

	// 5. persist: source row first (content-addressed, idempotent; adopt the
	// stored ID), then the variant row with its FINAL status and report.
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

	// 5b. variant row: identity upsert keeps the first row (PutVariant never
	// touches status/review on replay); the review verdict moves through the
	// guarded ReviewAndPublish transition, which returns the row AS STORED —
	// the response is the database's state, never this call's memory.
	if err := s.repo.PutVariant(ctx, &derived); err != nil {
		return nil, fmt.Errorf("create variant: put variant: %w", err)
	}
	final, err := s.repo.ReviewAndPublish(ctx, derived.WorkspaceID, derived.VariantHash,
		derived.Status, derived.Review, derived.ReviewOverrideReason)
	if err != nil {
		return nil, fmt.Errorf("create variant: review+publish: %w", err)
	}

	// 6. asset registration (idempotent: content-addressed keys mean a replay
	// writes nothing new). A storage failure after the DB rows landed surfaces
	// as an error — the row exists but is unusable until the objects are
	// there; the next replay of the same content repairs it without forking
	// identity (PutVariant keeps the row; the guarded transition re-applies).
	// P1-02: the go-ir lane persists its pair too — the .ir.json snapshot at
	// BundleKey and the .variant.json manifest at ManifestKey (the
	// GoIRVariantKeys shapes DeriveVariant derived), so export/lowering read
	// storage truth instead of trusting the row's inline copy alone.
	if s.store != nil {
		switch final.ArtifactKind {
		case ArtifactKindNodeBundle:
			if _, err := s.store.Put(ctx, final.BundleKey, "application/json", bytes.NewReader(compiled.BundleBytes)); err != nil {
				return nil, fmt.Errorf("create variant: store bundle: %w", err)
			}
			if _, err := s.store.Put(ctx, final.ManifestKey, "application/json", bytes.NewReader(compiled.ManifestBytes)); err != nil {
				return nil, fmt.Errorf("create variant: store manifest: %w", err)
			}
		case ArtifactKindGoIR:
			if _, err := s.store.Put(ctx, final.BundleKey, "application/json", bytes.NewReader(compiled.IRSnapshot)); err != nil {
				return nil, fmt.Errorf("create variant: store IR snapshot: %w", err)
			}
			manifestBytes := compiled.ManifestBytes
			if len(manifestBytes) == 0 {
				// A compiler lane that skipped the sidecar still gets a
				// coherent manifest from the verified row (never a missing
				// document at the manifest key — export and lowering open it).
				manifestBytes = mustMarshalVariantManifest(*final)
			}
			if _, err := s.store.Put(ctx, final.ManifestKey, "application/json", bytes.NewReader(manifestBytes)); err != nil {
				return nil, fmt.Errorf("create variant: store variant manifest: %w", err)
			}
		}
	}

	// 7. audit.
	if s.audit != nil {
		s.audit.Record(ctx, &p.WorkspaceID, p.UserID, AuditComponentVariantCreated,
			"video_component_variant", final.VariantHash, map[string]any{
				"sourceHash":   final.SourceHash,
				"variantHash":  final.VariantHash,
				"artifactKind": final.ArtifactKind,
				"bundleHash":   final.BundleHash,
				"status":       final.Status,
				"degraded":     strings.Join(final.Degraded, ","),
				"reviewStatus": string(report.Status),
			})
	}
	if final.Status == VariantStatusRejected {
		return final, ErrVariantReviewFailed
	}
	return final, nil
}

// errComponentCompilerUnavailable returns a fresh structured degradation
// error (webx errors are values; sharing one instance across call sites is
// safe for errors.As, but a constructor keeps the message single-sourced).
func errComponentCompilerUnavailable() *webx.Error {
	return webx.NewError(503, "E_COMPONENT_COMPILER_UNAVAILABLE",
		"component compiler is not configured")
}

// --- Task 6: Replace / RestoreVariant --------------------------------------

// Replace points the node element `elementID` of `projectID` at the published
// variant `variantID` (plan Task 6 Step 2). Inside ONE project Mutate
// transaction (same FOR UPDATE row lock, optimistic expectedVersion check,
// full IR Validate as every other IR write):
//
//  1. the variant row is read through the workspace-scoped repository — a
//     foreign tenant's variant reads ErrNotFound and maps to the same 404 as
//     a miss (existence erasure);
//  2. the variant must be status=published (draft/rejected are
//     diagnostics-only) and artifactKind=node-bundle (go-ir snapshots enter
//     SceneSpec/native lowering, never a NodeRef);
//  3. the element must exist and be Type=node (placement targets are not
//     swappable);
//  4. the NodeRef's identity fields (manifestKey/bundleKey/bundleHash/
//     bundleBytesSha256/sourceId/variantId/events/frameCount/fps/viewport)
//     are refreshed FROM THE VARIANT ROW — placement (elementID, x/y, w/h,
//     atFrame/atBeat, Host and any other hand-tuned fields) is preserved
//     verbatim. The version bumps exactly once (Mutate's own increment);
//  5. the previous variant is only UNREFERENCED — artifacts are immutable,
//     nothing is deleted, so RestoreVariant can point back at it later.
//
// RestoreVariant is the same flow recorded under the video.component.restored
// audit action; Replace records video.component.replaced.
func (s *ComponentService) Replace(ctx context.Context, p *webx.Principal,
	projectID, elementID, variantID string, expectedVersion *int) (int, error) {
	return s.replaceVariant(ctx, p, projectID, elementID, variantID, expectedVersion, AuditComponentReplaced)
}

// RestoreVariant rolls one replace back: same gates, same single-version
// bump, old artifact untouched (rollback = pointing at the previously
// embedded variant row; its storage objects were never removed).
func (s *ComponentService) RestoreVariant(ctx context.Context, p *webx.Principal,
	projectID, elementID, variantID string, expectedVersion *int) (int, error) {
	return s.replaceVariant(ctx, p, projectID, elementID, variantID, expectedVersion, AuditComponentRestored)
}

// loadManifestKey reads and strictly validates the variant's manifest.json
// out of storage (the same loader path DescriptorFromManifest uses), giving
// Replace the artifact's own frameCount/frameRate/viewport to write into the
// NodeRef. The manifest's content-addressed key shape is re-checked here, so
// a variant row whose keys were tampered with fails closed instead of
// projecting a window the artifact cannot keep.
func loadManifestKey(ctx context.Context, store storagex.Store, manifestKey string) (*nodePackageManifestV9, error) {
	reader, _, err := store.Open(ctx, manifestKey)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, int64(maxNodeManifestBytes)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxNodeManifestBytes {
		return nil, fmt.Errorf("manifest exceeds %d bytes", maxNodeManifestBytes)
	}
	return loadManifestBytes(data)
}

// verifyVariantBindings checks a variant row's asset/font bindings against
// storage truth (delivery audit P1-03): every binding key must exist in the
// tenant's storage AND every object's bytes must hash to the recorded
// SHA-256. Fail-closed on both gates — a missing or substituted object must
// stop the swap, never swap a live element onto rot. A zero-binding variant
// passes (nothing to verify).
func verifyVariantBindings(ctx context.Context, store storagex.Store, v *ComponentVariant) error {
	check := func(kind, id, key, sha string) error {
		reader, _, err := store.Open(ctx, key)
		if err != nil {
			return fmt.Errorf("%s %q (%s): %w", kind, id, key, err)
		}
		data, rerr := io.ReadAll(io.LimitReader(reader, MaxBindingVerifyBytes+1))
		closeErr := reader.Close()
		if rerr != nil {
			return fmt.Errorf("%s %q (%s): %w", kind, id, key, rerr)
		}
		if closeErr != nil {
			return fmt.Errorf("%s %q (%s): close: %w", kind, id, key, closeErr)
		}
		if len(data) > MaxBindingVerifyBytes {
			return fmt.Errorf("%s %q (%s) exceeds the %d-byte verification cap", kind, id, key, MaxBindingVerifyBytes)
		}
		if got := nodeSHA256Hex(data); got != sha {
			return fmt.Errorf("%s %q (%s) bytes hash %s disagrees with the binding's %s", kind, id, key, got, sha)
		}
		return nil
	}
	for _, binding := range v.Assets {
		if err := check("asset", binding.AssetID, binding.Key, binding.SHA256); err != nil {
			return err
		}
	}
	for _, binding := range v.Fonts {
		if err := check("font", binding.ArtifactFamily, binding.Key, binding.SHA256); err != nil {
			return err
		}
	}
	return nil
}

// MaxBindingVerifyBytes is the per-binding read cap for the Replace
// verification pass (mirrors the 64MiB per-asset materialization cap: the
// binding objects were written under that cap, so a bigger object is not one
// of ours).
const MaxBindingVerifyBytes = 64 << 20

// replaceVariant is the shared implementation; `action` selects the audit
// record (replaced vs restored) so lineage queries can distinguish a fresh
// swap from a rollback.
func (s *ComponentService) replaceVariant(ctx context.Context, p *webx.Principal,
	projectID, elementID, variantID string, expectedVersion *int, action string) (int, error) {
	if p == nil || p.WorkspaceID == "" {
		return 0, ErrForbidden
	}
	if s.projects == nil {
		return 0, webx.NewError(503, "E_NOT_CONFIGURED", "component replace: project mutator not wired")
	}
	if s.repo == nil {
		return 0, webx.NewError(503, "E_NOT_CONFIGURED", "component replace: variant repository not wired")
	}
	// Membership first (the project write path's documented first gate): a
	// non-member gets the plain 403 before any variant lookup — the variant
	// id's existence is not theirs to probe.
	ok, err := s.projects.CanAccess(ctx, p, p.WorkspaceID)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrForbidden
	}
	if elementID == "" || variantID == "" {
		return 0, irInvalid(&ValidationError{Field: "elementId", Msg: "elementId and variantId are required"})
	}
	// Variant read BEFORE the Mutate: the repository predicates on the
	// caller's workspace, so a foreign id is indistinguishable from a miss
	// here — and both abort before the project row is locked. The row is
	// immutable (variants are never edited in place), so reading it outside
	// the transaction cannot observe a torn state; the inside-the-tx element
	// existence and version checks are what make the whole operation atomic.
	v, err := s.repo.Variant(ctx, p.WorkspaceID, variantID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return 0, ErrVariantNotFound
		}
		return 0, fmt.Errorf("replace variant: %w", err)
	}
	if v.Status != VariantStatusPublished {
		return 0, ErrVariantNotEmbeddable
	}
	if v.ArtifactKind != ArtifactKindNodeBundle {
		return 0, ErrVariantNotNodeBundle
	}
	if v.BundleHash == "" || v.BundleBytesSHA256 == "" || v.ManifestKey == "" || v.BundleKey == "" {
		return 0, irInvalid(&ValidationError{Field: "variantId",
			Msg: fmt.Sprintf("variant %s carries no compiled artifact keys (bundle/manifest missing)", v.ID)})
	}
	// FrameCount/FPS come from the artifact manifest, not caller input: the
	// NodeRef contract (validateNodeRef → resolveNodeWindow) derives the
	// half-open window from frameCount, so the value must be the artifact's
	// own. The manifest was verified at compile/persist time; here it is
	// re-read (storage truth) rather than invented from the variant row.
	if s.store == nil {
		return 0, webx.NewError(503, "E_NOT_CONFIGURED", "component replace: storage port not wired")
	}
	manifest, err := loadManifestKey(ctx, s.store, v.ManifestKey)
	if err != nil {
		return 0, irInvalid(&ValidationError{Field: "variantId",
			Msg: fmt.Sprintf("variant %s manifest unreadable: %v", v.ID, err)})
	}
	// Events snapshot agreement (Task 7): the events written into the NodeRef
	// come from the variant row, which is only legitimate when it equals the
	// manifest's public windows (artifact truth). A row whose snapshot was
	// hand-edited — claiming windows the compiled artifact does not declare —
	// fails closed here instead of projecting forged choreography.
	if !nodeEventsMatchManifest(v.Events, manifest.Events) {
		return 0, irInvalid(&ValidationError{Field: "variantId",
			Msg: fmt.Sprintf("variant %s event snapshot disagrees with its manifest; events are an immutable compile snapshot and cannot be hand-edited", v.ID)})
	}
	// Viewport/fps agreement gate: the embedded element's placement window
	// and native viewport were fitted to the incumbent's compile identity.
	// A variant compiled for a different aspect or fps would either break
	// validateNodeRef's native-viewport rule at the next write or reflow the
	// layout silently — both are SceneSpec recompile (Task 10) outcomes, not
	// swap outcomes, so the replace refuses with the same 400 family and a
	// pointer at the recompile path.
	if manifest.Viewport.Width <= 0 || manifest.Viewport.Height <= 0 || manifest.FrameRate.Numerator <= 0 || manifest.FrameRate.Denominator != 1 {
		return 0, irInvalid(&ValidationError{Field: "variantId",
			Msg: fmt.Sprintf("variant %s manifest has an invalid viewport/frameRate", v.ID)})
	}
	currentViewportOK := true
	currentFPSOK := true

	// P1-03: the new variant's tenant bindings are verified BEFORE the Mutate
	// (row reads are workspace-scoped; the storage probes are read-only, so
	// nothing here races the transaction). Each binding's key must exist in
	// this tenant's storage AND its bytes must hash to the recorded SHA-256 —
	// a row whose bindings name missing or substituted objects fails closed
	// instead of pointing a live project at rot. A zero-binding variant is
	// legal (its artifact references no external surface) and clears the
	// NodeRef's lists.
	if err := verifyVariantBindings(ctx, s.store, v); err != nil {
		return 0, irInvalid(&ValidationError{Field: "variantId",
			Msg: fmt.Sprintf("variant %s bindings fail verification: %v", v.ID, err)})
	}

	newVersion, _, err := s.projects.Mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
		idx := -1
		for i := range ir.Elements {
			if ir.Elements[i].ID == elementID {
				idx = i
				break
			}
		}
		if idx < 0 {
			return ErrElementNotFound
		}
		el := &ir.Elements[idx]
		if el.Type != ElementNode || el.Node == nil {
			return irInvalid(&ValidationError{Field: "elementId",
				Msg: fmt.Sprintf("element %s is not a node element; only node elements carry a component variant", elementID)})
		}
		// Host profile gate (Task 8): the incumbent's host transform survives
		// the swap verbatim, but it must still satisfy the host's declared
		// profile — a variant swap is no license to keep a transform the host
		// would refuse on a fresh embed. (AtBeat resolvability is NOT
		// re-checked here: the grid can change between writes and Mutate's
		// final Validate covers the resolved document.)
		if el.Node.Host != nil {
			if err := ValidateHostTransform(el.Node.Host, DefaultHostProfile); err != nil {
				return irInvalid(&ValidationError{Field: "elementId",
					Msg: fmt.Sprintf("element %s host transform invalid: %v", elementID, err)})
			}
		}
		// Aspect/fps changes are re-layout outcomes: refuse inside the tx
		// (where the element's CURRENT placement is authoritative) so a
		// mismatched variant never lands, not even transiently.
		if currentViewportOK && (el.Node.ViewportW != manifest.Viewport.Width || el.Node.ViewportH != manifest.Viewport.Height) {
			return webx.NewError(400, "E_VIDEO_VARIANT_VIEWPORT_MISMATCH",
				fmt.Sprintf("variant %s was compiled for a different viewport (%vx%v vs the embedded %vx%v); changing the aspect ratio is a SceneSpec recompile, not a swap",
					v.ID, manifest.Viewport.Width, manifest.Viewport.Height, el.Node.ViewportW, el.Node.ViewportH))
		}
		if currentFPSOK && el.Node.FPS != manifest.FrameRate.Numerator {
			return webx.NewError(400, "E_VIDEO_VARIANT_FPS_MISMATCH",
				fmt.Sprintf("variant %s was compiled at %d fps but the embedded node runs at %d; retime via SceneSpec recompile, not a swap",
					v.ID, manifest.FrameRate.Numerator, el.Node.FPS))
		}
		// Identity refresh from the verified variant row; placement (X/Y/W/H,
		// AtFrame/AtBeat, Host and everything else hand-tuned) survives
		// untouched. P1-03: the bindings are the NEW variant's — the row was
		// verified above (every key exists, every sha matches its bytes), so
		// the NodeRef stops carrying the incumbent's asset/font lists and
		// rebinds to the swap target. A zero-binding variant CLEARS the lists
		// (an empty slice, so the old image/font is no longer referenced by
		// the swapped element).
		el.Node.ManifestKey = v.ManifestKey
		el.Node.BundleKey = v.BundleKey
		el.Node.BundleHash = v.BundleHash
		el.Node.BundleBytesSHA256 = v.BundleBytesSHA256
		el.Node.SourceID = v.SourceID
		el.Node.VariantID = v.ID
		el.Node.Events = v.Events
		if el.Node.Events == nil {
			el.Node.Events = map[string]NodeEventWindow{}
		}
		if len(v.Assets) > 0 {
			el.Node.Assets = append([]NodeAssetBinding(nil), v.Assets...)
		} else {
			el.Node.Assets = nil
		}
		if len(v.Fonts) > 0 {
			el.Node.Fonts = append([]NodeFontBinding(nil), v.Fonts...)
		} else {
			el.Node.Fonts = nil
		}
		el.Node.FrameCount = manifest.FrameCount
		el.Node.FPS = manifest.FrameRate.Numerator
		el.Node.ViewportW = manifest.Viewport.Width
		el.Node.ViewportH = manifest.Viewport.Height
		return nil
	})
	if err != nil {
		return 0, err
	}
	if s.audit != nil {
		s.audit.Record(ctx, &p.WorkspaceID, p.UserID, action,
			"video_project", projectID, map[string]any{
				"elementId":    elementID,
				"variantId":    v.ID,
				"variantHash":  v.VariantHash,
				"sourceId":     v.SourceID,
				"artifactKind": v.ArtifactKind,
				"version":      newVersion,
			})
	}
	return newVersion, nil
}

// ---- Task 12 surfaces ------------------------------------------------------

// ParseCompileInput decodes the HTTP/MCP compile body pieces (shared entry;
// the JSON shapes mirror ComponentSource / StyleProfile exactly).
func ParseCompileInput(sourceRaw, styleRaw []byte, width, height float64) (ComponentSource, StyleProfile, Viewport, error) {
	var source ComponentSource
	if err := json.Unmarshal(sourceRaw, &source); err != nil {
		return ComponentSource{}, StyleProfile{}, Viewport{}, irInvalid(&ValidationError{Field: "source", Msg: err.Error()})
	}
	var style StyleProfile
	if err := json.Unmarshal(styleRaw, &style); err != nil {
		return ComponentSource{}, StyleProfile{}, Viewport{}, irInvalid(&ValidationError{Field: "style", Msg: err.Error()})
	}
	return source, style, Viewport{Width: width, Height: height}, nil
}

// CreateVariantParsed is CreateVariant with pre-decoded inputs (the HTTP
// face's entry; the MCP tool shares it).
func (s *ComponentService) CreateVariantParsed(ctx context.Context, p *webx.Principal,
	source ComponentSource, style StyleProfile, viewport Viewport, fps int) (*ComponentVariant, error) {
	return s.CreateVariant(ctx, p, source, style, viewport, fps)
}

// NewCataloger is the listing surface wired from the HTTP/MCP faces.
// definitions is the DECLARATION source (delivery audit P2-02): the
// composition root aggregates the immutable definition surface (native
// template six-pack + tovideo node pack + free-scene sources — this package
// cannot import those registries) and hands it in, so uncompiled public
// definitions stay visible in the catalog. The service's storage port is
// carried along for the lazy artifact-integrity probe.
func (s *ComponentService) NewCataloger(definitions func() []ComponentDefinition) *ComponentCataloger {
	return NewComponentCataloger(s.repo, definitions).WithStore(s.store)
}

// NewExporter / NewImporter are the bundle surfaces (same repo+store).
func (s *ComponentService) NewExporter() *ComponentExporter {
	return NewComponentExporter(s.repo, s.store)
}

func (s *ComponentService) NewImporter() *ComponentImporter {
	return NewComponentImporter(s.repo, s.store)
}
