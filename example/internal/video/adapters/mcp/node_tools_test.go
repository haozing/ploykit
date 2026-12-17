package videomcp

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// Task 26: video_embed_node is registered through the shared scope gate; the
// handler reaches the storage/service boundary without a database.
func TestEmbedNodeTool_RegisteredAndGated(t *testing.T) {
	deps := Deps{
		Svc: videoapp.NewProjectService(nil, videoapp.Ports{}, nil),
		Cap: capFake{ok: true},
	}
	args := map[string]any{
		"project_id":   "00000000-0000-0000-0000-000000000000",
		"manifest_key": "video/ws-demo/nodes/x.manifest.json",
		"at_frame":     0,
	}

	denied := runToolViaTransport(t, deps, "video_embed_node", args, "video:read")
	assert.True(t, denied.IsError)
	assert.Contains(t, resultText(t, denied), "scope denied")
	assert.Equal(t, "E_FORBIDDEN", decodeToolError(t, denied).Code)

	allowed := runToolViaTransport(t, deps, "video_embed_node", args, ScopeWrite)
	assert.True(t, allowed.IsError)
	assert.Contains(t, resultText(t, allowed), "capability not configured",
		"nil Store is a configuration error before any package read")
	assert.Equal(t, "E_NOT_CONFIGURED", decodeToolError(t, allowed).Code)
}

func TestEmbedNodeInput_WireShape(t *testing.T) {
	payload := `{
		"project_id": "p",
		"manifest_key": "video/ws/nodes/x.manifest.json",
		"at_beat": {"bar": 1, "beat": 0.5, "offset_frames": 3},
		"x": 10, "y": 20,
		"asset_bindings": [{"asset_id": "logo", "key": "video/ws/a.svg", "sha256": "` + testHashConst + `"}],
		"font_bindings": [{"artifact_family": "Inter", "key": "video/ws/f.woff2", "family": "Inter Host", "sha256": "` + testHashConst + `"}]
	}`
	var in embedNodeIn
	require.NoError(t, json.Unmarshal([]byte(payload), &in))
	require.NotNil(t, in.AtBeat)
	assert.Equal(t, 1, *in.AtBeat.Bar)
	assert.Equal(t, 0.5, *in.AtBeat.Beat)
	assert.Equal(t, 3, in.AtBeat.OffsetFrames)
	require.Len(t, in.AssetBindings, 1)
	require.Len(t, in.FontBindings, 1)
	assert.Equal(t, "logo", in.AssetBindings[0].AssetID)
	assert.Equal(t, "Inter", in.FontBindings[0].ArtifactFamily)
}

const testHashConst = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
