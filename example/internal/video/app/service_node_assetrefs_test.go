package videoapp

// Task 0.6 (stage 0, gap 3): node references must ride the same
// registry-or-storage gate as image src / fontAssets / audio keys.
// validateNodeRef only checks the key SHAPE (video/ prefix), so before this
// gate a PUT /ir or video_upsert_element could admit a cross-workspace key or
// a key that exists nowhere — failing one full render cycle later at
// projection (or inlining another tenant's bytes).
//
// The service is built with a nil pool + a fake storage: the nil-pool path
// skips the video_asset registry and lets the storage probe decide, which is
// exactly the legacy window and makes these three cases unit-testable without
// TEST_DATABASE_URL.

import (
	"bytes"
	"context"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateAssetRefs_NodeRefs(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	svc := NewProjectService(nil, Ports{Store: store}, testLogger())

	newIR := func() *IR {
		ir := nodeTestIR()
		ir.Elements = []Element{validNodeElement(0)}
		return ir
	}
	putKey := func(key string) {
		t.Helper()
		_, err := store.Put(ctx, key, "application/octet-stream", bytes.NewReader([]byte("x")))
		require.NoError(t, err)
	}
	allNodeKeys := func(ir *IR) []string {
		ref := ir.Elements[0].Node
		keys := []string{ref.ManifestKey, ref.BundleKey}
		for _, b := range ref.Assets {
			keys = append(keys, b.Key)
		}
		for _, b := range ref.Fonts {
			keys = append(keys, b.Key)
		}
		return keys
	}
	expectInvalid := func(t *testing.T, err error, field string) {
		t.Helper()
		require.Error(t, err)
		var we *webx.Error
		require.True(t, errorAs(err, &we), "expected webx error, got %T: %v", err, err)
		assert.Equal(t, "E_VIDEO_IR_INVALID", we.Code)
		assert.Equal(t, 400, we.Status)
		assert.Contains(t, we.Message, field)
	}

	// 1. Missing key: no registry row (nil pool) and no storage object.
	ir := newIR()
	expectInvalid(t, svc.validateAssetRefs(ctx, "ws-demo", "proj-demo", ir), "elements[0].node.manifestKey")

	// 2. Legal: every node key physically present in this workspace.
	for _, key := range allNodeKeys(ir) {
		putKey(key)
	}
	require.NoError(t, svc.validateAssetRefs(ctx, "ws-demo", "proj-demo", ir),
		"present node keys pass the storage branch")

	// 3. Each key category is checked individually: bundle, asset binding and
	// font binding all report their own field path.
	ref := ir.Elements[0].Node
	delete(store.puts, ref.BundleKey)
	expectInvalid(t, svc.validateAssetRefs(ctx, "ws-demo", "proj-demo", ir), "elements[0].node.bundleKey")
	putKey(ref.BundleKey)

	delete(store.puts, ref.Assets[0].Key)
	expectInvalid(t, svc.validateAssetRefs(ctx, "ws-demo", "proj-demo", ir), "elements[0].node.assets[0].key")
	putKey(ref.Assets[0].Key)

	delete(store.puts, ref.Fonts[0].Key)
	expectInvalid(t, svc.validateAssetRefs(ctx, "ws-demo", "proj-demo", ir), "elements[0].node.fonts[0].key")
	putKey(ref.Fonts[0].Key)

	// 4. Cross-workspace: the key exists in storage but lives under another
	// tenant's prefix — rejected before any probe, even though the object is
	// physically present.
	foreign := newIR()
	foreignKey := "video/ws-other/nodes/pkg.manifest.json"
	foreign.Elements[0].Node.ManifestKey = foreignKey
	putKey(foreignKey)
	err := svc.validateAssetRefs(ctx, "ws-demo", "proj-demo", foreign)
	expectInvalid(t, err, "elements[0].node.manifestKey")
	assert.Contains(t, err.Error(), "cross-workspace")

	// Sanity: the same key set under ITS OWN workspace passes the prefix gate
	// and the storage probe (proving the rejection above was the tenant gate,
	// not a blanket key rejection).
	foreign.Elements[0].Node.BundleKey = "video/ws-other/nodes/pkg.bundle.json"
	foreign.Elements[0].Node.Assets[0].Key = "video/ws-other/assets/logo.svg"
	foreign.Elements[0].Node.Fonts[0].Key = "video/ws-other/fonts/noto.woff2"
	for _, key := range allNodeKeys(foreign) {
		putKey(key)
	}
	require.NoError(t, svc.validateAssetRefs(ctx, "ws-other", "proj-other", foreign))
}
