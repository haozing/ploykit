package components

// Visual publication and the artifact set on REAL PostgreSQL (delivery audit
// r3, T3-01 — the audit reproduced the hole on this very lane: evidence was
// taken, then the bundle or the manifest was deleted, and a passing visual
// conclusion still moved the database row to `published`).
//
// What these tests prove, with a real row, real local storage and the guarded
// transition:
//
//   - after the evidence exists, a deleted or substituted bundle, manifest,
//     tenant asset, tenant font, IR snapshot or sidecar refuses a PASS with
//     E_VIDEO_VARIANT_ARTIFACTS_UNAVAILABLE and the row stays draft;
//   - a pre-gate published row (published, never visually reviewed) is refused
//     the same way and stays unusable;
//   - recovery: the same content recompiled repairs the objects for their
//     bytes, the evidence binding is untouched, the conclusion publishes on
//     the SAME row, and no second identity appears;
//   - a refusal never overwrites somebody else's terminal state: once another
//     reviewer's FAIL has landed, a later PASS is a 409 and the row stays
//     rejected.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

const goIRSnapshotDoc = `{"schemaVersion":1,"meta":{"fps":30,"width":1080,"height":1920,"durationSec":3},"elements":[{"id":"tpl_cover_01_bg","type":"shape","color":"#000000","x":0,"y":0,"w":1080,"h":1920,"z":0}]}`

// goIRCompile builds the consistent go-ir compile for one derived identity:
// the snapshot's semantic + raw hashes are the reported twin and the sidecar
// is a ComponentVariantManifest agreeing with them.
func goIRCompile(t *testing.T, derived videoapp.ComponentVariant, snapshot string) *videoapp.CompiledVariant {
	t.Helper()
	bundle := []byte(snapshot)
	semantic, err := videoapp.SemanticBundleHash(bundle)
	require.NoError(t, err)
	raw := fmt.Sprintf("%x", sha256.Sum256(bundle))
	manifest, err := json.Marshal(videoapp.ComponentVariantManifest{
		ManifestVersion:   videoapp.ManifestVersionV1,
		ArtifactKind:      videoapp.ArtifactKindGoIR,
		SourceHash:        derived.SourceHash,
		VariantHash:       derived.VariantHash,
		BundleHash:        semantic,
		BundleBytesSHA256: raw,
		Viewport:          derived.Viewport,
		FPS:               derived.FPS,
		Events:            map[string]videoapp.NodeEventWindow{},
		Theme:             derived.Style.Name,
	})
	require.NoError(t, err)
	return &videoapp.CompiledVariant{
		ArtifactKind:  videoapp.ArtifactKindGoIR,
		SourceHash:    derived.SourceHash,
		VariantHash:   derived.VariantHash,
		BundleHash:    semantic,
		BundleSHA256:  raw,
		BundleBytes:   bundle,
		ManifestBytes: manifest,
		IRSnapshot:    bundle,
		Events:        map[string]videoapp.NodeEventWindow{},
	}
}

// goIRContent is one go-ir compile request (the fixture source is native).
func (e *publishEnv) goIRContent(t *testing.T, styleName string, vp videoapp.Viewport) content {
	t.Helper()
	src := fixtureSource(e.p.WorkspaceID)
	require.NoError(t, src.ComputeSourceHash())
	style := fixtureStyle(styleName)
	derived, err := videoapp.DeriveVariant(src, style, vp, 30)
	require.NoError(t, err)
	require.Equal(t, videoapp.ArtifactKindGoIR, derived.ArtifactKind)
	return content{source: src, style: style, vp: vp, derived: derived, bundleDoc: goIRSnapshotDoc}
}

// bindCompile arms the compiler double for a prepared compile and returns the
// service call.
func (e *publishEnv) bindCompile(c content, compiled *videoapp.CompiledVariant) func() (*videoapp.ComponentVariant, error) {
	return func() (*videoapp.ComponentVariant, error) {
		e.compiler.mu.Lock()
		e.compiler.compiled = compiled
		e.compiler.mu.Unlock()
		return e.svc.CreateVariant(context.Background(), e.p, c.source, c.style, c.vp, 30)
	}
}

