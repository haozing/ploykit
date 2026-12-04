package videoapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/require"
)

// fakeManifestStore extends noopStorageStore with a readable in-memory object
// map: Replace reads the variant's manifest.json out of storage to fill
// frameCount/FPS from the artifact itself, so the fake must serve real
// manifest bytes at the variant's manifestKey.
type fakeManifestStore struct {
	noopStorageStore
	objects map[string][]byte
}

func (s *fakeManifestStore) Open(_ context.Context, key string) (io.ReadCloser, storagexObject, error) {
	data, ok := s.objects[key]
	if !ok {
		return nil, storagexObject{}, errors.New("fakeManifestStore: object missing: " + key)
	}
	return io.NopCloser(bytes.NewReader(data)), storagexObject{Key: key}, nil
}

// Put lands the bytes in the object map (the go-ir persist lane's snapshot +
// manifest writes are read back verbatim by the round-trip tests).
func (s *fakeManifestStore) Put(_ context.Context, key, _ string, r io.Reader) (storagexObject, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return storagexObject{}, err
	}
	s.objects[key] = data
	return storagexObject{Key: key, Size: int64(len(data))}, nil
}

// putManifest writes a minimal valid NodePackage v9 manifest at the given key
// (the shape loadManifestBytes accepts: versions, background, content-
// addressed keys, positive frameCount/frameRate/viewport) with the caller's
// frameCount/fps/viewport pinned. The events argument is the PUBLIC event
// window set the compiled artifact declares (Task 7: Replace cross-checks the
// variant row's event snapshot against this manifest truth, so a fixture
// manifest must mirror its variant's Events or the swap fails closed —
// exactly what a hand-forged row deserves).
func (s *fakeManifestStore) putManifest(key string, wsID string, bundleHash string, frameCount, fps int, vp Viewport, events map[string]NodeEventWindow) {
	manifestEvents := map[string]any{}
	for name, w := range events {
		manifestEvents[name] = map[string]any{"start": w.Start, "end": w.End}
	}
	manifest := map[string]any{
		"manifestVersion":   "1",
		"consumerProfile":   NodeConsumerProfileV9,
		"artifactProtocol":  "9",
		"manifestKey":       key,
		"bundleKey":         "video/" + wsID + "/nodes/" + bundleHash + ".bundle.json",
		"bundleHash":        bundleHash,
		"bundleBytesSha256": remediationNodeHash,
		"nodeId":            "fixture-node",
		"background":        "page",
		"viewport":          map[string]any{"width": vp.Width, "height": vp.Height},
		"frameRate":         map[string]any{"numerator": fps, "denominator": 1},
		"frameCount":        frameCount,
		"requirements":      []string{},
		"assets":            []string{},
		"fontFamilies":      []string{},
		"anchors":           []string{},
		"events":            manifestEvents,
	}
	b, err := json.Marshal(manifest)
	if err != nil {
		panic("putManifest: " + err.Error())
	}
	s.objects[key] = b
}

// ctxBackground is the tests' context source (named to keep call sites short).
func ctxBackground() context.Context { return context.Background() }

// storagexObject aliases the platform object type for the local doubles.
type storagexObject = storagex.Object

// pgxTx aliases the transaction interface for the local doubles.
type pgxTx = pgx.Tx

// fakeComponentCompiler is the ComponentCompiler double for the service
// tests: it returns the plan-shaped CompiledVariant the tests pin, or a
// configured error.
type fakeComponentCompiler struct {
	called   bool
	compiled *CompiledVariant
	err      error
}

func (f *fakeComponentCompiler) Compile(_ context.Context, _ ComponentSource, _ StyleProfile,
	_ Viewport, _ int) (*CompiledVariant, error) {
	f.called = true
	if f.err != nil {
		return nil, f.err
	}
	return f.compiled, nil
}

// fakeSourceRepo is the in-memory SourceRepository double (per the
// component_registry.go contract: workspace-scoped, ErrNotFound on misses).
type fakeSourceRepo struct {
	sources  map[string]*ComponentSource // key: ws|hash
	variants map[string]*ComponentVariant // key: ws|hash
}

func newFakeSourceRepo() *fakeSourceRepo {
	return &fakeSourceRepo{
		sources:  map[string]*ComponentSource{},
		variants: map[string]*ComponentVariant{},
	}
}

func (r *fakeSourceRepo) PutSource(_ context.Context, src *ComponentSource) error {
	stored := *src
	if stored.SourceHash == "" {
		if err := stored.ComputeSourceHash(); err != nil {
			return err
		}
	}
	key := stored.WorkspaceID + "|" + stored.SourceHash
	if existing, ok := r.sources[key]; ok {
		src.ID = existing.ID
		return nil
	}
	if stored.ID == "" {
		stored.ID = "src-" + stored.SourceHash[:12]
	}
	r.sources[key] = &stored
	src.ID = stored.ID
	src.SourceHash = stored.SourceHash
	return nil
}

func (r *fakeSourceRepo) Source(_ context.Context, wsID, hash string) (*ComponentSource, error) {
	if src, ok := r.sources[wsID+"|"+hash]; ok {
		out := *src
		return &out, nil
	}
	return nil, ErrNotFound
}

func (r *fakeSourceRepo) PutVariant(_ context.Context, v *ComponentVariant) error {
	stored := *v
	if stored.VariantHash == "" {
		if err := stored.ComputeVariantHash(); err != nil {
			return err
		}
	}
	key := stored.WorkspaceID + "|" + stored.VariantHash
	if existing, ok := r.variants[key]; ok {
		// Identity replay keeps the first row (artifacts are immutable);
		// status/review moves only through ReviewAndPublish, mirroring the
		// real store's DO NOTHING upsert semantics.
		v.ID = existing.ID
		v.VariantHash = existing.VariantHash
		v.Status = existing.Status
		return nil
	}
	if stored.ID == "" {
		stored.ID = "var-" + stored.VariantHash[:12]
	}
	if stored.SourceID == "" {
		return errors.New("fakeSourceRepo: sourceId required")
	}
	if stored.Status == "" {
		stored.Status = VariantStatusDraft
	}
	r.variants[key] = &stored
	v.ID = stored.ID
	v.VariantHash = stored.VariantHash
	v.Status = stored.Status
	return nil
}

