package videoapp

// Component variant publication, replay and repair (delivery audits R-01 and
// R-02), pinned on the service doubles. The PostgreSQL twins of these
// scenarios live in adapters/components (service_publish_db_test.go); this
// file pins the SERVICE's own decisions:
//
//   - a row may only leave draft after its artifact pair is written AND read
//     back verified — a storage failure leaves a DRAFT row, never published;
//   - a retry of the same content reuses the row, re-writes the objects and
//     re-collects the evidence — without forking identity or re-auditing
//     creation;
//   - a compile never publishes: the evidence reviewer photographs the row
//     and SubmitVisualReview (component_service_test.go) is the only publish
//     lane. Here the fixture publishes through visualPass to reach the
//     final-row lanes;
//   - a final row (published / rejected) never changes verdict: its replay
//     only repairs the objects, from a recompile that must agree with the row;
//   - "same verdict" ignores timestamps (ReviewVerdictEqual);
//   - concurrent compiles of one content converge on one identity and one
//     evidence set.

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/require"
)

// publishFixture is one wired component service with its doubles, set up for
// the standard node-bundle content (nodeComponentSource × midnightStyle ×
// the caller's viewport @30), evidence reviewer included.
type publishFixture struct {
	repo     *fakeSourceRepo
	compiler *fakeComponentCompiler
	store    *fakeManifestStore
	reviewer *fakeEvidenceReviewer
	audit    *recordingAuditor
	svc      *ComponentService
	p        *webx.Principal
	src      ComponentSource
	style    StyleProfile
	vp       Viewport
	derived  ComponentVariant
	// manifestKey / bundleKey are the REAL storage keys of the compiled pair
	// (the node-bundle lane derives them from the compile's bundle hash —
	// DeriveVariant leaves them empty, so damage scenarios must use these).
	manifestKey string
	bundleKey   string
}

func newPublishFixture(t *testing.T, vp Viewport, opts compiledNodeOptions) *publishFixture {
	t.Helper()
	f := &publishFixture{
		repo:  newFakeSourceRepo(),
		store: &fakeManifestStore{objects: map[string][]byte{}},
		audit: &recordingAuditor{},
		src:   nodeComponentSource(),
		style: midnightStyle(),
		vp:    vp,
	}
	f.derived = variantFor(f.src, f.style, f.vp, 30)
	f.compiler = &fakeComponentCompiler{compiled: compiledNodeFor(f.derived, 90, opts)}
	f.manifestKey, f.bundleKey = NodeBundleKeys(f.src.WorkspaceID, f.compiler.compiled.BundleHash)
	f.reviewer = &fakeEvidenceReviewer{store: f.store}
	f.svc = newComponentService(f.repo, f.compiler, f.store, f.audit).WithReviewer(f.reviewer)
	f.p = &webx.Principal{UserID: "u1", WorkspaceID: f.src.WorkspaceID}
	return f
}

func newPortraitFixture(t *testing.T, opts compiledNodeOptions) *publishFixture {
	t.Helper()
	return newPublishFixture(t, Viewport{Width: 1080, Height: 1920}, opts)
}

func (f *publishFixture) create(t *testing.T) (*ComponentVariant, error) {
	t.Helper()
	return f.svc.CreateVariant(ctxBackground(), f.p, f.src, f.style, f.vp, 30)
}

// storedRow re-reads the fixture identity's row from the repository.
func (f *publishFixture) storedRow(t *testing.T) *ComponentVariant {
	t.Helper()
	row, err := f.repo.VariantByHash(ctxBackground(), f.src.WorkspaceID, f.derived.VariantHash)
	require.NoError(t, err)
	return row
}

// publish compiles (or replays) the fixture content and passes its visual
// review — the way a row reaches `published` since the visual gate.
func (f *publishFixture) publish(t *testing.T) *ComponentVariant {
	t.Helper()
	draft, err := f.create(t)
	require.NoError(t, err)
	published, err := visualPass(t, f.svc, f.p, draft, "")
	require.NoError(t, err)
	require.Equal(t, VariantStatusPublished, published.Status)
	return published
}

