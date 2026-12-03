package videoapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// Audit action for one compiled variant (remediation plan Task 5: authoring
// is an auditable data write, not a render — it consumes no render quota).
const AuditComponentVariantCreated = "video.component.variant.created"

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
	// Review is the CLI verdict verbatim (Task 15 attaches it as the
	// variant's review lineage).
	Review []byte
}

// ComponentService is the authoring-side entry for component variants
// (remediation plan Task 5). HTTP/MCP faces call CreateVariant; tenancy,
// the compile → double-hash → persist → register → audit flow and the draft
// status all live here. Task 15 adds the review gate at this entry.
type ComponentService struct {
	repo     SourceRepository
	compiler ComponentCompiler
	store    storagex.Store
	audit    Auditor
}

// NewComponentService wires the service. compiler nil = every CreateVariant
// degrades (no dynamic compilation); store nil = node-bundle variants refuse
// at the storage step; audit nil skips the audit record (tests only —
// production wiring always passes one).
func NewComponentService(repo SourceRepository, compiler ComponentCompiler,
	store storagex.Store, audit Auditor) *ComponentService {
	return &ComponentService{repo: repo, compiler: compiler, store: store, audit: audit}
}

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
//  4. idempotent persistence — source first (content-addressed upsert; the
//     FIRST row wins and its stored ID is adopted), then the variant row
//     keyed by (workspace, variantHash); re-runs of the same content reuse
//     the stored rows (artifacts are immutable, replays never fork them);
//  5. asset registration — the manifest/bundle pair lands in storagex under
//     the workspace prefix at the content-derived keys;
//  6. audit — one video.component.variant.created record.
//
// The variant persists as draft: the publication gate is Task 15.
func (s *ComponentService) CreateVariant(ctx context.Context, p *webx.Principal,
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

	// 4a. source row: content-addressed, idempotent; adopt the stored ID.
	stored := source
	if err := s.repo.PutSource(ctx, &stored); err != nil {
		return nil, fmt.Errorf("create variant: put source: %w", err)
	}
	derived.SourceID = stored.ID

	// Artifact fields from the verified compile (node-bundle lane: the keys
	// derive from the verified bundle hash; go-ir keys were derived by
	// DeriveVariant itself).
	if derived.ArtifactKind == ArtifactKindNodeBundle {
		manifestKey, bundleKey := NodeBundleKeys(derived.WorkspaceID, compiled.BundleHash)
		derived.BundleHash = compiled.BundleHash
		derived.BundleBytesSHA256 = compiled.BundleSHA256
		derived.ManifestKey = manifestKey
		derived.BundleKey = bundleKey
	} else {
		derived.IRSnapshot = compiled.IRSnapshot
		if compiled.BundleHash != "" {
			derived.BundleHash = compiled.BundleHash
			derived.BundleBytesSHA256 = compiled.BundleSHA256
		}
	}
	derived.Events = compiled.Events
	if derived.Events == nil {
		derived.Events = map[string]NodeEventWindow{}
	}
	derived.Degraded = compiled.Degraded

	// 4b. variant row: identity upsert; replay keeps the first row.
	if err := s.repo.PutVariant(ctx, &derived); err != nil {
		return nil, fmt.Errorf("create variant: put variant: %w", err)
	}

	// 5. asset registration (best-effort idempotent: content-addressed keys
	// mean a replay writes nothing new). A storage failure after the DB rows
	// landed surfaces as an error — the variant row exists but is unusable
	// until the objects are there; the next replay of the same content
	// repairs it without forking identity.
	if s.store != nil && derived.ArtifactKind == ArtifactKindNodeBundle {
		if _, err := s.store.Put(ctx, derived.BundleKey, "application/json", bytes.NewReader(compiled.BundleBytes)); err != nil {
			return nil, fmt.Errorf("create variant: store bundle: %w", err)
		}
		if _, err := s.store.Put(ctx, derived.ManifestKey, "application/json", bytes.NewReader(compiled.ManifestBytes)); err != nil {
			return nil, fmt.Errorf("create variant: store manifest: %w", err)
		}
	}

	// 6. audit.
	if s.audit != nil {
		s.audit.Record(ctx, &p.WorkspaceID, p.UserID, AuditComponentVariantCreated,
			"video_component_variant", derived.VariantHash, map[string]any{
				"sourceHash":   derived.SourceHash,
				"variantHash":  derived.VariantHash,
				"artifactKind": derived.ArtifactKind,
				"bundleHash":   derived.BundleHash,
				"status":       derived.Status,
				"degraded":     strings.Join(derived.Degraded, ","),
			})
	}
	out := derived
	return &out, nil
}

// errComponentCompilerUnavailable returns a fresh structured degradation
// error (webx errors are values; sharing one instance across call sites is
// safe for errors.As, but a constructor keeps the message single-sourced).
func errComponentCompilerUnavailable() *webx.Error {
	return webx.NewError(503, "E_COMPONENT_COMPILER_UNAVAILABLE",
		"component compiler is not configured")
}
