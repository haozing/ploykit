package videoapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// Audit actions for the component authoring surface (remediation plan Tasks
// 5 and 6: authoring is an auditable data write, not a render — it consumes
// no render quota).
const (
	// AuditComponentVariantCreated fires once per compiled variant — on the
	// call that inserted the row (replays of the same identity never repeat
	// it; delivery audit R-01).
	AuditComponentVariantCreated = "video.component.variant.created"
	// AuditComponentVariantPublished fires when an EXISTING draft row moves to
	// published through the compile lane (the WARN override replay). A row
	// published by its own creating call is covered by the created record,
	// whose meta carries status=published.
	AuditComponentVariantPublished = "video.component.variant.published"
	// AuditComponentVariantRejected fires when an EXISTING draft row moves to
	// rejected through the compile lane (a re-review that turned a held WARN
	// into a FAIL). Same rule as published: the creating call's record covers
	// a row that was born rejected.
	AuditComponentVariantRejected = "video.component.variant.rejected"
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
	// reviewer (delivery-audit R-02): the visual-evidence reviewer. Wired =
	// every compile photographs the persisted variant and the report carries
	// the evidence; nil = no evidence can be produced, so nothing can ever
	// publish (the structural gate refuses a report without evidence — the
	// old "nil reviewer ⇒ published on a schema aggregate" hole).
	reviewer EvidenceReviewer
	// locks serializes the persistence section of createVariant per variant
	// identity (workspace + variantHash): concurrent compiles of ONE content
	// re-read the row under the lock, so exactly one of them lands the row and
	// applies the verdict, and the audit trail records each state change once
	// (delivery audit R-01). The compile itself runs outside the lock.
	locks identityLocks
}

// WithReviewer wires the visual-evidence reviewer (composition root;
// satisfied by *adapters/review.GoReviewer). Nil is rejected — wiring an
// absent reviewer is a bug, not an option: without one no variant can pass
// the visual publication gate.
func (s *ComponentService) WithReviewer(r EvidenceReviewer) *ComponentService {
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
	// Visual gate (delivery audit R-02): a published row that never passed a
	// visual review (it predates the gate) is not embeddable either — the
	// catalog reports the same row as unavailable, with this remedy.
	if !v.VisuallyVerified() {
		return 0, ErrVariantNotVisuallyVerified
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

	// Delivery audit R-14: on a spec-authored (synced) project the swap is
	// applied to the SceneSpec and the scene is re-lowered in the same
	// transaction, so the row stays synced (the generic Mutate would flip it
	// to custom while the spec still named the old variant). IR-only
	// projects take fn through the plain Mutate, as before.
	mutate := s.projects.Mutate
	if cm, ok := s.projects.(ComponentMutator); ok {
		mutate = func(mctx context.Context, mp *webx.Principal, mProjectID string, mExpected *int, mFn func(ir *IR) error) (int, []AnchorResolution, error) {
			version, merr := cm.MutateComponent(mctx, mp, mProjectID, mExpected, elementID, variantID, mFn)
			return version, nil, merr
		}
	}
	newVersion, _, err := mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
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