// TestCreateVariantStorageFailureLeavesDraft is THE R-01 regression: when the
// object store fails, the variant row must stay draft — the old order
// published first and the retry could never repair the missing objects. The
// retry of the same content then writes the objects, collects the evidence
// and leaves a reviewable draft without forking identity.
func TestCreateVariantStorageFailureLeavesDraft(t *testing.T) {
	cases := []struct {
		name        string
		suffix      string // every Put whose key ends with this fails
		wantObjects int    // objects that landed before the failure
	}{
		{"bundle write fails", ".bundle.json", 0},
		{"manifest write fails", ".manifest.json", 1},
		{"storage always fails", ".json", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPortraitFixture(t, compiledNodeOptions{})
			f.store.failForever(tc.suffix, errors.New("disk full"))

			out, err := f.create(t)
			require.Error(t, err, "a failed artifact write must surface")
			require.NotErrorIs(t, err, ErrVariantReviewFailed, "the compile's automated verdict was PASS")
			require.Contains(t, err.Error(), "disk full")
			require.Nil(t, out)
			row := f.storedRow(t)
			require.Equal(t, VariantStatusDraft, row.Status, "a storage failure must never leave a published row")
			require.Len(t, f.store.objects, tc.wantObjects)
			require.Error(t, f.svc.verifyArtifacts(ctxBackground(), row), "an incomplete pair must not verify")
			require.Equal(t, 0, f.reviewer.callCount(), "nothing is photographed before the artifacts verify")
			require.Equal(t, []string{AuditComponentVariantCreated}, f.audit.recorded(),
				"the draft row is real: its creation is on record, nothing was published")

			// Recovery: the same content retried after the outage heals.
			f.store.heal()
			out2, err := f.create(t)
			require.NoError(t, err)
			require.Equal(t, VariantStatusDraft, out2.Status)
			require.Equal(t, row.ID, out2.ID, "the retry must reuse the draft row, not fork an identity")
			require.Len(t, f.repo.variants, 1)
			require.NoError(t, f.svc.verifyArtifacts(ctxBackground(), f.storedRow(t)))
			require.NoError(t, VerifyEvidence(ctxBackground(), f.store, f.storedRow(t)), "the retry collects the evidence")
			require.Equal(t, 2, f.compiler.callCount(), "a draft row is not final: the retry recompiles")
			require.Equal(t, []string{AuditComponentVariantCreated}, f.audit.recorded())
		})
	}
}

// TestCreateVariantReplayRepairsDamagedObjects: a published row whose objects
// vanished or were corrupted is repaired by the next compile of the same
// content — the stored verdict is reused byte for byte, nothing is re-audited,
// and the repaired bytes are exactly the compile's (the identity is
// content-derived, so the repaired objects are the row's own).
func TestCreateVariantReplayRepairsDamagedObjects(t *testing.T) {
	tamperedBundle := []byte(`{"artifact":{"protocol":"9"},"evil":true}`)
	damage := map[string]func(f *publishFixture){
		"manifest missing":  func(f *publishFixture) { f.store.drop(f.manifestKey) },
		"bundle missing":    func(f *publishFixture) { f.store.drop(f.bundleKey) },
		"both missing":      func(f *publishFixture) { f.store.drop(f.manifestKey); f.store.drop(f.bundleKey) },
		"manifest tampered": func(f *publishFixture) { f.store.putObject(f.manifestKey, []byte(`{"manifestVersion":"1"}`)) },
		"manifest substituted": func(f *publishFixture) {
			other := nodeManifestJSON(f.manifestKey, f.src.WorkspaceID, remediationNodeHash, remediationNodeHash, 90, 30, f.vp, nil)
			f.store.putObject(f.manifestKey, other)
		},
		"bundle tampered": func(f *publishFixture) { f.store.putObject(f.bundleKey, tamperedBundle) },
	}
	for name, apply := range damage {
		t.Run(name, func(t *testing.T) {
			f := newPortraitFixture(t, compiledNodeOptions{})
			first := f.publish(t)
			derived := f.storedRow(t)
			require.Equal(t, 1, f.compiler.callCount())

			apply(f)
			require.Error(t, f.svc.verifyArtifacts(ctxBackground(), derived), "the damage must be detected")

			second, err := f.create(t)
			require.NoError(t, err)
			require.Equal(t, first.ID, second.ID)
			require.Equal(t, VariantStatusPublished, second.Status)
			require.Equal(t, string(first.Review), string(second.Review), "the stored verdict is reused byte for byte")
			require.Equal(t, 2, f.compiler.callCount(), "damaged objects force a recompile for their bytes")
			require.Equal(t, f.compiler.compiled.BundleBytes, f.store.object(f.bundleKey), "the bundle is the compile's own bytes")
			require.Equal(t, f.compiler.compiled.ManifestBytes, f.store.object(f.manifestKey), "the manifest is the compile's own bytes")
			require.NoError(t, f.svc.verifyArtifacts(ctxBackground(), f.storedRow(t)), "the repair restores a verifiable pair")
			require.Equal(t, []string{AuditComponentVariantCreated, AuditComponentVariantPublished}, f.audit.recorded(),
				"a repair changes no state: nothing new to audit")
		})
	}
}