// ReviewAndPublish mirrors the PG store's guarded transition: draft →
// published/rejected per the verdict; a replay whose row already carries the
// same status returns the STORED row (the DB truth, not the caller's
// memory); anything else is an error.
func (r *fakeSourceRepo) ReviewAndPublish(_ context.Context, wsID, variantHash string,
	status string, review json.RawMessage, overrideReason string) (*ComponentVariant, error) {
	stored, ok := r.variants[wsID+"|"+variantHash]
	if !ok {
		return nil, ErrNotFound
	}
	switch status {
	case VariantStatusDraft:
		out := *stored
		return &out, nil
	case VariantStatusPublished, VariantStatusRejected:
	default:
		return nil, errors.New("fakeSourceRepo: unknown review status " + status)
	}
	if stored.Status == VariantStatusDraft {
		stored.Status = status
		stored.Review = review
		stored.ReviewOverrideReason = overrideReason
	} else if stored.Status != status {
		return nil, errors.New("fakeSourceRepo: variant already " + stored.Status)
	}
	out := *stored
	return &out, nil
}

func (r *fakeSourceRepo) Variant(_ context.Context, wsID, id string) (*ComponentVariant, error) {
	for key, v := range r.variants {
		if strings.HasPrefix(key, wsID+"|") && v.ID == id {
			out := *v
			return &out, nil
		}
	}
	return nil, ErrNotFound
}

func (r *fakeSourceRepo) VariantByHash(_ context.Context, wsID, hash string) (*ComponentVariant, error) {
	if v, ok := r.variants[wsID+"|"+hash]; ok {
		out := *v
		return &out, nil
	}
	return nil, ErrNotFound
}

// recordingAuditor captures audit calls.
type recordingAuditor struct {
	actions []string
}

func (a *recordingAuditor) RecordTx(_ context.Context, _ pgx.Tx, _ *string, _, _, _, _ string, _ map[string]any) error {
	return nil
}

func (a *recordingAuditor) Record(_ context.Context, wsID *string, _ string, action, _, _ string, _ map[string]any) {
	_ = wsID
	a.actions = append(a.actions, action)
}

// noopStorageStore is a storagex.Store double that records keys.
type noopStorageStore struct {
	puts []string
}

func (s *noopStorageStore) Put(_ context.Context, key, _ string, _ io.Reader) (storagexObject, error) {
	s.puts = append(s.puts, key)
	return storagexObject{Key: key}, nil
}

func (s *noopStorageStore) Open(_ context.Context, _ string) (io.ReadCloser, storagexObject, error) {
	return nil, storagexObject{}, errors.New("noopStorageStore: Open not supported")
}

func (s *noopStorageStore) List(_ context.Context, _ string) ([]storagexObject, error) { return nil, nil }
func (s *noopStorageStore) Delete(_ context.Context, _ string) error                   { return nil }
func (s *noopStorageStore) DeleteMulti(_ context.Context, _ ...string) error           { return nil }
func (s *noopStorageStore) URL(key string) string                                      { return "/" + key }
func (s *noopStorageStore) Presign(_ context.Context, key string, _ time.Duration) (string, error) {
	return "/" + key, nil
}

func newComponentService(repo SourceRepository, compiler ComponentCompiler, store *noopStorageStore, audit *recordingAuditor) *ComponentService {
	return NewComponentService(repo, compiler, store, audit)
}

func TestCreateVariantUnavailableDegrades(t *testing.T) {
	svc := newComponentService(newFakeSourceRepo(), &fakeComponentCompiler{
		err: webx.NewError(503, "E_COMPONENT_COMPILER_UNAVAILABLE", "compiler not configured"),
	}, &noopStorageStore{}, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}
	_, err := svc.CreateVariant(ctxBackground(), p, validComponentSource(), midnightStyle(),
		Viewport{Width: 1080, Height: 1920}, 30)
	var we *webx.Error
	if !errors.As(err, &we) || we.Code != "E_COMPONENT_COMPILER_UNAVAILABLE" {
		t.Fatalf("want E_COMPONENT_COMPILER_UNAVAILABLE passthrough, got %v", err)
	}
}

// nodeComponentSource is the §22.1 native fixture switched to the node lane:
// same identity payload (the hash formulas are lane-agnostic), but the
// derived artifact kind is node-bundle, matching the fake compiler below.
func nodeComponentSource() ComponentSource {
	src := validComponentSource()
	src.Kind = ComponentNode
	src.SourceHash = "" // recompute for the changed kind
	return src
}

// TestCreateVariantPersistsSourceAndPublishedVariant covers the healthy
// compile lane end to end: the review gate runs BEFORE persistence, the row
// lands in its FINAL state (published — the compile-verification check makes
// the aggregate a PASS), the response is the repository's row, and the
// audit/storage side effects are all present.
func TestCreateVariantPersistsSourceAndPublishedVariant(t *testing.T) {
	repo := newFakeSourceRepo()
	// The fake compiler returns the identity the Go formulas derive from the
	// same inputs: the service must trust-but-verify via the double hash.
	src := nodeComponentSource()
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	derived := variantFor(src, style, vp, 30)
	bundleHash := remediationNodeHash
	compiled := &CompiledVariant{
		ArtifactKind:  ArtifactKindNodeBundle,
		SourceHash:    derived.SourceHash,
		VariantHash:   derived.VariantHash,
		BundleHash:    bundleHash,
		BundleBytes:   []byte(`{"artifact":{}}`),
		BundleSHA256:  nodeSHA256Hex([]byte(`{"artifact":{}}`)),
		ManifestBytes: []byte(`{"manifestVersion":"1"}`),
		Events:        map[string]NodeEventWindow{"enter": {Start: 0, End: 12}},
	}
	compiler := &fakeComponentCompiler{compiled: compiled}
	store := &noopStorageStore{}
	audit := &recordingAuditor{}
	svc := newComponentService(repo, compiler, store, audit)
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}

	out, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	if err != nil {
		t.Fatalf("CreateVariant: %v", err)
	}
	if !compiler.called {
		t.Fatal("compiler was not invoked")
	}
	if out.ID == "" || out.VariantHash != derived.VariantHash {
		t.Fatalf("persisted variant identity mismatch: %+v", out)
	}
	if out.Status != VariantStatusPublished {
		t.Fatalf("a clean compile must publish (review ran pre-persistence with the compile-verification check), got %q", out.Status)
	}
	if len(out.Review) == 0 {
		t.Fatal("published variant must carry its review report")
	}
	var report ReviewReport
	if err := json.Unmarshal(out.Review, &report); err != nil {
		t.Fatalf("review report unmarshal: %v", err)
	}
	if report.Status != ReviewPass {
		t.Fatalf("review status = %q, want pass", report.Status)
	}
	// The DB row itself must carry the final state (not just the response).
	storedRow, err := repo.VariantByHash(ctxBackground(), src.WorkspaceID, derived.VariantHash)
	if err != nil {
		t.Fatal(err)
	}
	if storedRow.Status != VariantStatusPublished || len(storedRow.Review) == 0 {
		t.Fatalf("stored row must be published with its report, got status=%q review=%d bytes",
			storedRow.Status, len(storedRow.Review))
	}
	if out.BundleHash != bundleHash || out.BundleKey == "" || out.ManifestKey == "" {
		t.Fatalf("variant must carry the compiled artifact keys: %+v", out)
	}
	// Asset registration: bundle + manifest written under the workspace prefix.
	if len(store.puts) != 2 {
		t.Fatalf("want bundle+manifest persisted to storage, got %v", store.puts)
	}
	for _, key := range store.puts {
		if !strings.HasPrefix(key, "video/"+src.WorkspaceID+"/") {
			t.Fatalf("storage key %s escapes the workspace prefix", key)
		}
	}
	// Audit: exactly one variant-created event.
	if len(audit.actions) != 1 || audit.actions[0] != AuditComponentVariantCreated {
		t.Fatalf("audit actions = %v, want [AuditComponentVariantCreated]", audit.actions)
	}
}

