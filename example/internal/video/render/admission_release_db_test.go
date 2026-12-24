package render

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/quota"

	videoapp "myproduct/internal/video/app"
)

// DB-gated terminal compensation tests (Task 3.4b): worker failure, user
// cancel and crash reconciliation must release the combined plan+wallet
// admission, the DB concurrency lease and the rolling 24h budget row.

type testQuotaRelease struct {
	svc   *quota.Service
	mu    sync.Mutex
	calls []string
}

func (q *testQuotaRelease) Release(ctx context.Context, workspaceID, key string, n int64, now time.Time) error {
	return q.svc.Release(ctx, workspaceID, key, n, now)
}

func (q *testQuotaRelease) ReleasePeriod(ctx context.Context, workspaceID, key string, n int64, period string) error {
	return q.svc.ReleasePeriod(ctx, workspaceID, key, n, period)
}

func (q *testQuotaRelease) ReleaseAdmission(ctx context.Context, workspaceID, key, admissionKey string, now time.Time) error {
	q.mu.Lock()
	q.calls = append(q.calls, admissionKey)
	q.mu.Unlock()
	_, err := q.svc.ReleaseCombinedConsume(ctx, quota.CombinedReleaseRequest{
		WorkspaceID: workspaceID, Key: key, IdemKey: admissionKey, Now: now,
	})
	return err
}

func (q *testQuotaRelease) recorded() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]string(nil), q.calls...)
}

type releaseTestEnv struct {
	pool      *pgxpool.Pool
	quotaSvc  *quota.Service
	release   *testQuotaRelease
	userID    string
	wsID      string
	projID    string
	planCode  string
	now       time.Time
	walletRef int
	renderIDs []string
}

func newReleaseTestEnv(t *testing.T, planLimits map[string]int) *releaseTestEnv {
	t.Helper()
	pool := newReconcileEnv(t)
	ctx := context.Background()
	uniq := time.Now().UnixNano()
	var uid, wsID string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'release test') RETURNING id`,
		fmt.Sprintf("rel-%d@test.local", uniq)).Scan(&uid))
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, 'release', $2) RETURNING id`,
		fmt.Sprintf("rel-%d", uniq), uid).Scan(&wsID))

	planCode := fmt.Sprintf("vrel_%d", uniq)
	raw, merr := json.Marshal(planLimits)
	require.NoError(t, merr)
	_, err := pool.Exec(ctx, `
		INSERT INTO plan (code, name, limits, sort_no, currency)
		VALUES ($1, $1, $2::jsonb, 99, 'USD')`, planCode, raw)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE workspace SET plan_code = $2 WHERE id = $1`, wsID, planCode)
	require.NoError(t, err)

	var projID string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO video_project (id, workspace_id, title, created_by) VALUES ($1,$2,'release proj',$3) RETURNING id`,
		ids.NewV7().String(), wsID, uid).Scan(&projID))

	quotaSvc := quota.NewService(pool)
	env := &releaseTestEnv{
		pool: pool, quotaSvc: quotaSvc, release: &testQuotaRelease{svc: quotaSvc},
		userID: uid, wsID: wsID, projID: projID, planCode: planCode,
		now: time.Now().UTC().Truncate(time.Second),
	}
	t.Cleanup(func() {
		cctx := context.Background()
		for _, rid := range env.renderIDs {
			_, _ = pool.Exec(cctx, `DELETE FROM river_job WHERE kind = 'video_render' AND args->>'render_id' = $1`, rid)
		}
		_, _ = pool.Exec(cctx, `DELETE FROM workspace WHERE id = $1`, wsID)
		_, _ = pool.Exec(cctx, `DELETE FROM plan WHERE code = $1`, planCode)
		_, _ = pool.Exec(cctx, `DELETE FROM "user" WHERE id = $1`, uid)
	})
	return env
}

