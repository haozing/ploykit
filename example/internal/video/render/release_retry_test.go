package render

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/ids"
	videoapp "myproduct/internal/video/app"
)

// TestRenewRenderLease_FixedTTL_DB guards P2-05: renewal must always be
// now + the original persisted TTL, never now + (expires_at - created_at)
// which compounded on every renewal.
func TestRenewRenderLease_FixedTTL_DB(t *testing.T) {
	pool := newReconcileEnv(t)
	ctx := context.Background()
	uniq := time.Now().UnixNano()
	var uid, wsID string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'lease ttl test') RETURNING id`,
		fmt.Sprintf("lease-ttl-%d@test.local", uniq)).Scan(&uid))
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, 'lease', $2) RETURNING id`,
		fmt.Sprintf("lease-ttl-%d", uniq), uid).Scan(&wsID))
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pool.Exec(cctx, `DELETE FROM workspace WHERE id=$1`, wsID)
		_, _ = pool.Exec(cctx, `DELETE FROM "user" WHERE id=$1`, uid)
	})

	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	readExpiry := func(key string) (time.Time, *float64) {
		t.Helper()
		var exp time.Time
		var ttl *float64
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT expires_at, ttl_seconds FROM video_render_lease WHERE workspace_id=$1 AND lease_key=$2`,
			wsID, key).Scan(&exp, &ttl))
		return exp, ttl
	}

	t.Run("persisted TTL stays fixed across renewals", func(t *testing.T) {
		const key = "render-ttl-fixed"
		ttl := 30 * time.Minute
		_, err := pool.Exec(ctx, `
			INSERT INTO video_render_lease (id, workspace_id, kind, lease_key, expires_at, created_at, ttl_seconds)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			ids.NewV7().String(), wsID, videoapp.LeaseKindRender, key,
			t0.Add(ttl), t0, ttl.Seconds())
		require.NoError(t, err)

		for _, now := range []time.Time{
			t0.Add(10 * time.Minute),
			t0.Add(25 * time.Minute),
			t0.Add(2 * time.Hour),
			t0.Add(5 * time.Hour),
		} {
			renewRenderLease(ctx, pool, testLogger(), wsID, key, now)
			exp, storedTTL := readExpiry(key)
			assert.WithinDuration(t, now.Add(ttl), exp, time.Second,
				"renew at %s must be now+TTL, not a growing span", now.Format(time.RFC3339))
			require.NotNil(t, storedTTL)
			assert.InDelta(t, ttl.Seconds(), *storedTTL, 0.001)
		}
	})

	t.Run("legacy row without ttl_seconds backfills once and does not grow", func(t *testing.T) {
		const key = "render-ttl-legacy"
		ttl := 2 * time.Hour
		_, err := pool.Exec(ctx, `
			INSERT INTO video_render_lease (id, workspace_id, kind, lease_key, expires_at, created_at)
			VALUES ($1,$2,$3,$4,$5,$6)`,
			ids.NewV7().String(), wsID, videoapp.LeaseKindRender, key,
			t0.Add(ttl), t0)
		require.NoError(t, err)

		firstNow := t0.Add(10 * time.Minute)
		renewRenderLease(ctx, pool, testLogger(), wsID, key, firstNow)
		exp, storedTTL := readExpiry(key)
		assert.WithinDuration(t, firstNow.Add(ttl), exp, time.Second)
		require.NotNil(t, storedTTL)
		assert.InDelta(t, ttl.Seconds(), *storedTTL, 0.001)

		secondNow := t0.Add(20 * time.Minute)
		renewRenderLease(ctx, pool, testLogger(), wsID, key, secondNow)
		exp, _ = readExpiry(key)
		assert.WithinDuration(t, secondNow.Add(ttl), exp, time.Second,
			"second renewal must use the original TTL, not the enlarged span")
	})
}

