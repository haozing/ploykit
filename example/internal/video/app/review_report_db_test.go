package videoapp

// Advisory scene / render reviews (delivery audit r3, T3-13), real Postgres.
//
// The audit's finding was that ReviewScene/ReviewRender had no production
// caller: only adapters and tests reached them, and nothing a report belonged
// to. These tests drive the SERVICE lane the HTTP/MCP faces call — generation
// persists a tenant-scoped, version-bound row; readback returns the newest
// one; a render that never succeeded has no output to photograph; and the
// component reviewer port is the SAME one the publish gate uses (a nil port is
// a wiring error answered with 503, never a silent no-op).

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/ids"

	"github.com/jackc/pgx/v5/pgxpool"
)

type advisoryReviewer struct {
	sceneCalls, renderCalls int
	sceneIR                 *IR
	sceneSpec               *SceneSpec
	renderKey               string
	renderDuration          float64
	status                  ReviewStatus
	err                     error
}

func (f *advisoryReviewer) ReviewComponent(context.Context, string, *ComponentVariant) (*ReviewReport, error) {
	return nil, errors.New("not used")
}

func (f *advisoryReviewer) ReviewScene(_ context.Context, ws, projectID string, ir *IR, spec *SceneSpec) (*ReviewReport, error) {
	f.sceneCalls++
	f.sceneIR, f.sceneSpec = ir, spec
	if f.err != nil {
		return nil, f.err
	}
	status := f.status
	if status == "" {
		status = ReviewPass
	}
	return &ReviewReport{
		Status: status,
		Checks: []ReviewCheck{{Code: "AUTOMATED_PASS", Status: ReviewPass, Message: "ran", Ref: projectID}},
		Images: map[string]string{
			"contact-sheet": "video/" + ws + "/review/project/" + projectID + "/contact-sheet.png",
		},
		ImageHashes:    map[string]string{"contact-sheet": "sha-abc"},
		EvidenceDigest: "digest-abc",
	}, nil
}

func (f *advisoryReviewer) ReviewRender(_ context.Context, ws, renderID, outputKey string, durationSec float64) (*ReviewReport, error) {
	f.renderCalls++
	f.renderKey, f.renderDuration = outputKey, durationSec
	if f.err != nil {
		return nil, f.err
	}
	return &ReviewReport{
		RenderID: renderID,
		Status:   ReviewPass,
		Checks:   []ReviewCheck{{Code: "MP4_FRAME_EXTRACT", Status: ReviewPass, Message: "ran", Ref: outputKey}},
		Images: map[string]string{
			"frame-00": "video/" + ws + "/review/render/" + renderID + "/frame-00.png",
		},
		ImageHashes:    map[string]string{"frame-00": "sha-def"},
		EvidenceDigest: "digest-def",
	}, nil
}

func seedReviewProject(t *testing.T, pool *pgxpool.Pool, ws, irJSON string) string {
	t.Helper()
	var id string
	require.NoError(t, pool.QueryRow(context.Background(), `
		INSERT INTO video_project (id, workspace_id, title, ir, created_by, updated_by)
		VALUES ($1, $2, '评审项目', $3::jsonb, 'tester', 'tester') RETURNING id`,
		ids.NewV7().String(), ws, irJSON).Scan(&id))
	return id
}

