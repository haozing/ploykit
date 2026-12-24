package videoapp

import (
	"bytes"
	"context"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestValidateAssetRefs_ProjectScoped rejects cross-project asset references
// inside one workspace even when the storage object exists: keys live under
// video/<ws>/assets/<projectID>/ and deleting the owning project would
// physically delete bytes another project still references.
func TestValidateAssetRefs_ProjectScoped(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	svc := NewProjectService(nil, Ports{Store: store}, testLogger())

	const ws = "ws-demo"
	const projA = "11111111-1111-1111-1111-111111111111"
	const projB = "22222222-2222-2222-2222-222222222222"

	keyOf := func(project string) string {
		return "video/" + ws + "/assets/" + project + "/abc.png"
	}
	put := func(key string) {
		t.Helper()
		_, err := store.Put(ctx, key, "image/png", bytes.NewReader([]byte("x")))
		require.NoError(t, err)
	}
	imgIR := func(key string) *IR {
		ir := validIR()
		ir.Elements = []Element{{ID: "img1", Type: ElementImage, Src: key, X: 0, Y: 0, W: 10, H: 10}}
		return ir
	}
	expectCrossProject := func(t *testing.T, err error) {
		t.Helper()
		require.Error(t, err)
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, "E_VIDEO_IR_INVALID", we.Code)
		assert.Contains(t, we.Message, "elements[0].src")
		assert.Contains(t, we.Message, "another project")
	}

	// Key owned by project B registered under B: referencing it from A is
	// rejected before any storage probe.
	put(keyOf(projB))
	expectCrossProject(t, svc.validateAssetRefs(ctx, ws, projA, imgIR(keyOf(projB))))

	// Same project passes (storage probe path; nil pool = legacy window).
	put(keyOf(projA))
	require.NoError(t, svc.validateAssetRefs(ctx, ws, projA, imgIR(keyOf(projA))))

	// Legacy keys without a UUID project segment keep working through the
	// storage probe (pre-round-8 stock and node/voice layouts).
	legacy := "video/" + ws + "/assets/voice/tts-1.mp3"
	put(legacy)
	require.NoError(t, svc.validateAssetRefs(ctx, ws, projA, imgIR(legacy)))
}