// failOnceRelease wraps a real QuotaReleasePort and fails its first release
// call, simulating a transient quota outage on the compensation path.
type failOnceRelease struct {
	inner    *testQuotaRelease
	mu       sync.Mutex
	failNext bool
	attempts int
	success  int
}

func (f *failOnceRelease) takeFailure() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.attempts++
	if f.failNext {
		f.failNext = false
		return true
	}
	return false
}

func (f *failOnceRelease) recordSuccess(err error) error {
	if err == nil {
		f.mu.Lock()
		f.success++
		f.mu.Unlock()
	}
	return err
}

func (f *failOnceRelease) Release(ctx context.Context, wsID, key string, n int64, now time.Time) error {
	if f.takeFailure() {
		return errors.New("injected release failure")
	}
	return f.recordSuccess(f.inner.Release(ctx, wsID, key, n, now))
}

func (f *failOnceRelease) ReleasePeriod(ctx context.Context, wsID, key string, n int64, period string) error {
	if f.takeFailure() {
		return errors.New("injected release failure")
	}
	return f.recordSuccess(f.inner.ReleasePeriod(ctx, wsID, key, n, period))
}

func (f *failOnceRelease) ReleaseAdmission(ctx context.Context, wsID, key, admissionKey string, now time.Time) error {
	if f.takeFailure() {
		return errors.New("injected release failure")
	}
	return f.recordSuccess(f.inner.ReleaseAdmission(ctx, wsID, key, admissionKey, now))
}

func (f *failOnceRelease) stats() (attempts, success int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attempts, f.success
}

func assertPendingRelease(t *testing.T, env *releaseTestEnv, renderID, wantStatus string) {
	t.Helper()
	var status string
	var releasedAt, completedAt *time.Time
	require.NoError(t, env.pool.QueryRow(context.Background(),
		`SELECT status, released_at, release_completed_at FROM video_render WHERE id=$1`, renderID).
		Scan(&status, &releasedAt, &completedAt))
	assert.Equal(t, wantStatus, status)
	assert.Nil(t, releasedAt, "released_at must not be stamped before compensation succeeds")
	assert.Nil(t, completedAt)
}

func assertCompletedRelease(t *testing.T, env *releaseTestEnv, renderID, wantStatus string) {
	t.Helper()
	var status string
	var releasedAt, completedAt *time.Time
	require.NoError(t, env.pool.QueryRow(context.Background(),
		`SELECT status, released_at, release_completed_at FROM video_render WHERE id=$1`, renderID).
		Scan(&status, &releasedAt, &completedAt))
	assert.Equal(t, wantStatus, status)
	assert.NotNil(t, releasedAt)
	assert.NotNil(t, completedAt)
}

// TestRenderCompensation_FailOnceRelease_RetriedByReconciler_DB guards
// P1-03: a failed release leaves the row pending (not permanently marked
// released), the reconciler's pending scan retries it, compensation lands
// exactly once (plan/wallet, lease, budget) and repeated retries are
// idempotent.
func TestRenderReleaseClaim_BlocksConcurrentlyThenExpires_DB(t *testing.T) {
	env := newReleaseTestEnv(t, map[string]int{"video_renders_monthly": -1})
	ctx := context.Background()
	rID := ids.NewV7().String()
	env.insertRender(t, rID, "adm-claim-lease", videoapp.RenderFailed)

	now := env.now
	_, ok, err := claimRenderRelease(ctx, env.pool, rID, now, time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "first releaser gets the claim")

	_, ok, err = claimRenderRelease(ctx, env.pool, rID, now.Add(30*time.Second), time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "concurrent releaser is blocked while the claim is live")

	// Claim lease expiry makes the failed/pending row eligible again.
	_, ok, err = claimRenderRelease(ctx, env.pool, rID, now.Add(61*time.Second), time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "expired claim is reclaimable")

	// Once compensation completed, no further claim is granted.
	_, err = env.pool.Exec(ctx, `
		UPDATE video_render SET release_completed_at=now(), released_at=now() WHERE id=$1`, rID)
	require.NoError(t, err)
	_, ok, err = claimRenderRelease(ctx, env.pool, rID, now.Add(10*time.Minute), time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "completed release is never claimed again")
}