func TestIntegration_AdvisorySceneReviewPersistsAndReadsBack(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	fr := &advisoryReviewer{}
	e.svc.UseReviewService(NewReviewService(e.svc, fr))
	p := e.principal(e.wsID)

	irJSON := `{"meta":{"fps":30,"width":1080,"height":1920,"durationSec":3},` +
		`"elements":[{"id":"el_t","type":"text","text":"春天来了","x":96,"y":96,"w":600,"h":200}]}`
	projectID := seedReviewProject(t, e.pool, e.wsID, irJSON)

	rec, err := e.svc.ReviewSceneNow(ctx, p, projectID)
	require.NoError(t, err)
	assert.Equal(t, ReviewKindScene, rec.Kind)
	assert.Equal(t, e.wsID, rec.WorkspaceID)
	assert.Equal(t, projectID, rec.ProjectID)
	assert.Equal(t, 1, rec.ProjectVersion, "the report names the version it photographed")
	assert.Equal(t, ReviewPass, rec.Status)
	assert.Equal(t, "digest-abc", rec.EvidenceDigest)
	assert.NotEmpty(t, rec.ID)
	require.NotNil(t, fr.sceneIR, "the reviewer receives the stored lowered IR")
	require.Len(t, fr.sceneIR.Elements, 1)
	assert.Equal(t, "el_t", fr.sceneIR.Elements[0].ID)

	latest, err := e.svc.LatestSceneReview(ctx, p, projectID)
	require.NoError(t, err)
	assert.Equal(t, rec.ID, latest.ID, "readback returns the persisted report, not a re-derivation")
	assert.Equal(t, rec.Report.EvidenceDigest, latest.Report.EvidenceDigest)
	assert.Equal(t, rec.Report.Images["contact-sheet"], latest.Report.Images["contact-sheet"])

	// A re-review is a NEW row; "latest" follows.
	second, err := e.svc.ReviewSceneNow(ctx, p, projectID)
	require.NoError(t, err)
	require.NotEqual(t, rec.ID, second.ID)
	latest, err = e.svc.LatestSceneReview(ctx, p, projectID)
	require.NoError(t, err)
	assert.Equal(t, second.ID, latest.ID)
	var rows int
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT count(*) FROM video_review_report WHERE workspace_id=$1 AND project_id=$2`,
		e.wsID, projectID).Scan(&rows))
	assert.Equal(t, 2, rows, "every generated report is kept (immutable rows)")
}

func TestIntegration_AdvisorySceneReviewUnwiredAndReviewerFailure(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	p := e.principal(e.wsID)
	projectID := seedReviewProject(t, e.pool, e.wsID, `{}`)

	// No reviewer wired: a structured 503, never a silent pass.
	_, err := e.svc.ReviewSceneNow(ctx, p, projectID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not wired")

	fr := &advisoryReviewer{err: errors.New("capture bridge offline")}
	e.svc.UseReviewService(NewReviewService(e.svc, fr))
	_, err = e.svc.ReviewSceneNow(ctx, p, projectID)
	require.Error(t, err, "an infrastructure failure is an error, not a fabricated report")
	assert.Contains(t, err.Error(), "capture bridge offline")
	var rows int
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT count(*) FROM video_review_report WHERE workspace_id=$1`, e.wsID).Scan(&rows))
	assert.Zero(t, rows, "a failed generation persists nothing")
}

func TestIntegration_AdvisorySceneReviewTenancy(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	fr := &advisoryReviewer{}
	e.svc.UseReviewService(NewReviewService(e.svc, fr))

	foreignProject := seedReviewProject(t, e.pool, e.wsForeign, `{}`)
	// A member of the main workspace cannot review a project of another one
	// (the SQL predicate and the access gate both refuse; the row is invisible).
	_, err := e.svc.ReviewSceneNow(ctx, e.principal(e.wsID), foreignProject)
	require.ErrorIs(t, err, ErrProjectNotFound)
	assert.Zero(t, fr.sceneCalls, "a foreign project id never reaches the reviewer")

	// A non-member is refused outright (the gate's ErrForbidden text).
	_, err = e.svc.ReviewSceneNow(ctx, e.principal(e.wsForeign), foreignProject)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a member of this workspace")

	// Readback of a foreign project is refused the same way.
	_, err = e.svc.LatestSceneReview(ctx, e.principal(e.wsID), foreignProject)
	require.ErrorIs(t, err, ErrProjectNotFound)
}

func seedRenderRow(t *testing.T, pool *pgxpool.Pool, ws, projectID, status, outputKey, snapshot string) string {
	t.Helper()
	var id string
	require.NoError(t, pool.QueryRow(context.Background(), `
		INSERT INTO video_render (id, project_id, workspace_id, status, ir_snapshot, output_key, created_by)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6, 'tester') RETURNING id`,
		ids.NewV7().String(), projectID, ws, status, snapshot, outputKey).Scan(&id))
	return id
}

