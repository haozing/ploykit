package render

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/ids"

	videoapp "myproduct/internal/video/app"
)

// --- fakes ---

type fakeStore struct {
	mu       sync.Mutex
	rows     rowMap
	updated  []updateCall
	released []string
	touches  int
}

type updateCall struct {
	id     string
	status string
	errMsg string
	frames int
	outKey string
}

func (f *fakeStore) fetch(_ context.Context, id string) (renderRow, []byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rows == nil {
		return renderRow{}, nil, errNotFound
	}
	row, ok := f.rows[id]
	if !ok {
		return renderRow{}, nil, errNotFound
	}
	return row, row.IRSnapshot, nil
}

type rowMap = map[string]renderRow

var errNotFound = pgx.ErrNoRows // matches the worker noop contract

func (f *fakeStore) update(_ context.Context, id, status, errMsg string, frames int, outKey string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// Mirror the real guarded UPDATE (WHERE status IN ('queued','running')):
	// terminal rows reject writes so the worker's terminal-skip paths are
	// exercised in unit tests too. The release claim mirrors released_at CAS:
	// true iff this write moves the row to failed/interrupted from a
	// charging state.
	row, ok := f.rows[id]
	if !ok {
		return false, errNotFound
	}
	if row.Status != videoapp.RenderQueued && row.Status != videoapp.RenderRunning {
		return false, ErrTerminalSkip
	}
	f.updated = append(f.updated, updateCall{id: id, status: status, errMsg: errMsg, frames: frames, outKey: outKey})
	claim := (status == videoapp.RenderFailed || status == videoapp.RenderInterrupted)
	row.Status = status
	row.FramesDone = frames
	if outKey != "" {
		row.OutputKey = outKey
	}
	f.rows[id] = row
	return claim, nil
}

// progress mirrors the dedicated progress UPDATE: only frames_done while
// running, never error/output_key growth, never a state flip.
func (f *fakeStore) progress(_ context.Context, id string, frames int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[id]
	if !ok {
		return errNotFound
	}
	if row.Status != videoapp.RenderRunning {
		return ErrTerminalSkip
	}
	row.FramesDone = frames
	f.rows[id] = row
	f.updated = append(f.updated, updateCall{id: id, status: videoapp.RenderRunning, frames: frames})
	return nil
}

// touch mirrors the heartbeat UPDATE (updated_at only, running guard).
func (f *fakeStore) touch(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[id]
	if !ok {
		return errNotFound
	}
	if row.Status != videoapp.RenderRunning {
		return ErrTerminalSkip
	}
	f.touches++
	return nil
}

func (f *fakeStore) touchCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.touches
}

func (f *fakeStore) setStatus(id, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row := f.rows[id]
	row.Status = status
	f.rows[id] = row
}

func (f *fakeStore) status(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rows[id].Status
}

func (f *fakeStore) releaseQuota(_ context.Context, wsID, renderID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.released = append(f.released, wsID+"/"+renderID)
}

type fakePub struct {
	mu     sync.Mutex
	events []string
}

func (f *fakePub) BroadcastEvent(_ context.Context, event string, _ []byte, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, event)
	return nil
}

type fakeAuditor struct {
	mu       sync.Mutex
	recorded []string
}

func (f *fakeAuditor) Record(_ context.Context, _ *string, _ string, action, _, _ string, _ map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recorded = append(f.recorded, action)
}

type fakeQuotaRelease struct {
	mu       sync.Mutex
	released []string
}

func (f *fakeQuotaRelease) Release(_ context.Context, wsID, key string, _ int64, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.released = append(f.released, wsID+":"+key)
	return nil
}

func (f *fakeQuotaRelease) ReleasePeriod(_ context.Context, wsID, key string, _ int64, period string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.released = append(f.released, wsID+":"+key+"@"+period)
	return nil
}

func (f *fakeQuotaRelease) ReleaseAdmission(_ context.Context, wsID, key, admissionKey string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.released = append(f.released, wsID+":"+key+"#"+admissionKey)
	return nil
}