// TestCreateVariantReviewReportLineageUsesStoredHash pins the stored-source
// lineage fix: AggregateChecks must see the source identity the row will
// carry (the computed hash), so a caller who omits sourceHash is not
// misreported as broken lineage.
func TestCreateVariantReviewReportLineageUsesStoredHash(t *testing.T) {
	repo := newFakeSourceRepo()
	src := nodeComponentSource()
	src.SourceHash = "" // callers may omit it — the Go derivation fills it
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	compiler := &fakeComponentCompiler{compiled: &CompiledVariant{
		ArtifactKind:  ArtifactKindNodeBundle,
		BundleHash:    remediationNodeHash,
		BundleBytes:   []byte(`{"artifact":{}}`),
		BundleSHA256:  nodeSHA256Hex([]byte(`{"artifact":{}}`)),
		ManifestBytes: []byte(`{"manifestVersion":"1"}`),
		Events:        map[string]NodeEventWindow{},
	}}
	svc := newComponentService(repo, compiler, &noopStorageStore{}, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}
	out, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	if err != nil {
		t.Fatalf("CreateVariant: %v", err)
	}
	if out.Status != VariantStatusPublished {
		t.Fatalf("status=%q", out.Status)
	}
	var report ReviewReport
	if err := json.Unmarshal(out.Review, &report); err != nil {
		t.Fatal(err)
	}
	if report.SourceHash == "" {
		t.Fatal("report must carry the computed source hash")
	}
	for _, c := range report.Checks {
		if c.Status == ReviewFail {
			t.Fatalf("clean compile must not produce FAIL checks: %+v", report.Checks)
		}
	}
}

// TestCreateVariantFailPersistsRejected: a compile whose Degraded list
// carries a non-goal capability aggregates to FAIL — the variant persists as
// REJECTED (not draft), the report explains why, and the caller gets the
// structured 422.
func TestCreateVariantFailPersistsRejected(t *testing.T) {
	repo := newFakeSourceRepo()
	src := nodeComponentSource()
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	identity := variantFor(src, style, vp, 30)
	compiler := &fakeComponentCompiler{compiled: &CompiledVariant{
		ArtifactKind:  ArtifactKindNodeBundle,
		SourceHash:    identity.SourceHash,
		VariantHash:   identity.VariantHash,
		BundleHash:    remediationNodeHash,
		BundleBytes:   []byte(`{"artifact":{}}`),
		BundleSHA256:  nodeSHA256Hex([]byte(`{"artifact":{}}`)),
		ManifestBytes: []byte(`{"manifestVersion":"1"}`),
		Events:        map[string]NodeEventWindow{},
		Degraded:      []string{"video-playback"}, // non-goal → CAPABILITY_NON_GOAL FAIL
	}}
	svc := newComponentService(repo, compiler, &noopStorageStore{}, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}
	out, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	if !errors.Is(err, ErrVariantReviewFailed) {
		t.Fatalf("want ErrVariantReviewFailed, got %v", err)
	}
	if out == nil || out.Status != VariantStatusRejected {
		t.Fatalf("FAIL must persist as rejected, got %+v", out)
	}
	var report ReviewReport
	if err := json.Unmarshal(out.Review, &report); err != nil {
		t.Fatal(err)
	}
	if report.Status != ReviewFail {
		t.Fatalf("report status=%q, want fail", report.Status)
	}
	storedRow, err := repo.VariantByHash(ctxBackground(), src.WorkspaceID, identity.VariantHash)
	if err != nil {
		t.Fatal(err)
	}
	if storedRow.Status != VariantStatusRejected {
		t.Fatalf("stored row status=%q, want rejected", storedRow.Status)
	}
}

// TestCreateVariantWarnOverrideSemantics: a WARN verdict (benign degradation)
// stays draft without a reason; with CreateVariantWithOverride the variant
// publishes AND the reason persists on the row.
func TestCreateVariantWarnOverrideSemantics(t *testing.T) {
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	newSvc := func(degraded []string) (*fakeSourceRepo, *ComponentService, ComponentSource) {
		repo := newFakeSourceRepo()
		src := nodeComponentSource()
		identity := variantFor(src, style, vp, 30)
		compiler := &fakeComponentCompiler{compiled: &CompiledVariant{
			ArtifactKind:  ArtifactKindNodeBundle,
			SourceHash:    identity.SourceHash,
			VariantHash:   identity.VariantHash,
			BundleHash:    remediationNodeHash,
			BundleBytes:   []byte(`{"artifact":{}}`),
			BundleSHA256:  nodeSHA256Hex([]byte(`{"artifact":{}}`)),
			ManifestBytes: []byte(`{"manifestVersion":"1"}`),
			Events:        map[string]NodeEventWindow{},
			Degraded:      degraded, // benign → CAPABILITY_DEGRADED WARN
		}}
		svc := newComponentService(repo, compiler, &noopStorageStore{}, &recordingAuditor{})
		return repo, svc, src
	}
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}

	// WARN without an override: draft, report persisted, no error.
	repo, svc, src := newSvc([]string{"fonts.subset"})
	out, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	if err != nil {
		t.Fatalf("WARN without override must not error (draft holds), got %v", err)
	}
	if out.Status != VariantStatusDraft {
		t.Fatalf("WARN without reason must stay draft, got %q", out.Status)
	}
	storedRow, err := repo.VariantByHash(ctxBackground(), p.WorkspaceID, out.VariantHash)
	if err != nil {
		t.Fatal(err)
	}
	if storedRow.Status != VariantStatusDraft || len(storedRow.Review) == 0 {
		t.Fatalf("stored draft row must carry its WARN report, status=%q review=%d",
			storedRow.Status, len(storedRow.Review))
	}

	// WARN with an override: published + reason persisted.
	repo2, svc2, src2 := newSvc([]string{"fonts.subset"})
	out2, err := svc2.CreateVariantWithOverride(ctxBackground(), p, src2, style, vp, 30,
		"accepting the subset degradation for this campaign")
	if err != nil {
		t.Fatalf("WARN override publish: %v", err)
	}
	if out2.Status != VariantStatusPublished {
		t.Fatalf("accepted WARN must publish, got %q", out2.Status)
	}
	if out2.ReviewOverrideReason != "accepting the subset degradation for this campaign" {
		t.Fatalf("override reason lost: %q", out2.ReviewOverrideReason)
	}
	storedRow2, err := repo2.VariantByHash(ctxBackground(), p.WorkspaceID, out2.VariantHash)
	if err != nil {
		t.Fatal(err)
	}
	if storedRow2.Status != VariantStatusPublished ||
		storedRow2.ReviewOverrideReason != "accepting the subset degradation for this campaign" {
		t.Fatalf("DB row must carry published+reason, got %q / %q",
			storedRow2.Status, storedRow2.ReviewOverrideReason)
	}
}

