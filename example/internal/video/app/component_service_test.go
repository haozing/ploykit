package videoapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// fakeManifestStore extends noopStorageStore with a readable in-memory object
// map: Replace reads the variant's manifest.json out of storage to fill
// frameCount/FPS from the artifact itself, so the fake must serve real
// manifest bytes at the variant's manifestKey. It is goroutine-safe (the
// concurrent-replay tests drive one store from many goroutines) and carries
// fault-injection hooks for the publish-ordering tests (delivery audit R-01):
// failOnce fails the FIRST Put of a key ending with the given suffix and then
// heals (the "storage outage, later recovered" shape); failAlways never
// heals.
type fakeManifestStore struct {
	noopStorageStore
	mu         sync.Mutex
	objects    map[string][]byte
	failOnce   map[string]error // key suffix → error, one shot
	failAlways map[string]error // key suffix → error
}

func (s *fakeManifestStore) Open(_ context.Context, key string) (io.ReadCloser, storagexObject, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.objects[key]
	if !ok {
		return nil, storagexObject{}, fmt.Errorf("fakeManifestStore: object missing: %s: %w", key, fs.ErrNotExist)
	}
	return io.NopCloser(bytes.NewReader(data)), storagexObject{Key: key, Size: int64(len(data))}, nil
}

// Put lands the bytes in the object map (the go-ir persist lane's snapshot +
// manifest writes are read back verbatim by the round-trip tests).
func (s *fakeManifestStore) Put(_ context.Context, key, _ string, r io.Reader) (storagexObject, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return storagexObject{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for suffix, ferr := range s.failAlways {
		if strings.HasSuffix(key, suffix) {
			return storagexObject{}, ferr
		}
	}
	for suffix, ferr := range s.failOnce {
		if strings.HasSuffix(key, suffix) {
			delete(s.failOnce, suffix)
			return storagexObject{}, ferr
		}
	}
	s.objects[key] = data
	return storagexObject{Key: key, Size: int64(len(data))}, nil
}

// failNext arms the one-shot fault for the next Put whose key ends with
// suffix.
func (s *fakeManifestStore) failNext(suffix string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failOnce == nil {
		s.failOnce = map[string]error{}
	}
	s.failOnce[suffix] = err
}

// failAlwaysSet arms a permanent fault for every Put whose key ends with suffix.
func (s *fakeManifestStore) failForever(suffix string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failAlways == nil {
		s.failAlways = map[string]error{}
	}
	s.failAlways[suffix] = err
}

// heal clears every armed fault.
func (s *fakeManifestStore) heal() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failOnce, s.failAlways = nil, nil
}

// drop removes one object (the "object vanished" replay scenario).
func (s *fakeManifestStore) drop(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
}

// object returns a copy of one stored object (nil when absent).
func (s *fakeManifestStore) object(key string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.objects[key]...)
}

// putObject writes one object directly (test setup for binding objects).
func (s *fakeManifestStore) putObject(key string, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = append([]byte(nil), data...)
}

// has reports whether the key has an object.
func (s *fakeManifestStore) has(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.objects[key]
	return ok
}

// nodeManifestJSON builds one valid NodePackage v9 manifest document (the
// shape loadManifestBytes accepts) that agrees with a variant row's artifact
// identity: content-addressed keys, the caller's bundle hash twin,
// frameCount/fps/viewport and PUBLIC event windows. A trailing `true` declares
// the artifact a beat-locked loop (delivery audit R-05: the manifest is the
// artifact-boundary declaration; absent = an ordinary, tempo-agnostic node).
func nodeManifestJSON(key, wsID, bundleHash, bundleBytesSHA256 string, frameCount, fps int, vp Viewport, events map[string]NodeEventWindow, beatLocked ...bool) []byte {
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
		"bundleBytesSha256": bundleBytesSHA256,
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
		"beatLocked":        len(beatLocked) > 0 && beatLocked[0],
	}
	b, err := json.Marshal(manifest)
	if err != nil {
		panic("nodeManifestJSON: " + err.Error())
	}
	return b
}

// putManifest writes a minimal valid NodePackage v9 manifest at the given key
// (the shape loadManifestBytes accepts: versions, background, content-
// addressed keys, positive frameCount/frameRate/viewport) with the caller's
// frameCount/fps/viewport pinned. The events argument is the PUBLIC event
// window set the compiled artifact declares (Task 7: Replace cross-checks the
// variant row's event snapshot against this manifest truth, so a fixture
// manifest must mirror its variant's Events or the swap fails closed —
// exactly what a hand-forged row deserves).
func (s *fakeManifestStore) putManifest(key string, wsID string, bundleHash string, frameCount, fps int, vp Viewport, events map[string]NodeEventWindow, beatLocked ...bool) {
	s.objects[key] = nodeManifestJSON(key, wsID, bundleHash, remediationNodeHash, frameCount, fps, vp, events, beatLocked...)
}

// compiledNodeOptions tunes the node-bundle compile double (zero values are
// the healthy shape).
type compiledNodeOptions struct {
	// events are the artifact's PUBLIC event windows (carried on the row).
	events map[string]NodeEventWindow
	// degraded lands on the compile (capability checks read it).
	degraded []string
	// bundle overrides the bundle document (default: a tiny artifact).
	bundle []byte
	// assets/fonts become the compile's tenant bindings (their objects must
	// exist in the store — see putBinding).
	assets []NodeAssetBinding
	fonts  []NodeFontBinding
}

// compiledNodeFor is the CONSISTENT node-bundle compile double the publish
// pipeline accepts: the bundle's semantic + raw hashes ARE the reported hash
// twin and the manifest document agrees with them. The service re-derives
// both at the persistence boundary and reads the pair back before a row may
// leave draft (delivery audit R-01), so a fixture whose bundleHash is an
// unrelated constant is refused — as it should be.
func compiledNodeFor(derived ComponentVariant, frameCount int, opts compiledNodeOptions) *CompiledVariant {
	bundle := opts.bundle
	if len(bundle) == 0 {
		bundle = []byte(`{"artifact":{"protocol":"9"}}`)
	}
	semantic, err := SemanticBundleHash(bundle)
	if err != nil {
		panic("compiledNodeFor: " + err.Error())
	}
	raw := nodeSHA256Hex(bundle)
	manifestKey, _ := NodeBundleKeys(derived.WorkspaceID, semantic)
	events := opts.events
	if events == nil {
		events = map[string]NodeEventWindow{}
	}
	return &CompiledVariant{
		SourceHash:    derived.SourceHash,
		VariantHash:   derived.VariantHash,
		ArtifactKind:  ArtifactKindNodeBundle,
		BundleHash:    semantic,
		BundleSHA256:  raw,
		BundleBytes:   bundle,
		ManifestBytes: nodeManifestJSON(manifestKey, derived.WorkspaceID, semantic, raw, frameCount, derived.FPS, derived.Viewport, events),
		Events:        events,
		Degraded:      opts.degraded,
		Assets:        opts.assets,
		Fonts:         opts.fonts,
	}
}

