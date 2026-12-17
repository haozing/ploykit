package videoapp

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

func TestIntegration_SubmitRender_SubmissionKeyBindsRequest(t *testing.T) {
	policy := AdmissionPolicy{
		Free:     AdmissionLimits{MaxConcurrent: 10, Budget24h: 10},
		Paid:     AdmissionLimits{MaxConcurrent: 10, Budget24h: 10},
		LeaseTTL: time.Hour,
		Window:   24 * time.Hour,
	}
	e := newAdmissionTestEnv(t, map[string]int{"video_renders_monthly": -1}, policy, false)
	ctx := context.Background()
	p := e.principal()
	params := RenderParams{FPS: 30, Width: 720, Height: 1280}

	r1, err := e.svc.SubmitRender(ctx, p, e.projID, params, nil, "bind-key")
	require.NoError(t, err)

	// Same key + same project/params is a replay (no new charge).
	r2, err := e.svc.SubmitRender(ctx, p, e.projID, params, nil, "bind-key")
	require.NoError(t, err)
	assert.Equal(t, r1.ID, r2.ID)
	assert.Equal(t, 1, e.renderCount())
	assert.EqualValues(t, 1, e.planUsed())

	// Same key + different params is 409 E_CONFLICT, not the old render.
	_, err = e.svc.SubmitRender(ctx, p, e.projID, RenderParams{FPS: 24, Width: 720, Height: 1280}, nil, "bind-key")
	assertWebxCode(t, err, webx.CodeConflict, 409)
	assert.Equal(t, 1, e.renderCount())
	assert.EqualValues(t, 1, e.planUsed(), "conflicting replay must not charge")

	// Same key + different project is also 409.
	pr2, err := e.svc.Create(ctx, p, "second project")
	require.NoError(t, err)
	_, err = e.svc.SubmitRender(ctx, p, pr2.ID, params, nil, "bind-key")
	assertWebxCode(t, err, webx.CodeConflict, 409)
	assert.Equal(t, 1, e.renderCount())
	assert.EqualValues(t, 1, e.planUsed())

	// Legacy row (pre-1018, empty fingerprint) still binds through its stored
	// project+params: same request replays, a changed request conflicts.
	_, err = e.pool.Exec(ctx, `UPDATE video_render SET submission_fingerprint='' WHERE id=$1`, r1.ID)
	require.NoError(t, err)

	legacyReplay, err := e.svc.SubmitRender(ctx, p, e.projID, params, nil, "bind-key")
	require.NoError(t, err)
	assert.Equal(t, r1.ID, legacyReplay.ID)

	_, err = e.svc.SubmitRender(ctx, p, e.projID, RenderParams{FPS: 24, Width: 720, Height: 1280}, nil, "bind-key")
	assertWebxCode(t, err, webx.CodeConflict, 409)
}
