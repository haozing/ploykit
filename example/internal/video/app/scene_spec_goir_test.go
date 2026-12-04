// Native go-ir lowering tests (delivery audit P1-02 §4.3/#4): a go-ir
// variant restores NATIVE SceneElements from its IR snapshot (never a
// NodeRef, never the NodePackage manifest read), placement re-anchors from
// the ComponentInstance, and a tampered/mismatched snapshot fails closed.
// The compile side lives in adapters/tovideo (the adapter owns the
// template.Apply call site — app cannot import the template package); these
// tests pin the restore side with hand-built snapshot fixtures.
package videoapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// goIRSnapshotFixture is the minimal canonical snapshot the restore tests
// share: one background shape + one title text (the template element shape).
func goIRSnapshotFixture() json.RawMessage {
	return json.RawMessage(`{
		"schemaVersion": 1,
		"meta": {"fps": 30, "width": 1080, "height": 1920, "durationSec": 3},
		"elements": [
			{"id": "tpl_cover_01_bg", "type": "shape", "role": "background", "color": "#0E1A2B", "x": 0, "y": 0, "w": 1080, "h": 1920, "z": 0,
			 "startFrame": 0, "endFrame": 89},
			{"id": "tpl_cover_01_title", "type": "text", "role": "title", "text": "春天来了", "color": "#F5F8FC", "fontSize": 110, "x": 96, "y": 400, "w": 888, "h": 144, "z": 10,
			 "startFrame": 0, "endFrame": 89}
		]
	}`)
}