// review submits a conclusion in the caller's name, bound to the row's
// current evidence.
func (e *publishEnv) review(p *webx.Principal, v *videoapp.ComponentVariant, decision, note string) (*videoapp.ComponentVariant, error) {
	return e.svc.SubmitVisualReview(context.Background(), p, v.ID, videoapp.VisualReviewInput{
		Decision:       decision,
		Note:           note,
		EvidenceDigest: evidenceDigestOf(v),
	})
}

// withBindings returns the node compile of c carrying tenant asset/font
// bindings whose objects exist in the real store.
func (e *publishEnv) withBindings(t *testing.T, c content, frameCount int) (*videoapp.CompiledVariant, videoapp.NodeAssetBinding, videoapp.NodeFontBinding) {
	t.Helper()
	ctx := context.Background()
	assetBytes := []byte("\x89PNG\r\n\x1a\n real-pg asset bytes")
	fontBytes := []byte("wOF2 real-pg font bytes")
	asset := videoapp.NodeAssetBinding{AssetID: "bg", Key: "video/" + e.p.WorkspaceID + "/nodes/bind/assets/bg.png", SHA256: fmt.Sprintf("%x", sha256.Sum256(assetBytes))}
	font := videoapp.NodeFontBinding{ArtifactFamily: "Brand Font", Key: "video/" + e.p.WorkspaceID + "/nodes/bind/fonts/Brand_Font.woff2",
		Family: "Brand_Font", Weight: "600", SHA256: fmt.Sprintf("%x", sha256.Sum256(fontBytes))}
	_, err := e.store.Put(ctx, asset.Key, "image/png", bytes.NewReader(assetBytes))
	require.NoError(t, err)
	_, err = e.store.Put(ctx, font.Key, "font/woff2", bytes.NewReader(fontBytes))
	require.NoError(t, err)
	compiled := nodeCompile(t, c.derived, c.bundleDoc, frameCount)
	compiled.Assets = []videoapp.NodeAssetBinding{asset}
	compiled.Fonts = []videoapp.NodeFontBinding{font}
	return compiled, asset, font
}

func TestServiceVisualPublishRequiresWholeArtifactSet_RealPG(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name  string
		key   func(row *videoapp.ComponentVariant, asset videoapp.NodeAssetBinding, font videoapp.NodeFontBinding) string
		subst bool
	}{
		{"bundle deleted", func(row *videoapp.ComponentVariant, _ videoapp.NodeAssetBinding, _ videoapp.NodeFontBinding) string {
			return row.BundleKey
		}, false},
		{"manifest deleted", func(row *videoapp.ComponentVariant, _ videoapp.NodeAssetBinding, _ videoapp.NodeFontBinding) string {
			return row.ManifestKey
		}, false},
		{"asset binding deleted", func(_ *videoapp.ComponentVariant, asset videoapp.NodeAssetBinding, _ videoapp.NodeFontBinding) string {
			return asset.Key
		}, false},
		{"font binding deleted", func(_ *videoapp.ComponentVariant, _ videoapp.NodeAssetBinding, font videoapp.NodeFontBinding) string {
			return font.Key
		}, false},
		{"bundle substituted", func(row *videoapp.ComponentVariant, _ videoapp.NodeAssetBinding, _ videoapp.NodeFontBinding) string {
			return row.BundleKey
		}, true},
		{"manifest substituted", func(row *videoapp.ComponentVariant, _ videoapp.NodeAssetBinding, _ videoapp.NodeFontBinding) string {
			return row.ManifestKey
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newPublishEnv(t)
			c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
			compiled, asset, font := env.withBindings(t, c, 90)
			create := env.bindCompile(c, compiled)

			draft, err := create()
			require.NoError(t, err)
			require.Equal(t, videoapp.VariantStatusDraft, draft.Status)
			require.NoError(t, videoapp.VerifyEvidence(ctx, env.store, draft), "the evidence is whole: it alone must not vouch for the artifacts")

			key := tc.key(draft, asset, font)
			if tc.subst {
				_, err := env.store.Put(ctx, key, "application/json", bytes.NewReader([]byte(`{"substituted":true}`)))
				require.NoError(t, err)
			} else {
				require.NoError(t, env.store.Delete(ctx, key))
			}

			published, err := env.visualPass(draft, "")
			require.Error(t, err, "evidence alone must not publish a missing or substituted object")
			require.ErrorIs(t, err, videoapp.ErrVariantArtifactsUnavailable)
			require.Nil(t, published)
			row := env.dbRow(t, c)
			assert.Equal(t, videoapp.VariantStatusDraft, row.Status, "the database row must stay draft")
			assert.Equal(t, string(draft.Review), string(row.Review), "the refused conclusion changes nothing on the row")
			assert.NotContains(t, env.audit.recorded(), videoapp.AuditComponentVariantPublished)
		})
	}
}

