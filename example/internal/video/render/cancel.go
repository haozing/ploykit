package render

// Canceler is the explicit, injected implementation of the user-facing
// render-cancel surface (freefilm P1-12; remediation plan Task 17 removed
// the package-level SetCancelEnv slot). In ONE transaction the row CASes
// queued|running → interrupted (terminal) and the paired river job is
// cancelled through JobCancelTx:
//
//   - a queued job is immediately marked cancelled and never runs;
//   - a running job is marked for cancellation and the client holding it
//     receives River's cross-instance cancel notification, cancelling the
//     job's context so the capture/encode pipeline stops (works when the
//     cancel request lands on a different instance than the render);
//   - the job lands in the cancelled state instead of being retried or
//     reported completed.
//
// After the commit the local in-flight cancel hook fires immediately, then
// compensation runs through the shared retryable releaseRunner path
// (claim → quota → lease → budget → completion); a failed release stays
// pending for the reconciler. Reports whether a live render was actually
// stopped (false = already terminal, missing, or not in the caller's
// workspace — the adapters map that to 409 E_VIDEO_RENDER_NOT_CANCELLABLE via
// RenderService). Wire it once in main.go next to the worker construction and
// hand the same instance to RenderService.

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	videoapp "myproduct/internal/video/app"
)

// CancelerDeps carries everything CancelByUser needs (the same wiring the
// worker uses, so the CAS and the in-flight cancel see the same values).
// Nil fields degrade: without a pool cancels report ErrNoStore; without a
// river client the row is still cancelled but cross-instance job cancellation
// is unavailable; audit and publish are optional; without cancels the
// in-flight acceleration is skipped (the DB CAS alone still governs).
type CancelerDeps struct {
	Pool    *pgxpool.Pool
	Client  *river.Client[pgx.Tx]
	Quota   QuotaReleasePort
	Audit   Auditor
	Publish Publisher
	Log     *slog.Logger
	// Cancels is the shared in-flight render registry (Task 17): the same
	// app.CancelRegistry instance the Worker holds. Optional (nil-safe).
	Cancels *videoapp.CancelRegistry
}

// Canceler implements videoapp.RenderCanceler.
type Canceler struct {
	deps CancelerDeps
}

// NewCanceler assembles the cancel surface (composition-root call site).
func NewCanceler(deps CancelerDeps) *Canceler {
	if deps.Log == nil {
		deps.Log = slog.Default()
	}
	return &Canceler{deps: deps}
}

// CancelByUser stops a queued/running render on behalf of a workspace member.
// Reports whether a live render was actually stopped (false = already
// terminal, missing, or not in the caller's workspace — the adapters map
// that to 409 E_VIDEO_RENDER_NOT_CANCELLABLE via RenderService).
func (c *Canceler) CancelByUser(ctx context.Context, workspaceID, renderID, userID string) (stopped bool, err error) {
	if c.deps.Pool == nil {
		return false, ErrNoStore
	}
	log := c.deps.Log
	if log == nil {
		log = slog.Default()
	}
	tx, err := c.deps.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	var wsID, projectID, createdBy, id string
	var framesDone, framesTotal int
	err = tx.QueryRow(ctx, `
		SELECT id::text, workspace_id::text, project_id::text, created_by, frames_done, frames_total
		FROM video_render
		WHERE id=$1 AND workspace_id=$2 AND status IN ('queued','running')
		FOR UPDATE`, renderID, workspaceID).
		Scan(&id, &wsID, &projectID, &createdBy, &framesDone, &framesTotal)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE video_render
		SET status='interrupted', error='canceled by user', finished_at=now(), updated_at=now()
		WHERE id=$1`, id); err != nil {
		return false, err
	}
	if c.deps.Client != nil {
		// Cancel every live job carrying this render id in the same
		// transaction: the DB write and the job cancel commit together, so a
		// crashed/rolled-back cancel cannot leave the row interrupted while
		// the job keeps running (or vice versa).
		jobIDs, jerr := liveJobIDsTx(ctx, tx, id)
		if jerr != nil {
			return false, jerr
		}
		for _, jobID := range jobIDs {
			if _, cerr := c.deps.Client.JobCancelTx(ctx, tx, jobID); cerr != nil {
				return false, cerr
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	stopped = true

	// Local fast path: wake the in-process capture context before the
	// compensation round-trips below (cross-instance renders are woken by
	// River's cancel notification from JobCancelTx).
	if c.deps.Cancels != nil && c.deps.Cancels.Cancel(id) {
		log.Info("video render canceled by user, in-flight capture context fired", "render_id", id)
	}

	now := time.Now().UTC()
	// Cancelled work runs the same retryable compensation as the worker
	// and reconciler: claim → quota refund → lease delete → budget refund
	// → completion marker. A failure aborts the claim and leaves the row
	// pending for the reconciler retry scan.
	runner := releaseRunner{pool: c.deps.Pool, port: c.deps.Quota, log: log}
	if _, rerr := runner.attempt(ctx, id, now); rerr != nil {
		log.Warn("video render cancel quota release failed; left pending",
			"render_id", id, "err", rerr)
	}
	// The audit actor is the user who performed the cancellation; createdBy
	// is the render's creator and rides in meta for attribution.
	actor := userID
	if actor == "" {
		actor = createdBy
	}
	if c.deps.Audit != nil {
		c.deps.Audit.Record(ctx, &wsID, actor, videoapp.AuditRenderInterrupt, "video_render", id,
			map[string]any{"project_id": projectID, "reason": "canceled by user", "created_by": createdBy})
	}
	w := &Worker{deps: WorkerDeps{Publish: c.deps.Publish, Log: log}}
	w.pushState(ctx, &renderRow{
		ID: id, ProjectID: projectID, WorkspaceID: wsID, Status: videoapp.RenderInterrupted,
		FramesDone: framesDone, FramesTotal: framesTotal,
	}, "canceled by user")
	return true, nil
}

// liveJobIDsTx lists the river jobs currently paired with a render row
// (available/running/retryable/scheduled). Finalized jobs are ignored —
// JobCancelTx documents that it makes no changes for them.
func liveJobIDsTx(ctx context.Context, tx pgx.Tx, renderID string) ([]int64, error) {
	rows, err := tx.Query(ctx, `
		SELECT id FROM river_job
		WHERE kind=$1 AND args->>'render_id'=$2
		  AND state IN ('available','running','retryable','scheduled')
		ORDER BY id DESC`, videoapp.RenderKind, renderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
