package quota

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreditWallet_RefundAfterExpireUnconsumedNoDebt_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	exp := now.Add(time.Hour)
	grant, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-expire-unused", IdemKey: "g-expire-unused",
		ExpiresAt: &exp, Now: now,
	})
	require.NoError(t, err)

	later := now.Add(2 * time.Hour)
	ex, err := svc.ExpireDueCredits(ctx, later, 100)
	require.NoError(t, err)
	require.GreaterOrEqual(t, ex.LotsExpired, 1)
	var remaining int64
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT remaining FROM quota_credit_lot WHERE id = $1`, grant.Lot.ID).Scan(&remaining))
	require.Zero(t, remaining, "expire cleanup must zero the unused lot")

	rf, err := svc.CreditRefund(ctx, CreditRefundRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefID: "order-expire-unused",
		Policy: CreditRefundPolicyClawbackConsumed, IdemKey: "rf-expire-unused", Now: later,
	})
	require.NoError(t, err)
	assert.Zero(t, rf.RefundedAmount, "expired unconsumed units are not refundable")
	assert.Zero(t, rf.ConsumedAmount, "expired unconsumed units are not consumption")
	assert.Zero(t, rf.ClawedBackAmount, "expired unconsumed units must not become debt")
	require.Len(t, rf.Lots, 1)
	assert.Zero(t, rf.Lots[0].ConsumedAmount)
	assert.Zero(t, rf.Lots[0].ClawedBackAmount)

	bal := mustBalance(t, svc, ws, "tasks_monthly", later)
	assert.Zero(t, bal.Available)
	assert.Zero(t, bal.Debt, "no false clawback debt after expiry")

	rec, err := svc.ReconcileCreditWallet(ctx, ws, "tasks_monthly", later)
	require.NoError(t, err)
	assert.True(t, rec.OK, "mismatches: %+v", rec.Mismatches)
	assert.Zero(t, rec.Debt)
}

func TestCreditWallet_RefundAfterExpireRevokeUnspentNoDebt_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	exp := now.Add(time.Hour)
	_, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-expire-revoke", IdemKey: "g-expire-revoke",
		ExpiresAt: &exp, Now: now,
	})
	require.NoError(t, err)

	later := now.Add(2 * time.Hour)
	_, err = svc.ExpireDueCredits(ctx, later, 100)
	require.NoError(t, err)

	rf, err := svc.CreditRefund(ctx, CreditRefundRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefID: "order-expire-revoke",
		IdemKey: "rf-expire-revoke", Now: later,
	})
	require.NoError(t, err)
	assert.Zero(t, rf.RefundedAmount)
	assert.Zero(t, rf.ConsumedAmount)
	assert.Zero(t, rf.ClawedBackAmount)
	assert.Zero(t, mustBalance(t, svc, ws, "tasks_monthly", later).Debt)
}

func TestCreditWallet_RefundAfterExpirePartialSpendClawsBackOnlyConsumed_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	exp := now.Add(time.Hour)
	grant, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-expire-spent", IdemKey: "g-expire-spent",
		ExpiresAt: &exp, Now: now,
	})
	require.NoError(t, err)
	_, err = svc.CreditSpend(ctx, CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 3, IdemKey: "s-expire-spent", Now: now,
	})
	require.NoError(t, err)

	later := now.Add(2 * time.Hour)
	ex, err := svc.ExpireDueCredits(ctx, later, 100)
	require.NoError(t, err)
	require.GreaterOrEqual(t, ex.LotsExpired, 1)
	var remaining int64
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT remaining FROM quota_credit_lot WHERE id = $1`, grant.Lot.ID).Scan(&remaining))
	require.Zero(t, remaining)

	rf, err := svc.CreditRefund(ctx, CreditRefundRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefID: "order-expire-spent",
		Policy: CreditRefundPolicyClawbackConsumed, IdemKey: "rf-expire-spent", Now: later,
	})
	require.NoError(t, err)
	assert.Zero(t, rf.RefundedAmount)
	assert.Equal(t, int64(3), rf.ConsumedAmount, "only the ledger spend counts as consumed")
	assert.Equal(t, int64(3), rf.ClawedBackAmount)
	require.Len(t, rf.Lots, 1)
	assert.Zero(t, rf.Lots[0].RemainingBefore)
	assert.Equal(t, int64(3), rf.Lots[0].ConsumedAmount)
	assert.Equal(t, int64(3), rf.Lots[0].ClawedBackAmount)

	bal := mustBalance(t, svc, ws, "tasks_monthly", later)
	assert.Zero(t, bal.Available)
	assert.Equal(t, int64(3), bal.Debt, "only consumed credits become clawback debt")

	rec, err := svc.ReconcileCreditWallet(ctx, ws, "tasks_monthly", later)
	require.NoError(t, err)
	assert.True(t, rec.OK, "mismatches: %+v", rec.Mismatches)
	assert.Equal(t, int64(3), rec.Debt)
}

func TestCreditWallet_RefundAfterExpireReleasedSpendNoDebt_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	exp := now.Add(time.Hour)
	_, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-expire-released", IdemKey: "g-expire-released",
		ExpiresAt: &exp, Now: now,
	})
	require.NoError(t, err)
	_, err = svc.CreditSpend(ctx, CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 4, IdemKey: "s-expire-released", Now: now,
	})
	require.NoError(t, err)
	rel, err := svc.CreditRelease(ctx, CreditReleaseRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly",
		RefKey: "s-expire-released", IdemKey: "r-expire-released", Now: now,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(4), rel.ReleasedAmount)

	later := now.Add(2 * time.Hour)
	_, err = svc.ExpireDueCredits(ctx, later, 100)
	require.NoError(t, err)

	rf, err := svc.CreditRefund(ctx, CreditRefundRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefID: "order-expire-released",
		Policy: CreditRefundPolicyClawbackConsumed, IdemKey: "rf-expire-released", Now: later,
	})
	require.NoError(t, err)
	assert.Zero(t, rf.RefundedAmount)
	assert.Zero(t, rf.ConsumedAmount, "released spend is not consumption")
	assert.Zero(t, rf.ClawedBackAmount)
	assert.Zero(t, mustBalance(t, svc, ws, "tasks_monthly", later).Debt)
}