func TestServiceVisualPublishGoIRRequiresSnapshotAndSidecar_RealPG(t *testing.T) {
	for _, which := range []string{"snapshot", "sidecar"} {
		t.Run(which+" deleted", func(t *testing.T) {
			ctx := context.Background()
			env := newPublishEnv(t)
			c := env.goIRContent(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
			create := env.bindCompile(c, goIRCompile(t, c.derived, goIRSnapshotDoc))

			draft, err := create()
			require.NoError(t, err)
			require.Equal(t, videoapp.ArtifactKindGoIR, draft.ArtifactKind)
			key := draft.BundleKey
			if which == "sidecar" {
				key = draft.ManifestKey
			}
			require.NoError(t, env.store.Delete(ctx, key))

			_, err = env.visualPass(draft, "")
			require.ErrorIs(t, err, videoapp.ErrVariantArtifactsUnavailable)
			assert.Equal(t, videoapp.VariantStatusDraft, env.dbRow(t, c).Status)
		})
	}
}

// TestServiceVisualPublishPreGateRowRequiresArtifacts_RealPG: a row published
// before the visual gate (no conclusion on its report) is unusable until a
// passing review lands — and that review must not land while its objects are
// gone: it would turn an unusable row into a "visually verified" one.
func TestServiceVisualPublishPreGateRowRequiresArtifacts_RealPG(t *testing.T) {
	ctx := context.Background()
	env := newPublishEnv(t)
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	create := env.compile(t, c, 90)
	_, err := create()
	require.NoError(t, err)
	// The shape of a pre-gate row: published, report without a conclusion.
	_, err = env.pool.Exec(ctx, `UPDATE video_component_variant SET status = 'published'
		WHERE workspace_id = $1 AND variant_hash = $2`, env.p.WorkspaceID, c.derived.VariantHash)
	require.NoError(t, err)
	preGate := env.dbRow(t, c)
	require.Equal(t, videoapp.VariantStatusPublished, preGate.Status)
	require.False(t, preGate.VisuallyVerified())

	bundle, err := readAll(ctx, env.store, preGate.BundleKey)
	require.NoError(t, err)
	require.NoError(t, env.store.Delete(ctx, preGate.BundleKey))
	_, err = env.visualPass(preGate, "")
	require.ErrorIs(t, err, videoapp.ErrVariantArtifactsUnavailable)
	row := env.dbRow(t, c)
	assert.Equal(t, videoapp.VariantStatusPublished, row.Status)
	assert.False(t, row.VisuallyVerified(), "still unusable: nothing was concluded")
	assert.NotContains(t, env.audit.recorded(), videoapp.AuditComponentVariantPublished)

	// Repair + the same conclusion: the row becomes usable, on its own row.
	_, err = env.store.Put(ctx, preGate.BundleKey, "application/json", bytes.NewReader(bundle))
	require.NoError(t, err)
	published, err := env.visualPass(preGate, "")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusPublished, published.Status)
	assert.True(t, published.VisuallyVerified())
	assert.Equal(t, preGate.ID, published.ID)
	assert.Equal(t, 1, env.rowCount(t, c))
}

