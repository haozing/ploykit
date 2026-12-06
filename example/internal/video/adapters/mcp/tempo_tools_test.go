package videomcp

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// Delivery audit R-11: video_analyze_tempo is registered through the shared
// scope gate (video:write — it runs an analyzer and may write the IR) and
// degrades structurally when no analyzer is wired.
func TestAnalyzeTempoTool_RegisteredAndGated(t *testing.T) {
	deps := Deps{
		Svc: videoapp.NewProjectService(nil, videoapp.Ports{}, nil),
		Cap: capFake{ok: true},
	}
	args := map[string]any{"project_id": "00000000-0000-0000-0000-000000000000"}

	denied := runToolViaTransport(t, deps, "video_analyze_tempo", args, "video:read")
	assert.True(t, denied.IsError)
	assert.Contains(t, resultText(t, denied), "scope denied")

	unwired := runToolViaTransport(t, deps, "video_analyze_tempo", args, ScopeWrite)
	assert.True(t, unwired.IsError)
	assert.Contains(t, resultText(t, unwired), "no beat analyzer is configured",
		"an unwired host answers the structured degradation, never a crash")

	// adopt without expected_version is refused at the tool layer.
	orphan := runToolViaTransport(t, deps, "video_analyze_tempo", map[string]any{
		"project_id": "00000000-0000-0000-0000-000000000000", "adopt": true,
	}, ScopeWrite)
	assert.True(t, orphan.IsError)
	assert.Contains(t, resultText(t, orphan), "expected_version")
}

// TestAnalyzeTempoTool_WireShape pins the snake_case wire contract.
func TestAnalyzeTempoTool_WireShape(t *testing.T) {
	var in analyzeTempoIn
	require.NoError(t, json.Unmarshal([]byte(`{
		"project_id": "p7",
		"track": "voice",
		"adopt": true,
		"expected_version": 3
	}`), &in))
	assert.Equal(t, "p7", in.ProjectID)
	assert.Equal(t, "voice", in.Track)
	assert.True(t, in.Adopt)
	require.NotNil(t, in.ExpectedVersion)
	assert.Equal(t, 3, *in.ExpectedVersion)
}
