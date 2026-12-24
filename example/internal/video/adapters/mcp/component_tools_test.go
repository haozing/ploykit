package videomcp

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// Task 6: video_replace_component is registered through the shared scope
// gate (video:write — it mutates the IR) and reaches the ComponentService
// boundary. With no Components service wired the structured degradation is
// E_NOT_CONFIGURED (capability offline ≠ hard error); with one wired and no
// project mutator, the service-level gate fires before any database work.
func TestReplaceComponentTool_RegisteredAndGated(t *testing.T) {
	deps := Deps{
		Svc: videoapp.NewProjectService(nil, videoapp.Ports{}, nil),
		Cap: capFake{ok: true},
	}
	args := map[string]any{
		"project_id": "00000000-0000-0000-0000-000000000000",
		"element_id": "hero",
		"variant_id": "var-1",
	}

	denied := runToolViaTransport(t, deps, "video_replace_component", args, "video:read")
	assert.True(t, denied.IsError)
	assert.Contains(t, resultText(t, denied), "scope denied")

	allowed := runToolViaTransport(t, deps, "video_replace_component", args, ScopeWrite)
	assert.True(t, allowed.IsError)
	assert.Contains(t, resultText(t, allowed), "not configured",
		"nil Components service is a configuration error before any replace")
}

// TestReplaceComponentTool_WireShape pins the wire contract: element_id /
// variant_id / expected_version / restore flag decode from snake_case, and
// restore=true routes to RestoreVariant (the audited rollback) instead of
// Replace.
func TestReplaceComponentTool_WireShape(t *testing.T) {
	payload := `{
		"project_id": "p1",
		"element_id": "hero",
		"variant_id": "var-9",
		"expected_version": 4,
		"restore": true
	}`
	var in replaceComponentIn
	require.NoError(t, json.Unmarshal([]byte(payload), &in))
	assert.Equal(t, "hero", in.ElementID)
	assert.Equal(t, "var-9", in.VariantID)
	require.NotNil(t, in.ExpectedVersion)
	assert.Equal(t, 4, *in.ExpectedVersion)
	assert.True(t, in.Restore)
}

// TestReplaceComponentTool_MissingVariantIDRejected: the element/variant pair
// is the tool's minimal input; an empty variant_id fails at the tool layer
// with the same field error the service uses (nil Components would otherwise
// mask which argument was wrong).
func TestReplaceComponentTool_MissingVariantIDRejected(t *testing.T) {
	deps := Deps{
		Svc:        videoapp.NewProjectService(nil, videoapp.Ports{}, nil),
		Components: videoapp.NewComponentService(nil, nil, nil, nil),
	}
	res := runToolViaTransport(t, deps, "video_replace_component", map[string]any{
		"project_id": "00000000-0000-0000-0000-000000000000",
		"element_id": "hero",
	}, ScopeWrite)
	require.NotNil(t, res)
	assert.True(t, res.IsError)
	assert.Contains(t, resultText(t, res), "variant_id")
}
