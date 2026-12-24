package videohttp

// Advisory scene/render reviews over the REAL HTTP mount (delivery audit r3,
// T3-13). The service, the PostgreSQL report table and the mounted routes are
// real; the capture bridge is the stack's deterministic PNG double (a browser
// per test belongs to the capx lane, which covers the real pixels).
//
// What this pins is the product surface the audit found missing: generation
// and READBACK exist as production calls, the report belongs to a tenant and a
// version, a foreign workspace cannot read it, and the render lane refuses a
// render that never succeeded.

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/ids"

	videoapp "myproduct/internal/video/app"
)

// e2eFrames is the encoded-output frame extractor double: a deterministic,
// non-blank PNG per probe second (the real bridge is capx.ExtractFrameAt).
type e2eFrames struct{}

func (e2eFrames) ExtractFrame(_ context.Context, _ string, sec float64) ([]byte, error) {
	w, h := 64, 64
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	tint := uint8(10 + int(sec*20))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{tint + uint8(x%120), tint + uint8(y%90), 0x60, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type advisoryRecord struct {
	ID             string                `json:"id"`
	Kind           string                `json:"kind"`
	WorkspaceID    string                `json:"workspace_id"`
	ProjectID      string                `json:"project_id"`
	RenderID       string                `json:"render_id"`
	ProjectVersion int                   `json:"project_version"`
	Status         string                `json:"status"`
	EvidenceDigest string                `json:"evidence_digest"`
	Report         videoapp.ReviewReport `json:"report"`
}

func TestAdvisoryReviews_RealHTTP(t *testing.T) {
	s := newE2EStack(t)
	ctx := context.Background()

	// 1. A project to review.
	code, body, _ := s.do(t, http.MethodPost, "/api/video/projects", `{"title":"advisory review"}`, s.wsID, nil)
	require.Equal(t, http.StatusCreated, code, "body: %s", body)
	var created struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	decodeInto(t, body, &created)
	require.NotEmpty(t, created.ID)

	// 2. Generate the scene review: 201, persisted identity, real evidence.
	code, body, _ = s.do(t, http.MethodPost, "/api/video/projects/"+created.ID+"/scene/review", "", s.wsID, nil)
	require.Equal(t, http.StatusCreated, code, "body: %s", body)
	var scene advisoryRecord
	decodeInto(t, body, &scene)
	assert.NotEmpty(t, scene.ID)
	assert.Equal(t, videoapp.ReviewKindScene, scene.Kind)
	assert.Equal(t, s.wsID, scene.WorkspaceID)
	assert.Equal(t, created.ID, scene.ProjectID)
	assert.Equal(t, created.Version, scene.ProjectVersion, "the report names the version it photographed")
	assert.Equal(t, string(videoapp.ReviewPass), scene.Status, "checks: %v", scene.Report.Checks)
	assert.NotEmpty(t, scene.EvidenceDigest)
	key, ok := scene.Report.Images["contact-sheet"]
	require.True(t, ok, "the report carries real evidence: %v", scene.Report.Checks)
	assert.Contains(t, key, "video/"+s.wsID+"/review/projects/"+created.ID+"/")
	assert.NotEmpty(t, scene.Report.ImageHashes["contact-sheet"])

	// 3. Readback returns the SAME persisted report.
	code, body, _ = s.do(t, http.MethodGet, "/api/video/projects/"+created.ID+"/scene/review", "", s.wsID, nil)
	require.Equal(t, http.StatusOK, code, "body: %s", body)
	var latest advisoryRecord
	decodeInto(t, body, &latest)
	assert.Equal(t, scene.ID, latest.ID)
	assert.Equal(t, scene.EvidenceDigest, latest.EvidenceDigest)

	// 4. Tenancy: another workspace reads not-found (the project is invisible).
	code, body, _ = s.do(t, http.MethodGet, "/api/video/projects/"+created.ID+"/scene/review", "", s.otherWsID, nil)
	require.Equal(t, http.StatusNotFound, code, "body: %s", body)
	assert.Equal(t, "E_VIDEO_PROJECT_NOT_FOUND", errCode(t, body))

	// 5. A queued render has no output to photograph: 409, no report row.
	var queuedID string
	require.NoError(t, s.pool.QueryRow(ctx, `
		INSERT INTO video_render (id, project_id, workspace_id, status, ir_snapshot, created_by)
		VALUES ($1,$2,$3,'queued','{"meta":{"fps":30,"width":1080,"height":1920,"durationSec":3}}'::jsonb,'tester')
		RETURNING id`, ids.NewV7().String(), created.ID, s.wsID).Scan(&queuedID))
	code, body, _ = s.do(t, http.MethodPost, "/api/video/renders/"+queuedID+"/review", "", s.wsID, nil)
	require.Equal(t, http.StatusConflict, code, "body: %s", body)
	assert.Equal(t, "E_VIDEO_RENDER_NOT_SUCCEEDED", errCode(t, body))

	// 6. A succeeded render is reviewable: the fake extractor answers real
	// PNGs for early/middle/late and the report is persisted with its render.
	outputKey := "video/" + s.wsID + "/renders/succeeded/output.mp4"
	_, err := s.store.Put(ctx, outputKey, "video/mp4", bytes.NewReader([]byte("fake-mp4-bytes")))
	require.NoError(t, err)
	var renderID string
	require.NoError(t, s.pool.QueryRow(ctx, `
		INSERT INTO video_render (id, project_id, workspace_id, status, ir_snapshot, output_key, created_by)
		VALUES ($1,$2,$3,'succeeded','{"meta":{"fps":30,"width":1080,"height":1920,"durationSec":3}}'::jsonb,$4,'tester')
		RETURNING id`, ids.NewV7().String(), created.ID, s.wsID, outputKey).Scan(&renderID))
	code, body, _ = s.do(t, http.MethodPost, "/api/video/renders/"+renderID+"/review", "", s.wsID, nil)
	require.Equal(t, http.StatusCreated, code, "body: %s", body)
	var render advisoryRecord
	decodeInto(t, body, &render)
	assert.Equal(t, videoapp.ReviewKindRender, render.Kind)
	assert.Equal(t, renderID, render.RenderID)
	assert.Equal(t, created.ID, render.ProjectID)
	assert.Equal(t, string(videoapp.ReviewPass), render.Status, "checks: %v", render.Report.Checks)
	require.Len(t, render.Report.Images, 3, "early/middle/late: %v", render.Report.Images)
	for name, imgKey := range render.Report.Images {
		assert.Contains(t, imgKey, "video/"+s.wsID+"/review/renders/"+renderID+"/")
		assert.NotEmpty(t, render.Report.ImageHashes[name])
	}

	// 7. Readback of the render report, and its tenant gate.
	code, body, _ = s.do(t, http.MethodGet, "/api/video/renders/"+renderID+"/review", "", s.wsID, nil)
	require.Equal(t, http.StatusOK, code, "body: %s", body)
	var renderLatest advisoryRecord
	decodeInto(t, body, &renderLatest)
	assert.Equal(t, render.ID, renderLatest.ID)
	code, _, _ = s.do(t, http.MethodGet, "/api/video/renders/"+renderID+"/review", "", s.otherWsID, nil)
	assert.Equal(t, http.StatusNotFound, code)

	// 8. A second scene review is a NEW immutable row; GET follows the newest.
	code, body, _ = s.do(t, http.MethodPost, "/api/video/projects/"+created.ID+"/scene/review", "", s.wsID, nil)
	require.Equal(t, http.StatusCreated, code)
	var second advisoryRecord
	decodeInto(t, body, &second)
	assert.NotEqual(t, scene.ID, second.ID)
	code, body, _ = s.do(t, http.MethodGet, "/api/video/projects/"+created.ID+"/scene/review", "", s.wsID, nil)
	require.Equal(t, http.StatusOK, code)
	var newest advisoryRecord
	require.NoError(t, json.Unmarshal(body, &newest))
	assert.Equal(t, second.ID, newest.ID)
}