// fakePipeline drives the happy path (counts frames, returns the output key).
type fakePipeline struct {
	frames  int
	fail    error
	onFrame func(int)
}

func (f *fakePipeline) Run(_ context.Context, _ *Worker, row renderRow, _ *videoapp.IR, _ videoapp.RenderParams, onFrame func(int)) (string, string, error) {
	total := row.FramesTotal
	if total <= 0 {
		total = f.frames
	}
	for i := 1; i <= total; i++ {
		onFrame(i)
	}
	if f.fail != nil {
		return "", "", f.fail
	}
	return "video/ws1/renders/" + row.ID + "/output.mp4", "", nil
}

func workerWith(t *testing.T, store *fakeStore, pub *fakePub, aud *fakeAuditor, pipe pipeline) *Worker {
	t.Helper()
	w := NewWorker(WorkerDeps{
		Publish: pub,
		Audit:   aud,
		Log:     testLogger(),
		store:   store,
	})
	w.pipe = pipe
	return w
}

func testLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func sampleIR() *videoapp.IR {
	return &videoapp.IR{
		Meta:   videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 2},
		Script: "你好 世界",
		Words: []videoapp.Word{
			{Index: 0, Text: "你好", Start: 0, End: 1, Source: videoapp.WordSourceEstimated},
			{Index: 1, Text: "世界", Start: 1, End: 2, Source: videoapp.WordSourceEstimated},
		},
	}
}

func rowWith(ir *videoapp.IR) renderRow {
	b, _ := json.Marshal(ir)
	return renderRow{
		ID: "r1", ProjectID: "p1", WorkspaceID: "ws1", Status: videoapp.RenderQueued,
		Params:     videoapp.RenderParams{FPS: 30, Width: 1080, Height: 1920, SubtitleMode: "none"},
		IRSnapshot: b, FramesTotal: 60, CreatedBy: "u1",
	}
}

func job(id string) *river.Job[videoapp.RenderArgs] {
	return &river.Job[videoapp.RenderArgs]{Args: videoapp.RenderArgs{RenderID: id}}
}

func TestWorker_QueuedToRunningToSucceeded(t *testing.T) {
	store := &fakeStore{rows: rowMap{"r1": rowWith(sampleIR())}}
	pub := &fakePub{}
	aud := &fakeAuditor{}
	pipe := &fakePipeline{}
	w := workerWith(t, store, pub, aud, pipe)

	err := w.Work(t.Context(), job("r1"))
	require.NoError(t, err)

	require.NotEmpty(t, store.updated)
	first := store.updated[0]
	assert.Equal(t, videoapp.RenderRunning, first.status, "first transition = running")
	last := store.updated[len(store.updated)-1]
	assert.Equal(t, videoapp.RenderSucceeded, last.status)
	assert.Equal(t, 60, last.frames, "frames counted to total")
	assert.Contains(t, last.outKey, "output.mp4")

	// progress updates every 15 frames: frames 15/30/45/60 land in updates
	var progressFrames []int
	for _, u := range store.updated {
		if u.status == videoapp.RenderRunning {
			progressFrames = append(progressFrames, u.frames)
		}
	}
	assert.Contains(t, progressFrames, 15)
	assert.Contains(t, progressFrames, 30)
	assert.Contains(t, progressFrames, 45)

	// WS pushes: running + succeeded at minimum
	pub.mu.Lock()
	defer pub.mu.Unlock()
	assert.Contains(t, pub.events, videoapp.EventRenderUpdated)

	// audit only on terminal events (succeeded here)
	aud.mu.Lock()
	defer aud.mu.Unlock()
	assert.Contains(t, aud.recorded, videoapp.AuditRenderCompleted)
}

