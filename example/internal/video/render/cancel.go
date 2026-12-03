package render

// Canceler is the explicit, injected implementation of the user-facing
// render-cancel surface (freefilm P1-12; remediation plan Task 17 removed
// the package-level SetCancelEnv slot). The row CAS (queued|running →
// interrupted with the SAME one-shot quota-release claim the fail path uses,
// released_at) is the CROSS-INSTANCE truth; the injected app.CancelRegistry
// accelerates the in-process stop. Wire it once in main.go next to the
// worker construction and hand the same instance to RenderService.

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	videoapp "myproduct/internal/video/app"
)

// CancelerDeps carries everything CancelByUser needs (the same wiring the
// worker uses, so the CAS and the in-flight cancel see the same values).
// Nil fields degrade: without a pool cancels report ErrNoStore; audit and
// publish are optional; without cancels the in-flight acceleration is
// skipped (the DB CAS alone still governs).
type CancelerDeps struct {
	Pool    *pgxpool.Pool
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
	rows, err := c.deps.Pool.Query(ctx, `
		WITH target AS (
			SELECT id, workspace_id, project_id, created_by, quota_period,
			       to_char(created_at, 'YYYY-MM') AS created_month,
			       released_at IS NULL AS release_claim
			FROM video_render
			WHERE id=$1 AND workspace_id=$2 AND status IN ('queued','running')
			FOR UPDATE
		)
		UPDATE video_render vr
		SET status='interrupted', error='canceled by user', finished_at=now(),
		  released_at = CASE WHEN vr.released_at IS NULL THEN now() ELSE vr.released_at END
		FROM target t
		WHERE vr.id=t.id
		RETURNING t.workspace_id, t.project_id, t.created_by, t.id::text, t.quota_period, t.created_month, t.release_claim`,
		renderID, workspaceID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var wsID, projectID, createdBy, id, quotaPeriod, createdMonth string
		var claim bool
		if err := rows.Scan(&wsID, &projectID, &createdBy, &id, &quotaPeriod, &createdMonth, &claim); err != nil {
			return stopped, err
		}
		stopped = true
		if claim {
			releaseRenderQuota(ctx, c.deps.Quota, c.deps.Log, id, wsID, quotaPeriod, createdMonth)
		}
		if c.deps.Audit != nil {
			c.deps.Audit.Record(ctx, &wsID, createdBy, videoapp.AuditRenderInterrupt, "video_render", id,
				map[string]any{"project_id": projectID, "reason": "canceled by user"})
		}
		w := &Worker{deps: WorkerDeps{Publish: c.deps.Publish, Log: c.deps.Log}}
		w.pushState(ctx, &renderRow{ID: id, ProjectID: projectID, Status: videoapp.RenderInterrupted}, "canceled by user")
	}
	if err := rows.Err(); err != nil {
		return stopped, err
	}
	if stopped && c.deps.Cancels != nil && c.deps.Cancels.Cancel(renderID) {
		c.deps.Log.Info("video render canceled by user, in-flight capture context fired", "render_id", renderID)
	}
	return stopped, nil
}
