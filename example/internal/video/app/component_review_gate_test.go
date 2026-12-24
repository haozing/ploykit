package videoapp

// Visual publication and the artifact set (delivery audit r3, T3-01 —
// reproduced on the service doubles and on real PostgreSQL before the fix).
//
// The compile lane verifies the artifact pair BEFORE the evidence is
// photographed, but nothing re-checked it between the evidence and the
// publication: a bundle or manifest deleted after the evidence was taken still
// published on a passing conclusion. Evidence images vouch for pixels; they
// say nothing about the objects every consumer (Replace, SceneSpec lowering,
// the catalog) loads. So a passing conclusion re-verifies the row's WHOLE
// artifact set — bundle, manifest, every tenant binding — under the same
// identity lock, before it asks for the transition.
//
//   - a missing or substituted object refuses the publication (409), the row
//     stays draft, and the stored evidence is left exactly as it was;
//   - a FAIL needs no artifact: rejecting is the safe terminal state either
//     way, and it must not be held hostage by a storage problem;
//   - recovery: the objects are repaired (restored, or recompiled for their
//     bytes), the evidence binding is untouched, the same conclusion
//     publishes, and no second identity appears.
//
// The PostgreSQL twins (a real row, real local storage, the guarded
// transition) live in adapters/components.

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/require"
)

// artifactFixture is a draft row with evidence AND tenant bindings, its
// binding objects present in the store.
func artifactFixture(t *testing.T) *publishFixture {
	t.Helper()
	f := newPortraitFixture(t, compiledNodeOptions{
		assets: []NodeAssetBinding{assetBindingA()},
		fonts:  []NodeFontBinding{fontBindingBrand()},
	})
	f.store.objects[assetBindingA().Key] = append([]byte(nil), bindingPNG...)
	f.store.objects[fontBindingBrand().Key] = append([]byte(nil), bindingWOFF...)
	return f
}

var artifactKeys = map[string]func(f *publishFixture) string{
	"bundle":        func(f *publishFixture) string { return f.bundleKey },
	"manifest":      func(f *publishFixture) string { return f.manifestKey },
	"asset binding": func(f *publishFixture) string { return assetBindingA().Key },
	"font binding":  func(f *publishFixture) string { return fontBindingBrand().Key },
}

// The service double states the same fact the PostgreSQL store does, so the
// service's exactly-once audit is exercised against both.
var _ ReviewTransitionRepository = (*fakeSourceRepo)(nil)

func TestVisualPublishRequiresWholeArtifactSet(t *testing.T) {
	for name, keyOf := range artifactKeys {
		t.Run(name+" deleted", func(t *testing.T) {
			f := artifactFixture(t)
			draft, err := f.create(t)
			require.NoError(t, err)
			key := keyOf(f)
			delete(f.store.objects, key)

			published, err := visualPass(t, f.svc, f.p, draft, "")
			require.Error(t, err, "evidence alone must not publish a missing "+name)
			require.ErrorIs(t, err, ErrVariantArtifactsUnavailable)
			require.Nil(t, published)
			row := f.storedRow(t)
			require.Equal(t, VariantStatusDraft, row.Status, "the row must stay draft")
			require.Equal(t, draft.Review, row.Review, "a refused publication changes nothing on the row")
			require.NotContains(t, f.audit.recorded(), AuditComponentVariantPublished)
		})
	}

	for name, keyOf := range artifactKeys {
		t.Run(name+" substituted", func(t *testing.T) {
			f := artifactFixture(t)
			draft, err := f.create(t)
			require.NoError(t, err)
			key := keyOf(f)
			f.store.objects[key] = []byte(`{"artifact":{"protocolVersion":"9"},"substituted":true}`)

			_, err = visualPass(t, f.svc, f.p, draft, "")
			require.Error(t, err, "an object that no longer hashes to the row's identity must not publish")
			require.ErrorIs(t, err, ErrVariantArtifactsUnavailable)
			require.Equal(t, VariantStatusDraft, f.storedRow(t).Status)
		})
	}
}

// TestVisualPublishRecoversAfterRepair: the refusal is not a dead end. The
// same content recompiled repairs the objects for their bytes; the evidence
// (and its digest) is untouched, so the conclusion the reviewer already drew
// publishes on resubmission — on the SAME row.
func TestVisualPublishRecoversAfterRepair(t *testing.T) {
	f := artifactFixture(t)
	draft, err := f.create(t)
	require.NoError(t, err)
	digest := evidenceDigestOf(t, draft)
	delete(f.store.objects, f.bundleKey)
	_, err = visualPass(t, f.svc, f.p, draft, "")
	require.ErrorIs(t, err, ErrVariantArtifactsUnavailable)

	repaired, err := f.create(t)
	require.NoError(t, err)
	require.Equal(t, draft.ID, repaired.ID, "the repair reuses the row — it never forks an identity")
	require.Len(t, f.repo.variants, 1)
	require.Equal(t, digest, evidenceDigestOf(t, repaired), "the repair leaves the evidence binding alone")
	require.Equal(t, 2, f.compiler.callCount(), "the missing object is recompiled for its bytes")

	published, err := visualPass(t, f.svc, f.p, repaired, "")
	require.NoError(t, err)
	require.Equal(t, VariantStatusPublished, published.Status)
	require.Equal(t, draft.ID, published.ID)
	require.Len(t, f.repo.variants, 1)
	require.NoError(t, f.svc.verifyArtifacts(ctxBackground(), f.storedRow(t)))
}