func TestWorker_InvalidIR_FailsWithRelease(t *testing.T) {
	ir := sampleIR()
	ir.Meta.FPS = 29 // invalid
	bad := rowWith(ir)
	store := &fakeStore{rows: rowMap{"r1": bad}}
	w := workerWith(t, store, &fakePub{}, &fakeAuditor{}, &fakePipeline{})

	require.NoError(t, w.Work(t.Context(), job("r1")))
	last := store.updated[len(store.updated)-1]
	assert.Equal(t, videoapp.RenderFailed, last.status)
	assert.Contains(t, last.errMsg, "E_VIDEO_IR_INVALID")
	// quota compensation on failure
	assert.Equal(t, []string{"ws1/r1"}, store.released)
}

func TestWorker_PipelineFailure_FailsAndReleases(t *testing.T) {
	store := &fakeStore{rows: rowMap{"r1": rowWith(sampleIR())}}
	aud := &fakeAuditor{}
	pipe := &fakePipeline{fail: ErrNotConfigured}
	w := workerWith(t, store, &fakePub{}, aud, pipe)

	err := w.Work(t.Context(), job("r1"))
	require.Error(t, err, "silent-fail sentinel returned so river does not retry")

	last := store.updated[len(store.updated)-1]
	assert.Equal(t, videoapp.RenderFailed, last.status)
	assert.Contains(t, last.errMsg, ErrNotConfigured.Error())
	assert.NotEmpty(t, store.released, "quota released on failure")
	aud.mu.Lock()
	defer aud.mu.Unlock()
	assert.Contains(t, aud.recorded, videoapp.AuditRenderFailed)
}

func TestWorker_MissingRow_Noop(t *testing.T) {
	store := &fakeStore{} // rows nil → not found
	w := workerWith(t, store, &fakePub{}, &fakeAuditor{}, &fakePipeline{})
	require.NoError(t, w.Work(t.Context(), job("ghost")))
	assert.Empty(t, store.updated)
}

func TestWorker_StubPipeline_DefaultBuild(t *testing.T) {
	// The default (!capx) build's pickPipeline returns the stub: every render
	// fails with ErrNotConfigured (observable failure, not silent). Under the
	// capx tag the real pipeline is compiled instead — probe the type by its
	// error behavior so this test file compiles under both tags.
	w := NewWorker(WorkerDeps{Log: testLogger()})
	_, _, err := w.pipe.Run(t.Context(), w, renderRow{}, &videoapp.IR{}, videoapp.RenderParams{}, func(int) {})
	if !errors.Is(err, ErrNotConfigured) {
		t.Skipf("capx tag active (real pipeline, err=%v) — stub assertion not applicable", err)
	}
}

func TestWorker_SweepOrphans_NilPoolSafe(t *testing.T) {
	w := NewWorker(WorkerDeps{Log: testLogger()})
	assert.NotPanics(t, func() { w.SweepOrphans(t.Context()) })
}

