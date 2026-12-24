package quota

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

func TestCreditGrant_NaturalKeyParameterMismatchRejected_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	exp := now.Add(24 * time.Hour)
	first, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-natural", IdemKey: "g-natural-1",
		ExpiresAt: &exp, Now: now,
	})
	require.NoError(t, err)
	require.True(t, first.Granted)

	// Same natural key + different amount under a new idem key → 409, no cache pollution.
	_, err = svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 1000,
		Reason: "credit_pack", RefID: "order-natural", IdemKey: "g-natural-2-bad",
		ExpiresAt: &exp, Now: now,
	})
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 409, we.Status)
	var opRows int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM quota_credit_op WHERE workspace_id=$1 AND idem_key=$2`, ws, "g-natural-2-bad").Scan(&opRows))
	assert.Zero(t, opRows, "mismatched natural replay must not write a quota_credit_op binding")

	// Different expiry is also a conflict.
	otherExp := exp.Add(time.Hour)
	_, err = svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-natural", IdemKey: "g-natural-3-bad",
		ExpiresAt: &otherExp, Now: now,
	})
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 409, we.Status)

	// A new idem key with matching parameters is still a legitimate replay.
	replay, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-natural", IdemKey: "g-natural-4",
		ExpiresAt: &exp, Now: now,
	})
	require.NoError(t, err)
	assert.True(t, replay.Replay)
	assert.Equal(t, first.Lot.ID, replay.Lot.ID)
}

func TestConsume_CrossTrackIdemKeyConflict_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC()
	svc := NewService(pool)

	// Combined admission first, then plain consume with the same key → 409.
	_, err := svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
		WorkspaceID: ws, Key: "tasks_monthly", Amount: 2,
		Policy: WalletPolicyPlanFirst, IdemKey: "cross-track-1", Now: now,
	})
	require.NoError(t, err)
	_, err = svc.ConsumeWith(ctx, ws, "tasks_monthly", 2, now, ConsumeOpts{IdemKey: "cross-track-1"})
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 409, we.Status, "plain consume must not fabricate a Replay over a combined admission key")

	// Plain consume first, then combined with the same key → 409 (no fake Replay).
	_, err = svc.ConsumeWith(ctx, ws, "tasks_monthly", 2, now, ConsumeOpts{IdemKey: "cross-track-2"})
	require.NoError(t, err)
	_, err = svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
		WorkspaceID: ws, Key: "tasks_monthly", Amount: 2,
		Policy: WalletPolicyPlanFirst, IdemKey: "cross-track-2", Now: now,
	})
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 409, we.Status)

	used, _, err := svc.Usage(ctx, ws, "tasks_monthly", Period(now))
	require.NoError(t, err)
	assert.Equal(t, int64(4), used, "only the two genuine charges count")
}

func TestConsumeWithTx_ExhaustedDoesNotFireHook_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedPlanWS(t, pool, `{"tasks_monthly":5,"limit_mode":"hard"}`)
	ctx := context.Background()
	now := time.Now().UTC()

	var exhausted int
	svc := NewService(pool).WithHooks(QuotaHooks{
		OnExhausted: func(context.Context, string, string) error { exhausted++; return nil },
	})

	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	_, err = svc.ConsumeWithTx(ctx, tx, ws, "tasks_monthly", 6, now, ConsumeOpts{IdemKey: "tx-exhaust"})
	require.Error(t, err)
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 402, we.Status)
	assert.Zero(t, exhausted, "ConsumeWithTx must not fire OnExhausted inside the caller's open transaction")
	require.NoError(t, tx.Rollback(ctx))

	// The non-tx wrapper fires the hook after rollback.
	err = svc.Consume(ctx, ws, "tasks_monthly", 6, now)
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 402, we.Status)
	assert.Equal(t, 1, exhausted)
}

func TestNearLimit_AccountsForGrantedCapacity_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedPlanWS(t, pool, `{"tasks_monthly":50,"limit_mode":"hard"}`)
	ctx := context.Background()
	now := time.Now().UTC()

	var nearCalls int
	var lastLimit int64
	svc := NewService(pool).WithHooks(QuotaHooks{
		OnNearLimit: func(_ context.Context, _, _ string, _, limit int64) error {
			nearCalls++
			lastLimit = limit
			return nil
		},
	})
	_, err := svc.Grant(ctx, ws, "tasks_monthly", "bonus", "near-grant", 50, now)
	require.NoError(t, err)
	// capacity = 50 + 50 = 100; 80% threshold = 80.
	require.NoError(t, svc.Consume(ctx, ws, "tasks_monthly", 60, now))
	assert.Zero(t, nearCalls, "60/100 is below the 80% threshold even though it exceeds the base limit")
	require.NoError(t, svc.Consume(ctx, ws, "tasks_monthly", 20, now))
	assert.Equal(t, 1, nearCalls)
	assert.Equal(t, int64(100), lastLimit, "hook limit must be effective capacity (limit + granted)")
}

func TestCreditRefund_ExpiredUnsweptLotNotRefunded_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	exp := now.Add(time.Hour)
	_, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-unswept", IdemKey: "g-unswept",
		ExpiresAt: &exp, Now: now,
	})
	require.NoError(t, err)

	later := now.Add(2 * time.Hour) // expired, never swept
	rf, err := svc.CreditRefund(ctx, CreditRefundRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefID: "order-unswept",
		IdemKey: "rf-unswept", Now: later,
	})
	require.NoError(t, err)
	assert.Zero(t, rf.RefundedAmount, "expired lot must not report its unswept remaining as a refund")
	assert.Zero(t, rf.ClawedBackAmount)
}

func TestCreditRefund_ExpiredLotReleasedSpendStillClawedBack_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	exp := now.Add(time.Hour)
	_, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-lost", IdemKey: "g-lost",
		ExpiresAt: &exp, Now: now,
	})
	require.NoError(t, err)
	_, err = svc.CreditSpend(ctx, CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 4, IdemKey: "s-lost", Now: now,
	})
	require.NoError(t, err)

	later := now.Add(2 * time.Hour)
	rel, err := svc.CreditRelease(ctx, CreditReleaseRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefKey: "s-lost", IdemKey: "r-lost", Now: later,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(4), rel.ExpiredAmount, "expired lot release is a write-off, not a return")

	rf, err := svc.CreditRefund(ctx, CreditRefundRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefID: "order-lost",
		Policy: CreditRefundPolicyClawbackConsumed, IdemKey: "rf-lost", Now: later,
	})
	require.NoError(t, err)
	assert.Zero(t, rf.RefundedAmount)
	assert.Equal(t, int64(4), rf.ConsumedAmount,
		"expired write-off release must not cancel the original spend in the consumed calculation")
	assert.Equal(t, int64(4), rf.ClawedBackAmount)
}