func TestRenderCompensation_FailOnceRelease_RetriedByReconciler_DB(t *testing.T) {
	cases := []struct {
		name       string
		planLimits map[string]int
		wallet     int64
		admKey     string
		wantPlan   int64
		wantWallet int64
	}{
		{
			name: "plan-funded failure", planLimits: map[string]int{"video_renders_monthly": 1},
			admKey: "adm-plan-failonce", wantPlan: 1, wantWallet: 0,
		},
		{
			name: "wallet-funded failure", planLimits: map[string]int{"video_renders_monthly": 0},
			wallet: 1, admKey: "adm-wallet-failonce", wantPlan: 0, wantWallet: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newReleaseTestEnv(t, tc.planLimits)
			ctx := context.Background()
			if tc.wallet > 0 {
				env.grantWallet(t, tc.wallet)
			}
			res := env.admit(t, tc.admKey)
			assert.Equal(t, tc.wantPlan, res.PlanAmount)
			assert.Equal(t, tc.wantWallet, res.WalletAmount)
			planBefore := env.planUsed(t)
			walletBefore := env.walletAvailable(t)

			rID := ids.NewV7().String()
			env.insertRender(t, rID, tc.admKey, videoapp.RenderQueued)
			env.insertAdmissionState(t, rID)

			fr := &failOnceRelease{inner: env.release, failNext: true}
			w := NewWorker(WorkerDeps{Pool: env.pool, QuotaRelease: fr, Log: testLogger()})
			w.pipe = &fakePipeline{fail: errors.New("boom")}
			require.Error(t, w.Work(ctx, job(rID)))

			// First release failed: row is terminal but pending, nothing has
			// been refunded/released yet.
			assertPendingRelease(t, env, rID, videoapp.RenderFailed)
			assert.Equal(t, planBefore, env.planUsed(t), "failed release must not change plan usage")
			assert.Equal(t, walletBefore, env.walletAvailable(t), "failed release must not change wallet")
			assert.Equal(t, 1, env.leaseCount(t), "lease still held while release pending")
			assert.False(t, env.budgetReleased(t, rID), "budget still consumed while release pending")
			attempts, successes := fr.stats()
			assert.Equal(t, 1, attempts)
			assert.Zero(t, successes)

			// Reconciler retries the pending release (no drift join needed for
			// a terminal row) and completes it exactly once.
			rc := NewReconciler(ReconcilerDeps{Pool: env.pool, QuotaRelease: fr, Log: testLogger()}, time.Minute)
			rc.now = func() time.Time { return env.now }
			n, err := rc.reconcileOnce(ctx)
			require.NoError(t, err)
			assert.Equal(t, 1, n, "pending release retried by the reconciler")

			assertCompletedRelease(t, env, rID, videoapp.RenderFailed)
			assert.Zero(t, env.planUsed(t), "plan share released once")
			assert.Equal(t, tc.wantWallet, env.walletAvailable(t), "wallet released once")
			assert.Zero(t, env.leaseCount(t), "lease released")
			assert.True(t, env.budgetReleased(t, rID), "budget refunded")
			attempts, successes = fr.stats()
			assert.Equal(t, 2, attempts)
			assert.Equal(t, 1, successes)
			assert.Equal(t, []string{tc.admKey}, env.release.recorded(), "quota release effective once")

			// Repeated rounds are idempotent: no extra attempts, no double refund.
			n, err = rc.reconcileOnce(ctx)
			require.NoError(t, err)
			assert.Zero(t, n)
			assert.Zero(t, env.planUsed(t))
			assert.Equal(t, tc.wantWallet, env.walletAvailable(t))
			attempts, _ = fr.stats()
			assert.Equal(t, 2, attempts, "completed row must not be retried again")
		})
	}
}