// TestWorker_SweepOrphans_DBIntegration anchors the e2e agent3 Bug-2 quota
// tail against real SQL: the boot sweep now RELEASES the quota slot per
// reclaimed row (it used to fail rows while silently keeping the slot
// spent). Cases: (1) a stale running row is failed + released on its frozen
// quota_period; (2) a stale running row whose released_at is ALREADY stamped
// (interrupted attempt released, river retry re-entered running, then the
// process died) is failed but NOT re-released — the one-shot release claim;
// (3) a fresh running row is untouched. Uses newReconcileEnv (reconciler_test.go,
// same package) for the migration bootstrap.
func TestWorker_SweepOrphans_DBIntegration(t *testing.T) {
	pool := newReconcileEnv(t)
	ctx := context.Background()

	uniq := time.Now().UnixNano()
	var uid, wsID, projID string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'sweep test') RETURNING id`,
		fmt.Sprintf("sweep-%d@test.local", uniq)).Scan(&uid))
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, $2, $3) RETURNING id`,
		fmt.Sprintf("sweep-%d", uniq), "sweep", uid).Scan(&wsID))
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO video_project (id, workspace_id, title, created_by) VALUES ($1,$2,$3,$4) RETURNING id`,
		ids.NewV7(), wsID, "sweep proj", uid).Scan(&projID))

	mkRender := func(status string, released bool) string {
		id := ids.NewV7()
		if released {
			mustExec(t, pool, `
				INSERT INTO video_render (id, project_id, workspace_id, status, ir_snapshot, frames_total, created_by, quota_period, updated_at, released_at)
				VALUES ($1,$2,$3,$4,'{}'::jsonb,300,$5,'2026-10', now() - interval '2 hours', now() - interval '3 hours')`,
				id, projID, wsID, status, uid)
		} else {
			mustExec(t, pool, `
				INSERT INTO video_render (id, project_id, workspace_id, status, ir_snapshot, frames_total, created_by, quota_period, updated_at)
				VALUES ($1,$2,$3,$4,'{}'::jsonb,300,$5,'2026-10', now() - interval '2 hours')`,
				id, projID, wsID, status, uid)
		}
		return id.String()
	}

	// (1) plain zombie: running, 2h stale → swept + released.
	zombie := mkRender(videoapp.RenderRunning, false)
	// (2) already-released zombie: interrupted attempt released earlier, the
	// river retry re-entered running, then the process died → swept, NOT re-released.
	alreadyReleased := mkRender(videoapp.RenderRunning, true)
	// (3) fresh running row (a healthy render mid-flight in another live
	// process) → untouched.
	fresh := ids.NewV7()
	mustExec(t, pool, `
		INSERT INTO video_render (id, project_id, workspace_id, status, ir_snapshot, frames_total, created_by, quota_period)
		VALUES ($1,$2,$3,'running','{}'::jsonb,300,$4,'2026-10')`,
		fresh, projID, wsID, uid)

	qr := &fakeQuotaRelease{}
	aud := &fakeAuditor{}
	w := NewWorker(WorkerDeps{
		Pool: pool, QuotaRelease: qr, Audit: aud, Log: testLogger(),
	})
	w.SetClock(func() time.Time { return time.Now() })
	w.SweepOrphans(ctx)

	// Both stale rows closed with the interrupted detail.
	for _, id := range []string{zombie, alreadyReleased} {
		var status, errMsg string
		var releasedAt *time.Time
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT status, error, released_at FROM video_render WHERE id=$1`, id).
			Scan(&status, &errMsg, &releasedAt))
		assert.Equal(t, videoapp.RenderFailed, status, id)
		assert.Equal(t, "interrupted: process restarted", errMsg, id)
		require.NotNil(t, releasedAt, "released_at CAS stamped: %s", id)
	}

	// Fresh row untouched (still running, no error).
	var ctrlStatus string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT status FROM video_render WHERE id=$1`, fresh).Scan(&ctrlStatus))
	assert.Equal(t, videoapp.RenderRunning, ctrlStatus)

	// Exactly ONE release: the already-released zombie keeps its claim.
	assert.Equal(t,
		[]string{wsID + ":" + videoapp.QuotaKey + "@2026-10"},
		qr.released, "one release on the frozen period; the pre-released row is not re-released")

	// Audit recorded the interruption per reclaimed row.
	aud.mu.Lock()
	n := 0
	for _, a := range aud.recorded {
		if a == videoapp.AuditRenderInterrupt {
			n++
		}
	}
	aud.mu.Unlock()
	assert.Equal(t, 2, n, "one interrupted audit per reclaimed row")

	_, _ = pool.Exec(ctx, `DELETE FROM video_render WHERE project_id=$1`, projID)
	_, _ = pool.Exec(ctx, `DELETE FROM video_project WHERE id=$1`, projID)
	_, _ = pool.Exec(ctx, `DELETE FROM workspace WHERE id=$1`, wsID)
	_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id=$1`, uid)
}

// --- quota release port wiring (worker-side compensation) ---

func TestWorker_QuotaReleasePort(t *testing.T) {
	// The port path fires only when no rowStore is wired (pure-port mode).
	qr := &fakeQuotaRelease{}
	w := NewWorker(WorkerDeps{Log: testLogger(), QuotaRelease: qr})
	row := renderRow{ID: "r1", WorkspaceID: "ws1"}
	w.releaseQuota(t.Context(), &row)
	qr.mu.Lock()
	defer qr.mu.Unlock()
	assert.Contains(t, qr.released, "ws1:"+videoapp.QuotaKey)
}