// TestCreateVariantReplayIntactDoesNotCompile: the replay probe of an intact
// published row reads the objects and returns the row — no compiler run, no
// second look at the evidence.
func TestCreateVariantReplayIntactDoesNotCompile(t *testing.T) {
	f := newPortraitFixture(t, compiledNodeOptions{})
	first := f.publish(t)
	second, err := f.create(t)
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID)
	require.Equal(t, string(first.Review), string(second.Review))
	require.Equal(t, 1, f.compiler.callCount())
	require.Equal(t, 1, f.reviewer.callCount())
}

// TestCreateVariantReplayRefusesNonDeterministicRecompile: the repair lane
// recompiles FOR BYTES. A recompile that reports another identity, or bytes
// that do not hash to the row's recorded twin, is refused and the stored
// objects are left exactly as they were (never overwritten with something the
// row does not describe).
func TestCreateVariantReplayRefusesNonDeterministicRecompile(t *testing.T) {
	tampered := []byte(`{"artifact":{"protocol":"9"},"evil":true}`)

	t.Run("identity drifted", func(t *testing.T) {
		f := newPortraitFixture(t, compiledNodeOptions{})
		f.publish(t)
		f.store.putObject(f.bundleKey, tampered)
		f.compiler.onCall = func(int) (*CompiledVariant, error) {
			other := *f.compiler.compiled
			other.VariantHash = remediationNodeHash
			return &other, nil
		}
		_, err := f.create(t)
		require.Error(t, err)
		require.Contains(t, err.Error(), "not deterministic")
		require.Equal(t, tampered, f.store.object(f.bundleKey), "stored objects left untouched")
	})

	t.Run("bytes drifted", func(t *testing.T) {
		f := newPortraitFixture(t, compiledNodeOptions{})
		f.publish(t)
		f.store.putObject(f.bundleKey, tampered)
		// Same identity, different bundle bytes: the compile is "for" this
		// variant but the bytes no longer hash to the row's twin.
		driftedBundle := []byte(`{"artifact":{"protocol":"9"},"drift":1}}`)
		f.compiler.onCall = func(int) (*CompiledVariant, error) {
			other := compiledNodeFor(f.derived, 90, compiledNodeOptions{bundle: driftedBundle})
			other.VariantHash = f.derived.VariantHash
			return other, nil
		}
		_, err := f.create(t)
		require.Error(t, err)
		require.Contains(t, err.Error(), "disagrees with variant")
		require.Contains(t, err.Error(), "stored objects left untouched")
		require.Equal(t, tampered, f.store.object(f.bundleKey), "stored objects left untouched")
	})

	t.Run("repair write fails again", func(t *testing.T) {
		f := newPortraitFixture(t, compiledNodeOptions{})
		f.publish(t)
		f.store.drop(f.bundleKey)
		f.store.failForever(".bundle.json", errors.New("still down"))
		_, err := f.create(t)
		require.Error(t, err)
		require.Contains(t, err.Error(), f.derived.VariantHash, "the error names the unusable variant")
		require.Contains(t, err.Error(), "still down")
		require.False(t, f.store.has(f.bundleKey))
	})
}