// TestServiceVisualPublishRecoversWithoutSecondIdentity_RealPG: the refusal is
// repaired by a recompile of the same content — objects rewritten for their
// bytes, evidence binding untouched, conclusion published on the same row.
func TestServiceVisualPublishRecoversWithoutSecondIdentity_RealPG(t *testing.T) {
	ctx := context.Background()
	env := newPublishEnv(t)
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	create := env.compile(t, c, 90)
	draft, err := create()
	require.NoError(t, err)
	digest := evidenceDigest(t, draft)

	require.NoError(t, env.store.Delete(ctx, draft.ManifestKey))
	_, err = env.visualPass(draft, "")
	require.ErrorIs(t, err, videoapp.ErrVariantArtifactsUnavailable)

	repaired, err := create()
	require.NoError(t, err)
	assert.Equal(t, draft.ID, repaired.ID, "the repair reuses the row")
	assert.Equal(t, videoapp.VariantStatusDraft, repaired.Status)
	assert.Equal(t, digest, evidenceDigest(t, repaired), "the evidence binding is untouched by the repair")
	assert.Equal(t, 1, env.rowCount(t, c), "no second identity")

	published, err := env.visualPass(repaired, "")
	require.NoError(t, err)
	assert.Equal(t, videoapp.VariantStatusPublished, published.Status)
	assert.Equal(t, draft.ID, published.ID)
	assert.Equal(t, 1, env.rowCount(t, c))
	assert.Equal(t, []string{videoapp.AuditComponentVariantCreated, videoapp.AuditComponentVariantPublished}, env.audit.recorded(),
		"the refused attempt recorded nothing; one creation, one publication")
}

// TestServiceVisualRefusalNeverOverwritesTerminalState_RealPG: while the
// objects are gone another reviewer's FAIL lands (rejecting needs no
// artifact). A later PASS — objects restored, evidence intact — is a 409: a
// final verdict is never overwritten.
func TestServiceVisualRefusalNeverOverwritesTerminalState_RealPG(t *testing.T) {
	ctx := context.Background()
	env := newPublishEnv(t)
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	create := env.compile(t, c, 90)
	draft, err := create()
	require.NoError(t, err)
	other := &webx.Principal{UserID: "reviewer-two", WorkspaceID: env.p.WorkspaceID, Source: webx.SourceSession}

	bundle, err := readAll(ctx, env.store, draft.BundleKey)
	require.NoError(t, err)
	require.NoError(t, env.store.Delete(ctx, draft.BundleKey))
	_, err = env.visualPass(draft, "")
	require.ErrorIs(t, err, videoapp.ErrVariantArtifactsUnavailable)

	rejected, err := env.review(other, draft, "fail", "the title is clipped")
	require.ErrorIs(t, err, videoapp.ErrVariantReviewFailed)
	require.NotNil(t, rejected)
	require.Equal(t, videoapp.VariantStatusRejected, env.dbRow(t, c).Status)

	_, err = env.store.Put(ctx, draft.BundleKey, "application/json", bytes.NewReader(bundle))
	require.NoError(t, err)
	_, err = env.visualPass(draft, "")
	require.ErrorIs(t, err, videoapp.ErrVariantAlreadyReviewed)
	assert.Equal(t, videoapp.VariantStatusRejected, env.dbRow(t, c).Status, "a final verdict is never overwritten")
	assert.Equal(t, 1, env.rowCount(t, c))
	assert.Equal(t, []string{videoapp.AuditComponentVariantCreated, videoapp.AuditComponentVariantRejected}, env.audit.recorded())
}