// --- subtitle degradation note (round-2 soft/degrade closure) ---

// notePipeline returns a soft-degradation note with its output key — what
// capxPipeline.Run produces after a burn→soft degrade.
type notePipeline struct {
	note string
}

func (n *notePipeline) Run(_ context.Context, _ *Worker, row renderRow, _ *videoapp.IR, _ videoapp.RenderParams, _ func(int)) (string, string, error) {
	return "video/ws1/renders/" + row.ID + "/output.mp4", n.note, nil
}

func TestWorker_SucceededCarriesDegradationNote(t *testing.T) {
	// A non-fatal degradation note must ride the succeeded write without
	// flipping the row to failed: the state machine keys off status, and the
	// error column merely carries the note (log/WS/audit surface it).
	const note = "subtitle degraded: burn→soft (no libass)"
	store := &fakeStore{rows: rowMap{"r1": rowWith(sampleIR())}}
	pub := &fakePub{}
	aud := &fakeAuditor{}
	w := workerWith(t, store, pub, aud, &notePipeline{note: note})

	require.NoError(t, w.Work(t.Context(), job("r1")))
	last := store.updated[len(store.updated)-1]
	assert.Equal(t, videoapp.RenderSucceeded, last.status, "note must not flip the row to failed")
	assert.Equal(t, note, last.errMsg, "note persisted on the succeeded row")
	assert.Empty(t, store.released, "no quota release on success")
	aud.mu.Lock()
	defer aud.mu.Unlock()
	assert.Contains(t, aud.recorded, videoapp.AuditRenderCompleted)
	assert.NotContains(t, aud.recorded, videoapp.AuditRenderFailed)
}

// --- batch-2 guard regressions (delivery-audit-video-studio §4 P4/P5) ---

func TestWorker_TerminalSucceeded_StaleAttemptSkipped(t *testing.T) {
	// A retry re-entering an already-succeeded render must not re-run the
	// pipeline, re-write, re-release quota, or flip the row back to running.
	store := &fakeStore{rows: rowMap{"r1": func() renderRow {
		r := rowWith(sampleIR())
		r.Status = videoapp.RenderSucceeded
		r.OutputKey = "video/ws1/renders/r1/output.mp4"
		return r
	}()}}
	pub := &fakePub{}
	aud := &fakeAuditor{}
	pipe := &fakePipeline{frames: 60}
	w := workerWith(t, store, pub, aud, pipe)
	require.NoError(t, w.Work(t.Context(), job("r1")))
	assert.Empty(t, store.updated, "no writes on stale attempt")
	assert.Empty(t, store.released, "no quota release on stale attempt")
	assert.Empty(t, pub.events, "no WS frames on stale attempt")
	assert.Empty(t, aud.recorded, "no duplicate audit on stale attempt")
}

func TestWorker_TerminalFailed_StaleAttemptSkipped(t *testing.T) {
	store := &fakeStore{rows: rowMap{"r1": func() renderRow {
		r := rowWith(sampleIR())
		r.Status = videoapp.RenderFailed
		r.Error = "boom"
		return r
	}()}}
	aud := &fakeAuditor{}
	w := workerWith(t, store, &fakePub{}, aud, &fakePipeline{frames: 60})
	require.NoError(t, w.Work(t.Context(), job("r1")))
	assert.Empty(t, store.updated)
	assert.Empty(t, store.released, "failed row already released by the losing attempt")
	assert.Empty(t, aud.recorded, "no duplicate failed audit")
}