func TestIntegration_AdvisoryRenderReview(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	fr := &advisoryReviewer{}
	e.svc.UseReviewService(NewReviewService(e.svc, fr))
	p := e.principal(e.wsID)
	projectID := seedReviewProject(t, e.pool, e.wsID, `{}`)
	snapshot := `{"meta":{"fps":30,"width":1080,"height":1920,"durationSec":6},"elements":[]}`

	// A queued render has no encoded output to photograph.
	queued := seedRenderRow(t, e.pool, e.wsID, projectID, RenderQueued, "", snapshot)
	_, err := e.svc.ReviewRenderNow(ctx, p, queued)
	require.ErrorIs(t, err, ErrRenderNotReviewable)
	assert.Zero(t, fr.renderCalls)

	// A succeeded render (output key present) is reviewable.
	done := seedRenderRow(t, e.pool, e.wsID, projectID, RenderSucceeded, "video/"+e.wsID+"/renders/x/output.mp4", snapshot)
	rec, err := e.svc.ReviewRenderNow(ctx, p, done)
	require.NoError(t, err)
	assert.Equal(t, ReviewKindRender, rec.Kind)
	assert.Equal(t, done, rec.RenderID)
	assert.Equal(t, projectID, rec.ProjectID)
	assert.Equal(t, "video/"+e.wsID+"/renders/x/output.mp4", fr.renderKey)
	assert.InDelta(t, 6.0, fr.renderDuration, 0.001, "the probe window comes from the render's own snapshot")

	latest, err := e.svc.LatestRenderReview(ctx, p, done)
	require.NoError(t, err)
	assert.Equal(t, rec.ID, latest.ID)
	assert.Equal(t, "digest-def", latest.EvidenceDigest)

	// No report yet for another render: the 404 sentinel, not an empty report.
	other := seedRenderRow(t, e.pool, e.wsID, projectID, RenderSucceeded, "video/"+e.wsID+"/renders/y/output.mp4", snapshot)
	_, err = e.svc.LatestRenderReview(ctx, p, other)
	require.ErrorIs(t, err, ErrReviewReportNotFound)
}

// TestIntegration_AdvisoryReviewLeavesRecomposeAndRenderAlone: the reports are
// ADVISORY — a FAIL verdict is persisted but no state machine consults it.
func TestIntegration_AdvisoryReviewLeavesRecomposeAndRenderAlone(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	p := e.principal(e.wsID)
	fr := &advisoryReviewer{status: ReviewFail}
	e.svc.UseReviewService(NewReviewService(e.svc, fr))

	pr, err := e.svc.Create(ctx, p, "可出片项目")
	require.NoError(t, err)
	rec, err := e.svc.ReviewSceneNow(ctx, p, pr.ID)
	require.NoError(t, err)
	assert.Equal(t, ReviewFail, rec.Status, "the FAIL is the report's content")

	// Recompose (the scene write path) is untouched by that FAIL.
	spec := SceneSpec{
		Meta: Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 3},
	}
	_, err = e.svc.RecomposeScene(ctx, p, pr.ID, spec, nil)
	require.NoError(t, err, "advisory review never blocks recompose")

	// And a succeeded render stays reviewable regardless of earlier reports.
	snapshot := `{"meta":{"fps":30,"width":1080,"height":1920,"durationSec":3},"elements":[]}`
	done := seedRenderRow(t, e.pool, e.wsID, pr.ID, RenderSucceeded, "video/"+e.wsID+"/renders/z/output.mp4", snapshot)
	_, err = e.svc.ReviewRenderNow(ctx, p, done)
	require.NoError(t, err)
	var status string
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT status FROM video_render WHERE id=$1`, done).Scan(&status))
	assert.Equal(t, RenderSucceeded, status, "reviewing a render never mutates its row")
}
