package videoapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/pg"
	"github.com/haozing/ploykit/platform/webx"
)

// RenderService owns the render lifecycle surface (remediation plan Task 17,
// completed by delivery-audit P1-13): submission (SubmitRender — the §4.6
// gate order: capability → params → snapshot → geometry → quota + row + river
// job + audit in ONE transaction), status reads (GetRender/ListRenders), the
// idempotency replay loader (renderBySubmissionKey) and the user-facing
// cancel. Like the other split services it holds the parent ProjectService
// (one backing state, split responsibility) — the façade methods delegate
// here with one-line bodies. Cancel goes through the RenderCanceler port —
// the implementation (render.NewCanceler) performs the DB CAS and fires the
// injected CancelRegistry — so HTTP and MCP faces call THIS service (through
// the façade) and never import the render package. The composition root
// wires one RenderService and both faces share it.
type RenderService struct {
	svc    *ProjectService
	cancel RenderCanceler
}

// NewRenderService assembles the render surface. cancel nil = cancel calls
// fail closed (ErrNotConfigured-shaped pool error comes from the unwired
// implementation; here a nil port answers not-cancellable, mirroring the
// "capability absent" posture of every other optional surface).
func NewRenderService(parent *ProjectService, cancel RenderCanceler) *RenderService {
	return &RenderService{svc: parent, cancel: cancel}
}

// Cancel stops a queued/running render on behalf of a workspace member
// (freefilm P1-12): the row CASes to interrupted (quota released through the
// released_at one-shot claim) and the in-flight capture/encode context is
// canceled. Reports whether a live render was stopped — the adapters map
// false to 409 E_VIDEO_RENDER_NOT_CANCELLABLE.
func (r *RenderService) Cancel(ctx context.Context, p *webx.Principal, renderID string) (*Render, error) {
	if r.cancel == nil {
		return nil, ErrRenderNotCancellable
	}
	stopped, err := r.cancel.CancelByUser(ctx, p.WorkspaceID, renderID, p.UserID)
	if err != nil {
		return nil, err
	}
	if !stopped {
		return nil, ErrRenderNotCancellable
	}
	return &Render{ID: renderID, Workspace: p.WorkspaceID, Status: RenderInterrupted}, nil
}