// seedGoIRVariant stores one PUBLISHED go-ir variant whose snapshot + hashes
// are internally consistent (the shape the real compile lane persists).
func seedGoIRVariant(t *testing.T, repo *listingRepo, store *fakeManifestStore,
	ws, id string, snapshot json.RawMessage) ComponentVariant {
	t.Helper()
	src := validComponentSource()
	src.WorkspaceID = ws
	src.Context.Seed = int64(len(id))*13 + int64(src.DefinitionRef[len(src.DefinitionRef)-1])
	src.SourceHash = ""
	if err := src.ComputeSourceHash(); err != nil {
		t.Fatal(err)
	}
	v := variantFor(src, midnightStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	v.ID = id
	v.WorkspaceID = ws
	v.Status = VariantStatusPublished
	v.IRSnapshot = snapshot
	semantic, err := SemanticBundleHash(snapshot)
	if err != nil {
		t.Fatalf("fixture snapshot hash: %v", err)
	}
	sum := sha256.Sum256(snapshot)
	v.BundleHash = semantic
	v.BundleBytesSHA256 = hex.EncodeToString(sum[:])
	v.BundleKey, v.ManifestKey = GoIRVariantKeys(ws, v.VariantHash)
	v.Events = map[string]NodeEventWindow{}
	store.objects[v.BundleKey] = snapshot
	stored := v
	repo.variants[ws+"|"+v.VariantHash] = &stored
	return v
}

// TestGoIRVariantRestoresNativeElements pins the lane fork: the go-ir
// variant lowers to the snapshot's NATIVE elements with the instance's
// placement re-anchor (translate + z-base + id namespace + atFrame shift);
// a node-bundle variant still lowers to exactly one NodeRef.
func TestGoIRVariantRestoresNativeElements(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	repo := &listingRepo{fakeSourceRepo: *newFakeSourceRepo()}
	v := seedGoIRVariant(t, repo, store, "ws", "v-native", goIRSnapshotFixture())

	spec := validSceneSpec()
	spec.Components = nil
	ci := ComponentInstance{ID: "hero", VariantID: v.ID, X: 120, Y: 240, Z: 3}
	els, err := lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.NoError(t, err)
	require.Len(t, els, 2, "the snapshot's two native elements restore verbatim")
	for i := range els {
		require.NotEqual(t, ElementNode, els[i].Type, "go-ir restore must never produce a NodeRef")
		require.Nil(t, els[i].Node)
	}
	bg, title := els[0], els[1]
	// Identity: instance-namespaced, roles carried.
	require.Equal(t, "hero_tpl_cover_01_bg", bg.ID)
	require.Equal(t, "hero_tpl_cover_01_title", title.ID)
	require.Equal(t, "background", bg.Role)
	require.Equal(t, "title", title.Role)
	// Geometry re-anchor: translate (+120,+240), z-base (+3), size verbatim.
	require.Equal(t, float64(120), bg.X)
	require.Equal(t, float64(240), bg.Y)
	require.Equal(t, float64(1080), bg.W)
	require.Equal(t, float64(1920), bg.H)
	require.Equal(t, 3, bg.Z)
	require.Equal(t, 96.0+120, title.X)
	require.Equal(t, 400.0+240, title.Y)
	require.Equal(t, 13, title.Z)
	// Content rides verbatim (text/color/size are template truth).
	require.Equal(t, "春天来了", title.Text)
	require.Equal(t, 110.0, title.FontSize)
	// Windows: unanchored instance → the snapshot's own [0,89].
	require.NotNil(t, bg.StartFrame)
	require.Equal(t, 0, *bg.StartFrame)
	require.Equal(t, 89, *bg.EndFrame)

	// atFrame shifts the windows (no shift when 0/unset).
	ci.AtFrame = intp(30)
	els, err = lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.NoError(t, err)
	require.Equal(t, 30, *els[0].StartFrame)
	require.Equal(t, 119, *els[0].EndFrame)
	ci.AtFrame = nil
}

// TestGoIRVariantAtBeatRefused: beat anchoring is not resolvable on a native
// restore (the snapshot's windows are frame numbers) — fail closed, never a
// silently dropped anchor.
func TestGoIRVariantAtBeatRefused(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	repo := &listingRepo{fakeSourceRepo: *newFakeSourceRepo()}
	v := seedGoIRVariant(t, repo, store, "ws", "v-beat", goIRSnapshotFixture())
	spec := validSceneSpec()
	spec.Components = nil
	beat := 4.0
	ci := ComponentInstance{ID: "hero", VariantID: v.ID, AtBeat: &BeatRef{Beat: &beat}}
	_, err := lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.Error(t, err)
	require.Contains(t, err.Error(), "atBeat")
}

// TestGoIRVariantTamperedSnapshotFailsClosed: a snapshot whose bytes were
// swapped in storage (either hash disagrees with the row) is refused — the
// lowering never projects artifact bytes the row does not vouch for.
func TestGoIRVariantTamperedSnapshotFailsClosed(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	repo := &listingRepo{fakeSourceRepo: *newFakeSourceRepo()}
	v := seedGoIRVariant(t, repo, store, "ws", "v-tamper", goIRSnapshotFixture())
	spec := validSceneSpec()
	spec.Components = nil
	ci := ComponentInstance{ID: "hero", VariantID: v.ID}

	// Tampered semantic content (same length, different pixels-in-text).
	tampered := json.RawMessage(`{
		"schemaVersion": 1,
		"meta": {"fps": 30, "width": 1080, "height": 1920, "durationSec": 3},
		"elements": [
			{"id": "tpl_cover_01_bg", "type": "shape", "role": "background", "color": "#000000", "x": 0, "y": 0, "w": 1080, "h": 1920, "z": 0,
			 "startFrame": 0, "endFrame": 89},
			{"id": "tpl_cover_01_title", "type": "text", "role": "title", "text": "春天走了", "color": "#F5F8FC", "fontSize": 110, "x": 96, "y": 400, "w": 888, "h": 144, "z": 10,
			 "startFrame": 0, "endFrame": 89}
		]
	}`)
	store.objects[v.BundleKey] = tampered
	_, err := lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.Error(t, err, "semantic hash must disagree")
	require.Contains(t, err.Error(), "semantic hash")

	// Truncated bytes (raw sha disagrees, JSON still valid is impossible
	// here — the semantic gate fires first; this shape hits it too).
	store.objects[v.BundleKey] = json.RawMessage(`{"elements":[]}`)
	_, err = lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.Error(t, err)
}

// TestGoIRVariantMissingArtifactFailsClosed: neither storage nor the row
// carries a snapshot → structured refusal (the replay-repair fallback is
// only reached with an inline snapshot present).
func TestGoIRVariantMissingArtifactFailsClosed(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	repo := &listingRepo{fakeSourceRepo: *newFakeSourceRepo()}
	v := seedGoIRVariant(t, repo, store, "ws", "v-miss", goIRSnapshotFixture())
	delete(store.objects, v.BundleKey) // storage truth gone, no inline copy either
	repo.variants["ws|"+v.VariantHash].IRSnapshot = nil
	spec := validSceneSpec()
	spec.Components = nil
	ci := ComponentInstance{ID: "hero", VariantID: v.ID}
	_, err := lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.Error(t, err)
	require.Contains(t, err.Error(), "snapshot")
}

// TestGoIRInlineSnapshotRepairsMissingStorage pins the replay-repair
// fallback: with the storage object missing but the row's inline snapshot
// intact (both were written at compile; a replay repairs), the restore
// succeeds from the row copy.
func TestGoIRInlineSnapshotRepairsMissingStorage(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	repo := &listingRepo{fakeSourceRepo: *newFakeSourceRepo()}
	v := seedGoIRVariant(t, repo, store, "ws", "v-repair", goIRSnapshotFixture())
	delete(store.objects, v.BundleKey)
	spec := validSceneSpec()
	spec.Components = nil
	ci := ComponentInstance{ID: "hero", VariantID: v.ID}
	els, err := lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.NoError(t, err, "the row's inline snapshot is the repair fallback")
	require.Len(t, els, 2)
}

// TestGoIRDraftVariantNotEmbeddable: the published gate covers the go-ir
// lane like every other lane.
func TestGoIRDraftVariantNotEmbeddable(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	repo := &listingRepo{fakeSourceRepo: *newFakeSourceRepo()}
	v := seedGoIRVariant(t, repo, store, "ws", "v-draft", goIRSnapshotFixture())
	draft := v
	draft.Status = VariantStatusDraft
	repo.fakeSourceRepo.variants["ws|"+v.VariantHash] = &draft
	spec := validSceneSpec()
	spec.Components = nil
	ci := ComponentInstance{ID: "hero", VariantID: v.ID}
	_, err := lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.Error(t, err)
	require.Contains(t, err.Error(), "published")
}

// TestLowerSceneGoIRComponentClosesLoop is the app-side half of the loop
// test (adapters/tovideo/native_test.go holds the full compile→lower
// parity): a spec whose Components carry a go-ir variant lowers through
// LowerScene into native elements inside the final IR.
func TestLowerSceneGoIRComponentClosesLoop(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	repo := &listingRepo{fakeSourceRepo: *newFakeSourceRepo()}
	v := seedGoIRVariant(t, repo, store, "ws", "v-scene", goIRSnapshotFixture())

	spec := validSceneSpec()
	spec.Components[0].VariantID = v.ID
	spec.Components[0].X, spec.Components[0].Y, spec.Components[0].Z = 10, 20, 4
	ir, err := LowerScene(context.Background(), spec, NewElementRegistry(), NewLayoutRegistry(),
		repo, "ws", store)
	require.NoError(t, err)
	nodeCount := 0
	var title *Element
	for i := range ir.Elements {
		if ir.Elements[i].Type == ElementNode {
			nodeCount++
		}
		if ir.Elements[i].ID == "hero_tpl_cover_01_title" {
			title = &ir.Elements[i]
		}
	}
	require.Zero(t, nodeCount, "a go-ir-only spec must lower to zero NodeRef elements")
	require.NotNil(t, title, "the restored title element must land in the IR")
	require.Equal(t, 96.0+10, title.X)
	require.Equal(t, 400.0+20, title.Y)
	require.Equal(t, 14, title.Z)
	require.NoError(t, Validate(ir), "the lowered IR must pass full write-time validation")
}