// TestCreateVariantIsIdempotent covers the replay lane: the same content
// compiled twice is one stored identity, the second response re-reads the
// DATABASE row (the stored verdict, not the second call's memory), and
// status/review do not fork.
func TestCreateVariantIsIdempotent(t *testing.T) {
	repo := newFakeSourceRepo()
	src := nodeComponentSource()
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	identity := variantFor(src, style, vp, 30)
	compiler := &fakeComponentCompiler{compiled: &CompiledVariant{
		ArtifactKind:  ArtifactKindNodeBundle,
		SourceHash:    identity.SourceHash,
		VariantHash:   identity.VariantHash,
		BundleHash:    remediationNodeHash,
		BundleBytes:   []byte(`{"artifact":{}}`),
		BundleSHA256:  nodeSHA256Hex([]byte(`{"artifact":{}}`)),
		ManifestBytes: []byte(`{"manifestVersion":"1"}`),
		Events:        map[string]NodeEventWindow{"enter": {Start: 0, End: 12}},
	}}
	svc := newComponentService(repo, compiler, &noopStorageStore{}, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}
	first, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	if err != nil {
		t.Fatalf("first CreateVariant: %v", err)
	}
	second, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	if err != nil {
		t.Fatalf("second CreateVariant: %v", err)
	}
	if first.ID != second.ID || first.VariantHash != second.VariantHash {
		t.Fatalf("replay must reuse the persisted identity: %s vs %s", first.ID, second.ID)
	}
	if first.Status != second.Status || first.Status != VariantStatusPublished {
		t.Fatalf("replay must report the same persisted verdict: %q vs %q", first.Status, second.Status)
	}
}

// TestCreateVariantNodeBundleRequiresStore pins the P1-01 fail-fast: with
// the storage port missing, a node-bundle compile refuses BEFORE any DB
// write — no source row, no variant row, no half-created "success".
func TestCreateVariantNodeBundleRequiresStore(t *testing.T) {
	repo := newFakeSourceRepo()
	src := nodeComponentSource()
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	identity := variantFor(src, style, vp, 30)
	compiler := &fakeComponentCompiler{compiled: &CompiledVariant{
		ArtifactKind: ArtifactKindNodeBundle,
		SourceHash:   identity.SourceHash,
		VariantHash:  identity.VariantHash,
		BundleHash:   remediationNodeHash,
	}}
	svc := NewComponentService(repo, compiler, nil, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}
	_, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	var we *webx.Error
	if !errors.As(err, &we) || we.Code != "E_NOT_CONFIGURED" {
		t.Fatalf("want E_NOT_CONFIGURED before any DB write, got %v", err)
	}
	if len(repo.sources) != 0 || len(repo.variants) != 0 {
		t.Fatalf("no DB row may exist after the storage refusal: %d sources, %d variants",
			len(repo.sources), len(repo.variants))
	}
}

func TestCreateVariantRefusesForeignWorkspace(t *testing.T) {
	svc := newComponentService(newFakeSourceRepo(), &fakeComponentCompiler{
		compiled: &CompiledVariant{ArtifactKind: ArtifactKindNodeBundle},
	}, &noopStorageStore{}, &recordingAuditor{})
	// The principal acts in ws-b, but the source belongs to ws-components:
	// the service must refuse before any compile or write.
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b"}
	_, err := svc.CreateVariant(ctxBackground(), p, validComponentSource(), midnightStyle(),
		Viewport{Width: 1080, Height: 1920}, 30)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("want ErrForbidden for a cross-workspace source, got %v", err)
	}
}

func TestCreateVariantGoIRPersistsSnapshotAndManifest(t *testing.T) {
	// P1-02: the go-ir lane now persists. A compiler that returns the full
	// snapshot + hash twin must produce a row carrying the snapshot AND two
	// storage objects at the GoIRVariantKeys shapes (.ir.json + .variant.json).
	repo := newFakeSourceRepo()
	store := &fakeManifestStore{objects: map[string][]byte{}}
	snapshot := json.RawMessage(`{"schemaVersion":1,"meta":{"fps":30,"width":1080,"height":1920,"durationSec":3},"elements":[{"id":"tpl_cover_01_bg","type":"shape","color":"#000","x":0,"y":0,"w":1080,"h":1920,"z":0}]}`)
	semantic, err := SemanticBundleHash(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(snapshot)
	src := validComponentSource()
	compiler := &fakeComponentCompiler{compiled: func() *CompiledVariant {
		derived := variantFor(src, midnightStyle(), Viewport{Width: 1080, Height: 1920}, 30)
		return &CompiledVariant{
			ArtifactKind:  ArtifactKindGoIR,
			SourceHash:    derived.SourceHash,
			VariantHash:   derived.VariantHash,
			BundleHash:    semantic,
			BundleSHA256:  hex.EncodeToString(sum[:]),
			BundleBytes:   snapshot,
			ManifestBytes: []byte(`{"manifestVersion":"1","artifactKind":"go-ir","theme":"midnight"}`),
			IRSnapshot:    snapshot,
			Events:        map[string]NodeEventWindow{},
			Degraded:      []string{},
		}
	}()}
	svc := NewComponentService(repo, compiler, store, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}
	v, err := svc.CreateVariant(ctxBackground(), p, src, midnightStyle(),
		Viewport{Width: 1080, Height: 1920}, 30)
	if err != nil {
		t.Fatalf("go-ir CreateVariant: %v", err)
	}
	if v.ArtifactKind != ArtifactKindGoIR || v.BundleHash != semantic || v.BundleBytesSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("row identity = kind %q hashes %s/%s", v.ArtifactKind, v.BundleHash, v.BundleBytesSHA256)
	}
	irKey, manifestKey := GoIRVariantKeys(src.WorkspaceID, v.VariantHash)
	if v.BundleKey != irKey || v.ManifestKey != manifestKey {
		t.Fatalf("row keys %s/%s are not the go-ir shapes %s/%s", v.BundleKey, v.ManifestKey, irKey, manifestKey)
	}
	if stored, ok := store.objects[irKey]; !ok || string(stored) != string(snapshot) {
		t.Fatalf("IR snapshot not stored verbatim at %s", irKey)
	}
	if _, ok := store.objects[manifestKey]; !ok {
		t.Fatalf(".variant.json manifest not stored at %s", manifestKey)
	}
	if len(repo.variants) == 0 {
		t.Fatal("the variant row must persist")
	}
}