func (e *releaseTestEnv) admit(t *testing.T, idemKey string) quota.CombinedConsumeResult {
	t.Helper()
	res, err := e.quotaSvc.ConsumeWithWallet(context.Background(), quota.CombinedConsumeRequest{
		WorkspaceID: e.wsID, Key: videoapp.QuotaKey, Amount: 1,
		Policy: quota.WalletPolicyPlanFirst, IdemKey: idemKey, Now: e.now,
	})
	require.NoError(t, err)
	return res
}

func (e *releaseTestEnv) grantWallet(t *testing.T, amount int64) {
	t.Helper()
	e.walletRef++
	_, err := e.quotaSvc.CreditGrant(context.Background(), quota.CreditGrantRequest{
		WorkspaceID: e.wsID, QuotaKey: videoapp.QuotaKey, Amount: amount,
		Reason: "credit_pack", RefID: fmt.Sprintf("pack-%d", e.walletRef),
		IdemKey: fmt.Sprintf("grant-%d", e.walletRef), Now: e.now,
	})
	require.NoError(t, err)
}

func (e *releaseTestEnv) insertRender(t *testing.T, id, admissionKey, status string) {
	t.Helper()
	ir, err := json.Marshal(videoapp.IR{Meta: videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 2}})
	require.NoError(t, err)
	params := []byte(`{"fps":30,"width":1080,"height":1920,"subtitle_mode":"none"}`)
	_, err = e.pool.Exec(context.Background(), `
		INSERT INTO video_render
		  (id, project_id, workspace_id, status, params, ir_snapshot, frames_total, created_by, quota_period, admission_key)
		VALUES ($1,$2,$3,$4,$5::jsonb,$6::jsonb,1,$7,$8,$9)`,
		id, e.projID, e.wsID, status, params, ir, e.userID, quota.Period(e.now), admissionKey)
	require.NoError(t, err)
}

func (e *releaseTestEnv) insertAdmissionState(t *testing.T, renderID string) {
	t.Helper()
	ctx := context.Background()
	_, err := e.pool.Exec(ctx, `
		INSERT INTO video_render_lease (id, workspace_id, kind, lease_key, expires_at, created_at)
		VALUES ($1,$2,$3,$4,$5,$5)`,
		ids.NewV7().String(), e.wsID, videoapp.LeaseKindRender, renderID, e.now.Add(time.Hour))
	require.NoError(t, err)
	_, err = e.pool.Exec(ctx, `
		INSERT INTO video_budget_usage (id, workspace_id, kind, ref_key, units, occurred_at)
		VALUES ($1,$2,$3,$4,1,$5)`,
		ids.NewV7().String(), e.wsID, videoapp.BudgetKindRender24h, renderID, e.now)
	require.NoError(t, err)
	e.renderIDs = append(e.renderIDs, renderID)
}

func (e *releaseTestEnv) planUsed(t *testing.T) int64 {
	t.Helper()
	used, _, err := e.quotaSvc.Usage(context.Background(), e.wsID, videoapp.QuotaKey, quota.Period(e.now))
	require.NoError(t, err)
	return used
}

func (e *releaseTestEnv) walletAvailable(t *testing.T) int64 {
	t.Helper()
	bal, err := e.quotaSvc.CreditBalance(context.Background(), e.wsID, videoapp.QuotaKey, e.now)
	require.NoError(t, err)
	return bal.Available
}