// TestCreateVariantFailRecordedBeforeArtifacts: a FAIL needs no artifacts, so
// its rejection is recorded BEFORE any storage work — a storage outage can
// never leave a FAIL looking reviewable. The rejected row's replay still
// writes the diagnostic objects and keeps answering the review sentinel.
func TestCreateVariantFailRecordedBeforeArtifacts(t *testing.T) {
	f := newPortraitFixture(t, compiledNodeOptions{degraded: []string{"video-playback"}})
	f.store.failForever(".manifest.json", errors.New("disk full"))

	out, err := f.create(t)
	require.ErrorIs(t, err, ErrVariantReviewFailed)
	require.Contains(t, err.Error(), "artifacts not persisted")
	require.Equal(t, VariantStatusRejected, out.Status)
	require.Equal(t, VariantStatusRejected, f.storedRow(t).Status)
	require.Equal(t, []string{AuditComponentVariantCreated}, f.audit.recorded())

	// Replay of the rejected row: the verdict is immutable, the diagnostics
	// objects are repaired, the caller still gets the review sentinel.
	f.store.heal()
	again, err := f.create(t)
	require.ErrorIs(t, err, ErrVariantReviewFailed)
	require.Equal(t, out.ID, again.ID)
	require.Equal(t, VariantStatusRejected, again.Status)
	require.Equal(t, string(out.Review), string(again.Review))
	require.NoError(t, f.svc.verifyArtifacts(ctxBackground(), f.storedRow(t)))
	require.Equal(t, []string{AuditComponentVariantCreated}, f.audit.recorded())
}

// TestCreateVariantGoIRStorageFailureLeavesDraft: the go-ir lane follows the
// same order — snapshot + sidecar verified before anything is photographed.
func TestCreateVariantGoIRStorageFailureLeavesDraft(t *testing.T) {
	repo := newFakeSourceRepo()
	store := &fakeManifestStore{objects: map[string][]byte{}}
	audit := &recordingAuditor{}
	src := validComponentSource()
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	derived := variantFor(src, style, vp, 30)
	compiler := &fakeComponentCompiler{compiled: compiledGoIRFor(derived, goIRFixtureSnapshot)}
	reviewer := &fakeEvidenceReviewer{store: store}
	svc := newComponentService(repo, compiler, store, audit).WithReviewer(reviewer)
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}
	irKey, manifestKey := GoIRVariantKeys(src.WorkspaceID, derived.VariantHash)

	store.failForever(".ir.json", errors.New("disk full"))
	out, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	require.Error(t, err)
	require.Nil(t, out)
	row, err := repo.VariantByHash(ctxBackground(), src.WorkspaceID, derived.VariantHash)
	require.NoError(t, err)
	require.Equal(t, VariantStatusDraft, row.Status)
	require.Equal(t, []string{AuditComponentVariantCreated}, audit.recorded())

	store.heal()
	out2, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	require.NoError(t, err)
	require.Equal(t, VariantStatusDraft, out2.Status)
	require.Equal(t, row.ID, out2.ID)
	require.Equal(t, string(goIRFixtureSnapshot), string(store.object(irKey)))
	require.True(t, store.has(manifestKey))
	require.NoError(t, svc.verifyArtifacts(ctxBackground(), row))
	require.Equal(t, 1, reviewer.callCount())
}