func TestCreateVariantGoIRRefusesHashlessCompile(t *testing.T) {
	// P1-02 fail-closed: a go-ir compile that arrives without the snapshot
	// hash twin (or with a snapshot whose semantic hash disagrees) is
	// refused BEFORE any DB write — a hash-less go-ir row can never be
	// verified by the lowering path, so it must never exist.
	for name, compiled := range map[string]*CompiledVariant{
		"no hash twin": {ArtifactKind: ArtifactKindGoIR, IRSnapshot: json.RawMessage(`{"elements":[]}`)},
		"no snapshot": func() *CompiledVariant {
			identity := variantFor(validComponentSource(), midnightStyle(), Viewport{Width: 1080, Height: 1920}, 30)
			return &CompiledVariant{ArtifactKind: ArtifactKindGoIR,
				SourceHash: identity.SourceHash, VariantHash: identity.VariantHash,
				BundleHash: remediationNodeHash, BundleSHA256: remediationNodeHash}
		}(),
		"hash disagrees": func() *CompiledVariant {
			identity := variantFor(validComponentSource(), midnightStyle(), Viewport{Width: 1080, Height: 1920}, 30)
			return &CompiledVariant{ArtifactKind: ArtifactKindGoIR,
				SourceHash: identity.SourceHash, VariantHash: identity.VariantHash,
				BundleHash: remediationNodeHash, BundleSHA256: remediationNodeHash,
				IRSnapshot: json.RawMessage(`{"elements":[]}`)}
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			repo := newFakeSourceRepo()
			svc := newComponentService(repo, &fakeComponentCompiler{compiled: compiled},
				&noopStorageStore{}, &recordingAuditor{})
			p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}
			_, err := svc.CreateVariant(ctxBackground(), p, validComponentSource(), midnightStyle(),
				Viewport{Width: 1080, Height: 1920}, 30)
			if err == nil {
				t.Fatalf("%s: want a refusal", name)
			}
			if len(repo.variants) != 0 || len(repo.sources) != 0 {
				t.Fatalf("%s: no row may exist after the refusal", name)
			}
		})
	}
}