func TestRenderCompensation_CancelFailOnceRelease_RetriedByReconciler_DB(t *testing.T) {
	env := newReleaseTestEnv(t, map[string]int{"video_renders_monthly": 0})
	ctx := context.Background()
	env.grantWallet(t, 1)
	env.admit(t, "adm-cancel-failonce")
	require.Zero(t, env.walletAvailable(t))

	rID := ids.NewV7().String()
	env.insertRender(t, rID, "adm-cancel-failonce", videoapp.RenderQueued)
	env.insertAdmissionState(t, rID)

	fr := &failOnceRelease{inner: env.release, failNext: true}
	canceler := NewCanceler(CancelerDeps{Pool: env.pool, Quota: fr, Log: testLogger()})
	stopped, err := canceler.CancelByUser(ctx, env.wsID, rID, env.userID)
	require.NoError(t, err)
	assert.True(t, stopped)

	assertPendingRelease(t, env, rID, videoapp.RenderInterrupted)
	assert.Zero(t, env.walletAvailable(t))
	assert.Equal(t, 1, env.leaseCount(t))
	assert.False(t, env.budgetReleased(t, rID))

	rc := NewReconciler(ReconcilerDeps{Pool: env.pool, QuotaRelease: fr, Log: testLogger()}, time.Minute)
	rc.now = func() time.Time { return env.now }
	n, err := rc.reconcileOnce(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assertCompletedRelease(t, env, rID, videoapp.RenderInterrupted)
	assert.Equal(t, int64(1), env.walletAvailable(t))
	assert.Zero(t, env.leaseCount(t))
	assert.True(t, env.budgetReleased(t, rID))
	assert.Equal(t, []string{"adm-cancel-failonce"}, env.release.recorded())

	n, err = rc.reconcileOnce(ctx)
	require.NoError(t, err)
	assert.Zero(t, n)
	assert.Equal(t, int64(1), env.walletAvailable(t))
}

func TestRenderCompensation_OrphanSweepFailOnceRelease_RetriedByReconciler_DB(t *testing.T) {
	env := newReleaseTestEnv(t, map[string]int{"video_renders_monthly": 0})
	ctx := context.Background()
	env.grantWallet(t, 1)
	env.admit(t, "adm-sweep-failonce")
	require.Zero(t, env.walletAvailable(t))

	rID := ids.NewV7().String()
	env.insertRender(t, rID, "adm-sweep-failonce", videoapp.RenderRunning)
	env.insertAdmissionState(t, rID)
	_, err := env.pool.Exec(ctx, `
		UPDATE video_render SET updated_at = now() - interval '2 hours' WHERE id = $1`, rID)
	require.NoError(t, err)

	fr := &failOnceRelease{inner: env.release, failNext: true}
	w := NewWorker(WorkerDeps{Pool: env.pool, QuotaRelease: fr, Log: testLogger()})
	w.SweepOrphans(ctx)

	assertPendingRelease(t, env, rID, videoapp.RenderFailed)
	assert.Zero(t, env.walletAvailable(t))
	assert.Equal(t, 1, env.leaseCount(t))
	assert.False(t, env.budgetReleased(t, rID))

	rc := NewReconciler(ReconcilerDeps{Pool: env.pool, QuotaRelease: fr, Log: testLogger()}, time.Minute)
	rc.now = func() time.Time { return env.now }
	n, err := rc.reconcileOnce(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assertCompletedRelease(t, env, rID, videoapp.RenderFailed)
	assert.Equal(t, int64(1), env.walletAvailable(t))
	assert.Zero(t, env.leaseCount(t))
	assert.True(t, env.budgetReleased(t, rID))
	assert.Equal(t, []string{"adm-sweep-failonce"}, env.release.recorded())
}