// TestCreateVariantGoIRWithoutCompilerManifestWritesCoherentSidecar: a go-ir
// compiler lane that supplies no sidecar document still gets one — derived
// from the verified row (identity twin, viewport, frame rate, theme).
func TestCreateVariantGoIRWithoutCompilerManifestWritesCoherentSidecar(t *testing.T) {
	repo := newFakeSourceRepo()
	store := &fakeManifestStore{objects: map[string][]byte{}}
	src := validComponentSource()
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	derived := variantFor(src, style, vp, 30)
	compiled := compiledGoIRFor(derived, goIRFixtureSnapshot)
	compiled.ManifestBytes = nil // the lane skipped the sidecar
	svc := newComponentService(repo, &fakeComponentCompiler{compiled: compiled}, store, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}

	out, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	require.NoError(t, err)
	require.Equal(t, VariantStatusDraft, out.Status)
	var manifest ComponentVariantManifest
	require.NoError(t, json.Unmarshal(store.object(out.ManifestKey), &manifest))
	require.Equal(t, ArtifactKindGoIR, manifest.ArtifactKind)
	require.Equal(t, out.VariantHash, manifest.VariantHash)
	require.Equal(t, out.BundleHash, manifest.BundleHash)
	require.Equal(t, out.BundleBytesSHA256, manifest.BundleBytesSHA256)
	require.Equal(t, vp, manifest.Viewport)
	require.Equal(t, 30, manifest.FPS)
	require.Equal(t, style.Name, manifest.Theme)
	require.NotEmpty(t, manifest.Theme)
}

// verdictFixture builds a FRESH report (independent slices/maps — a shared
// backing array would make "mutate the copy" mutate the original too).
func verdictFixture() ReviewReport {
	return ReviewReport{
		SourceHash: "a", VariantHash: "b", Status: ReviewWarn,
		Checks: []ReviewCheck{{Code: "CAPABILITY_DEGRADED", Status: ReviewWarn, Message: "x"}},
		Images: map[string]string{"contact": "video/ws/review/variants/b/contact.png"},
	}
}

// TestReviewVerdictEqual pins the ONE comparison both stores use: timestamps
// (the report's and its visual conclusion's) are not verdict; everything else
// is; undecodable payloads are never equal.
func TestReviewVerdictEqual(t *testing.T) {
	marshal := func(r ReviewReport) json.RawMessage { return mustMarshalReview(&r) }
	base := verdictFixture()
	later := verdictFixture()
	later.CreatedAt = later.CreatedAt.Add(1)
	require.True(t, ReviewVerdictEqual(marshal(base), marshal(base)))
	require.True(t, ReviewVerdictEqual(marshal(base), marshal(later)), "createdAt is not verdict")

	looked, lookedLater := verdictFixture(), verdictFixture()
	for i, r := range []*ReviewReport{&looked, &lookedLater} {
		r.Visual = &VisualVerdict{Decision: ReviewPass, Note: "fine", EvidenceDigest: "d", At: time.Now().Add(time.Duration(i) * time.Hour)}
	}
	require.True(t, ReviewVerdictEqual(marshal(looked), marshal(lookedLater)), "the conclusion's at is not verdict")
	require.False(t, ReviewVerdictEqual(marshal(base), marshal(looked)), "a conclusion IS verdict")

	reviewed := func() ReviewReport {
		r := verdictFixture()
		r.Visual = &VisualVerdict{Decision: ReviewPass, Note: "fine", EvidenceDigest: "d"}
		return r
	}
	for name, mutate := range map[string]func(r *ReviewReport){
		"status":          func(r *ReviewReport) { r.Status = ReviewPass },
		"check status":    func(r *ReviewReport) { r.Checks[0].Status = ReviewFail },
		"check message":   func(r *ReviewReport) { r.Checks[0].Message = "y" },
		"check code":      func(r *ReviewReport) { r.Checks[0].Code = "OTHER" },
		"checks empty":    func(r *ReviewReport) { r.Checks = nil },
		"images":          func(r *ReviewReport) { r.Images = map[string]string{} },
		"image key":       func(r *ReviewReport) { r.Images["contact"] = "video/ws/review/variants/b/other.png" },
		"image hash":      func(r *ReviewReport) { r.ImageHashes = map[string]string{"contact": "ff"} },
		"evidence digest": func(r *ReviewReport) { r.EvidenceDigest = "changed" },
		"visual decision": func(r *ReviewReport) { r.Visual = &VisualVerdict{Decision: ReviewFail} },
		"visual note":     func(r *ReviewReport) { r.Visual = &VisualVerdict{Decision: ReviewPass, Note: "other"} },
		"source hash":     func(r *ReviewReport) { r.SourceHash = "c" },
		"variant hash":    func(r *ReviewReport) { r.VariantHash = "c" },
		"render id":       func(r *ReviewReport) { r.RenderID = "r-1" },
	} {
		other := reviewed() // a FRESH report: mutating a copy must not touch the original
		mutate(&other)
		require.False(t, ReviewVerdictEqual(marshal(reviewed()), marshal(other)), "%s differs: not the same verdict", name)
	}
	require.False(t, ReviewVerdictEqual(marshal(base), nil), "an absent report is never equal")
	require.False(t, ReviewVerdictEqual(nil, nil))
	require.False(t, ReviewVerdictEqual(marshal(base), json.RawMessage(`{not json`)), "undecodable is never equal")
}