// ctxBackground is the tests' context source (named to keep call sites short).
func ctxBackground() context.Context { return context.Background() }

// storagexObject aliases the platform object type for the local doubles.
type storagexObject = storagex.Object

// pgxTx aliases the transaction interface for the local doubles.
type pgxTx = pgx.Tx

// fakeComponentCompiler is the ComponentCompiler double for the service
// tests: it returns the plan-shaped CompiledVariant the tests pin, or a
// configured error. calls counts Compile invocations (the replay lane must
// not compile when a final row's objects are intact).
type fakeComponentCompiler struct {
	mu       sync.Mutex
	called   bool
	calls    int
	compiled *CompiledVariant
	err      error
	// onCall, when set, replaces the canned result for that call index
	// (1-based) — tamper tests make the "recompile" disagree.
	onCall func(call int) (*CompiledVariant, error)
}

func (f *fakeComponentCompiler) Compile(_ context.Context, _ ComponentSource, _ StyleProfile,
	_ Viewport, _ int) (*CompiledVariant, error) {
	f.mu.Lock()
	f.called = true
	f.calls++
	call, onCall := f.calls, f.onCall
	f.mu.Unlock()
	if onCall != nil {
		return onCall(call)
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.compiled, nil
}

// callCount reads the compile counter goroutine-safely.
func (f *fakeComponentCompiler) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// fakeSourceRepo is the in-memory SourceRepository double (per the
// component_registry.go contract: workspace-scoped, ErrNotFound on misses).
// It mirrors the PostgreSQL store's transition semantics EXACTLY — including
// the different-verdict refusal the real store applies — through the shared
// videoapp.ReviewVerdictEqual, so a unit test can no longer pass where the
// database would refuse (delivery audit R-01: the old double skipped that
// branch and TestCreateVariantIsIdempotent passed vacuously). Goroutine-safe.
type fakeSourceRepo struct {
	mu       sync.Mutex
	sources  map[string]*ComponentSource  // key: ws|hash
	variants map[string]*ComponentVariant // key: ws|hash
}

func newFakeSourceRepo() *fakeSourceRepo {
	return &fakeSourceRepo{
		sources:  map[string]*ComponentSource{},
		variants: map[string]*ComponentVariant{},
	}
}

func (r *fakeSourceRepo) PutSource(_ context.Context, src *ComponentSource) error {
	r.mu.Lock()
	defer r.mu.Unlock()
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
	r.mu.Lock()
	defer r.mu.Unlock()
	if src, ok := r.sources[wsID+"|"+hash]; ok {
		out := *src
		return &out, nil
	}
	return nil, ErrNotFound
}

func (r *fakeSourceRepo) PutVariant(_ context.Context, v *ComponentVariant) error {
	r.mu.Lock()
	defer r.mu.Unlock()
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
// same status AND the same business verdict (ReviewVerdictEqual — timestamps
// excluded) returns the STORED row (the DB truth, not the caller's memory);
// a different verdict on a final row is refused, exactly like the database;
// a draft verdict with a report refreshes a row that is still draft.
func (r *fakeSourceRepo) ReviewAndPublish(_ context.Context, wsID, variantHash string,
	status string, review json.RawMessage, overrideReason string) (*ComponentVariant, error) {
	row, _, err := r.ReviewAndPublishApplied(context.Background(), wsID, variantHash, status, review, overrideReason)
	return row, err
}

// ReviewAndPublishApplied is the optional strength the real PostgreSQL store
// offers (videoapp.ReviewTransitionRepository): applied says whether THIS
// call moved the row — the service audits a transition exactly once by it.
func (r *fakeSourceRepo) ReviewAndPublishApplied(_ context.Context, wsID, variantHash string,
	status string, review json.RawMessage, overrideReason string) (*ComponentVariant, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, ok := r.variants[wsID+"|"+variantHash]
	if !ok {
		return nil, false, ErrNotFound
	}
	switch status {
	case VariantStatusDraft:
		// Mirrors the PostgreSQL store: a draft, or a pre-gate published row
		// (no conclusion on its report), takes the refreshed report; reviewed
		// rows are untouched.
		if len(review) > 0 && (stored.Status == VariantStatusDraft ||
			(stored.Status == VariantStatusPublished && !ReviewHasVisual(stored.Review))) {
			stored.Review = append(json.RawMessage(nil), review...)
		}
		out := *stored
		return &out, false, nil
	case VariantStatusPublished, VariantStatusRejected:
	default:
		return nil, false, errors.New("fakeSourceRepo: unknown review status " + status)
	}
	if status == VariantStatusPublished {
		// The structural half of the visual publication gate, exactly as the
		// PostgreSQL store enforces it.
		if err := ReviewAllowsPublish(review); err != nil {
			return nil, false, fmt.Errorf("fakeSourceRepo: variant %s cannot be published: %w", variantHash, err)
		}
	}
	// Mirrors the PostgreSQL statements (delivery audit r3, T3-02): every
	// transition is ONE conditional step on the row AS STORED — the mutex
	// plays the part the single UPDATE plays there — and a step whose
	// condition no longer holds is classified through the shared rule, never
	// forced. A visual conclusion only lands on a row still carrying the
	// evidence it was drawn on.
	expected, err := ReviewConclusionDigest(review)
	if err != nil {
		return nil, false, err
	}
	onDrawnEvidence := expected == "" || storedEvidenceDigest(stored.Review) == expected
	switch {
	case stored.Status == VariantStatusDraft && onDrawnEvidence:
		stored.Status = status
		stored.Review = append(json.RawMessage(nil), review...)
		stored.ReviewOverrideReason = overrideReason
	case stored.Status == VariantStatusPublished && !ReviewHasVisual(stored.Review) && onDrawnEvidence:
		// A pre-gate row (published before the visual gate, no conclusion on
		// its report) takes its first review in place — PASS annotates it,
		// FAIL rejects it — on the same automated verdict when it carries one.
		if len(stored.Review) > 0 && !ReviewAutomatedEqual(review, stored.Review) {
			return nil, false, fmt.Errorf("%w: variant %s was published with a different automated verdict; a visual conclusion cannot replace it",
				ErrReviewVerdictConflict, variantHash)
		}
		stored.Status = status
		stored.Review = append(json.RawMessage(nil), review...)
		if status == VariantStatusRejected {
			stored.ReviewOverrideReason = ""
		} else if overrideReason != "" {
			stored.ReviewOverrideReason = overrideReason
		}
	default:
		row, err := ClassifyReviewMiss(review, stored, status, overrideReason)
		return row, false, err
	}
	out := *stored
	return &out, true, nil
}

// storedEvidenceDigest is the evidence digest of a stored report ("" when it
// carries none) — what a visual conclusion must still find on the row.
func storedEvidenceDigest(raw json.RawMessage) string {
	var r ReviewReport
	if err := json.Unmarshal(raw, &r); err != nil {
		return ""
	}
	return r.EvidenceDigest
}

func (r *fakeSourceRepo) Variant(_ context.Context, wsID, id string) (*ComponentVariant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, v := range r.variants {
		if strings.HasPrefix(key, wsID+"|") && v.ID == id {
			out := *v
			return &out, nil
		}
	}
	return nil, ErrNotFound
}

func (r *fakeSourceRepo) VariantByHash(_ context.Context, wsID, hash string) (*ComponentVariant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v, ok := r.variants[wsID+"|"+hash]; ok {
		out := *v
		return &out, nil
	}
	return nil, ErrNotFound
}

// recordingAuditor captures audit calls (goroutine-safe: concurrent-replay
// tests share one).
type recordingAuditor struct {
	mu      sync.Mutex
	actions []string
}

func (a *recordingAuditor) RecordTx(_ context.Context, _ pgx.Tx, _ *string, _, _, _, _ string, _ map[string]any) error {
	return nil
}

func (a *recordingAuditor) Record(_ context.Context, wsID *string, _ string, action, _, _ string, _ map[string]any) {
	_ = wsID
	a.mu.Lock()
	defer a.mu.Unlock()
	a.actions = append(a.actions, action)
}

func (a *recordingAuditor) recorded() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.actions...)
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

func (s *noopStorageStore) List(_ context.Context, _ string) ([]storagexObject, error) {
	return nil, nil
}
func (s *noopStorageStore) Delete(_ context.Context, _ string) error         { return nil }
func (s *noopStorageStore) DeleteMulti(_ context.Context, _ ...string) error { return nil }
func (s *noopStorageStore) URL(key string) string                            { return "/" + key }
func (s *noopStorageStore) Presign(_ context.Context, key string, _ time.Duration) (string, error) {
	return "/" + key, nil
}

// newComponentService accepts any storagex.Store double: the recording-only
// noopStorageStore for the paths that never read an object back, and the
// fault-injecting fakeManifestStore for the publish-ordering paths.
func newComponentService(repo SourceRepository, compiler ComponentCompiler, store storagex.Store, audit *recordingAuditor) *ComponentService {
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

// newReviewedFixture wires the standard node-bundle content with the
// evidence reviewer double (real PNG evidence in the fake store).
func newReviewedFixture(t *testing.T, opts compiledNodeOptions, reviewer *fakeEvidenceReviewer) (*publishFixture, *fakeEvidenceReviewer) {
	t.Helper()
	f := newPortraitFixture(t, opts)
	if reviewer == nil {
		reviewer = &fakeEvidenceReviewer{store: f.store}
	}
	if reviewer.store == nil {
		reviewer.store = f.store
	}
	f.svc = newComponentService(f.repo, f.compiler, f.store, f.audit).WithReviewer(reviewer)
	return f, reviewer
}

// evidenceDigestOf reads the evidence digest off a variant row's report.
func evidenceDigestOf(t *testing.T, v *ComponentVariant) string {
	t.Helper()
	var report ReviewReport
	require.NoError(t, json.Unmarshal(v.Review, &report))
	return report.EvidenceDigest
}

// visualPass submits a passing HUMAN review bound to the variant's current
// evidence (override accepts an automated warn).
func visualPass(t *testing.T, svc *ComponentService, p *webx.Principal, v *ComponentVariant, override string) (*ComponentVariant, error) {
	t.Helper()
	return svc.SubmitVisualReview(ctxBackground(), p, v.ID, VisualReviewInput{
		Decision:       "pass",
		Note:           "looked at the contact sheet and the motion strip: layout, text and motion are as intended",
		EvidenceDigest: evidenceDigestOf(t, v),
		OverrideReason: override,
	})
}

// TestCompilePersistsSourceAndDraftWithEvidence covers the healthy compile
// lane end to end under the visual gate: source + variant rows land, the
// artifact pair is written and verified, the evidence is collected and rides
// on the report with its digest — and the row is DRAFT, because nobody has
// looked at it yet (delivery audit R-02: a compile never publishes).
func TestCompilePersistsSourceAndDraftWithEvidence(t *testing.T) {
	f, reviewer := newReviewedFixture(t, compiledNodeOptions{}, nil)

	out, err := f.create(t)
	require.NoError(t, err)
	require.True(t, f.compiler.called)
	require.NotEmpty(t, out.ID)
	require.Equal(t, f.derived.VariantHash, out.VariantHash)
	require.Equal(t, VariantStatusDraft, out.Status, "a compile leaves the row draft until a visual review lands")

	var report ReviewReport
	require.NoError(t, json.Unmarshal(out.Review, &report))
	require.Equal(t, ReviewPass, report.Status, "automated + evidence checks are clean")
	require.Nil(t, report.Visual, "no human/Agent conclusion exists yet")
	require.NotEmpty(t, report.Images)
	require.NotEmpty(t, report.EvidenceDigest)
	require.Equal(t, 1, reviewer.callCount())
	for name, key := range report.Images {
		require.True(t, strings.HasPrefix(key, ReviewEvidencePrefix(f.src.WorkspaceID, EvidenceKindVariant, out.VariantHash)),
			"evidence %s must sit under this variant's tenant prefix", name)
	}
	// The published row's artifacts AND evidence verify against the row.
	storedRow := f.storedRow(t)
	require.NoError(t, f.svc.verifyArtifacts(ctxBackground(), storedRow))
	require.NoError(t, VerifyEvidence(ctxBackground(), f.store, storedRow))
	// Nothing may publish on this report: the structural gate refuses it.
	require.Error(t, ReviewAllowsPublish(storedRow.Review))
	require.False(t, storedRow.VisuallyVerified())

	if actions := f.audit.recorded(); len(actions) != 1 || actions[0] != AuditComponentVariantCreated {
		t.Fatalf("audit actions = %v, want exactly one creation (nothing was published)", actions)
	}
}

// TestCreateVariantReviewReportLineageUsesStoredHash pins the stored-source
// lineage fix: the report sees the source identity the row carries (the
// computed hash), so a caller who omits sourceHash is not misreported as
// broken lineage.
func TestCreateVariantReviewReportLineageUsesStoredHash(t *testing.T) {
	repo := newFakeSourceRepo()
	src := nodeComponentSource()
	src.SourceHash = "" // callers may omit it — the Go derivation fills it
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	derived := variantFor(src, style, vp, 30)
	compiled := compiledNodeFor(derived, 90, compiledNodeOptions{})
	store := &fakeManifestStore{objects: map[string][]byte{}}
	svc := newComponentService(repo, &fakeComponentCompiler{compiled: compiled}, store, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}
	out, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	if err != nil {
		t.Fatalf("CreateVariant: %v", err)
	}
	if out.Status != VariantStatusDraft {
		t.Fatalf("status=%q", out.Status)
	}
	var report ReviewReport
	if err := json.Unmarshal(out.Review, &report); err != nil {
		t.Fatal(err)
	}
	if report.SourceHash == "" {
		t.Fatal("report must carry the computed source hash")
	}
	if report.SourceHash != out.SourceHash {
		t.Fatalf("report lineage hash %s must be the stored row's %s", report.SourceHash, out.SourceHash)
	}
	for _, c := range report.Checks {
		if c.Status == ReviewFail {
			t.Fatalf("clean compile must not produce FAIL checks: %+v", report.Checks)
		}
	}
}

// TestCreateVariantFailPersistsRejected: a compile whose Degraded list
// carries a non-goal capability aggregates to FAIL — the variant persists as
// REJECTED before any evidence work, the report explains why, and the caller
// gets the structured 422. Its artifacts are still written (the rejected row
// must be inspectable).
func TestCreateVariantFailPersistsRejected(t *testing.T) {
	f, reviewer := newReviewedFixture(t, compiledNodeOptions{degraded: []string{"video-playback"}}, nil)

	out, err := f.create(t)
	require.ErrorIs(t, err, ErrVariantReviewFailed)
	require.NotNil(t, out)
	require.Equal(t, VariantStatusRejected, out.Status)
	var report ReviewReport
	require.NoError(t, json.Unmarshal(out.Review, &report))
	require.Equal(t, ReviewFail, report.Status)
	require.Equal(t, VariantStatusRejected, f.storedRow(t).Status)
	require.True(t, f.store.has(f.bundleKey) && f.store.has(f.manifestKey),
		"a rejected row's artifacts must still be inspectable")
	require.Equal(t, 0, reviewer.callCount(), "a FAIL is recorded before any evidence work")
	if actions := f.audit.recorded(); len(actions) != 1 || actions[0] != AuditComponentVariantCreated {
		t.Fatalf("a rejected variant records only its creation, got %v", actions)
	}
}

// TestCreateVariantIsIdempotent covers the replay of a DRAFT row: the same
// content compiled twice is one stored identity, the second response is the
// stored row with the evidence the first compile collected (the reviewer does
// not run again), and status/review do not fork.
func TestCreateVariantIsIdempotent(t *testing.T) {
	f, reviewer := newReviewedFixture(t, compiledNodeOptions{}, nil)

	first, err := f.create(t)
	require.NoError(t, err)
	second, err := f.create(t)
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID)
	require.Equal(t, first.VariantHash, second.VariantHash)
	require.Equal(t, VariantStatusDraft, first.Status)
	require.Equal(t, string(first.Review), string(second.Review), "replay must return the STORED review (evidence included)")
	require.Equal(t, 1, reviewer.callCount(), "evidence already on the row is not photographed again")
	require.Len(t, f.repo.variants, 1)
	if actions := f.audit.recorded(); len(actions) != 1 {
		t.Fatalf("a replay must not re-audit, got %v", actions)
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

var goIRFixtureSnapshot = json.RawMessage(`{"schemaVersion":1,"meta":{"fps":30,"width":1080,"height":1920,"durationSec":3},"elements":[{"id":"tpl_cover_01_bg","type":"shape","color":"#000","x":0,"y":0,"w":1080,"h":1920,"z":0}]}`)

// compiledGoIRFor is the consistent go-ir compile double: the snapshot's
// semantic + raw hashes ARE the reported twin and the manifest document is a
// real ComponentVariantManifest agreeing with them (the sidecar is metadata,
// never a second copy of the snapshot).
func compiledGoIRFor(derived ComponentVariant, snapshot json.RawMessage) *CompiledVariant {
	semantic, err := SemanticBundleHash(snapshot)
	if err != nil {
		panic("compiledGoIRFor: " + err.Error())
	}
	raw := nodeSHA256Hex(snapshot)
	manifest, err := json.Marshal(ComponentVariantManifest{
		ManifestVersion:   ManifestVersionV1,
		ArtifactKind:      ArtifactKindGoIR,
		SourceHash:        derived.SourceHash,
		VariantHash:       derived.VariantHash,
		BundleHash:        semantic,
		BundleBytesSHA256: raw,
		Viewport:          derived.Viewport,
		FPS:               derived.FPS,
		Events:            map[string]NodeEventWindow{},
		Theme:             derived.Style.Name,
	})
	if err != nil {
		panic("compiledGoIRFor: " + err.Error())
	}
	return &CompiledVariant{
		ArtifactKind:  ArtifactKindGoIR,
		SourceHash:    derived.SourceHash,
		VariantHash:   derived.VariantHash,
		BundleHash:    semantic,
		BundleSHA256:  raw,
		BundleBytes:   append([]byte(nil), snapshot...),
		ManifestBytes: manifest,
		IRSnapshot:    append([]byte(nil), snapshot...),
		Events:        map[string]NodeEventWindow{},
		Degraded:      []string{},
	}
}

func TestCreateVariantGoIRPersistsSnapshotAndManifest(t *testing.T) {
	// P1-02: the go-ir lane persists. A compiler that returns the full
	// snapshot + hash twin must produce a row carrying the snapshot AND two
	// storage objects at the GoIRVariantKeys shapes (.ir.json + .variant.json).
	// R-01 adds: the .variant.json sidecar is a ComponentVariantManifest that
	// agrees with the row — not the IR snapshot under a second name.
	repo := newFakeSourceRepo()
	store := &fakeManifestStore{objects: map[string][]byte{}}
	snapshot := goIRFixtureSnapshot
	src := validComponentSource()
	derived := variantFor(src, midnightStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	compiled := compiledGoIRFor(derived, snapshot)
	compiler := &fakeComponentCompiler{compiled: compiled}
	svc := NewComponentService(repo, compiler, store, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}
	v, err := svc.CreateVariant(ctxBackground(), p, src, midnightStyle(),
		Viewport{Width: 1080, Height: 1920}, 30)
	if err != nil {
		t.Fatalf("go-ir CreateVariant: %v", err)
	}
	if v.Status != VariantStatusDraft {
		t.Fatalf("a clean go-ir compile leaves the row draft (nobody has looked at it), got %q", v.Status)
	}
	semantic, raw := compiled.BundleHash, compiled.BundleSHA256
	if v.ArtifactKind != ArtifactKindGoIR || v.BundleHash != semantic || v.BundleBytesSHA256 != raw {
		t.Fatalf("row identity = kind %q hashes %s/%s", v.ArtifactKind, v.BundleHash, v.BundleBytesSHA256)
	}
	irKey, manifestKey := GoIRVariantKeys(src.WorkspaceID, v.VariantHash)
	if v.BundleKey != irKey || v.ManifestKey != manifestKey {
		t.Fatalf("row keys %s/%s are not the go-ir shapes %s/%s", v.BundleKey, v.ManifestKey, irKey, manifestKey)
	}
	if stored := store.object(irKey); string(stored) != string(snapshot) {
		t.Fatalf("IR snapshot not stored verbatim at %s", irKey)
	}
	// The sidecar decodes as variant metadata and names the row's identity.
	var manifest ComponentVariantManifest
	if err := json.Unmarshal(store.object(manifestKey), &manifest); err != nil {
		t.Fatalf(".variant.json at %s is not a ComponentVariantManifest: %v", manifestKey, err)
	}
	if manifest.ArtifactKind != ArtifactKindGoIR || manifest.VariantHash != v.VariantHash ||
		manifest.BundleHash != semantic || manifest.BundleBytesSHA256 != raw {
		t.Fatalf("sidecar disagrees with the row: %+v", manifest)
	}
	if manifest.Theme != midnightStyle().Name {
		t.Fatalf("sidecar must name the theme the snapshot renders under, got %q", manifest.Theme)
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
	markVisuallyVerified(&v)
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
	markVisuallyVerified(&goIR)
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

// ---- visual review gate (delivery audit R-02) ------------------------------

// fakeEvidenceReviewer is the EvidenceReviewer double: it writes REAL PNG
// evidence for the variant into the store and returns a report bound to it —
// the shape the production GoReviewer produces. The knobs model the lanes
// that matter to the service: no evidence (capture bridge offline), an
// infrastructure failure, near-uniform captures, and an automated verdict.
type fakeEvidenceReviewer struct {
	store    *fakeManifestStore
	mu       sync.Mutex
	calls    int
	usedWS   []string
	offline  bool         // bridge missing: WARN, no images
	infraErr error        // capture failure: (nil, err) — never a verdict
	blank    bool         // near-uniform captures: WARN on the report
	status   ReviewStatus // automated verdict override ("" = the aggregate)
}

func (f *fakeEvidenceReviewer) ReviewComponent(_ context.Context, ws string, v *ComponentVariant) (*ReviewReport, error) {
	f.mu.Lock()
	f.calls++
	f.usedWS = append(f.usedWS, ws)
	f.mu.Unlock()
	if f.infraErr != nil {
		return nil, f.infraErr
	}
	checks := AggregateChecks(ComponentSource{SourceHash: v.SourceHash}, *v, nil, nil)
	report := &ReviewReport{
		SourceHash: v.SourceHash, VariantHash: v.VariantHash,
		Checks: checks, Images: map[string]string{}, ImageHashes: map[string]string{},
	}
	if f.offline {
		report.Checks = append(report.Checks, ReviewCheck{
			Code: "VISUAL_EVIDENCE_UNAVAILABLE", Status: ReviewWarn, Message: "capture bridge offline",
		})
	} else {
		prefix := ReviewEvidencePrefix(ws, EvidenceKindVariant, v.VariantHash)
		for i, name := range []string{"contact-sheet", "motion-strip", "key-00"} {
			png := fixtureEvidencePNG(uint8(30 + i*40))
			f.store.putObject(prefix+name+".png", png)
			report.Images[name] = prefix + name + ".png"
			report.ImageHashes[name] = nodeSHA256Hex(png)
		}
		report.EvidenceDigest = EvidenceDigestOf(report.Images, report.ImageHashes)
		if f.blank {
			report.Checks = append(report.Checks, ReviewCheck{
				Code: "VISUAL_EVIDENCE_BLANK", Status: ReviewWarn, Message: "every probe frame is near-uniform",
			})
		}
	}
	if f.status != "" {
		report.Status = f.status
	} else {
		report.Status = AggregateStatus(report.Checks)
	}
	report.CreatedAt = time.Now()
	return report, nil
}

func (f *fakeEvidenceReviewer) ReviewScene(context.Context, string, string, *IR, *SceneSpec) (*ReviewReport, error) {
	return nil, errors.New("fakeEvidenceReviewer: scene lane not used here")
}

func (f *fakeEvidenceReviewer) ReviewRender(context.Context, string, string, string, float64) (*ReviewReport, error) {
	return nil, errors.New("fakeEvidenceReviewer: render lane not used here")
}

func (f *fakeEvidenceReviewer) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeEvidenceReviewer) workspaces() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.usedWS...)
}

// TestVisualReviewPublishesBoundToEvidence is the gate's happy path: the
// compile leaves a draft with evidence; a human conclusion bound to that
// evidence publishes the row, the conclusion (who, when, what was seen, on
// which digest) is on the stored report, and the audit names the transition.
func TestVisualReviewPublishesBoundToEvidence(t *testing.T) {
	f, reviewer := newReviewedFixture(t, compiledNodeOptions{}, nil)
	draft, err := f.create(t)
	require.NoError(t, err)
	require.Equal(t, VariantStatusDraft, draft.Status)
	require.Equal(t, []string{f.src.WorkspaceID}, reviewer.workspaces(), "the reviewer is told the workspace explicitly")

	published, err := visualPass(t, f.svc, f.p, draft, "")
	require.NoError(t, err)
	require.Equal(t, draft.ID, published.ID)
	require.Equal(t, VariantStatusPublished, published.Status)

	var report ReviewReport
	require.NoError(t, json.Unmarshal(published.Review, &report))
	require.NotNil(t, report.Visual)
	require.Equal(t, ReviewPass, report.Visual.Decision)
	require.Equal(t, VisualReviewerHuman, report.Visual.Reviewer)
	require.Equal(t, f.p.UserID, report.Visual.Actor)
	require.NotEmpty(t, report.Visual.Note)
	require.Equal(t, report.EvidenceDigest, report.Visual.EvidenceDigest)
	require.Equal(t, evidenceDigestOf(t, draft), report.EvidenceDigest, "publishing never re-collects the evidence")
	require.NoError(t, ReviewAllowsPublish(published.Review))
	require.True(t, published.VisuallyVerified())

	stored := f.storedRow(t)
	require.Equal(t, VariantStatusPublished, stored.Status)
	require.NoError(t, VerifyEvidence(ctxBackground(), f.store, stored))
	require.Equal(t, []string{AuditComponentVariantCreated, AuditComponentVariantPublished}, f.audit.recorded())
}

// TestVisualReviewRefusesStaleDigest: a conclusion drawn on OTHER evidence
// (the digest does not match the row's) is refused and changes nothing.
func TestVisualReviewRefusesStaleDigest(t *testing.T) {
	f, _ := newReviewedFixture(t, compiledNodeOptions{}, nil)
	draft, err := f.create(t)
	require.NoError(t, err)

	_, err = f.svc.SubmitVisualReview(ctxBackground(), f.p, draft.ID, VisualReviewInput{
		Decision: "pass", Note: "looked", EvidenceDigest: remediationNodeHash,
	})
	require.ErrorIs(t, err, ErrReviewEvidenceStale)
	var we *webx.Error
	require.True(t, errors.As(err, &we) && we.Status == 409, "stale evidence is a conflict: %v", err)
	require.Equal(t, VariantStatusDraft, f.storedRow(t).Status)
	require.Equal(t, []string{AuditComponentVariantCreated}, f.audit.recorded())
}

// TestVisualReviewFailsClosedOnMissingEvidence: with the capture bridge
// offline the compile says so and leaves a draft WITHOUT evidence; no
// conclusion — and no override reason — can publish it.
func TestVisualReviewFailsClosedOnMissingEvidence(t *testing.T) {
	f, _ := newReviewedFixture(t, compiledNodeOptions{}, &fakeEvidenceReviewer{offline: true})
	draft, err := f.create(t)
	require.NoError(t, err)
	require.Equal(t, VariantStatusDraft, draft.Status)
	var report ReviewReport
	require.NoError(t, json.Unmarshal(draft.Review, &report))
	require.Empty(t, report.Images)
	require.Equal(t, ReviewWarn, report.Status)

	_, err = f.svc.SubmitVisualReview(ctxBackground(), f.p, draft.ID, VisualReviewInput{
		Decision: "pass", Note: "looks fine", OverrideReason: "accept the risk",
	})
	require.ErrorIs(t, err, ErrReviewEvidenceMissing)
	var we *webx.Error
	require.True(t, errors.As(err, &we) && we.Status == 422, "missing evidence is a 422: %v", err)
	require.Equal(t, VariantStatusDraft, f.storedRow(t).Status)

	// Without a reviewer at all the compile says the same thing.
	bare := newPortraitFixture(t, compiledNodeOptions{})
	bare.svc = newComponentService(bare.repo, bare.compiler, bare.store, bare.audit) // no reviewer wired
	out, err := bare.create(t)
	require.NoError(t, err)
	require.Equal(t, VariantStatusDraft, out.Status)
	require.Contains(t, string(out.Review), "VISUAL_EVIDENCE_UNAVAILABLE")
	_, err = bare.svc.SubmitVisualReview(ctxBackground(), bare.p, out.ID, VisualReviewInput{Decision: "pass", Note: "looks fine"})
	require.ErrorIs(t, err, ErrReviewEvidenceMissing)
}

// TestRefreshEvidenceRecollectsForADraft: the bridge comes back; a draft's
// evidence is collected on request and the row becomes reviewable.
func TestRefreshEvidenceRecollectsForADraft(t *testing.T) {
	f, reviewer := newReviewedFixture(t, compiledNodeOptions{}, &fakeEvidenceReviewer{offline: true})
	draft, err := f.create(t)
	require.NoError(t, err)
	require.Empty(t, mustReportOf(t, draft).Images)

	reviewer.offline = false
	refreshed, err := f.svc.RefreshEvidence(ctxBackground(), f.p, draft.ID)
	require.NoError(t, err)
	require.Equal(t, VariantStatusDraft, refreshed.Status)
	require.NotEmpty(t, mustReportOf(t, refreshed).Images)
	require.NoError(t, VerifyEvidence(ctxBackground(), f.store, refreshed))

	published, err := visualPass(t, f.svc, f.p, refreshed, "")
	require.NoError(t, err)
	require.Equal(t, VariantStatusPublished, published.Status)

	// A final row's evidence is immutable.
	_, err = f.svc.RefreshEvidence(ctxBackground(), f.p, published.ID)
	require.Error(t, err)
	require.Equal(t, VariantStatusPublished, f.storedRow(t).Status)
}

func mustReportOf(t *testing.T, v *ComponentVariant) *ReviewReport {
	t.Helper()
	var report ReviewReport
	require.NoError(t, json.Unmarshal(v.Review, &report))
	return &report
}

// TestVisualReviewFailRejects: a failing conclusion rejects the row with its
// note on the report; the verdict is final (a later pass is refused).
func TestVisualReviewFailRejects(t *testing.T) {
	f, _ := newReviewedFixture(t, compiledNodeOptions{}, nil)
	draft, err := f.create(t)
	require.NoError(t, err)

	rejected, err := f.svc.SubmitVisualReview(ctxBackground(), f.p, draft.ID, VisualReviewInput{
		Decision: "fail", Note: "the title overflows the safe area on the last frame",
		EvidenceDigest: evidenceDigestOf(t, draft), Reviewer: "agent",
	})
	require.ErrorIs(t, err, ErrVariantReviewFailed)
	require.Equal(t, VariantStatusRejected, rejected.Status)
	var report ReviewReport
	require.NoError(t, json.Unmarshal(rejected.Review, &report))
	require.NotNil(t, report.Visual)
	require.Equal(t, ReviewFail, report.Visual.Decision)
	require.Equal(t, VisualReviewerAgent, report.Visual.Reviewer)
	require.Contains(t, report.Visual.Note, "overflows the safe area")
	require.Equal(t, []string{AuditComponentVariantCreated, AuditComponentVariantRejected}, f.audit.recorded())

	_, err = visualPass(t, f.svc, f.p, rejected, "")
	require.ErrorIs(t, err, ErrVariantAlreadyReviewed)
	require.Equal(t, VariantStatusRejected, f.storedRow(t).Status)
}

// TestVisualReviewWarnRequiresOverrideReason: an automated WARN publishes
// only with a written reason, given WITH the conclusion that accepts it; the
// reason is persisted next to the report.
func TestVisualReviewWarnRequiresOverrideReason(t *testing.T) {
	f, _ := newReviewedFixture(t, compiledNodeOptions{degraded: []string{"fonts.subset"}}, nil)
	draft, err := f.create(t)
	require.NoError(t, err)
	require.Equal(t, ReviewWarn, mustReportOf(t, draft).Status)

	_, err = visualPass(t, f.svc, f.p, draft, "")
	require.Error(t, err)
	var we *webx.Error
	require.True(t, errors.As(err, &we) && we.Code == "E_VIDEO_REVIEW_OVERRIDE_REQUIRED", "want the override-required refusal, got %v", err)
	require.Equal(t, VariantStatusDraft, f.storedRow(t).Status)

	published, err := visualPass(t, f.svc, f.p, draft, "subset degradation accepted for this campaign")
	require.NoError(t, err)
	require.Equal(t, VariantStatusPublished, published.Status)
	require.Equal(t, "subset degradation accepted for this campaign", published.ReviewOverrideReason)
	require.Equal(t, "subset degradation accepted for this campaign", f.storedRow(t).ReviewOverrideReason)
}

// TestVisualReviewCannotRescueAutomatedFail: a FAIL recorded at compile is
// final before anyone can look — no conclusion overrides it.
func TestVisualReviewCannotRescueAutomatedFail(t *testing.T) {
	f, _ := newReviewedFixture(t, compiledNodeOptions{degraded: []string{"video-playback"}}, nil)
	rejected, err := f.create(t)
	require.ErrorIs(t, err, ErrVariantReviewFailed)
	_, err = visualPass(t, f.svc, f.p, rejected, "please")
	require.ErrorIs(t, err, ErrVariantAlreadyReviewed)
	require.Equal(t, VariantStatusRejected, f.storedRow(t).Status)
}

// TestVisualReviewInputValidation pins the written-conclusion contract.
func TestVisualReviewInputValidation(t *testing.T) {
	f, _ := newReviewedFixture(t, compiledNodeOptions{}, nil)
	draft, err := f.create(t)
	require.NoError(t, err)
	digest := evidenceDigestOf(t, draft)
	cases := map[string]VisualReviewInput{
		"warn is not a conclusion": {Decision: "warn", Note: "meh", EvidenceDigest: digest},
		"no decision":              {Decision: "", Note: "looked", EvidenceDigest: digest},
		"empty note":               {Decision: "pass", Note: "   ", EvidenceDigest: digest},
		"no digest":                {Decision: "pass", Note: "looked", EvidenceDigest: ""},
		"malformed digest":         {Decision: "pass", Note: "looked", EvidenceDigest: "deadbeef"},
		"unknown reviewer":         {Decision: "pass", Note: "looked", EvidenceDigest: digest, Reviewer: "robot"},
		"note too long":            {Decision: "pass", Note: strings.Repeat("长", maxReviewNoteRunes+1), EvidenceDigest: digest},
	}
	for name, in := range cases {
		_, err := f.svc.SubmitVisualReview(ctxBackground(), f.p, draft.ID, in)
		require.Error(t, err, name)
		var we *webx.Error
		require.True(t, errors.As(err, &we) && we.Code == "E_VIDEO_REVIEW_INVALID", "%s: want E_VIDEO_REVIEW_INVALID, got %v", name, err)
	}
	require.Equal(t, VariantStatusDraft, f.storedRow(t).Status, "an invalid submission changes nothing")

	// Defaults and normalization: PASS + surrounding whitespace + no reviewer.
	published, err := f.svc.SubmitVisualReview(ctxBackground(), f.p, draft.ID, VisualReviewInput{
		Decision: " PASS ", Note: "  fine  ", EvidenceDigest: "  " + digest + " ",
	})
	require.NoError(t, err)
	require.Equal(t, VariantStatusPublished, published.Status)
	report := mustReportOf(t, published)
	require.Equal(t, "fine", report.Visual.Note)
	require.Equal(t, VisualReviewerHuman, report.Visual.Reviewer)
}

// TestVisualReviewVerifiesEvidenceBytes: the conclusion must be about
// evidence that is still whole — substituted, damaged, undecodable or
// vanished images refuse the review.
func TestVisualReviewVerifiesEvidenceBytes(t *testing.T) {
	damage := map[string]func(f *publishFixture, v *ComponentVariant){
		"object deleted": func(f *publishFixture, v *ComponentVariant) {
			f.store.drop(mustReportOf(t, v).Images["contact-sheet"])
		},
		"bytes substituted": func(f *publishFixture, v *ComponentVariant) {
			f.store.putObject(mustReportOf(t, v).Images["motion-strip"], fixtureEvidencePNG(200))
		},
		"not a png": func(f *publishFixture, v *ComponentVariant) {
			f.store.putObject(mustReportOf(t, v).Images["key-00"], []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
		},
	}
	for name, apply := range damage {
		t.Run(name, func(t *testing.T) {
			f, _ := newReviewedFixture(t, compiledNodeOptions{}, nil)
			draft, err := f.create(t)
			require.NoError(t, err)
			apply(f, draft)
			_, err = visualPass(t, f.svc, f.p, draft, "")
			require.Error(t, err)
			require.NotErrorIs(t, err, ErrReviewEvidenceStale, "damaged evidence is not a stale-digest conflict: %v", err)
			require.Equal(t, VariantStatusDraft, f.storedRow(t).Status)
		})
	}
}

// TestVisualReviewTenantIsolation: a foreign variant id is a miss — no
// state change, no evidence read.
func TestVisualReviewTenantIsolation(t *testing.T) {
	f, _ := newReviewedFixture(t, compiledNodeOptions{}, nil)
	draft, err := f.create(t)
	require.NoError(t, err)
	alien := &webx.Principal{UserID: "u2", WorkspaceID: "ws-other"}
	_, reviewErr := f.svc.SubmitVisualReview(ctxBackground(), alien, draft.ID, VisualReviewInput{
		Decision: "fail", Note: "sabotage", EvidenceDigest: evidenceDigestOf(t, draft)})
	_, evidenceErr := f.svc.VariantEvidence(ctxBackground(), alien, draft.ID)
	_, getErr := f.svc.GetVariant(ctxBackground(), alien, draft.ID)
	for _, err := range []error{reviewErr, evidenceErr, getErr} {
		require.ErrorIs(t, err, ErrVariantNotFound)
	}
	require.Equal(t, VariantStatusDraft, f.storedRow(t).Status)
}

// TestReviewerInfrastructureFailureKeepsDraft: a capture failure is an
// error, not a verdict — the row stays draft with its artifacts whole, and
// the retry collects the evidence.
func TestReviewerInfrastructureFailureKeepsDraft(t *testing.T) {
	f, reviewer := newReviewedFixture(t, compiledNodeOptions{}, nil)
	reviewer.infraErr = context.DeadlineExceeded
	_, err := f.create(t)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	row := f.storedRow(t)
	require.Equal(t, VariantStatusDraft, row.Status)
	require.NoError(t, f.svc.verifyArtifacts(ctxBackground(), row), "the artifacts were verified before the capture ran")

	reviewer.infraErr = nil
	draft, err := f.create(t)
	require.NoError(t, err)
	require.NotEmpty(t, mustReportOf(t, draft).Images)
	require.Equal(t, []string{AuditComponentVariantCreated}, f.audit.recorded())
}

// TestPreGatePublishedRowIsUnusableUntilReviewed: a row published before the
// gate existed (no visual verdict) is not embeddable and not available; a
// passing review on freshly collected evidence makes it usable; a failing
// one rejects it.
func TestPreGatePublishedRowIsUnusableUntilReviewed(t *testing.T) {
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	// A pre-gate row the way the pipeline leaves a real one: a VERIFIED
	// artifact pair in storage (a visual PASS re-verifies it — delivery audit
	// r3, T3-01 — so the stand-in fixture hashes no longer carry this test),
	// status published, and a report nobody ever concluded on.
	f := newPublishFixture(t, Viewport{Width: 960, Height: 540}, compiledNodeOptions{
		events: map[string]NodeEventWindow{"enter": {Start: 0, End: 12}},
	})
	svc := f.svc.WithProjectMutator(pr)
	reviewer := f.reviewer
	owner := f.p
	draft, err := f.create(t)
	require.NoError(t, err)
	preGate := *draft
	preGate.Status = VariantStatusPublished
	preGate.Review = nil // published by a pre-gate compile: nobody ever looked
	storeVariants(f.repo, preGate)
	legacy := f.storedRow(t)

	require.False(t, legacy.VisuallyVerified())
	_, err = svc.Replace(ctxBackground(), owner, "project", "hero", legacy.ID, intp(4))
	require.ErrorIs(t, err, ErrVariantNotVisuallyVerified)
	require.Zero(t, pr.mutated)

	// A pre-gate row has no evidence: it is collected by its own step (no
	// status change), the reviewer looks, and only then concludes.
	row, err := svc.GetVariant(ctxBackground(), owner, legacy.ID)
	require.NoError(t, err)
	_, err = svc.SubmitVisualReview(ctxBackground(), owner, legacy.ID, VisualReviewInput{
		Decision: "pass", Note: "looks fine", EvidenceDigest: remediationNodeHash})
	require.ErrorIs(t, err, ErrReviewEvidenceMissing, "nobody may conclude before the evidence exists")
	row, err = svc.RefreshEvidence(ctxBackground(), owner, legacy.ID)
	require.NoError(t, err)
	require.Equal(t, VariantStatusPublished, row.Status, "collecting evidence changes no status")
	require.False(t, row.VisuallyVerified())
	require.NotEmpty(t, mustReportOf(t, row).Images)
	published, err := visualPass(t, svc, owner, row, "")
	require.NoError(t, err)
	require.Equal(t, VariantStatusPublished, published.Status)
	require.True(t, published.VisuallyVerified())
	// Photographed twice: once by the compile (evidence the pre-gate row
	// never had — it went with the report), once by the explicit refresh. The
	// conclusion itself never brings evidence into existence.
	require.Equal(t, 2, reviewer.callCount())

	if _, err := svc.Replace(ctxBackground(), owner, "project", "hero", legacy.ID, intp(4)); err != nil {
		t.Fatalf("replace after the visual review: %v", err)
	}

	// A pre-gate row that FAILS its look is rejected (staying published after
	// a failing look is the hole the gate closes).
	legacy2 := publishedNodeVariant("legacy-fail")
	legacy2.Review = nil
	storeVariants(f.repo, legacy2)
	f.store.putManifest(legacy2.ManifestKey, legacy2.WorkspaceID, legacy2.BundleHash, 90, 30, legacy2.Viewport, legacy2.Events)
	row2, err := svc.RefreshEvidence(ctxBackground(), owner, legacy2.ID)
	require.NoError(t, err)
	rejected, err := svc.SubmitVisualReview(ctxBackground(), owner, legacy2.ID, VisualReviewInput{
		Decision: "fail", Note: "broken layout", EvidenceDigest: evidenceDigestOf(t, row2),
	})
	require.ErrorIs(t, err, ErrVariantReviewFailed)
	require.Equal(t, VariantStatusRejected, rejected.Status)
}

// TestReplaceGatesOnVisualReview: the embed gate refuses an unreviewed
// published row even though its status says published.
func TestReplaceGatesOnVisualReview(t *testing.T) {
	unreviewed := publishedNodeVariant("unreviewed")
	unreviewed.Review = nil
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	svc, repo, store, _ := newComponentServiceWithVariants(pr, unreviewed)
	storeVariants(repo, unreviewed)
	store.putManifest(unreviewed.ManifestKey, unreviewed.WorkspaceID, unreviewed.BundleHash, 90, 30, unreviewed.Viewport, unreviewed.Events)
	owner := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}
	_, err := svc.Replace(ctxBackground(), owner, "project", "hero", unreviewed.ID, intp(4))
	require.ErrorIs(t, err, ErrVariantNotVisuallyVerified)
	require.Zero(t, pr.mutated)
}

// TestVariantEvidenceReturnsVerifiedImages: the review surfaces get exactly
// the images the gate verifies.
func TestVariantEvidenceReturnsVerifiedImages(t *testing.T) {
	f, _ := newReviewedFixture(t, compiledNodeOptions{}, nil)
	draft, err := f.create(t)
	require.NoError(t, err)
	images, err := f.svc.VariantEvidence(ctxBackground(), f.p, draft.ID)
	require.NoError(t, err)
	require.NotEmpty(t, images)
	for _, img := range images {
		require.NotEmpty(t, img.PNG)
		require.Equal(t, nodeSHA256Hex(img.PNG), img.SHA256)
		require.Equal(t, EvidenceKindVariant, func() string { _, kind, _, _ := EvidenceOwner(img.Key); return kind }())
	}
}

// TestVisualReviewResubmissionIsIdempotent: submitting the very same
// conclusion again (double click, retry, concurrent reviewers agreeing)
// returns the stored row; a DIFFERENT conclusion is the conflict.
func TestVisualReviewResubmissionIsIdempotent(t *testing.T) {
	f, _ := newReviewedFixture(t, compiledNodeOptions{}, nil)
	draft, err := f.create(t)
	require.NoError(t, err)

	first, err := visualPass(t, f.svc, f.p, draft, "")
	require.NoError(t, err)
	again, err := visualPass(t, f.svc, f.p, draft, "")
	require.NoError(t, err, "the same conclusion resubmitted is a replay, not a conflict")
	require.Equal(t, first.ID, again.ID)
	require.Equal(t, string(first.Review), string(again.Review), "the first conclusion's timestamp is kept")
	require.Equal(t, []string{AuditComponentVariantCreated, AuditComponentVariantPublished}, f.audit.recorded())

	_, err = f.svc.SubmitVisualReview(ctxBackground(), f.p, draft.ID, VisualReviewInput{
		Decision: "pass", Note: "a different observation", EvidenceDigest: evidenceDigestOf(t, first),
	})
	require.ErrorIs(t, err, ErrVariantAlreadyReviewed, "a different conclusion is a conflict")
}
