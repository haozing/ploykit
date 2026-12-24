package render

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/platform/ids"

	videoapp "myproduct/internal/video/app"
)

// ReconcileIntervalDefault is the reconcile period; CAPX_RECONCILE_INTERVAL
// overrides it (time.ParseDuration).
const ReconcileIntervalDefault = 5 * time.Minute

// StaleAfter is the DEFAULT updated_at staleness threshold for the
// stale-running reconcile branch (e2e agent3 Bug-2, HIGH): a hard process kill
// leaves both the video_render row AND its river_job in 'running' forever —
// river has no cross-restart cleanup for a job that died mid-flight, so the
// old discarded/cancelled-only predicate could never match these zombies and
// the quota slot was spent permanently with no tenant self-rescue.
//
// Liveness is a worker-owned heartbeat (HeartbeatInterval = 30s) that
// refreshes video_render.updated_at and renews the lease for the ENTIRE
// attempt, including non-frame phases (asset preload, burn re-encode, mux,
// upload, browser-pool waits). A live render therefore never goes stale; the
// reconciler only trips on a dead/hung worker.
//
// The window is configurable through ReconcilerDeps.StaleAfter so wiring can
// derive it from the resolved job timeout / RescueStuckJobsAfter (feature.go
// passes JobTimeout+15m, matching River's rescue horizon). The exported
// default stays 30 minutes for callers/tests that construct the reconciler
// without the override.
const StaleAfter = 30 * time.Minute

// staleAfterOr returns the configured stale window or the default.
func staleAfterOr(d time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return StaleAfter
}

// staleRunningLabel marks the LastJobState of stale-running rows (the river
// job is NOT terminal here — it is stuck in 'running' past StaleAfter), so
// logs/audit can tell the two reconcile causes apart.
const staleRunningLabel = "running(stale)"

// errReconciled is the error detail stamped on rows the reconciler closes:
// the river job reached a terminal-failure state (discarded / cancelled)
// without the worker's state machine having closed the render row — e.g. the
// job was discarded after MaxAttempts while the process was down, or
// cancelled in a drain window that cut the attempt short (round4 §4 P5).
const errReconciled = "reconciled: river job terminal"

// errReconciledStale is the error detail for the stale-running branch: the
// river job itself is still 'running' (never cleaned by river after a hard
// kill) while the row has had no progress update for StaleAfter — the
// process-died-mid-render signature (agent3 Bug-2 zombie).
const errReconciledStale = "reconciled: river job stale (running without progress over the stale window)"

// reconcilableRow is one drift row found by the JOIN query.
type reconcilableRow struct {
	ID           string
	ProjectID    string
	WorkspaceID  string
	Status       string
	FramesDone   int
	FramesTotal  int
	CreatedBy    string
	QuotaPeriod  string // consumption-time period fixed at submission ('' = legacy row)
	CreatedMonth string // created_at month; legacy-row fallback period
	AdmissionKey string // combined-admission idempotency key ('' = legacy row)
	LastJobState string // river_job.state that triggered the reconcile
}

// Reconciler periodically reconciles river_job ↔ video_render: renders stuck
// in queued/running are failed with a quota release, audit and WS push when
// either (a) their river job has already reached a terminal-failure state
// (discarded/cancelled), or (b) the job itself is still 'running' but the row
// has had no progress update for StaleAfter — the hard-kill zombie signature
// (agent3 Bug-2: river never cleans a job that died mid-flight across a
// restart, so predicate (a) alone left those rows "running" forever with the
// quota still spent). This is round4 §4 P5 plus the e2e-verified zombie tail.
//
// It implements workers.Worker (Name + Run ticker loop) and shares the
// worker's lifecycle: env-default on, registered in main.go's wk.
type Reconciler struct {
	deps     ReconcilerDeps
	interval time.Duration
	now      func() time.Time
}