func TestWorker_FailFlow_ExactlyOneQuotaRelease(t *testing.T) {
	// Normal failing flow: exactly one release despite transition+release
	// being separate steps (the fail-path ErrTerminalSkip guard prevents a
	// second release if another actor closed the row first — audit §4 P3).
	store := &fakeStore{rows: rowMap{"r1": rowWith(sampleIR())}}
	pipe := &fakePipeline{fail: errors.New("boom")}
	w := workerWith(t, store, &fakePub{}, &fakeAuditor{}, pipe)
	err := w.Work(t.Context(), job("r1"))
	// river.JobCancel = non-retryable: Work surfaces the wrapped sentinel.
	var jce *rivertype.JobCancelError
	require.ErrorAs(t, err, &jce, "fail path must be non-retryable (river.JobCancel)")
	assert.Len(t, store.released, 1, "exactly one quota release per render")
}

func TestWorker_DrainCancellation_LeavesRunningForRetry(t *testing.T) {
	// Drain / soft stop: the pipeline observes ctx cancellation while the row
	// is still running. The row must stay running with quota/lease/budget
	// untouched so River's retry re-enters the deterministic snapshot without
	// double-refunding or re-charging; a terminal interrupt is reserved for
	// user cancellation.
	store := &fakeStore{rows: rowMap{"r1": rowWith(sampleIR())}}
	pub := &fakePub{}
	aud := &fakeAuditor{}
	pipe := &cancelPipeline{started: make(chan struct{})}
	w := workerWith(t, store, pub, aud, pipe)

	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		// let Work start, then cancel mid-pipeline (soft-stop / job timeout)
		pipe.waitStarted()
		cancel()
	}()
	err := w.Work(ctx, job("r1"))
	require.ErrorIs(t, err, context.Canceled)

	store.mu.Lock()
	for _, u := range store.updated {
		assert.NotEqual(t, videoapp.RenderInterrupted, u.status,
			"drain must not write a terminal interrupted row")
	}
	store.mu.Unlock()
	assert.Equal(t, videoapp.RenderRunning, store.status("r1"), "row stays running for river retry")
	assert.Empty(t, store.released, "drain must not release compensation before the render is terminal")
	aud.mu.Lock()
	assert.NotContains(t, aud.recorded, videoapp.AuditRenderInterrupt)
	aud.mu.Unlock()
}

func TestWorker_UserCancel_DoesNotOverwriteTerminalState(t *testing.T) {
	// User cancel: CancelByUser already flipped the row to the terminal
	// interrupted state (and released compensation/audited/pushed) before the
	// in-flight cancel fires. The worker branch must not rewrite error/audit/
	// release; it returns the cancellation error so river marks the job
	// cancelled.
	store := &fakeStore{rows: rowMap{"r1": rowWith(sampleIR())}}
	pub := &fakePub{}
	aud := &fakeAuditor{}
	pipe := &cancelPipeline{started: make(chan struct{})}
	w := workerWith(t, store, pub, aud, pipe)

	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		pipe.waitStarted()
		store.setStatus("r1", videoapp.RenderInterrupted)
		cancel()
	}()
	err := w.Work(ctx, job("r1"))
	require.ErrorIs(t, err, context.Canceled)

	store.mu.Lock()
	last := store.updated[len(store.updated)-1]
	store.mu.Unlock()
	assert.Equal(t, videoapp.RenderRunning, last.status,
		"the only write is the initial running transition; the terminal cancel write belongs to CancelByUser")
	assert.Equal(t, videoapp.RenderInterrupted, store.status("r1"))
	assert.Empty(t, store.released, "worker must not double-release a user-canceled render")
	aud.mu.Lock()
	assert.NotContains(t, aud.recorded, videoapp.AuditRenderInterrupt)
	aud.mu.Unlock()
}

func TestWorker_TerminalInterrupted_StaleAttemptCancelsJob(t *testing.T) {
	// A retry reaching an interrupted (terminal canceled) row must not run
	// the pipeline or report the river job completed — it cancels the job so
	// river_job and video_render agree.
	store := &fakeStore{rows: rowMap{"r1": func() renderRow {
		r := rowWith(sampleIR())
		r.Status = videoapp.RenderInterrupted
		r.Error = "canceled by user"
		return r
	}()}}
	w := workerWith(t, store, &fakePub{}, &fakeAuditor{}, &fakePipeline{frames: 60})
	err := w.Work(t.Context(), job("r1"))
	var jce *rivertype.JobCancelError
	require.ErrorAs(t, err, &jce, "stale interrupted attempt must return river.JobCancel")
	assert.Empty(t, store.updated, "no writes on stale attempt")
	assert.Empty(t, store.released)
}