func TestCreateVariantGoIRRequiresStore(t *testing.T) {
	// P1-02 extends P1-01 to the go-ir lane: without the storage port the
	// snapshot could never land — refuse BEFORE any DB write.
	identity := variantFor(validComponentSource(), midnightStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	compiler := &fakeComponentCompiler{compiled: &CompiledVariant{
		ArtifactKind: ArtifactKindGoIR,
		SourceHash:   identity.SourceHash,
		VariantHash:  identity.VariantHash,
		BundleHash:   remediationNodeHash,
		BundleSHA256: remediationNodeHash,
		IRSnapshot:   json.RawMessage(`{"elements":[]}`),
	}}
	svc := NewComponentService(newFakeSourceRepo(), compiler, nil, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}
	_, err := svc.CreateVariant(ctxBackground(), p, validComponentSource(), midnightStyle(),
		Viewport{Width: 1080, Height: 1920}, 30)
	var we *webx.Error
	if !errors.As(err, &we) || we.Code != "E_NOT_CONFIGURED" {
		t.Fatalf("want E_NOT_CONFIGURED before any DB write, got %v", err)
	}
}

// --- Task 6: Replace / RestoreVariant -------------------------------------
//
// §22.1: the stateful fake project. fakeMutatingProject is the ProjectMutator
// double — it keeps ONE IR with ONE node element (the "hero" instance) and a
// version counter, replaying Mutate's exact semantics the replace flow relies
// on: membership pass, optimistic-lock check against the counter, fn applied
// in-transaction, version bumped exactly once per successful mutate.
type fakeMutatingProject struct {
	ir      *IR
	version int
	mutated int // number of fn invocations that reached the ir (observability)
}

// fakeProjectIR builds the standard replace-fixture project: the §22.1
// node IR with the hero element explicitly id'd and placed (atFrame 48, x/y
// placement, 960px viewport) so the preservation assertions read on real
// placement fields rather than the fixture defaults.
func fakeProjectIR() *IR {
	ir := validIRWithNodeAtFrame(48)
	el := &ir.Elements[0]
	el.ID = "hero"
	el.X, el.Y = 40, 80
	el.Node.ViewportW, el.Node.ViewportH = 960, 540
	el.Node.FPS = 30
	ir.Meta.Width, ir.Meta.Height = 1920, 1080
	return ir
}

func newComponentServiceWithVariants(mut *fakeMutatingProject, variants ...ComponentVariant) (*ComponentService, *fakeSourceRepo, *fakeManifestStore, *recordingAuditor) {
	repo := newFakeSourceRepo()
	store := &fakeManifestStore{objects: map[string][]byte{}}
	audit := &recordingAuditor{}
	svc := NewComponentService(repo, &fakeComponentCompiler{}, store, audit).
		WithProjectMutator(mut)
	return svc, repo, store, audit
}

func (f *fakeMutatingProject) Mutate(_ context.Context, _ *webx.Principal, _ string, expectedVersion *int, fn func(ir *IR) error) (int, []AnchorResolution, error) {
	if expectedVersion != nil && *expectedVersion != f.version {
		return 0, nil, conflict(f.version)
	}
	if err := fn(f.ir); err != nil {
		return 0, nil, err
	}
	f.mutated++
	f.version++
	return f.version, nil, nil
}

// CanAccess always allows: the tenant gate is exercised through the repo's
// workspace predicates in these tests, not through the membership double.
func (f *fakeMutatingProject) CanAccess(context.Context, *webx.Principal, string) (bool, error) {
	return true, nil
}

// projectNodeRef returns the CURRENT NodeRef of the element with the given id
// in the fake project (§22.1 helper): the plan's rollback/preservation test
// reads placement fields through it after each operation.
func projectNodeRef(pr *fakeMutatingProject, elementID string) *NodeRef {
	for i := range pr.ir.Elements {
		if pr.ir.Elements[i].ID == elementID {
			return pr.ir.Elements[i].Node
		}
	}
	return nil
}

// storeVariants publishes the given variants into the fake repo (bypassing
// PutVariant's draft pinning): replace fixtures construct published variants
// directly because today no code path sets published (the review gate is
// Task 15) — the service must NOT draft-gate away the test setup.
func storeVariants(repo *fakeSourceRepo, variants ...ComponentVariant) {
	for i := range variants {
		v := variants[i]
		if v.WorkspaceID == "" {
			v.WorkspaceID = "ws-components"
		}
		if v.ID == "" {
			v.ID = "var-" + v.VariantHash[:12]
		}
		key := v.WorkspaceID + "|" + v.VariantHash
		stored := v
		repo.variants[key] = &stored
	}
}

// publishedNodeVariant returns the §22.1 fixture variant as a published
// node-bundle variant of the fixture source, identity-discriminated by id:
// the seed (part of the source identity) carries the id so two fixture ids
// never collide on the repo's (workspace|hash) key. The viewport/fps are
// pinned to the fake project's hero geometry (960x540 @30) — Replace gates
// on that match (an aspect/fps change is SceneSpec recompile territory, not
// a swap), so every fixture must compile inside it. Events are declared so
// the test can assert the NodeRef picked them up.
func publishedNodeVariant(id string) ComponentVariant {
	src := validComponentSource()
	src.Context.Seed = int64(len(id))*10 + int64([]rune(id)[0])
	v := variantFor(src, midnightStyle(), Viewport{Width: 960, Height: 540}, 30)
	v.ID = id
	v.SourceID = "src-fixture-" + id
	v.Status = VariantStatusPublished
	v.ArtifactKind = ArtifactKindNodeBundle
	// Per-id artifact hash: the manifest store is content-addressed by
	// bundleHash, so two fixtures sharing the fixed hash would overwrite each
	// other's manifest.json (the frameCount rollback assertion needs two).
	v.BundleHash = remediationNodeHash[:56] + fmt.Sprintf("%08x", len(id)*1000+int([]rune(id)[0]))
	v.BundleBytesSHA256 = remediationNodeHash
	v.ManifestKey = "video/" + v.WorkspaceID + "/nodes/" + v.BundleHash + ".manifest.json"
	v.BundleKey = "video/" + v.WorkspaceID + "/nodes/" + v.BundleHash + ".bundle.json"
	v.Events = map[string]NodeEventWindow{"enter": {Start: 0, End: 12}}
	return v
}

// TestReplacePreservesPlacementAndAllowsRollback is the plan Task 6 Step 1
// test (verbatim semantics): replace swaps the NodeRef identity fields
// (key/hash/events/frameCount/FPS/viewport/SourceID/VariantID) while
// placement (x/y, atFrame/atBeat, Host) survives; the version increments
// exactly once per operation; and RestoreVariant points the element back at
// the old variant without touching the old artifact (it only unbinds).
func TestReplacePreservesPlacementAndAllowsRollback(t *testing.T) {
	oldV, newV := publishedNodeVariant("old"), publishedNodeVariant("new")
	if oldV.VariantHash == newV.VariantHash {
		t.Fatal("fixtures must be two distinct variant identities")
	}
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	svc, repo, store, audit := newComponentServiceWithVariants(pr, oldV, newV)
	storeVariants(repo, oldV, newV)
	store.putManifest(oldV.ManifestKey, oldV.WorkspaceID, oldV.BundleHash, 120, 30, oldV.Viewport, oldV.Events)
	store.putManifest(newV.ManifestKey, newV.WorkspaceID, newV.BundleHash, 90, 30, newV.Viewport, newV.Events)
	owner := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}

	version, err := svc.Replace(ctxBackground(), owner, "project", "hero", newV.ID, intp(4))
	if err != nil {
		t.Fatal(err)
	}
	if version != 5 {
		t.Fatalf("version=%d", version)
	}
	got := projectNodeRef(pr, "hero")
	if got == nil {
		t.Fatal("hero element vanished")
	}
	if got.VariantID != newV.ID || got.AtFrame == nil || *got.AtFrame != 48 || got.ViewportW != 960 {
		t.Fatalf("placement lost: %+v", got)
	}
	if got.ViewportW != newV.Viewport.Width || got.ViewportH != newV.Viewport.Height {
		t.Fatalf("viewport must follow the variant compile identity: %+v vs %+v", got, newV.Viewport)
	}
	if got.SourceID != newV.SourceID || got.BundleKey != newV.BundleKey || got.BundleHash != newV.BundleHash {
		t.Fatalf("identity fields not refreshed from the new variant: %+v", got)
	}
	if len(got.Events) != 1 || got.Events["enter"].End != 12 {
		t.Fatalf("events not carried into the NodeRef: %+v", got.Events)
	}
	// FrameCount/FPS come from the artifact manifest (90 frames @ 30fps for
	// the "new" fixture above), not from caller input.
	if got.FrameCount != 90 || got.FPS != 30 {
		t.Fatalf("frameCount/FPS wrong: frameCount=%d fps=%d", got.FrameCount, got.FPS)
	}

	// Rollback: RestoreVariant points the element back at the old variant.
	if _, err := svc.RestoreVariant(ctxBackground(), owner, "project", "hero", oldV.ID, intp(5)); err != nil {
		t.Fatal(err)
	}
	rolledBack := projectNodeRef(pr, "hero")
	if rolledBack.VariantID != oldV.ID {
		t.Fatal("rollback failed")
	}
	if rolledBack.FrameCount != 120 {
		t.Fatalf("rollback must restore the old artifact's frameCount, got %d", rolledBack.FrameCount)
	}
	// The old artifact was never deleted — only the reference unbound.
	if _, err := repo.Variant(ctxBackground(), "ws-components", oldV.ID); err != nil {
		t.Fatalf("old variant artifact must survive rollback: %v", err)
	}
	// Storage is untouched by both operations (rollback only rebinds refs).
	if len(store.puts) != 0 {
		t.Fatalf("replace/restore must not write storage objects, put keys = %v", store.puts)
	}
	// Both operations audited, restore under its own action name.
	if len(audit.actions) != 2 || audit.actions[0] != AuditComponentReplaced || audit.actions[1] != AuditComponentRestored {
		t.Fatalf("audit actions = %v, want [replaced, restored]", audit.actions)
	}
}

