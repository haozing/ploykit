package videoapp

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

// seedSecondVariant is seedPublishedVariant with its own id and bundle
// bytes, so a swap has somewhere to go (identity, keys and hashes all differ).
func seedSecondVariant(repo *fakeSourceRepo, store *fakeManifestStore, wsID string) sceneVariant {
	src := nodeComponentSource()
	src.WorkspaceID = wsID
	v := variantFor(src, midnightStyle(), Viewport{Width: 960, Height: 540}, 30)
	compiled := compiledNodeFor(v, 90, compiledNodeOptions{bundle: []byte(`{"artifact":{"protocol":"9","nodeId":"swapped"}}`)})
	v.ID = "variant-other"
	markVisuallyVerified(&v)
	v.BundleHash = compiled.BundleHash
	v.BundleBytesSHA256 = compiled.BundleSHA256
	v.ManifestKey, v.BundleKey = NodeBundleKeys(wsID, compiled.BundleHash)
	v.Events = map[string]NodeEventWindow{}
	store.putObject(v.BundleKey, compiled.BundleBytes)
	store.putObject(v.ManifestKey, compiled.ManifestBytes)
	repo.variants[wsID+"|"+v.ID] = &v
	return sceneVariant{
		id: v.ID, manifestKey: v.ManifestKey, bundleKey: v.BundleKey,
		manifestSHA256: nodeSHA256Hex(compiled.ManifestBytes), bundleSHA256: compiled.BundleSHA256,
	}
}

// The composition root hands *ProjectService to the component service as a
// ProjectMutator; the spec-aware swap is reached through this assertion.
var _ ComponentMutator = (*ProjectService)(nil)