// TestReviewAutomatedEqual pins the pre-gate annotation rule: two reports
// agree on their AUTOMATED verdict when status, checks and lineage agree —
// evidence and the conclusion are exactly what may be ADDED.
func TestReviewAutomatedEqual(t *testing.T) {
	marshal := func(r ReviewReport) json.RawMessage { return mustMarshalReview(&r) }
	base := verdictFixture()
	reviewed := verdictFixture()
	reviewed.Images["motion-strip"] = "video/ws/review/variants/b/motion-strip.png"
	reviewed.ImageHashes = map[string]string{"contact": "aa"}
	reviewed.EvidenceDigest = "d"
	reviewed.Visual = &VisualVerdict{Decision: ReviewPass, At: time.Now()}
	reviewed.CreatedAt = base.CreatedAt.Add(time.Hour)
	require.True(t, ReviewAutomatedEqual(marshal(base), marshal(reviewed)), "evidence + conclusion may be added")

	drifted := reviewed
	drifted.Checks = append([]ReviewCheck(nil), reviewed.Checks...)
	drifted.Checks[0].Message = "different finding"
	require.False(t, ReviewAutomatedEqual(marshal(base), marshal(drifted)), "a different automated verdict is not an annotation")
	drifted = reviewed
	drifted.Status = ReviewFail
	require.False(t, ReviewAutomatedEqual(marshal(base), marshal(drifted)))
	require.False(t, ReviewAutomatedEqual(marshal(base), nil))
}

// TestCreateVariantConcurrentReplaySingleIdentity: N concurrent compiles of
// one content converge on ONE row with ONE id and ONE evidence set — every
// caller gets the same draft. Callers that arrive after the first finished
// do not compile at all.
func TestCreateVariantConcurrentReplaySingleIdentity(t *testing.T) {
	f := newPortraitFixture(t, compiledNodeOptions{})
	const n = 16
	var wg sync.WaitGroup
	results := make([]*ComponentVariant, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = f.create(t)
		}(i)
	}
	wg.Wait()
	require.Len(t, f.repo.variants, 1, "one content = one identity")
	for i := 0; i < n; i++ {
		require.NoError(t, errs[i], "caller %d", i)
		require.Equal(t, results[0].ID, results[i].ID, "caller %d", i)
		require.Equal(t, VariantStatusDraft, results[i].Status, "caller %d", i)
		require.Equal(t, string(results[0].Review), string(results[i].Review), "caller %d", i)
	}
	compiles := f.compiler.callCount()
	require.GreaterOrEqual(t, compiles, 1)
	require.LessOrEqual(t, compiles, n, "callers that found the row already complete did not compile")
	require.NoError(t, f.svc.verifyArtifacts(ctxBackground(), f.storedRow(t)))
	require.NoError(t, VerifyEvidence(ctxBackground(), f.store, f.storedRow(t)))
	// The persistence section is serialized per identity: exactly one caller
	// landed the row (one creation record) and photographed it (one evidence
	// set), the others recorded nothing.
	require.Equal(t, []string{AuditComponentVariantCreated}, f.audit.recorded())
	require.Equal(t, 1, f.reviewer.callCount())
}