func (e *releaseTestEnv) leaseCount(t *testing.T) int {
	t.Helper()
	var n int
	require.NoError(t, e.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM video_render_lease WHERE workspace_id=$1`, e.wsID).Scan(&n))
	return n
}

func (e *releaseTestEnv) budgetReleased(t *testing.T, renderID string) bool {
	t.Helper()
	var released *time.Time
	require.NoError(t, e.pool.QueryRow(context.Background(),
		`SELECT released_at FROM video_budget_usage WHERE workspace_id=$1 AND ref_key=$2`,
		e.wsID, renderID).Scan(&released))
	return released != nil
}

func TestRenderCompensation_WorkerFailureAndCancel_ReleasePlanWalletLeaseBudget(t *testing.T) {
	env := newReleaseTestEnv(t, map[string]int{"video_renders_monthly": 1})
	ctx := context.Background()
	env.grantWallet(t, 1)

	planRes := env.admit(t, "adm-plan")
	require.Equal(t, int64(1), planRes.PlanAmount)
	require.Equal(t, int64(0), planRes.WalletAmount)
	walletRes := env.admit(t, "adm-wallet")
	require.Equal(t, int64(0), walletRes.PlanAmount)
	require.Equal(t, int64(1), walletRes.WalletAmount)
	require.Equal(t, int64(1), env.planUsed(t))
	require.Equal(t, int64(0), env.walletAvailable(t))

	rPlan, rWallet := ids.NewV7().String(), ids.NewV7().String()
	env.insertRender(t, rPlan, "adm-plan", videoapp.RenderQueued)
	env.insertAdmissionState(t, rPlan)
	env.insertRender(t, rWallet, "adm-wallet", videoapp.RenderQueued)
	env.insertAdmissionState(t, rWallet)
	require.Equal(t, 2, env.leaseCount(t))

	// Worker failure on the wallet-paid render: wallet credits return to the
	// original lot, lease deleted, budget refunded; plan-paid row untouched.
	w := NewWorker(WorkerDeps{
		Pool: env.pool, QuotaRelease: env.release, Log: testLogger(),
	})
	w.pipe = &fakePipeline{fail: errors.New("boom")}
	require.Error(t, w.Work(ctx, job(rWallet)))
	var status string
	require.NoError(t, env.pool.QueryRow(ctx, `SELECT status FROM video_render WHERE id=$1`, rWallet).Scan(&status))
	assert.Equal(t, videoapp.RenderFailed, status)
	assert.Equal(t, int64(1), env.walletAvailable(t), "wallet credits refunded to original lot")
	assert.Equal(t, int64(1), env.planUsed(t), "plan-paid row still consumes its slot")
	assert.Equal(t, 1, env.leaseCount(t), "failed render lease removed")
	assert.True(t, env.budgetReleased(t, rWallet))
	assert.False(t, env.budgetReleased(t, rPlan), "unrelated active row keeps its budget")
	assert.Contains(t, env.release.recorded(), "adm-wallet")

	// Re-running the stale attempt must not double-refund.
	_ = w.Work(ctx, job(rWallet))
	assert.Equal(t, int64(1), env.walletAvailable(t))
	assert.Equal(t, int64(1), env.planUsed(t))

	// User cancel on the plan-paid render: plan share returns to its original
	// monthly period, lease deleted, budget refunded.
	canceler := NewCanceler(CancelerDeps{Pool: env.pool, Quota: env.release, Log: testLogger()})
	stopped, err := canceler.CancelByUser(ctx, env.wsID, rPlan, env.userID)
	require.NoError(t, err)
	assert.True(t, stopped)
	require.NoError(t, env.pool.QueryRow(ctx, `SELECT status FROM video_render WHERE id=$1`, rPlan).Scan(&status))
	assert.Equal(t, videoapp.RenderInterrupted, status)
	assert.Equal(t, int64(0), env.planUsed(t), "plan share released to the original counter")
	assert.Equal(t, int64(1), env.walletAvailable(t))
	assert.Equal(t, 0, env.leaseCount(t), "cancel released the remaining lease")
	assert.True(t, env.budgetReleased(t, rPlan))
	assert.Contains(t, env.release.recorded(), "adm-plan")

	// Second cancel is a no-op (already terminal) and must not double-refund.
	stopped, err = canceler.CancelByUser(ctx, env.wsID, rPlan, env.userID)
	require.NoError(t, err)
	assert.False(t, stopped)
	assert.Equal(t, int64(0), env.planUsed(t))
	assert.Equal(t, int64(1), env.walletAvailable(t))
}

func TestRenderCompensation_CrashReconcile_ReleasesWalletLeaseBudget(t *testing.T) {
	env := newReleaseTestEnv(t, map[string]int{"video_renders_monthly": 0})
	ctx := context.Background()
	env.grantWallet(t, 1)
	res := env.admit(t, "adm-crash")
	require.Equal(t, int64(1), res.WalletAmount)
	require.Equal(t, int64(0), env.walletAvailable(t))

	rID := ids.NewV7().String()
	env.insertRender(t, rID, "adm-crash", videoapp.RenderRunning)
	env.insertAdmissionState(t, rID)
	// Crash signature: the river job was discarded without the worker closing
	// the render row.
	_, err := env.pool.Exec(ctx, `
		INSERT INTO river_job (kind, args, state, queue, max_attempts, finalized_at)
		VALUES ('video_render', $1::jsonb, 'discarded', 'video', 2, now())`,
		fmt.Sprintf(`{"render_id":%q}`, rID))
	require.NoError(t, err)

	rc := NewReconciler(ReconcilerDeps{
		Pool: env.pool, QuotaRelease: env.release, Log: testLogger(),
	}, time.Minute)
	rc.now = func() time.Time { return env.now }
	n, err := rc.reconcileOnce(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	var status string
	require.NoError(t, env.pool.QueryRow(ctx, `SELECT status FROM video_render WHERE id=$1`, rID).Scan(&status))
	assert.Equal(t, videoapp.RenderFailed, status)
	assert.Equal(t, int64(1), env.walletAvailable(t), "crash recovery refunded the wallet lot")
	assert.Equal(t, 0, env.leaseCount(t), "crash recovery deleted the abandoned lease")
	assert.True(t, env.budgetReleased(t, rID), "crash recovery refunded the 24h budget")
	assert.Contains(t, env.release.recorded(), "adm-crash")

	// Idempotent second round: nothing reconciled, nothing double-refunded.
	n, err = rc.reconcileOnce(ctx)
	require.NoError(t, err)
	assert.Equal(t, 0, n)
	assert.Equal(t, int64(1), env.walletAvailable(t))
}

func TestRenderCompensation_SuccessReleasesLeaseKeepsBudget(t *testing.T) {
	env := newReleaseTestEnv(t, map[string]int{"video_renders_monthly": 1})
	ctx := context.Background()
	res := env.admit(t, "adm-ok")
	require.Equal(t, int64(1), res.PlanAmount)

	rID := ids.NewV7().String()
	env.insertRender(t, rID, "adm-ok", videoapp.RenderQueued)
	env.insertAdmissionState(t, rID)

	w := NewWorker(WorkerDeps{Pool: env.pool, QuotaRelease: env.release, Log: testLogger()})
	w.pipe = &fakePipeline{frames: 1}
	require.NoError(t, w.Work(ctx, job(rID)))
	var status string
	require.NoError(t, env.pool.QueryRow(ctx, `SELECT status FROM video_render WHERE id=$1`, rID).Scan(&status))
	assert.Equal(t, videoapp.RenderSucceeded, status)
	assert.Equal(t, 0, env.leaseCount(t), "success frees the concurrency slot")
	assert.False(t, env.budgetReleased(t, rID), "successful work keeps consuming its 24h budget")
	assert.Equal(t, int64(1), env.planUsed(t), "successful work keeps its quota charge")
	var releasedAt, completedAt *time.Time
	require.NoError(t, env.pool.QueryRow(ctx,
		`SELECT released_at, release_completed_at FROM video_render WHERE id=$1`, rID).
		Scan(&releasedAt, &completedAt))
	assert.Nil(t, releasedAt, "success must not mark released")
	assert.Nil(t, completedAt, "success must not mark release completed")
	assert.Empty(t, env.release.recorded())
}