// SubmitRender is the render gate (§4.6 order, fixed): CapAvailable check →
// quota ConsumeWith(idempotency=renderID) → INSERT video_render(queued,
// ir_snapshot) → Enqueue → audit. Reversing any two steps breaks the
// fail-closed property (a queued row with no quota, or spent quota with no
// row).
func (r *RenderService) SubmitRender(ctx context.Context, p *webx.Principal, projectID string, params RenderParams, expectedVersion *int, submissionKey string) (*Render, error) {
	s := r.svc
	ok, aerr := s.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return nil, aerr
	}
	if !ok {
		return nil, ErrForbidden
	}
	// 1. capability gate BEFORE any side effect
	if s.ports.Cap == nil || !s.ports.Cap.CapAvailable() {
		return nil, ErrNotConfigured
	}
	// 1b. render-parameter range gate (e2e agent3 Bug-3): pure check, no pool
	// touch — a bad submission must fail closed before the quota transaction.
	if perr := params.validate(); perr != nil {
		return nil, perr
	}
	// snapshot the project (also validates ownership)
	pr, err := s.Get(ctx, p, projectID)
	if err != nil {
		return nil, err
	}
	if expectedVersion != nil && *expectedVersion != pr.Version {
		return nil, conflict(pr.Version)
	}
	params.normalize(pr.IR)

	// 1c. geometry gate (remediation plan Task 2 / F-02): resolve the output
	// geometry against the snapshot IR BEFORE the quota transaction — a
	// rejected geometry (inherit with an overriding size, aspect change,
	// odd target) costs no quota, creates no render row and no river job.
	// The decision itself is recomputed by the worker pipeline, so params +
	// snapshot stay the joint reproduction key.
	if _, gerr := ResolveGeometry(pr.IR, params); gerr != nil {
		return nil, gerr
	}

	// 2. ONE transaction for the whole submission (audit §4 P2): quota
	// charge (idem-keyed) + render row + river job + audit commit or roll
	// back together — no window where quota is spent without a row,
	// or a row exists without a charge.
	//
	// Task 17: the consumption period AND the replay classification come
	// through QuotaPort (Period / IsIdemReplay) — the domain no longer
	// imports the quota package. No quota port (pure-port tests) = no
	// consumption; the row still carries the documented YYYY-MM period shape.
	period := s.now().UTC().Format("2006-01")
	if s.ports.Quota != nil {
		period = s.ports.Quota.Period(s.now())
	}
	renderID := ids.NewV7().String()
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if s.ports.Quota != nil {
		if qerr := s.ports.Quota.ConsumeWithTx(ctx, tx, p.WorkspaceID, QuotaKey, 1, s.now(), submissionKey); qerr != nil {
			if s.ports.Quota.IsIdemReplay(qerr) {
				// Duplicate submission (network retry / agent double-call):
				// return the row the first submission created instead of an
				// error — the agent sees its render, no double charge.
				tx.Rollback(ctx)
				return r.renderBySubmissionKey(ctx, p.WorkspaceID, submissionKey)
			}
			return nil, qerr
		}
	}
	var row Render
	err = tx.QueryRow(ctx, `
		INSERT INTO video_render (id, project_id, workspace_id, status, params, ir_snapshot, frames_total, created_by, submission_key, quota_period)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		RETURNING id, project_id, workspace_id, status, params, frames_done, frames_total, output_key, error,
		          created_by, created_at, updated_at, finished_at`,
		renderID, projectID, p.WorkspaceID, RenderQueued, mustJSON(params), irBytes(pr.IR),
		DurationFrames(pr.IR, params.FPS), p.UserID, submissionKey, period).
		Scan(&row.ID, &row.ProjectID, &row.Workspace, &row.Status, &paramsDest{&row.Params}, &row.FramesDone, &row.FramesTotal,
			&row.OutputKey, &row.Error, &row.CreatedBy, &row.CreatedAt, &row.UpdatedAt, &row.FinishedAt)
	if err != nil {
		// The (workspace_id, submission_key) unique index rejects a duplicate
		// when quota is not wired (or key set but quota nil): same replay
		// contract as the idem table.
		if submissionKey != "" && pg.IsUniqueViolation(err, "uq_video_render_submission") {
			tx.Rollback(ctx)
			return r.renderBySubmissionKey(ctx, p.WorkspaceID, submissionKey)
		}
		return nil, err
	}
	if s.ports.Enqueue != nil {
		if eerr := s.ports.Enqueue.InsertTx(ctx, tx, RenderArgs{RenderID: renderID},
			&river.InsertOpts{Queue: RenderQueue}); eerr != nil {
			return nil, eerr
		}
	}
	if s.ports.Audit != nil {
		if aerr := s.ports.Audit.RecordTx(ctx, tx, &p.WorkspaceID, p.UserID,
			AuditRenderCreated, "video_render", renderID,
			map[string]any{"project_id": projectID, "origin": originOf(ctx), "idempotent": submissionKey != ""}); aerr != nil {
			return nil, aerr
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &row, nil
}

// renderBySubmissionKey loads the render a previous submission with the
// same idempotency key created (replay path).
func (r *RenderService) renderBySubmissionKey(ctx context.Context, wsID, key string) (*Render, error) {
	var row Render
	err := r.svc.pool.QueryRow(ctx, `
		SELECT id, project_id, workspace_id, status, params, frames_done, frames_total, output_key, error,
		       created_by, created_at, updated_at, finished_at
		FROM video_render WHERE workspace_id=$1 AND submission_key=$2`, wsID, key).
		Scan(&row.ID, &row.ProjectID, &row.Workspace, &row.Status, &paramsDest{&row.Params}, &row.FramesDone, &row.FramesTotal,
			&row.OutputKey, &row.Error, &row.CreatedBy, &row.CreatedAt, &row.UpdatedAt, &row.FinishedAt)
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// GetRender loads one render (membership enforced through the workspace).
func (r *RenderService) GetRender(ctx context.Context, p *webx.Principal, renderID string) (*Render, error) {
	if !uuidShape(renderID) {
		return nil, ErrRenderNotFound
	}
	ok, aerr := r.svc.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return nil, aerr
	}
	if !ok {
		return nil, ErrForbidden
	}
	var row Render
	err := r.svc.pool.QueryRow(ctx, `
		SELECT id, project_id, workspace_id, status, params, frames_done, frames_total,
		       output_key, error, created_by, created_at, updated_at, finished_at
		FROM video_render WHERE id=$1 AND workspace_id=$2`, renderID, p.WorkspaceID).
		Scan(&row.ID, &row.ProjectID, &row.Workspace, &row.Status, &paramsDest{&row.Params}, &row.FramesDone, &row.FramesTotal,
			&row.OutputKey, &row.Error, &row.CreatedBy, &row.CreatedAt, &row.UpdatedAt, &row.FinishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRenderNotFound
	}
	if err != nil {
		return nil, err
	}
	row.deriveURLs()
	return &row, nil
}

// ListRenders lists a project's render history, newest first.
func (r *RenderService) ListRenders(ctx context.Context, p *webx.Principal, projectID string) ([]Render, error) {
	if !uuidShape(projectID) {
		return nil, ErrProjectNotFound
	}
	ok, aerr := r.svc.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return nil, aerr
	}
	if !ok {
		return nil, ErrForbidden
	}
	rows, err := r.svc.pool.Query(ctx, `
		SELECT id, project_id, workspace_id, status, params, frames_done, frames_total,
		       output_key, error, created_by, created_at, updated_at, finished_at
		FROM video_render WHERE project_id=$1 AND workspace_id=$2
		ORDER BY created_at DESC LIMIT 100`, projectID, p.WorkspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Render{}
	for rows.Next() {
		var row Render
		var pd RenderParams
		row.Params = pd
		if err := rows.Scan(&row.ID, &row.ProjectID, &row.Workspace, &row.Status, &paramsDest{&row.Params}, &row.FramesDone, &row.FramesTotal,
			&row.OutputKey, &row.Error, &row.CreatedBy, &row.CreatedAt, &row.UpdatedAt, &row.FinishedAt); err != nil {
			return nil, err
		}
		row.deriveURLs()
		out = append(out, row)
	}
	return out, rows.Err()
}

// deriveURLs fills the REST convenience fields from OutputKey (openapi
// VideoRender schema). Thumb: the pipeline writes <render>/thumb.png next to
// output.mp4 (§4.9.6 — first frame of the encoded deliverable via
// capx.ExtractFrameAt); absent when the render never succeeded or the
// best-effort extraction failed.
func (r *Render) deriveURLs() {
	if r.OutputKey != "" {
		r.OutputURL = "/api/video/files/" + r.OutputKey
		if thumb := strings.Replace(r.OutputKey, "output.mp4", "thumb.png", 1); thumb != r.OutputKey {
			r.ThumbURL = "/api/video/files/" + thumb
		}
	}
}

// paramsDest adapts *RenderParams for row scanning.
type paramsDest struct{ dst *RenderParams }

func (d paramsDest) Scan(src any) error {
	b, ok := src.([]byte)
	if !ok && src != nil {
		return fmt.Errorf("params column not []byte")
	}
	if len(b) > 0 {
		if err := json.Unmarshal(b, d.dst); err != nil {
			return err
		}
	}
	return nil
}