// TestIntegration_ComponentSwapKeepsSyncedSceneSynced (delivery audit R-14):
// on a spec-authored project a Replace edits the SceneSpec — the instance's
// variantId changes and the scene is re-lowered in one transaction — so the
// row stays synced instead of flipping to custom while the spec still named
// the old variant.
func TestIntegration_ComponentSwapKeepsSyncedSceneSynced(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	pr, err := e.svc.Create(ctx, e.principal(e.wsID), "换肤项目")
	require.NoError(t, err)
	repo, mstore := wireSceneSurface(t, e)
	hero := seedPublishedVariant(repo, mstore, e.wsID, 90, 30)
	other := seedSecondVariant(repo, mstore, e.wsID)
	registerNodeAssetRows(t, e, ctx, pr.ID, hero)
	registerNodeAssetRows(t, e, ctx, pr.ID, other)

	spec := validSceneSpec()
	spec.Components[0].VariantID = hero.id
	ir, err := e.svc.RecomposeScene(ctx, e.principal(e.wsID), pr.ID, spec, intp(1))
	require.NoError(t, err)
	require.Equal(t, hero.manifestKey, elementByID(ir, "hero").Node.ManifestKey)
	requireStatus(t, e, ctx, pr.ID, SourceSynced)

	components := NewComponentService(repo, nil, mstore, noopAudit{}).WithProjectMutator(e.svc)

	// Version-gated like every write: a stale expected_version conflicts and
	// changes nothing.
	_, err = components.Replace(ctx, e.principal(e.wsID), pr.ID, "hero", other.id, intp(1))
	require.Error(t, err)
	requireStatus(t, e, ctx, pr.ID, SourceSynced)

	version, err := components.Replace(ctx, e.principal(e.wsID), pr.ID, "hero", other.id, intp(2))
	require.NoError(t, err)
	require.Equal(t, 3, version)
	requireStatus(t, e, ctx, pr.ID, SourceSynced)

	// The stored spec names the new variant and the stored hash is ITS hash;
	// the IR follows the spec.
	var specJSON []byte
	var sourceHash string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT scene_spec, source_hash FROM video_project WHERE id=$1`, pr.ID).Scan(&specJSON, &sourceHash))
	var stored SceneSpec
	require.NoError(t, json.Unmarshal(specJSON, &stored))
	require.Len(t, stored.Components, 1)
	assert.Equal(t, other.id, stored.Components[0].VariantID)
	hashed := stored
	hashed.SourceHash = ""
	assert.Equal(t, sourceHash, hashed.Hash(), "source_hash is the swapped spec's hash")

	got, err := e.svc.Get(ctx, e.principal(e.wsID), pr.ID)
	require.NoError(t, err)
	heroEl := elementByID(got.IR, "hero")
	require.NotNil(t, heroEl)
	assert.Equal(t, other.bundleKey, heroEl.Node.BundleKey)
	assert.Equal(t, other.id, heroEl.Node.VariantID)

	// The swap must survive a re-compose from the stored spec: the author
	// truth and the IR agree again (they disagreed after every old-style
	// swap, which is what forced a re-adopt).
	_, err = e.svc.RecomposeScene(ctx, e.principal(e.wsID), pr.ID, stored, intp(3))
	require.NoError(t, err, "recomposing the stored spec is not a source conflict")
	requireStatus(t, e, ctx, pr.ID, SourceSynced)
}

// TestIntegration_ComponentSwapOnLegacyProjectMutatesTheIR: without a spec
// the swap is the IR-level mutation it always was (legacy stays legacy).
func TestIntegration_ComponentSwapOnLegacyProjectMutatesTheIR(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	pr, err := e.svc.Create(ctx, e.principal(e.wsID), "手写项目")
	require.NoError(t, err)
	repo, mstore := wireSceneSurface(t, e)
	hero := seedPublishedVariant(repo, mstore, e.wsID, 90, 30)
	other := seedSecondVariant(repo, mstore, e.wsID)
	registerNodeAssetRows(t, e, ctx, pr.ID, hero)
	registerNodeAssetRows(t, e, ctx, pr.ID, other)

	// A hand-written IR embed (no spec): the node ref of the hero variant.
	variant := repo.variants[e.wsID+"|"+hero.id]
	_, _, err = e.svc.Mutate(ctx, e.principal(e.wsID), pr.ID, nil, func(ir *IR) error {
		ir.Meta = Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 3}
		ref := NodeRef{
			ManifestKey: variant.ManifestKey, BundleKey: variant.BundleKey,
			BundleHash: variant.BundleHash, BundleBytesSHA256: variant.BundleBytesSHA256,
			SourceID: variant.SourceID, VariantID: variant.ID, Events: variant.Events,
			AtFrame: intp(0), FrameCount: 90, FPS: 30,
			ViewportW: variant.Viewport.Width, ViewportH: variant.Viewport.Height,
		}
		ref.Assets = append([]NodeAssetBinding(nil), variant.Assets...)
		ref.Fonts = append([]NodeFontBinding(nil), variant.Fonts...)
		ir.Elements = []Element{{ID: "hero", Type: ElementNode, X: 60, Y: 700, Z: 2,
			W: ref.ViewportW, H: ref.ViewportH, Node: &ref}}
		return nil
	})
	require.NoError(t, err)

	components := NewComponentService(repo, nil, mstore, noopAudit{}).WithProjectMutator(e.svc)
	version, err := components.Replace(ctx, e.principal(e.wsID), pr.ID, "hero", other.id, intp(2))
	require.NoError(t, err)
	require.Equal(t, 3, version)
	requireStatus(t, e, ctx, pr.ID, SourceLegacy)
	got, err := e.svc.Get(ctx, e.principal(e.wsID), pr.ID)
	require.NoError(t, err)
	assert.Equal(t, other.id, elementByID(got.IR, "hero").Node.VariantID)
}

// seedSwapVariant seeds one published, visually reviewed node variant of src
// at the given viewport/fps under id — its own artifact bytes, so its
// identity, keys and hashes differ from every other fixture.
func seedSwapVariant(t *testing.T, repo *fakeSourceRepo, store *fakeManifestStore, wsID, id string,
	src ComponentSource, vp Viewport, fps int) sceneVariant {
	t.Helper()
	src.WorkspaceID = wsID
	src.SourceHash = ""
	require.NoError(t, src.ComputeSourceHash(), "source hash")
	require.NoError(t, repo.PutSource(context.Background(), &src))
	v := variantFor(src, midnightStyle(), vp, fps)
	compiled := compiledNodeFor(v, 90, compiledNodeOptions{
		bundle: []byte(`{"artifact":{"protocol":"9","nodeId":"` + id + `"}}`),
	})
	v.ID = id
	markVisuallyVerified(&v)
	v.BundleHash = compiled.BundleHash
	v.BundleBytesSHA256 = compiled.BundleSHA256
	v.ManifestKey, v.BundleKey = NodeBundleKeys(wsID, compiled.BundleHash)
	v.Events = map[string]NodeEventWindow{}
	store.putObject(v.BundleKey, compiled.BundleBytes)
	store.putObject(v.ManifestKey, compiled.ManifestBytes)
	repo.variants[wsID+"|"+v.ID] = &v
	return sceneVariant{
		id: v.ID, manifestKey: v.ManifestKey, bundleKey: v.BundleKey,
		manifestSHA256: nodeSHA256Hex(compiled.ManifestBytes), bundleSHA256: compiled.BundleSHA256,
	}
}

// TestIntegration_ComponentSwapRefusesReflowOnSyncedScene is delivery audit
// r3, T3-04: the synced branch re-lowers the SceneSpec with the target
// variant, and re-lowering silently adopts the target's native viewport. The
// IR path refuses an aspect or fps change (it is a recompile, not a swap);
// the spec path must refuse the same thing, with the same codes — the
// incumbent variant's compile identity is the geometry the layout was
// authored against.
func TestIntegration_ComponentSwapRefusesReflowOnSyncedScene(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	pr, err := e.svc.Create(ctx, e.principal(e.wsID), "画幅守卫项目")
	require.NoError(t, err)
	repo, mstore := wireSceneSurface(t, e)
	hero := seedPublishedVariant(repo, mstore, e.wsID, 90, 30) // 960x540@30
	narrow := seedSwapVariant(t, repo, mstore, e.wsID, "variant-narrow", nodeComponentSource(),
		Viewport{Width: 480, Height: 270}, 30)
	slow := seedSwapVariant(t, repo, mstore, e.wsID, "variant-24fps", nodeComponentSource(),
		Viewport{Width: 960, Height: 540}, 24)
	compatible := seedSwapVariant(t, repo, mstore, e.wsID, "variant-same-shape", nodeComponentSource(),
		Viewport{Width: 960, Height: 540}, 30)
	for _, v := range []sceneVariant{hero, narrow, slow, compatible} {
		registerNodeAssetRows(t, e, ctx, pr.ID, v)
	}

	spec := validSceneSpec()
	spec.Components[0].VariantID = hero.id
	_, err = e.svc.RecomposeScene(ctx, e.principal(e.wsID), pr.ID, spec, intp(1))
	require.NoError(t, err)
	requireStatus(t, e, ctx, pr.ID, SourceSynced)

	components := NewComponentService(repo, nil, mstore, noopAudit{}).WithProjectMutator(e.svc)
	requireRefused := func(refused sceneVariant, code string) {
		t.Helper()
		_, rerr := components.Replace(ctx, e.principal(e.wsID), pr.ID, "hero", refused.id, intp(2))
		require.Error(t, rerr)
		var we *webx.Error
		require.ErrorAs(t, rerr, &we)
		assert.Equal(t, code, we.Code)
		requireStatus(t, e, ctx, pr.ID, SourceSynced)
		var stored SceneSpec
		var specJSON []byte
		require.NoError(t, e.pool.QueryRow(ctx, `SELECT scene_spec FROM video_project WHERE id=$1`, pr.ID).Scan(&specJSON))
		require.NoError(t, json.Unmarshal(specJSON, &stored))
		assert.Equal(t, hero.id, stored.Components[0].VariantID, "a refused swap changes nothing")
	}
	requireRefused(narrow, "E_VIDEO_VARIANT_VIEWPORT_MISMATCH")
	requireRefused(slow, "E_VIDEO_VARIANT_FPS_MISMATCH")

	// A shape-compatible target still swaps: the guard refuses reflow, not
	// replacement.
	version, err := components.Replace(ctx, e.principal(e.wsID), pr.ID, "hero", compatible.id, intp(2))
	require.NoError(t, err)
	require.Equal(t, 3, version)
	requireStatus(t, e, ctx, pr.ID, SourceSynced)

	// Swapping back (restore) is a swap like any other and stays available.
	version, err = components.RestoreVariant(ctx, e.principal(e.wsID), pr.ID, "hero", hero.id, intp(3))
	require.NoError(t, err)
	require.Equal(t, 4, version)
	requireStatus(t, e, ctx, pr.ID, SourceSynced)
}

// TestIntegration_ComponentSwapEnforcesDefinitionOnSyncedScene: an instance
// that names its definition only accepts variants compiled from that
// definition — on the spec path the rule is applied by the re-lowering
// (checkInstanceDefinition), so the spec can never point a declared instance
// at another component's artifact.
func TestIntegration_ComponentSwapEnforcesDefinitionOnSyncedScene(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	pr, err := e.svc.Create(ctx, e.principal(e.wsID), "定义守卫项目")
	require.NoError(t, err)
	repo, mstore := wireSceneSurface(t, e)
	hero := seedPublishedVariant(repo, mstore, e.wsID, 90, 30)
	// The instance names its definition, so lowering resolves the incumbent's
	// source row too: seed it like the compile lane does.
	heroSrc := nodeComponentSource()
	heroSrc.WorkspaceID = e.wsID
	require.NoError(t, heroSrc.ComputeSourceHash())
	require.NoError(t, repo.PutSource(ctx, &heroSrc))
	require.Equal(t, repo.variants[e.wsID+"|"+hero.id].SourceHash, heroSrc.SourceHash)
	foreignSrc := nodeComponentSource()
	foreignSrc.DefinitionRef = "cover@1"
	foreign := seedSwapVariant(t, repo, mstore, e.wsID, "variant-other-definition", foreignSrc,
		Viewport{Width: 960, Height: 540}, 30)
	registerNodeAssetRows(t, e, ctx, pr.ID, hero)
	registerNodeAssetRows(t, e, ctx, pr.ID, foreign)

	spec := validSceneSpec()
	spec.Components[0].VariantID = hero.id
	spec.Components[0].DefinitionRef = "hero-title@3"
	_, err = e.svc.RecomposeScene(ctx, e.principal(e.wsID), pr.ID, spec, intp(1))
	require.NoError(t, err)

	components := NewComponentService(repo, nil, mstore, noopAudit{}).WithProjectMutator(e.svc)
	_, err = components.Replace(ctx, e.principal(e.wsID), pr.ID, "hero", foreign.id, intp(2))
	require.Error(t, err, "a variant of another definition must not replace a declared instance")
	require.Contains(t, err.Error(), "definition")
	requireStatus(t, e, ctx, pr.ID, SourceSynced)
}