// TestVisualPublishRestoredObjectsKeepEvidenceBinding: a restored object (an
// operator putting the exact bytes back) is as good as a repair — the
// evidence digest is the same, the conclusion is the same, and only then is
// the row published.
func TestVisualPublishRestoredObjectsKeepEvidenceBinding(t *testing.T) {
	f := artifactFixture(t)
	draft, err := f.create(t)
	require.NoError(t, err)
	manifest := f.store.objects[f.manifestKey]
	delete(f.store.objects, f.manifestKey)
	_, err = visualPass(t, f.svc, f.p, draft, "")
	require.ErrorIs(t, err, ErrVariantArtifactsUnavailable)

	f.store.objects[f.manifestKey] = manifest
	published, err := visualPass(t, f.svc, f.p, draft, "")
	require.NoError(t, err)
	require.Equal(t, VariantStatusPublished, published.Status)
	require.Equal(t, 1, f.compiler.callCount(), "intact bytes need no recompile")
}

// TestVisualFailNeedsNoArtifact: a failing conclusion lands even when the
// artifacts are gone — rejecting is the safe terminal state, and a broken
// component must not stay reviewable because its bundle vanished.
func TestVisualFailNeedsNoArtifact(t *testing.T) {
	f := artifactFixture(t)
	draft, err := f.create(t)
	require.NoError(t, err)
	delete(f.store.objects, f.bundleKey)

	final, err := f.svc.SubmitVisualReview(ctxBackground(), f.p, draft.ID, VisualReviewInput{
		Decision:       "fail",
		Note:           "the title is clipped on the contact sheet",
		EvidenceDigest: evidenceDigestOf(t, draft),
	})
	require.ErrorIs(t, err, ErrVariantReviewFailed)
	require.NotNil(t, final)
	require.Equal(t, VariantStatusRejected, final.Status)
	require.Contains(t, f.audit.recorded(), AuditComponentVariantRejected)
}

// TestVisualPublishGoIRRequiresSnapshotAndSidecar: the go-ir lane's pair —
// the IR snapshot and the variant-manifest sidecar — is gated the same way.
func TestVisualPublishGoIRRequiresSnapshotAndSidecar(t *testing.T) {
	for _, which := range []string{"snapshot", "sidecar"} {
		t.Run(which+" deleted", func(t *testing.T) {
			repo := newFakeSourceRepo()
			store := &fakeManifestStore{objects: map[string][]byte{}}
			src := validComponentSource()
			style := midnightStyle()
			vp := Viewport{Width: 1080, Height: 1920}
			derived := variantFor(src, style, vp, 30)
			compiler := &fakeComponentCompiler{compiled: compiledGoIRFor(derived, goIRFixtureSnapshot)}
			reviewer := &fakeEvidenceReviewer{store: store}
			svc := newComponentService(repo, compiler, store, &recordingAuditor{}).WithReviewer(reviewer)
			p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}

			draft, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
			require.NoError(t, err)
			key := draft.BundleKey
			if which == "sidecar" {
				key = draft.ManifestKey
			}
			delete(store.objects, key)

			_, err = visualPass(t, svc, p, draft, "")
			require.ErrorIs(t, err, ErrVariantArtifactsUnavailable)
			row, err := repo.VariantByHash(ctxBackground(), src.WorkspaceID, derived.VariantHash)
			require.NoError(t, err)
			require.Equal(t, VariantStatusDraft, row.Status)
		})
	}
}

// TestVisualArtifactRefusalIsAMappedConflict: the refusal reaches the client
// as a mapped 409 with a stable code — the reviewer learns the remedy
// (recompile for repair), never an opaque internal error.
func TestVisualArtifactRefusalIsAMappedConflict(t *testing.T) {
	var we *webx.Error
	require.True(t, errors.As(error(ErrVariantArtifactsUnavailable), &we))
	require.Equal(t, 409, we.Status)
	require.Equal(t, "E_VIDEO_VARIANT_ARTIFACTS_UNAVAILABLE", we.Code)

	f := artifactFixture(t)
	draft, err := f.create(t)
	require.NoError(t, err)
	delete(f.store.objects, f.bundleKey)
	_, err = visualPass(t, f.svc, f.p, draft, "")
	require.True(t, errors.As(err, &we), "the wrapped refusal still maps to the HTTP error")
	require.Equal(t, 409, we.Status)
	require.Contains(t, err.Error(), "bundle", "the log line names what failed")

	var report ReviewReport
	require.NoError(t, json.Unmarshal(f.storedRow(t).Review, &report))
	require.Nil(t, report.Visual, "a refused conclusion is not written to the report")
}