// ReconcilerDeps mirrors the worker's injection surface; Pool nil = pure-fake
// mode (tests drive reconcileOnce through the reconcileStore directly).
type ReconcilerDeps struct {
	Pool         *pgxpool.Pool
	QuotaRelease QuotaReleasePort
	Publish      Publisher
	Audit        Auditor
	Log          *slog.Logger
	// StaleAfter overrides the stale-running window; zero = StaleAfter
	// default (30m). Wiring derives it from the resolved job timeout.
	StaleAfter time.Duration

	// store abstracts the SQL layer (pgReconcileStore when Pool is wired;
	// fake in tests). Exported for tests only.
	store reconcileStore
}

// NewReconciler builds the reconciler. interval <= 0 falls back to
// CAPX_RECONCILE_INTERVAL (default 5 minutes).
func NewReconciler(deps ReconcilerDeps, interval time.Duration) *Reconciler {
	if deps.Log == nil {
		deps.Log = slog.Default()
	}
	if interval <= 0 {
		interval = ReconcileIntervalDefault
		if v := os.Getenv("CAPX_RECONCILE_INTERVAL"); v != "" {
			if d, err := time.ParseDuration(v); err == nil && d > 0 {
				interval = d
			}
		}
	}
	return &Reconciler{deps: deps, interval: interval, now: time.Now}
}

// Name satisfies workers.Worker.
func (r *Reconciler) Name() string { return "video_render_reconciler" }

// Run ticks until ctx is done; each tick runs one reconcile round. Errors
// are logged (the round is retried next tick), never fatal — a transient DB
// outage must not take the whole worker pool down.
func (r *Reconciler) Run(ctx context.Context) error {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	r.deps.Log.Info("video render reconciler started", "interval", r.interval)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if _, err := r.reconcileOnce(ctx); err != nil {
				r.deps.Log.Warn("video render reconcile round failed, will retry next tick",
					"worker", r.Name(), "err", err)
			}
		}
	}
}

// reconcileOnce performs one round and returns the number of rows reconciled
// (drifted rows closed + pending releases completed by the retry scan).
func (r *Reconciler) reconcileOnce(ctx context.Context) (int, error) {
	st := r.deps.store
	if st == nil {
		if r.deps.Pool == nil {
			return 0, ErrNoStore
		}
		st = pgReconcileStore{pool: r.deps.Pool, staleAfter: staleAfterOr(r.deps.StaleAfter)}
	}
	rows, err := st.findDrifted(ctx)
	if err != nil {
		return 0, err
	}
	handled := make(map[string]bool, len(rows))
	closed := 0
	for _, row := range rows {
		handled[row.ID] = true
		if r.reconcileRow(ctx, st, row) {
			closed++
		}
	}
	retried := 0
	// Periodic reclaim of abandoned DB concurrency leases (lazy reclaim also
	// happens on acquire; this bounds leftover rows from crashed workers).
	// Budget rows older than the rolling window are pruned here too (the 24h
	// sum never reads them; keep a 7-day safety margin for diagnostics).
	if r.deps.Pool != nil {
		// Retry terminal rows whose compensation was claimed but never
		// completed (a failed release clears its claim; a crashed one waits
		// for the claim lease to expire). Rows already attempted in this round
		// are skipped so a single round does not spin on a persistently
		// failing release.
		n, perr := r.retryPendingReleases(ctx, handled)
		if perr != nil {
			r.deps.Log.Warn("video render pending release scan failed", "err", perr)
		} else {
			retried = n
		}
		now := r.now().UTC()
		if _, cerr := r.deps.Pool.Exec(ctx,
			`DELETE FROM video_render_lease WHERE expires_at <= $1`, now); cerr != nil {
			r.deps.Log.Warn("video render lease cleanup failed", "err", cerr)
		}
		if _, cerr := r.deps.Pool.Exec(ctx,
			`DELETE FROM video_budget_usage WHERE occurred_at < $1`, now.Add(-7*24*time.Hour)); cerr != nil {
			r.deps.Log.Warn("video render budget cleanup failed", "err", cerr)
		}
	}
	total := closed + retried
	if total > 0 {
		r.deps.Log.Info("video render reconcile round", "reconciled", closed, "pending_released", retried)
	}
	return total, nil
}