// TestReplaceRejectsForeignVariant anchors the tenant gate: a variant row of
// ANOTHER workspace must be indistinguishable from a nonexistent one
// (ErrNotFound semantics — the repository's cross-workspace reads already
// answer ErrNotFound; the service maps it to a 404-class webx error and must
// never leak the foreign row's contents into the error).
func TestReplaceRejectsForeignVariant(t *testing.T) {
	oldV := publishedNodeVariant("old")
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	svc, repo, store, _ := newComponentServiceWithVariants(pr, oldV)
	storeVariants(repo, oldV)
	store.putManifest(oldV.ManifestKey, oldV.WorkspaceID, oldV.BundleHash, 90, 30, oldV.Viewport, oldV.Events)
	foreign := publishedNodeVariant("foreign")
	foreign.WorkspaceID = "ws-other"
	storeVariants(repo, foreign)
	owner := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}

	_, err := svc.Replace(ctxBackground(), owner, "project", "hero", foreign.ID, intp(4))
	if err == nil {
		t.Fatal("foreign variant must be rejected")
	}
	var we *webx.Error
	if !errors.As(err, &we) || we.Status != 404 {
		t.Fatalf("foreign variant must read as not-found (no existence leak), got %v", err)
	}
	// The project was not mutated by the failed replace.
	if pr.mutated != 0 || pr.version != 4 {
		t.Fatalf("failed replace must not touch the project (mutated=%d version=%d)", pr.mutated, pr.version)
	}
}

// TestReplaceGatesOnPublishedStatus: draft/rejected variants are diagnostics
// only — embedding one must be refused with a field error, not silently
// swapped in.
func TestReplaceGatesOnPublishedStatus(t *testing.T) {
	draft := publishedNodeVariant("draftV")
	draft.Status = VariantStatusDraft
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	svc, repo, store, _ := newComponentServiceWithVariants(pr, draft)
	storeVariants(repo, draft)
	store.putManifest(draft.ManifestKey, draft.WorkspaceID, draft.BundleHash, 90, 30, draft.Viewport, draft.Events)
	owner := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}
	_, err := svc.Replace(ctxBackground(), owner, "project", "hero", draft.ID, intp(4))
	var we *webx.Error
	if !errors.As(err, &we) || we.Code != "E_VIDEO_VARIANT_NOT_EMBEDDABLE" {
		t.Fatalf("draft variant must be refused with E_VIDEO_VARIANT_NOT_EMBEDDABLE, got %v", err)
	}
	if pr.mutated != 0 {
		t.Fatal("refused replace must not mutate")
	}
}

// TestReplaceRejectsGoIRVariantIntoNodeRef: only node-bundle artifacts can be
// written into a NodeRef; the go-ir lane enters SceneSpec/native lowering
// (Task 10 — until then a structured error), never the embedded-node path.
func TestReplaceRejectsGoIRVariantIntoNodeRef(t *testing.T) {
	goIR := variant("goirV")
	goIR.Status = VariantStatusPublished
	goIR.ArtifactKind = ArtifactKindGoIR
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	svc, repo, _, _ := newComponentServiceWithVariants(pr, goIR)
	storeVariants(repo, goIR)
	owner := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}
	_, err := svc.Replace(ctxBackground(), owner, "project", "hero", goIR.ID, intp(4))
	var we *webx.Error
	if !errors.As(err, &we) || we.Status != 400 {
		t.Fatalf("go-ir variant into NodeRef must be a 400-class refusal, got %v", err)
	}
}

// TestReplaceVersionConflict: the optimistic-lock contract composes — a stale
// expectedVersion aborts before the mutation fn runs and reports 409
// E_VIDEO_VERSION_CONFLICT (the shared Mutate semantics).
func TestReplaceVersionConflict(t *testing.T) {
	oldV, newV := publishedNodeVariant("old"), publishedNodeVariant("new")
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	svc, repo, store, _ := newComponentServiceWithVariants(pr, oldV, newV)
	storeVariants(repo, oldV, newV)
	store.putManifest(newV.ManifestKey, newV.WorkspaceID, newV.BundleHash, 90, 30, newV.Viewport, newV.Events)
	owner := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}
	_, err := svc.Replace(ctxBackground(), owner, "project", "hero", newV.ID, intp(2))
	var we *webx.Error
	if !errors.As(err, &we) || we.Code != "E_VIDEO_VERSION_CONFLICT" {
		t.Fatalf("want E_VIDEO_VERSION_CONFLICT, got %v", err)
	}
	if pr.mutated != 0 {
		t.Fatal("conflict must abort before the mutation fn")
	}
}

// TestReplaceUnknownElementAndMissingVariant: element existence and variant
// existence are both checked inside the same transaction boundary — a missing
// element is the precise E_VIDEO_ELEMENT_NOT_FOUND code; a missing variant id
// reads as not-found without leaking whether some other workspace holds it.
func TestReplaceUnknownElementAndMissingVariant(t *testing.T) {
	oldV := publishedNodeVariant("old")
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	svc, repo, store, _ := newComponentServiceWithVariants(pr, oldV)
	storeVariants(repo, oldV)
	store.putManifest(oldV.ManifestKey, oldV.WorkspaceID, oldV.BundleHash, 90, 30, oldV.Viewport, oldV.Events)
	owner := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}

	_, err := svc.Replace(ctxBackground(), owner, "project", "ghost", oldV.ID, intp(4))
	var we *webx.Error
	if !errors.As(err, &we) || we.Code != "E_VIDEO_ELEMENT_NOT_FOUND" {
		t.Fatalf("unknown element must be E_VIDEO_ELEMENT_NOT_FOUND, got %v", err)
	}
	_, err = svc.Replace(ctxBackground(), owner, "project", "hero", "var-nonexistent", intp(4))
	if !errors.As(err, &we) || we.Status != 404 {
		t.Fatalf("missing variant must be 404-class, got %v", err)
	}
}

// TestReplaceIsIdempotentUnderSameVariant: replacing with the variant already
// embedded re-runs the identity write (same fields) and still bumps the
// version once per accepted call — no hidden short-circuit, no double bump.
func TestReplaceIsIdempotentUnderSameVariant(t *testing.T) {
	v := publishedNodeVariant("same")
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	svc, repo, store, _ := newComponentServiceWithVariants(pr, v)
	storeVariants(repo, v)
	store.putManifest(v.ManifestKey, v.WorkspaceID, v.BundleHash, 90, 30, v.Viewport, v.Events)
	owner := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}
	if _, err := svc.Replace(ctxBackground(), owner, "project", "hero", v.ID, intp(4)); err != nil {
		t.Fatal(err)
	}
	v2, err := svc.Replace(ctxBackground(), owner, "project", "hero", v.ID, intp(5))
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 6 {
		t.Fatalf("second replace must bump exactly once more, version=%d", v2)
	}
	if projectNodeRef(pr, "hero").VariantID != v.ID {
		t.Fatal("variant binding lost on re-replace")
	}
}