// TestCreateVariantIdentityIgnoresCallerSourceHash: the persisted identity is
// the Go derivation of the CONTENT — a client that edits `inputs` but resends
// a stored source JSON (with its now-stale sourceHash) lands on the content's
// own row with the content's own hash, never a row whose sourceHash and
// sourceId disagree.
func TestCreateVariantIdentityIgnoresCallerSourceHash(t *testing.T) {
	f := newPortraitFixture(t, compiledNodeOptions{})
	first, err := f.create(t)
	require.NoError(t, err)

	stale := f.src
	stale.SourceHash = remediationNodeHash
	second, err := f.svc.CreateVariant(ctxBackground(), f.p, stale, f.style, f.vp, 30)
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID)
	require.Equal(t, f.derived.SourceHash, second.SourceHash)
	require.NotEqual(t, remediationNodeHash, second.SourceHash)
	require.Len(t, f.repo.sources, 1, "one content = one source row")

	// And an edited content with the stale hash is a DIFFERENT, coherent row
	// (the compiler double answers with the edited content's own compile).
	edited := stale
	edited.Inputs = json.RawMessage(`{"title":"夏天","accentColor":"#FF3D8A","lines":2}`)
	edited.SourceHash = ""
	require.NoError(t, edited.ComputeSourceHash())
	editedDerived := variantFor(edited, f.style, f.vp, 30)
	editedCompiled := compiledNodeFor(editedDerived, 90, compiledNodeOptions{})
	f.compiler.onCall = func(int) (*CompiledVariant, error) { return editedCompiled, nil }
	third, err := f.svc.CreateVariant(ctxBackground(), f.p, edited, f.style, f.vp, 30)
	require.NoError(t, err)
	require.NotEqual(t, first.ID, third.ID)
	require.Equal(t, editedDerived.SourceHash, third.SourceHash)
	require.Equal(t, editedDerived.VariantHash, third.VariantHash)
	storedSource, err := f.repo.Source(ctxBackground(), f.src.WorkspaceID, third.SourceHash)
	require.NoError(t, err)
	require.Equal(t, third.SourceID, storedSource.ID, "the row's sourceId and sourceHash name the same source")
}

// TestCreateVariantUnavailableVariantRefusedByReplaceUntilRecovered is the
// audit's "Replace after recovery" scenario at the service level: while the
// row is draft (objects never landed) Replace refuses and the project is
// untouched; after the replay lands the objects AND the visual review
// publishes the variant, the same Replace call succeeds.
func TestCreateVariantUnavailableVariantRefusedByReplaceUntilRecovered(t *testing.T) {
	// The project's hero geometry (960x540 @30) is what Replace gates on.
	f := newPublishFixture(t, Viewport{Width: 960, Height: 540}, compiledNodeOptions{
		events: map[string]NodeEventWindow{"enter": {Start: 0, End: 12}},
	})
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	f.svc.WithProjectMutator(pr)
	owner := &webx.Principal{UserID: "u1", WorkspaceID: f.src.WorkspaceID}

	f.store.failForever(".manifest.json", errors.New("disk full"))
	_, err := f.create(t)
	require.Error(t, err)
	row := f.storedRow(t)
	require.Equal(t, VariantStatusDraft, row.Status)
	_, err = f.svc.Replace(ctxBackground(), owner, "project", "hero", row.ID, intp(4))
	require.ErrorIs(t, err, ErrVariantNotEmbeddable)
	require.Zero(t, pr.mutated, "the refused swap must not touch the project")
	require.Equal(t, 4, pr.version)

	f.store.heal()
	draft, err := f.create(t)
	require.NoError(t, err)
	require.Equal(t, VariantStatusDraft, draft.Status, "a recovered variant still needs its visual review")
	_, err = f.svc.Replace(ctxBackground(), owner, "project", "hero", row.ID, intp(4))
	require.ErrorIs(t, err, ErrVariantNotEmbeddable, "a reviewed-by-nobody variant is not embeddable")

	published, err := visualPass(t, f.svc, owner, draft, "")
	require.NoError(t, err)
	require.Equal(t, VariantStatusPublished, published.Status)
	require.Equal(t, row.ID, published.ID)

	newVersion, err := f.svc.Replace(ctxBackground(), owner, "project", "hero", row.ID, intp(4))
	require.NoError(t, err, "replace after recovery and review")
	require.Equal(t, 5, newVersion)
	got := projectNodeRef(pr, "hero")
	require.NotNil(t, got)
	require.Equal(t, row.ID, got.VariantID)
}