// pendingReleaseSQL finds terminal non-success rows whose compensation has
// not completed and whose claim is absent or expired. It is the retry face
// of the same releaseRunner path the worker/cancel/sweep use.
const pendingReleaseSQL = `
	SELECT id, project_id, workspace_id, status, frames_done, frames_total,
	       created_by, COALESCE(quota_period,''), to_char(created_at, 'YYYY-MM'),
	       COALESCE(admission_key,'')
	FROM video_render
	WHERE status IN ('failed','interrupted')
	  AND release_completed_at IS NULL
	  AND released_at IS NULL
	  AND (release_claimed_at IS NULL OR release_claim_expires_at IS NULL OR release_claim_expires_at <= $1)
	ORDER BY finished_at NULLS FIRST, created_at
	LIMIT 500`

func (r *Reconciler) retryPendingReleases(ctx context.Context, skip map[string]bool) (int, error) {
	now := r.now().UTC()
	rows, err := r.deps.Pool.Query(ctx, pendingReleaseSQL, now)
	if err != nil {
		return 0, err
	}
	var pending []reconcilableRow
	for rows.Next() {
		var row reconcilableRow
		if err := rows.Scan(&row.ID, &row.ProjectID, &row.WorkspaceID, &row.Status,
			&row.FramesDone, &row.FramesTotal, &row.CreatedBy, &row.QuotaPeriod,
			&row.CreatedMonth, &row.AdmissionKey); err != nil {
			rows.Close()
			return 0, err
		}
		pending = append(pending, row)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	runner := releaseRunner{pool: r.deps.Pool, port: r.deps.QuotaRelease, log: r.deps.Log}
	released := 0
	for _, row := range pending {
		if skip[row.ID] {
			continue
		}
		ok, rerr := runner.attempt(ctx, row.ID, now)
		if rerr != nil {
			r.deps.Log.Warn("video render pending release retry failed",
				"render_id", row.ID, "err", rerr)
			continue
		}
		if ok {
			released++
		}
	}
	return released, nil
}

// reconcileRow closes one drifted row: guarded UPDATE to failed (leaving the
// release marker pending), then — only when this call won the release claim —
// the shared retryable compensation path, audit and WS frame. The error detail
// distinguishes the two drift causes: a terminal river job
// (discarded/cancelled) vs a stale running one (StaleAfter window).
func (r *Reconciler) reconcileRow(ctx context.Context, st reconcileStore, row reconcilableRow) bool {
	msg := errReconciled
	if row.LastJobState == staleRunningLabel {
		msg = errReconciledStale
	}
	claim, err := st.failWithReleaseClaim(ctx, row.ID, msg)
	if err != nil {
		r.deps.Log.Warn("video render reconcile update failed", "render_id", row.ID, "err", err)
		return false
	}
	if !claim {
		// Lost the race (the render worker's state machine, the boot orphan
		// sweep or a prior round closed the row first): the winner owns the
		// compensation; releasing here would double-decrement the counter.
		return false
	}
	if r.deps.Pool != nil {
		runner := releaseRunner{pool: r.deps.Pool, port: r.deps.QuotaRelease, log: r.deps.Log}
		if ok, rerr := runner.attempt(ctx, row.ID, r.now()); rerr != nil {
			// Claim was aborted; the pending scan retries next round.
			r.deps.Log.Warn("video render reconcile release failed; left pending", "render_id", row.ID, "err", rerr)
		} else if !ok {
			r.deps.Log.Warn("video render reconcile release skipped (claim unavailable)", "render_id", row.ID)
		}
	} else if rerr := r.release(ctx, row); rerr != nil {
		r.deps.Log.Warn("video render reconcile release failed", "render_id", row.ID, "err", rerr)
	}
	if r.deps.Audit != nil {
		r.deps.Audit.Record(ctx, &row.WorkspaceID, row.CreatedBy,
			videoapp.AuditRenderFailed, "video_render", row.ID,
			map[string]any{
				"project_id":  row.ProjectID,
				"error":       msg,
				"river_state": row.LastJobState,
			})
	}
	if r.deps.Publish != nil {
		payload, _ := json.Marshal(map[string]any{
			"render_id": row.ID, "project_id": row.ProjectID, "status": videoapp.RenderFailed,
			"frames_done": row.FramesDone, "frames_total": row.FramesTotal, "error": msg,
		})
		if err := r.deps.Publish.BroadcastEvent(ctx, videoapp.EventRenderUpdated, payload, ids.NewV7().String()); err != nil {
			r.deps.Log.Warn("video render reconcile push failed", "render_id", row.ID, "err", err)
		}
	}
	return true
}

// release performs the compensation with the SAME period rule as the
// worker's pgStore.releaseQuota: the consumption-time quota_period fixed on
// the row at submission — never "now" (the rows this reconciler exists for
// have by definition aged across at least one reconcile interval, frequently
// across a month boundary; audit §4 P3 / F-QTA-01). Delegates to the shared
// releaseRenderQuota helper (also used by the boot orphan sweep).
func (r *Reconciler) release(ctx context.Context, row reconcilableRow) error {
	return releaseRenderQuota(ctx, r.deps.QuotaRelease, row.ID,
		row.WorkspaceID, row.QuotaPeriod, row.CreatedMonth, row.AdmissionKey, r.now())
}

// idempotentPeriodReleaser is the optional legacy-row compensation surface:
// an implementation that reverses one unit on an explicit period
// idempotently (the quota adapter routes it through ReleaseCombinedConsume's
// fallback branch keyed by idemKey). Fakes that do not implement it fall back
// to ReleasePeriod.
type idempotentPeriodReleaser interface {
	ReleasePeriodIdempotent(ctx context.Context, workspaceID, key, idemKey, period string) error
}

// releaseRenderQuota is the compensation shared by the reconciler, cancel
// surface, boot orphan sweep and worker failure/interrupt path (audit §4 P3 /
// F-QTA-01):
//   - combined-admission rows (AdmissionKey set) reverse plan+wallet via
//     ReleaseAdmission: plan share to its original period, wallet share back
//     to its original lots;
//   - legacy rows release against the quota_period frozen on the row at
//     submission; pre-1009 rows fall back to the creation month — never today.
//     When the port supports idempotent period release (the production quota
//     adapter does), retries are keyed by the render id so a failed release
//     can be retried without double-decrement.
//
// port nil = compensation not wired (no-op).
func releaseRenderQuota(ctx context.Context, port QuotaReleasePort,
	renderID, wsID, quotaPeriod, createdMonth, admissionKey string, now time.Time) error {
	if port == nil {
		return nil
	}
	if admissionKey != "" {
		return port.ReleaseAdmission(ctx, wsID, videoapp.QuotaKey, admissionKey, now)
	}
	period := quotaPeriod
	if period == "" {
		period = createdMonth
	}
	if ip, ok := port.(idempotentPeriodReleaser); ok {
		return ip.ReleasePeriodIdempotent(ctx, wsID, videoapp.QuotaKey,
			"video_render_legacy:"+renderID, period)
	}
	return port.ReleasePeriod(ctx, wsID, videoapp.QuotaKey, 1, period)
}

// reconcileStore abstracts the reconciler's SQL so tests run against fakes.
type reconcileStore interface {
	// findDrifted returns render rows still non-terminal that drifted from
	// their river job: the job reached a terminal-failure state
	// (discarded/cancelled), OR it is stuck in 'running' while the row has
	// had no progress update for StaleAfter (the hard-kill zombie;
	// kind='video_render' only — no cross-queue misfires).
	findDrifted(ctx context.Context) ([]reconcilableRow, error)
	// failWithReleaseClaim flips one row to failed under the released_at
	// CAS (pgStore.update pattern): returns (true, nil) iff this call won
	// the one-shot release claim; (false, nil) when the row was already
	// terminal (another actor closed it first).
	failWithReleaseClaim(ctx context.Context, id, errMsg string) (bool, error)
}

// pgReconcileStore is the SQL-backed reconcileStore.
type pgReconcileStore struct {
	pool       *pgxpool.Pool
	staleAfter time.Duration
}

// findDrifted joins the drift surface: non-terminal renders whose video
// river job ended discarded/cancelled, OR whose job is still 'running' but
// the row's updated_at went stale past StaleAfter (hard-kill zombie — river
// has no cross-restart cleanup for a job that died mid-flight, so the
// terminal-state predicate alone never matched those rows; agent3 Bug-2).
// The JOIN key is the render_id inside the river args payload (river stores
// RenderArgs as {"render_id": "..."}), kind-pinned so events/schedule jobs
// can never match. The stale branch is parameterized with StaleAfter (secs)
// so the SQL can never drift from the constant. The LIMIT bounds one round;
// the next tick re-drains the rest.
const findDriftedSQL = `
	SELECT vr.id, vr.project_id, vr.workspace_id, vr.status, vr.frames_done, vr.frames_total,
	       vr.created_by, vr.quota_period, to_char(vr.created_at, 'YYYY-MM'), vr.admission_key,
	       CASE WHEN rj.state = 'running' THEN $2 ELSE rj.state::text END
	FROM video_render vr
	JOIN river_job rj
	  ON rj.kind = 'video_render'
	 AND rj.args->>'render_id' = vr.id::text
	 AND (rj.state IN ('discarded','cancelled')
	      OR (rj.state = 'running' AND vr.updated_at < now() - make_interval(secs => $1)))
	WHERE vr.status IN ('queued','running')
	ORDER BY vr.created_at
	LIMIT 500`

func (s pgReconcileStore) findDrifted(ctx context.Context) ([]reconcilableRow, error) {
	rows, err := s.pool.Query(ctx, findDriftedSQL,
		int32(staleAfterOr(s.staleAfter)/time.Second), staleRunningLabel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []reconcilableRow
	for rows.Next() {
		var r reconcilableRow
		if err := rows.Scan(&r.ID, &r.ProjectID, &r.WorkspaceID, &r.Status, &r.FramesDone,
			&r.FramesTotal, &r.CreatedBy, &r.QuotaPeriod, &r.CreatedMonth, &r.AdmissionKey, &r.LastJobState); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// failWithReleaseClaim closes the row in ONE guarded statement (the same
// CAS contract as pgStore.update): the WHERE clause rejects already-terminal
// rows (a stale actor must not resurrect a finished render, audit §4 P5). The
// terminal write no longer stamps released_at; instead it returns whether
// this close still needs compensation (release_completed_at/released_at both
// NULL), and the caller runs the retryable releaseRunner path. A concurrent
// racer resolves to (false, nil).
func (s pgReconcileStore) failWithReleaseClaim(ctx context.Context, id, errMsg string) (bool, error) {
	var claim bool
	err := s.pool.QueryRow(ctx, `
		WITH prev AS (
			SELECT id, release_completed_at, released_at FROM video_render
			WHERE id=$1 AND status IN ('queued','running')
			FOR UPDATE
		), upd AS (
			UPDATE video_render vr SET status='failed', error=$2,
			  finished_at=now(), updated_at=now()
			FROM prev
			WHERE vr.id = prev.id
			RETURNING (prev.release_completed_at IS NULL AND prev.released_at IS NULL) AS needs_release
		)
		SELECT needs_release FROM upd`, id, errMsg).Scan(&claim)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // already terminal: someone else closed it
	}
	if err != nil {
		return false, err
	}
	return claim, nil
}