// TestReplaceRejectsForgedEventSnapshot (Task 7): a variant row whose Events
// disagree with its own manifest (hand-edited choreography — a window the
// compiled artifact never declared, or a lost one) is refused; the project is
// not written and the version does not move. Events reach a NodeRef only as a
// whole snapshot derived from artifact truth.
func TestReplaceRejectsForgedEventSnapshot(t *testing.T) {
	v := publishedNodeVariant("forge")
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	svc, repo, store, _ := newComponentServiceWithVariants(pr, v)
	tampered := v
	tampered.Events = map[string]NodeEventWindow{
		"enter":   {Start: 0, End: 12},
		"private": {Start: 80, End: 88}, // never declared by the artifact
	}
	storeVariants(repo, tampered)
	store.putManifest(v.ManifestKey, v.WorkspaceID, v.BundleHash, 90, 30, v.Viewport, v.Events)
	owner := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}

	_, err := svc.Replace(ctxBackground(), owner, "project", "hero", v.ID, intp(4))
	if err == nil || !strings.Contains(err.Error(), "event snapshot disagrees with its manifest") {
		t.Fatalf("forged event snapshot must be refused, got %v", err)
	}
	if pr.mutated != 0 || pr.version != 4 {
		t.Fatalf("project must stay untouched, mutated=%d version=%d", pr.mutated, pr.version)
	}
	if got := projectNodeRef(pr, "hero"); got.VariantID != "" || got.Events != nil {
		t.Fatalf("incumbent NodeRef must keep its pre-replace shape, got %+v", got)
	}
}

// ---- P0-04: evidence reviewer in the publish chain -------------------------

// fakeEvidenceReviewer 返回调用方预置的报告（评审接线的行为钉）。
type fakeEvidenceReviewer struct {
	report *ReviewReport
	err    error
}

func (f *fakeEvidenceReviewer) ReviewComponent(context.Context, ComponentSource, ComponentVariant) (*ReviewReport, error) {
	return f.report, f.err
}

// newReviewerTestService 组一个带 fake compiler/repo 的服务（对齐既有
// fixture 的 workspace：ws-components），并挂调用方指定的评审员。
// P1-02：go-ir 车道现在要求 snapshot 哈希孪生自洽——fixture 给出真实
// 一致的 `{}` 快照（canonical hash == bytes sha），让编译门通过、评审链
// 被真正走到（这些测试钉的是评审链，不是编译门）。
func newReviewerTestService(reviewer ComponentReviewer) (*ComponentService, *webx.Principal) {
	svc := newComponentService(newFakeSourceRepo(), &fakeComponentCompiler{
		compiled: func() *CompiledVariant {
			snapshot := json.RawMessage(`{}`)
			semantic, herr := SemanticBundleHash(snapshot)
			if herr != nil {
				panic(herr)
			}
			sum := sha256.Sum256(snapshot)
			return &CompiledVariant{
				// source/variant hash 留空：createVariant 的交叉验证只在
				// 非空时比对，Go 侧 DeriveVariant 的真值身份照常落库。
				ArtifactKind: ArtifactKindGoIR,
				BundleHash:   semantic,
				BundleSHA256: hex.EncodeToString(sum[:]),
				BundleBytes:  snapshot,
				IRSnapshot:   snapshot,
				Degraded:     []string{},
			}
		}(),
	}, &noopStorageStore{}, &recordingAuditor{}).WithReviewer(reviewer)
	return svc, &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}
}

// 真 Reviewer 覆盖纯函数聚合：evidence FAIL 压过编译 AUTOMATED_PASS，
// 变体 rejected 且持久化的报告是 EVIDENCE 报告（非纯聚合）。
func TestEvidenceReviewerReplacesAggregateVerdict(t *testing.T) {
	svc, p := newReviewerTestService(&fakeEvidenceReviewer{report: &ReviewReport{
		Status: ReviewFail,
		Checks: []ReviewCheck{{Code: "TEXT_OVERFLOW", Status: ReviewFail, Message: "visual"}},
	}})
	src := validComponentSource()
	src.WorkspaceID = p.WorkspaceID
	v, err := svc.CreateVariant(ctxBackground(), p, src, midnightStyle(),
		Viewport{Width: 960, Height: 540}, 30)
	// a-pub 语义：FAIL→rejected 落库 + 422 E_VIDEO_VARIANT_REVIEW_FAILED
	// 返回——行存在且状态 rejected，err 只是指向报告的哨兵。
	require.Error(t, err)
	require.Contains(t, err.Error(), "review failed")
	require.NotNil(t, v, "the rejected row must still be returned for inspection")
	require.Equal(t, VariantStatusRejected, v.Status, "visual FAIL must reject the variant")
	var report ReviewReport
	require.NoError(t, json.Unmarshal(v.Review, &report))
	require.Equal(t, "TEXT_OVERFLOW", report.Checks[len(report.Checks)-1].Code,
		"the persisted report must be the EVIDENCE report, not the pure aggregate")

	// WARN 路径：无理由 draft、有理由 published + 理由持久化。
	svc2, p2 := newReviewerTestService(&fakeEvidenceReviewer{report: &ReviewReport{
		Status: ReviewWarn,
		Checks: []ReviewCheck{{Code: "VISUAL_EVIDENCE_DEFERRED", Status: ReviewWarn}},
	}})
	src2 := validComponentSource()
	src2.WorkspaceID = p2.WorkspaceID
	v2, err := svc2.CreateVariant(ctxBackground(), p2, src2, midnightStyle(), Viewport{Width: 960, Height: 540}, 30)
	require.NoError(t, err)
	require.Equal(t, VariantStatusDraft, v2.Status)
	src3 := validComponentSource()
	src3.WorkspaceID = p2.WorkspaceID
	src3.Inputs = json.RawMessage(`{"title":"不同输入避免同 hash 重放"}`)
	v3, err := svc2.CreateVariantWithOverride(ctxBackground(), p2, src3, midnightStyle(), Viewport{Width: 960, Height: 540}, 30, "confirmed visually")
	require.NoError(t, err)
	require.Equal(t, VariantStatusPublished, v3.Status)
	require.Equal(t, "confirmed visually", v3.ReviewOverrideReason)
}

// reviewer 失败 = 编译失败（fail-closed，绝不静默薄化 verdict）。
func TestEvidenceReviewerFailureFailsCompile(t *testing.T) {
	svc, p := newReviewerTestService(&fakeEvidenceReviewer{err: context.DeadlineExceeded})
	src := validComponentSource()
	src.WorkspaceID = p.WorkspaceID
	_, err := svc.CreateVariant(ctxBackground(), p, src, midnightStyle(), Viewport{Width: 960, Height: 540}, 30)
	require.Error(t, err)
	require.Contains(t, err.Error(), "evidence review")
}
