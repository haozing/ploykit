package render

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	videoapp "myproduct/internal/video/app"
)

// Admission resource cleanup shared by the worker, cancel surface, boot
// orphan sweep and reconciler (migration 1017 / ADR 0021 §4).
//
// releaseRenderLease removes the workspace concurrency lease held by this
// render. It is idempotent: terminal transitions, cancellation and crash
// recovery may all reach it; a missing row is success.
func releaseRenderLease(ctx context.Context, pool *pgxpool.Pool, wsID, renderID string) error {
	if pool == nil {
		return nil
	}
	_, err := pool.Exec(ctx, `
		DELETE FROM video_render_lease
		WHERE workspace_id = $1 AND kind = $2 AND lease_key = $3`,
		wsID, videoapp.LeaseKindRender, renderID)
	return err
}

// renewRenderLease extends an active lease by its persisted original TTL
// from now, keeping long-running renders from losing their concurrency slot
// while they are still making progress. A crashed worker stops renewing, so
// the lease expires after TTL and is reclaimed lazily.
//
// The TTL is persisted in video_render_lease.ttl_seconds at acquire time
// (migration 1018). Legacy rows without it fall back to the original
// expires_at-created_at span ONCE and backfill the column, so repeated
// renewals can never compound (the old SQL added the growing span every
// time: 2h → 3h → 5h).
func renewRenderLease(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger, wsID, renderID string, now time.Time) {
	if pool == nil {
		return
	}
	if log == nil {
		log = slog.Default()
	}
	if _, err := pool.Exec(ctx, `
		UPDATE video_render_lease
		SET ttl_seconds = COALESCE(
		      ttl_seconds,
		      CASE
		        WHEN EXTRACT(EPOCH FROM (expires_at - created_at)) > 0
		        THEN EXTRACT(EPOCH FROM (expires_at - created_at))
		        ELSE 7200
		      END),
		    expires_at = GREATEST(
		      expires_at,
		      $4::timestamptz + make_interval(secs => COALESCE(
		        ttl_seconds,
		        CASE
		          WHEN EXTRACT(EPOCH FROM (expires_at - created_at)) > 0
		          THEN EXTRACT(EPOCH FROM (expires_at - created_at))
		          ELSE 7200
		        END)))
		WHERE workspace_id = $1 AND kind = $2 AND lease_key = $3`,
		wsID, videoapp.LeaseKindRender, renderID, now.UTC()); err != nil {
		log.Warn("video render lease renew failed", "render_id", renderID, "err", err)
	}
}

// releaseRenderBudget refunds the rolling 24h budget row of a failed,
// cancelled or crash-recovered render by stamping released_at. Idempotent:
// the first releaser wins and released rows no longer count in the window.
func releaseRenderBudget(ctx context.Context, pool *pgxpool.Pool, wsID, renderID string) error {
	if pool == nil {
		return nil
	}
	_, err := pool.Exec(ctx, `
		UPDATE video_budget_usage
		SET released_at = COALESCE(released_at, now())
		WHERE workspace_id = $1 AND kind = $2 AND ref_key = $3 AND released_at IS NULL`,
		wsID, videoapp.BudgetKindRender24h, renderID)
	return err
}

// releaseClaimLease is how long a release claim blocks concurrent releasers.
// After it expires the row is eligible again — a crashed releaser must not
// strand compensation forever. A clean failure clears the claim immediately
// (releaseRunner.abort), making the row retryable on the next sweep.
const releaseClaimLease = 2 * time.Minute

// releaseTarget is the row snapshot needed to perform compensation.
type releaseTarget struct {
	renderID     string
	workspaceID  string
	quotaPeriod  string
	createdMonth string
	admissionKey string
	claimedAt    time.Time
}

// releaseRunner executes the retryable compensation path:
//
//	claim (lease timestamp) → quota refund → lease delete → budget refund →
//	mark release_completed_at (and the legacy released_at alias)
//
// A failure at any step clears the claim and returns the error; the row's
// release_completed_at/released_at stay NULL so the reconciler's pending
// scan retries it. Combined quota release is idempotent, so a claim that
// expires mid-flight (crashed process) and is stolen later still reverses the
// charge exactly once.
type releaseRunner struct {
	pool       *pgxpool.Pool
	port       QuotaReleasePort
	log        *slog.Logger
	claimLease time.Duration
}

func (r releaseRunner) attempt(ctx context.Context, renderID string, now time.Time) (bool, error) {
	if r.pool == nil {
		return false, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	lease := r.claimLease
	if lease <= 0 {
		lease = releaseClaimLease
	}
	target, ok, err := claimRenderRelease(ctx, r.pool, renderID, now, lease)
	if err != nil || !ok {
		return false, err
	}
	if qerr := releaseRenderQuota(ctx, r.port, target.renderID, target.workspaceID,
		target.quotaPeriod, target.createdMonth, target.admissionKey, now); qerr != nil {
		r.abort(ctx, target)
		return false, qerr
	}
	if lerr := releaseRenderLease(ctx, r.pool, target.workspaceID, target.renderID); lerr != nil {
		r.abort(ctx, target)
		return false, lerr
	}
	if berr := releaseRenderBudget(ctx, r.pool, target.workspaceID, target.renderID); berr != nil {
		r.abort(ctx, target)
		return false, berr
	}
	if _, cerr := r.pool.Exec(ctx, `
		UPDATE video_render
		SET release_completed_at = COALESCE(release_completed_at, $2),
		    released_at = COALESCE(released_at, $2),
		    release_claim_expires_at = NULL,
		    updated_at = now()
		WHERE id = $1 AND release_completed_at IS NULL AND released_at IS NULL`,
		target.renderID, now); cerr != nil {
		r.abort(ctx, target)
		return false, cerr
	}
	return true, nil
}

func (r releaseRunner) abort(ctx context.Context, t releaseTarget) {
	if _, err := r.pool.Exec(ctx, `
		UPDATE video_render
		SET release_claimed_at = NULL, release_claim_expires_at = NULL
		WHERE id = $1 AND release_claimed_at = $2
		  AND release_completed_at IS NULL AND released_at IS NULL`,
		t.renderID, t.claimedAt); err != nil && r.log != nil {
		r.log.Warn("video render release claim abort failed; will retry after claim lease",
			"render_id", t.renderID, "err", err)
	}
}

func claimRenderRelease(ctx context.Context, pool *pgxpool.Pool, renderID string, now time.Time, lease time.Duration) (releaseTarget, bool, error) {
	var t releaseTarget
	err := pool.QueryRow(ctx, `
		UPDATE video_render
		SET release_claimed_at = $2::timestamptz,
		    release_claim_expires_at = $2::timestamptz + make_interval(secs => $3::double precision)
		WHERE id = $1
		  AND status IN ('failed','interrupted')
		  AND release_completed_at IS NULL
		  AND released_at IS NULL
		  AND (release_claimed_at IS NULL OR release_claim_expires_at IS NULL OR release_claim_expires_at <= $2::timestamptz)
		RETURNING id::text, workspace_id::text,
		          COALESCE(quota_period,''), COALESCE(admission_key,''),
		          to_char(created_at, 'YYYY-MM'), release_claimed_at`,
		renderID, now, lease.Seconds()).
		Scan(&t.renderID, &t.workspaceID, &t.quotaPeriod, &t.admissionKey, &t.createdMonth, &t.claimedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return releaseTarget{}, false, nil
	}
	if err != nil {
		return releaseTarget{}, false, err
	}
	return t, true, nil
}
