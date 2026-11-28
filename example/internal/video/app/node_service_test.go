package videoapp

import (
	"context"
	"errors"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDescriptorFromManifest(t *testing.T) {
	fixture := newNodePackageFixture(t)
	loader := fixture.loader()
	ref, err := loader.DescriptorFromManifest(context.Background(), fixture.ref.ManifestKey)
	require.NoError(t, err)
	assert.Equal(t, fixture.ref.BundleKey, ref.BundleKey)
	assert.Equal(t, fixture.ref.BundleHash, ref.BundleHash)
	assert.Equal(t, fixture.ref.FrameCount, ref.FrameCount)
	assert.Equal(t, fixture.ref.FPS, ref.FPS)
	assert.Nil(t, ref.AtFrame)
	assert.Nil(t, ref.AtBeat)

	// Complete the descriptor exactly as the MCP tool does, then load.
	ref.AtFrame = intp(0)
	ref.Fonts = fixture.ref.Fonts
	_, err = loader.Load(context.Background(), ref)
	require.NoError(t, err)
}

func TestEmbedNode_RejectsCrossWorkspaceBeforeDatabase(t *testing.T) {
	svc := NewProjectService(nil, Ports{}, testLogger())
	ref := &NodeRef{
		ManifestKey:       "video/ws-b/nodes/x.manifest.json",
		BundleKey:         "video/ws-b/nodes/x.bundle.json",
		BundleHash:        testHash,
		BundleBytesSHA256: testHash,
		AtFrame:           intp(0),
		FrameCount:        10,
		FPS:               30,
		ViewportW:         100,
		ViewportH:         100,
	}
	p := &webx.Principal{UserID: "u", WorkspaceID: "ws-a"}
	_, _, err := svc.EmbedNode(context.Background(), p, "00000000-0000-0000-0000-000000000000",
		ref, "node-1", 0, 0, NodeEmbedMeta{}, nil)
	require.Error(t, err)
	var appErr *webx.Error
	require.True(t, errors.As(err, &appErr), "expected webx error, got %T: %v", err, err)
	assert.Equal(t, 403, appErr.Status)
	assert.Equal(t, "E_VIDEO_FORBIDDEN", appErr.Code)
}