// TestCreateVariantHeldWarnReReviewFailAuditsRejected: an existing draft (held
// WARN) row whose recompile FAILS moves to rejected, and that transition of
// an EXISTING row is audited under its own action.
func TestCreateVariantHeldWarnReReviewFailAuditsRejected(t *testing.T) {
	f := newPortraitFixture(t, compiledNodeOptions{degraded: []string{"fonts.subset"}})
	first, err := f.create(t)
	require.NoError(t, err)
	require.Equal(t, VariantStatusDraft, first.Status)

	f.compiler.mu.Lock()
	f.compiler.compiled = compiledNodeFor(f.derived, 90, compiledNodeOptions{degraded: []string{"video-playback"}})
	f.compiler.mu.Unlock()
	second, err := f.create(t)
	require.ErrorIs(t, err, ErrVariantReviewFailed)
	require.Equal(t, VariantStatusRejected, second.Status)
	require.Equal(t, first.ID, second.ID)
	require.Equal(t, []string{AuditComponentVariantCreated, AuditComponentVariantRejected}, f.audit.recorded())

	// The verdict is final now: a further replay neither compiles nor audits.
	third, err := f.create(t)
	require.ErrorIs(t, err, ErrVariantReviewFailed)
	require.Equal(t, first.ID, third.ID)
	require.Equal(t, 2, f.compiler.callCount())
	require.Equal(t, []string{AuditComponentVariantCreated, AuditComponentVariantRejected}, f.audit.recorded())
}

// TestIdentityLocksSerializeAndCleanUp pins the per-identity lock the
// persistence section relies on: holders of one key are mutually exclusive,
// different keys do not block each other, release is idempotent and the
// entry table returns to empty when the last holder leaves.
func TestIdentityLocksSerializeAndCleanUp(t *testing.T) {
	var locks identityLocks

	releaseA := locks.acquire("a")
	releaseOther := locks.acquire("b") // a different key never waits
	releaseOther()
	require.Len(t, locks.entries, 1)

	entered := make(chan struct{})
	go func() {
		release := locks.acquire("a")
		close(entered)
		release()
	}()
	select {
	case <-entered:
		t.Fatal("a second holder of the same key must wait for the first")
	case <-time.After(50 * time.Millisecond):
	}
	releaseA()
	releaseA() // double release is safe
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the waiting holder must proceed once the first released")
	}

	// Many holders of one key, one critical section at a time.
	var (
		wg     sync.WaitGroup
		inside int
		peak   int
	)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release := locks.acquire("shared")
			defer release()
			inside++
			if inside > peak {
				peak = inside
			}
			time.Sleep(time.Millisecond)
			inside--
		}()
	}
	wg.Wait()
	require.Equal(t, 1, peak, "the critical section must never be entered twice at once")

	deadline := time.Now().Add(2 * time.Second)
	for {
		locks.mu.Lock()
		n := len(locks.entries)
		locks.mu.Unlock()
		if n == 0 {
			break
		}
		require.True(t, time.Now().Before(deadline), "lock entries must be released: %d left", n)
		time.Sleep(5 * time.Millisecond)
	}
}
