package task

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/quota"
)

func TestTaskCreate_CombinedPlanWalletAdmission_DB(t *testing.T) {
	e := newTaskEnv(t)
	ctx := context.Background()

	// Custom plan with tasks_monthly = 2 so plan+wallet split is observable.
	code := fmt.Sprintf("taskquota_%d", time.Now().UnixNano())
	_, err := e.pool.Exec(ctx, `
		INSERT INTO plan (code, name, limits, sort_no, currency)
		VALUES ($1, $2, '{"tasks_monthly":2}'::jsonb, 99, 'USD')`, code, code)
	require.NoError(t, err)
	_, err = e.pool.Exec(ctx, `UPDATE workspace SET plan_code=$2 WHERE id=$1`, e.wsID, code)
	require.NoError(t, err)
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = e.pool.Exec(cctx, `UPDATE workspace SET plan_code='free' WHERE id=$1`, e.wsID)
		_, _ = e.pool.Exec(cctx, `DELETE FROM plan WHERE code=$1`, code)
	})

	now := time.Now().UTC()
	_, err = e.d.Quota.CreditGrant(ctx, quota.CreditGrantRequest{
		WorkspaceID: e.wsID, QuotaKey: "tasks_monthly", Amount: 3,
		Reason: "credit_pack", RefID: "order-task-test", IdemKey: "grant-task-test", Now: now,
	})
	require.NoError(t, err)

	used := func() int64 {
		st, err := e.d.Quota.Check(ctx, e.wsID, "tasks_monthly", time.Now().UTC())
		require.NoError(t, err)
		return st.Used
	}
	wallet := func() int64 {
		bal, err := e.d.Quota.CreditBalance(ctx, e.wsID, "tasks_monthly", time.Now().UTC())
		require.NoError(t, err)
		return bal.Available
	}

	// First two tasks consume the monthly plan (plan_first).
	t1 := e.createTask(t, "plan-1")
	e.createTask(t, "plan-2")
	assert.Equal(t, int64(2), used())
	assert.Equal(t, int64(3), wallet())

	// Next three fall back to the persistent wallet.
	t3 := e.createTask(t, "wallet-1")
	e.createTask(t, "wallet-2")
	e.createTask(t, "wallet-3")
	assert.Equal(t, int64(2), used())
	assert.Zero(t, wallet())

	// Both plan and wallet exhausted -> 402 E_QUOTA_EXCEEDED, no partial charge.
	w := e.doCreate(t, "over-limit", "", e.wsID)
	assert.Equal(t, 402, w.Code, w.Body.String())
	assert.Equal(t, int64(2), used())
	assert.Zero(t, wallet())

	// Deleting a wallet-funded task releases its wallet allocation back to the
	// original lot (not the plan).
	require.Equal(t, 204, e.doDelete(t, t3.ID, e.wsID).Code)
	assert.Equal(t, int64(1), wallet())
	assert.Equal(t, int64(2), used())

	// Deleting a plan-funded task releases the plan counter.
	require.Equal(t, 204, e.doDelete(t, t1.ID, e.wsID).Code)
	assert.Equal(t, int64(1), used())
	assert.Equal(t, int64(1), wallet())

	// Idempotent replay with the same Idempotency-Key charges exactly once.
	w1 := e.doCreate(t, "idem-task", "idem-wallet-1", e.wsID)
	require.Equal(t, 201, w1.Code, w1.Body.String())
	assert.Equal(t, int64(2), used())
	assert.Equal(t, int64(1), wallet())
	w2 := e.doCreate(t, "idem-task", "idem-wallet-1", e.wsID)
	require.Equal(t, 200, w2.Code, w2.Body.String())
	assert.Equal(t, int64(2), used(), "replayed create must not double-charge plan")
	assert.Equal(t, int64(1), wallet(), "replayed create must not double-charge wallet")

	rec, err := e.d.Quota.ReconcileCreditWallet(ctx, e.wsID, "tasks_monthly", time.Now().UTC())
	require.NoError(t, err)
	assert.True(t, rec.OK, "wallet reconciliation: %+v", rec.Mismatches)
}
