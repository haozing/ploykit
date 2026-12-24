package render

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// pgStore is the SQL-backed rowStore (used when Pool is wired).
type pgStore struct {
	w *Worker
}

func (s pgStore) fetch(ctx context.Context, id string) (renderRow, []byte, error) {
	var row renderRow
	var paramsRaw []byte
	err := s.w.deps.Pool.QueryRow(ctx, `
		SELECT id, project_id, workspace_id, status, params, ir_snapshot, frames_total, output_key, error, created_by, admission_key
		FROM video_render WHERE id=$1`, id).
		Scan(&row.ID, &row.ProjectID, &row.WorkspaceID, &row.Status, &paramsRaw, &row.IRSnapshot,
			&row.FramesTotal, &row.OutputKey, &row.Error, &row.CreatedBy, &row.AdmissionKey)
	if err != nil {
		return renderRow{}, nil, err
	}
	if len(paramsRaw) > 0 {
		if uerr := jsonUnmarshal(paramsRaw, &row.Params); uerr != nil {
			return renderRow{}, nil, fmt.Errorf("params unreadable: %w", uerr)
		}
	}
	return row, row.IRSnapshot, nil
}

// update transitions the row in one guarded statement. The bool result is
// whether THIS statement closed a non-success terminal state that still needs
// compensation (release_completed_at and the legacy released_at are both
// NULL). The terminal write itself no longer marks released_at — the shared
// releaseRunner stamps completion only after quota/lease/budget compensation
// actually succeeded, so a failed release stays eligible for retry.
//
// Rules encoded here:
//   - only charging states (queued/running) may be written; terminal states
//     (succeeded/failed/interrupted) are immutable, so a stale attempt or a
//     user cancel can never be resurrected into running/succeeded;
//   - the claim is granted when the row is not yet release-completed and the
//     new state is a terminal non-success (failed/interrupted);
//   - a row already release-completed (release_completed_at or legacy
//     released_at set) is never re-armed, so a retry can never double-release;
//   - an empty outputKey preserves the stored one (progress/failed writes
//     must not wipe a previously written output key).
func (s pgStore) update(ctx context.Context, id string, status, errMsg string, framesDone int, outputKey string) (bool, error) {
	var claimed bool
	err := s.w.deps.Pool.QueryRow(ctx, `
		WITH prev AS (
			SELECT id, release_completed_at, released_at FROM video_render
			WHERE id=$1 AND status IN ('queued','running')
			FOR UPDATE
		), upd AS (
			UPDATE video_render vr SET status=$2, error=$3, frames_done=$4,
			  output_key = CASE WHEN $5 <> '' THEN $5 ELSE vr.output_key END,
			  updated_at=now(),
			  finished_at = CASE WHEN $2 IN ('succeeded','failed','interrupted') THEN now() ELSE finished_at END
			FROM prev
			WHERE vr.id = prev.id
			RETURNING (prev.release_completed_at IS NULL AND prev.released_at IS NULL) AS needs_release
		)
		SELECT CASE
		  WHEN $2 IN ('failed','interrupted') AND needs_release THEN true
		  ELSE false
		END
		FROM upd`, id, status, errMsg, framesDone, outputKey).Scan(&claimed)
	if errors.Is(err, pgx.ErrNoRows) {
		// Already terminal — a stale attempt re-entered a finished render.
		// Overwriting would resurrect finished renders (audit §4 P5).
		return false, ErrTerminalSkip
	}
	if err != nil {
		return false, err
	}
	return claimed, nil
}

// progress persists the frame counter without touching error/output_key and
// only while the row is still running: a progress tick racing a user cancel
// or a terminal write must be a no-op, never a state flip (audit §4 P5).
func (s pgStore) progress(ctx context.Context, id string, framesDone int) error {
	tag, err := s.w.deps.Pool.Exec(ctx, `
		UPDATE video_render SET frames_done=$2, updated_at=now()
		WHERE id=$1 AND status='running'`, id, framesDone)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrTerminalSkip
	}
	return nil
}

// touch refreshes updated_at only (heartbeat liveness), guarded on running.
func (s pgStore) touch(ctx context.Context, id string) error {
	tag, err := s.w.deps.Pool.Exec(ctx, `
		UPDATE video_render SET updated_at=now()
		WHERE id=$1 AND status='running'`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrTerminalSkip
	}
	return nil
}

// releaseQuota performs the retryable compensation through the shared
// releaseRunner: claim lease → quota release (combined or period-fixed) →
// lease delete → budget refund → completion marker. A failure logs and
// aborts the claim; the row stays pending and the reconciler retries it.
func (s pgStore) releaseQuota(ctx context.Context, wsID, renderID string) {
	runner := releaseRunner{pool: s.w.deps.Pool, port: s.w.deps.QuotaRelease, log: s.w.deps.Log}
	if _, err := runner.attempt(ctx, renderID, s.w.now()); err != nil {
		s.w.deps.Log.Warn("video render quota release failed; left pending for retry",
			"render_id", renderID, "err", err)
	}
}

// ErrNoStore is returned by the nil-store fake mode when SQL is required.
var ErrNoStore = errors.New("video render: no store wired")

// ErrTerminalSkip is returned by update when the row is already in a
// terminal state — the stale attempt is a no-op (river at-least-once).
var ErrTerminalSkip = errors.New("video render: row already terminal; stale attempt skipped")

// videoappQuotaKey aliases the quota key without importing videoapp twice.
const videoappQuotaKey = quotaKeyAlias
