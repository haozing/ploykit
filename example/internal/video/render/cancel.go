package render

// CancelByUser stops a queued/running render on behalf of a workspace member
// (freefilm P1-12). The row CASes queued|running -> interrupted and a
// registered in-flight context is canceled so the capture/encode pipeline
// stops instead of finishing into a discarded render. Compensation then runs
// through the shared retryable releaseRunner path (claim → quota → lease →
// budget → completion); a failed release stays pending for the reconciler.
// Reports whether a live render was actually stopped (false = already
// terminal, missing, or not in the caller's workspace).
//
// The surface lives package-level (not on WorkerDeps) because the HTTP/MCP
// adapters import this package, not the reverse — wire it with SetCancelEnv
// from main.go next to the worker construction.

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	videoapp "myproduct/internal/video/app"
)

var cancelEnv struct {
	pool    *pgxpool.Pool
	qr      QuotaReleasePort
	log     *slog.Logger
	audit   Auditor
	publish Publisher
}

// SetCancelEnv wires the user-facing cancel surface. Nil fields degrade:
// without a pool cancels report ErrNoStore; audit/publish are optional.
func SetCancelEnv(pool *pgxpool.Pool, qr QuotaReleasePort, audit Auditor, publish Publisher, log *slog.Logger) {
	cancelEnv.pool = pool
	cancelEnv.qr = qr
	cancelEnv.audit = audit
	cancelEnv.publish = publish
	cancelEnv.log = log
}

// CancelByUser implements the semantics described above.
func CancelByUser(ctx context.Context, workspaceID, renderID, userID string) (stopped bool, err error) {
	if cancelEnv.pool == nil {
		return false, ErrNoStore
	}
	rows, err := cancelEnv.pool.Query(ctx, `
		WITH target AS (
			SELECT id, workspace_id, project_id, created_by
			FROM video_render
			WHERE id=$1 AND workspace_id=$2 AND status IN ('queued','running')
			FOR UPDATE
		)
		UPDATE video_render vr
		SET status='interrupted', error='canceled by user', finished_at=now(), updated_at=now()
		FROM target t
		WHERE vr.id=t.id
		RETURNING t.workspace_id, t.project_id, t.created_by, t.id::text`,
		renderID, workspaceID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	now := time.Now().UTC()
	runner := releaseRunner{pool: cancelEnv.pool, port: cancelEnv.qr, log: cancelEnv.log}
	for rows.Next() {
		var wsID, projectID, createdBy, id string
		if err := rows.Scan(&wsID, &projectID, &createdBy, &id); err != nil {
			return stopped, err
		}
		stopped = true
		// Cancelled work runs the same retryable compensation as the worker
		// and reconciler: claim → quota refund → lease delete → budget refund
		// → completion marker. A failure aborts the claim and leaves the row
		// pending for the reconciler retry scan.
		if _, rerr := runner.attempt(ctx, id, now); rerr != nil {
			if cancelEnv.log != nil {
				cancelEnv.log.Warn("video render cancel quota release failed; left pending",
					"render_id", id, "err", rerr)
			}
		}
		if cancelEnv.audit != nil {
			cancelEnv.audit.Record(ctx, &wsID, createdBy, videoapp.AuditRenderInterrupt, "video_render", id,
				map[string]any{"project_id": projectID, "reason": "canceled by user"})
		}
		w := &Worker{deps: WorkerDeps{Publish: cancelEnv.publish, Log: cancelEnv.log}}
		w.pushState(ctx, &renderRow{ID: id, ProjectID: projectID, Status: videoapp.RenderInterrupted}, "canceled by user")
	}
	if err := rows.Err(); err != nil {
		return stopped, err
	}
	if stopped && videoapp.CancelRegisteredRender(renderID) {
		cancelEnv.log.Info("video render canceled by user, in-flight capture context fired", "render_id", renderID)
	}
	return stopped, nil
}