// blockingPipeline holds the render open until released while the heartbeat
// goroutine ticks.
type blockingPipeline struct {
	started chan struct{}
	release chan struct{}
}

func (p *blockingPipeline) Run(_ context.Context, _ *Worker, row renderRow, _ *videoapp.IR, _ videoapp.RenderParams, _ func(int)) (string, string, error) {
	close(p.started)
	<-p.release
	return "video/ws1/renders/" + row.ID + "/output.mp4", "", nil
}

func TestWorker_HeartbeatTouchesRowWhileRunning(t *testing.T) {
	store := &fakeStore{rows: rowMap{"r1": rowWith(sampleIR())}}
	pipe := &blockingPipeline{started: make(chan struct{}), release: make(chan struct{})}
	w := workerWith(t, store, &fakePub{}, &fakeAuditor{}, pipe)
	w.heartbeatEvery = 5 * time.Millisecond

	done := make(chan error, 1)
	go func() { done <- w.Work(t.Context(), job("r1")) }()
	select {
	case <-pipe.started:
	case <-time.After(2 * time.Second):
		t.Fatal("pipeline did not start")
	}
	require.Eventually(t, func() bool { return store.touchCount() > 0 }, 2*time.Second, 5*time.Millisecond,
		"heartbeat must refresh the running row while the pipeline is active")
	close(pipe.release)
	require.NoError(t, <-done)
}

// cancelPipeline fails with context.Canceled once ctx dies.
//
// started is initialized EAGERLY at struct construction (test body uses
// &cancelPipeline{started: make(chan struct{})}) — a lazily-made channel
// here races between waitStarted and Run (both would create different
// channels and waitStarted blocks forever; audit gate F-G3-1, 2/8 runs).
type cancelPipeline struct {
	started chan struct{}
	once    sync.Once
}

func (c *cancelPipeline) waitStarted() {
	<-c.started
}

func (c *cancelPipeline) Run(ctx context.Context, _ *Worker, _ renderRow, _ *videoapp.IR, _ videoapp.RenderParams, _ func(int)) (string, string, error) {
	c.once.Do(func() { close(c.started) })
	<-ctx.Done()
	return "", "", ctx.Err()
}

// compile-time guards: fakes satisfy their ports.
var (
	_ rowStore         = (*fakeStore)(nil)
	_ Publisher        = (*fakePub)(nil)
	_ Auditor          = (*fakeAuditor)(nil)
	_ QuotaReleasePort = (*fakeQuotaRelease)(nil)
	_ pipeline         = (*fakePipeline)(nil)
)

// TestRenderJobBudget pins the freefilm P0-8 shape: base + 1.5s/frame,
// floored for degenerate inputs and capped at 90min (below the client-level
// CAPX_RENDER_JOB_TIMEOUT backstop so the worker's precise message wins).
func TestRenderJobBudget(t *testing.T) {
	cases := []struct {
		frames int
		want   time.Duration
	}{
		{0, 5*time.Minute + 1500*time.Millisecond},     // degenerate → 1 frame
		{-3, 5*time.Minute + 1500*time.Millisecond},    // ditto
		{300, 5*time.Minute + 450000*time.Millisecond}, // a 10s template film ≈ 12.5min
		{1800, 5*time.Minute + 2700*time.Second},       // the hero film ≈ 50min
		{36000, 90 * time.Minute},                      // 600s@60fps ceiling → cap
	}
	for _, c := range cases {
		if got := renderJobBudget(c.frames); got != c.want {
			t.Errorf("renderJobBudget(%d) = %v, want %v", c.frames, got, c.want)
		}
	}
}
