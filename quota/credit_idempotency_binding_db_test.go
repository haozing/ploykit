package quota

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

func requireCreditConflict(t *testing.T, err error, msg string) *webx.Error {
	t.Helper()
	require.Error(t, err, msg)
	var we *webx.Error
	require.ErrorAs(t, err, &we, msg)
	assert.Equal(t, 409, we.Status, msg)
	assert.Equal(t, webx.CodeConflict, we.Code, msg)
	return we
}

func TestCreditRequestFingerprint_Normalization(t *testing.T) {
	utc := time.Date(2026, 3, 1, 12, 0, 0, 123456789, time.UTC)
	shanghai := utc.In(time.FixedZone("UTC+8", 8*3600))
	sameInstant := &shanghai

	base := CreditGrantRequest{
		WorkspaceID: "ws", QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-1", ExpiresAt: &utc,
		RefOrderID: "123e4567-e89b-12d3-a456-426614174000",
	}
	normalized := base
	normalized.ExpiresAt = sameInstant
	normalized.RefOrderID = "123E4567-E89B-12D3-A456-426614174000"
	assert.Equal(t, creditGrantFingerprint(base), creditGrantFingerprint(normalized),
		"same instant / UUID in a different representation must hash identically")

	noExpiry := base
	noExpiry.ExpiresAt = nil
	assert.NotEqual(t, creditGrantFingerprint(base), creditGrantFingerprint(noExpiry))

	otherAmount := base
	otherAmount.Amount = 11
	assert.NotEqual(t, creditGrantFingerprint(base), creditGrantFingerprint(otherAmount))

	otherKey := base
	otherKey.QuotaKey = "storage_gb"
	assert.NotEqual(t, creditGrantFingerprint(base), creditGrantFingerprint(otherKey))
}

func TestCreditWallet_GrantIdempotencyBindsRequest_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	exp := now.Add(24 * time.Hour)
	refOrder := uuid.NewString()
	req := CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-grant-bind", IdemKey: "grant-bind",
		RefOrderID: refOrder, ExpiresAt: &exp, Now: now,
	}
	first, err := svc.CreditGrant(ctx, req)
	require.NoError(t, err)
	require.True(t, first.Granted)

	replay, err := svc.CreditGrant(ctx, req)
	require.NoError(t, err)
	assert.True(t, replay.Replay)
	assert.False(t, replay.Granted)
	assert.Equal(t, first.Lot.ID, replay.Lot.ID)

	otherAmount := req
	otherAmount.Amount = 11
	requireCreditConflict(t, func() error { _, err := svc.CreditGrant(ctx, otherAmount); return err }(), "cross amount")

	otherKey := req
	otherKey.QuotaKey = "storage_gb"
	requireCreditConflict(t, func() error { _, err := svc.CreditGrant(ctx, otherKey); return err }(), "cross quota key")

	otherRef := req
	otherRef.RefID = "order-grant-bind-other"
	requireCreditConflict(t, func() error { _, err := svc.CreditGrant(ctx, otherRef); return err }(), "cross ref_id")

	otherReason := req
	otherReason.Reason = "manual"
	requireCreditConflict(t, func() error { _, err := svc.CreditGrant(ctx, otherReason); return err }(), "cross reason")

	otherExpTime := exp.Add(time.Hour)
	otherExp := req
	otherExp.ExpiresAt = &otherExpTime
	requireCreditConflict(t, func() error { _, err := svc.CreditGrant(ctx, otherExp); return err }(), "cross expiry")

	otherOrder := req
	otherOrder.RefOrderID = uuid.NewString()
	requireCreditConflict(t, func() error { _, err := svc.CreditGrant(ctx, otherOrder); return err }(), "cross ref_order_id")

	// Same idempotency key used by a different operation kind is also a conflict.
	spendSameKey := CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 1, IdemKey: "grant-bind", Now: now,
	}
	requireCreditConflict(t, func() error { _, err := svc.CreditSpend(ctx, spendSameKey); return err }(), "cross operation kind")

	var lots int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM quota_credit_lot WHERE workspace_id = $1`, ws).Scan(&lots))
	assert.Equal(t, 1, lots, "conflicting replays must not create lots")
	assert.Equal(t, int64(10), mustBalance(t, svc, ws, "tasks_monthly", now).Available)
}

func TestCreditWallet_SpendIdempotencyBindsRequest_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	_, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-spend-bind", IdemKey: "g-spend-bind", Now: now,
	})
	require.NoError(t, err)

	refOrder := uuid.NewString()
	req := CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 3,
		IdemKey: "spend-bind", RefOrderID: refOrder, Now: now,
	}
	first, err := svc.CreditSpend(ctx, req)
	require.NoError(t, err)
	assert.False(t, first.Replay)
	assert.Equal(t, int64(3), first.Amount)

	replay, err := svc.CreditSpend(ctx, req)
	require.NoError(t, err)
	assert.True(t, replay.Replay)
	assert.Equal(t, first.Allocations, replay.Allocations)

	otherAmount := req
	otherAmount.Amount = 4
	requireCreditConflict(t, func() error { _, err := svc.CreditSpend(ctx, otherAmount); return err }(), "cross amount")

	otherKey := req
	otherKey.QuotaKey = "storage_gb"
	requireCreditConflict(t, func() error { _, err := svc.CreditSpend(ctx, otherKey); return err }(), "cross quota key")

	otherOrder := req
	otherOrder.RefOrderID = uuid.NewString()
	requireCreditConflict(t, func() error { _, err := svc.CreditSpend(ctx, otherOrder); return err }(), "cross ref_order_id")

	assert.Equal(t, int64(7), mustBalance(t, svc, ws, "tasks_monthly", now).Available,
		"conflicting spend replays must not deduct again")
	var spendEntries int
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT count(*) FROM quota_credit_entry
		WHERE workspace_id = $1 AND kind = 'spend'`, ws).Scan(&spendEntries))
	assert.Equal(t, 1, spendEntries)
}

func TestCreditWallet_ReleaseIdempotencyBindsRequest_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	_, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-release-bind", IdemKey: "g-release-bind", Now: now,
	})
	require.NoError(t, err)
	_, err = svc.CreditSpend(ctx, CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 4, IdemKey: "s-release-bind", Now: now,
	})
	require.NoError(t, err)

	req := CreditReleaseRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly",
		RefKey: "s-release-bind", IdemKey: "r-release-bind", Reason: "rollback", Now: now,
	}
	first, err := svc.CreditRelease(ctx, req)
	require.NoError(t, err)
	assert.False(t, first.Replay)
	assert.Equal(t, int64(4), first.ReleasedAmount)

	replay, err := svc.CreditRelease(ctx, req)
	require.NoError(t, err)
	assert.True(t, replay.Replay)
	assert.Equal(t, int64(4), replay.ReleasedAmount)

	otherRefKey := req
	otherRefKey.RefKey = "some-other-spend"
	requireCreditConflict(t, func() error { _, err := svc.CreditRelease(ctx, otherRefKey); return err }(), "cross ref_key")

	otherKey := req
	otherKey.QuotaKey = "storage_gb"
	requireCreditConflict(t, func() error { _, err := svc.CreditRelease(ctx, otherKey); return err }(), "cross quota key")

	otherReason := req
	otherReason.Reason = "other"
	requireCreditConflict(t, func() error { _, err := svc.CreditRelease(ctx, otherReason); return err }(), "cross reason")

	assert.Equal(t, int64(10), mustBalance(t, svc, ws, "tasks_monthly", now).Available,
		"conflicting release replays must not release again")
}

func TestCreditWallet_RefundIdempotencyBindsRequest_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	_, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-refund-bind", IdemKey: "g-refund-bind", Now: now,
	})
	require.NoError(t, err)
	_, err = svc.CreditSpend(ctx, CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 3, IdemKey: "s-refund-bind", Now: now,
	})
	require.NoError(t, err)

	req := CreditRefundRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefID: "order-refund-bind",
		Policy: CreditRefundPolicyRevokeUnspent, IdemKey: "rf-refund-bind", Now: now,
	}
	first, err := svc.CreditRefund(ctx, req)
	require.NoError(t, err)
	assert.False(t, first.Replay)
	assert.Equal(t, int64(7), first.RefundedAmount)
	assert.Equal(t, int64(3), first.ConsumedAmount)

	replay, err := svc.CreditRefund(ctx, req)
	require.NoError(t, err)
	assert.True(t, replay.Replay)
	assert.Equal(t, int64(7), replay.RefundedAmount)
	assert.Equal(t, int64(3), replay.ConsumedAmount)

	otherPolicy := req
	otherPolicy.Policy = CreditRefundPolicyClawbackConsumed
	requireCreditConflict(t, func() error { _, err := svc.CreditRefund(ctx, otherPolicy); return err }(), "cross policy")

	otherRefID := req
	otherRefID.RefID = "order-other"
	requireCreditConflict(t, func() error { _, err := svc.CreditRefund(ctx, otherRefID); return err }(), "cross ref_id")

	otherKey := req
	otherKey.QuotaKey = "storage_gb"
	requireCreditConflict(t, func() error { _, err := svc.CreditRefund(ctx, otherKey); return err }(), "cross quota key")

	otherOrder := req
	otherOrder.RefOrderID = uuid.NewString()
	requireCreditConflict(t, func() error { _, err := svc.CreditRefund(ctx, otherOrder); return err }(), "cross ref_order_id")

	bal := mustBalance(t, svc, ws, "tasks_monthly", now)
	assert.Zero(t, bal.Available)
	assert.Zero(t, bal.Debt, "conflicting clawback replay must not write debt")
	var adjusts int
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT count(*) FROM quota_credit_entry
		WHERE workspace_id = $1 AND kind = 'adjust'`, ws).Scan(&adjusts))
	assert.Zero(t, adjusts)
}

func TestCombinedAdmission_IdempotencyBindsRequest_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	setWorkspacePlan(t, pool, ws, map[string]int{"tasks_monthly": 5})
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	_, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 5,
		Reason: "credit_pack", RefID: "order-combined-bind", IdemKey: "g-combined-bind", Now: now,
	})
	require.NoError(t, err)

	refOrder := uuid.NewString()
	req := CombinedConsumeRequest{
		WorkspaceID: ws, Key: "tasks_monthly", Amount: 2,
		Policy: WalletPolicyPlanFirst, IdemKey: "c-combined-bind",
		RefOrderID: refOrder, Now: now,
	}
	first, err := svc.ConsumeWithWallet(ctx, req)
	require.NoError(t, err)
	assert.False(t, first.Replay)
	assert.Equal(t, int64(2), first.PlanAmount)
	assert.Zero(t, first.WalletAmount)

	replay, err := svc.ConsumeWithWallet(ctx, req)
	require.NoError(t, err)
	assert.True(t, replay.Replay)
	assert.Equal(t, first.PlanAmount, replay.PlanAmount)
	assert.Equal(t, first.WalletAmount, replay.WalletAmount)

	otherAmount := req
	otherAmount.Amount = 3
	requireCreditConflict(t, func() error {
		_, err := svc.ConsumeWithWallet(ctx, otherAmount)
		return err
	}(), "cross amount")

	otherPolicy := req
	otherPolicy.Policy = WalletPolicyWalletFirst
	requireCreditConflict(t, func() error {
		_, err := svc.ConsumeWithWallet(ctx, otherPolicy)
		return err
	}(), "cross policy")

	otherKey := req
	otherKey.Key = "storage_gb"
	requireCreditConflict(t, func() error {
		_, err := svc.ConsumeWithWallet(ctx, otherKey)
		return err
	}(), "cross quota key")

	otherStrict := req
	otherStrict.AllowSoftPlanOverrun = true
	requireCreditConflict(t, func() error {
		_, err := svc.ConsumeWithWallet(ctx, otherStrict)
		return err
	}(), "cross allow_soft_plan_overrun")

	otherOrder := req
	otherOrder.RefOrderID = uuid.NewString()
	requireCreditConflict(t, func() error {
		_, err := svc.ConsumeWithWallet(ctx, otherOrder)
		return err
	}(), "cross ref_order_id")

	st, err := svc.Check(ctx, ws, "tasks_monthly", now)
	require.NoError(t, err)
	assert.Equal(t, int64(2), st.Used, "conflicting combined replays must not charge the plan")
	assert.Equal(t, int64(5), mustBalance(t, svc, ws, "tasks_monthly", now).Available,
		"conflicting wallet_first replay must not charge the wallet")
}

func TestCombinedRelease_IdempotencyBindsRequest_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	setWorkspacePlan(t, pool, ws, map[string]int{"tasks_monthly": 5})
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	_, err := svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
		WorkspaceID: ws, Key: "tasks_monthly", Amount: 2,
		Policy: WalletPolicyPlanFirst, IdemKey: "c-release-bind", Now: now,
	})
	require.NoError(t, err)

	req := CombinedReleaseRequest{
		WorkspaceID: ws, Key: "tasks_monthly", IdemKey: "c-release-bind",
		FallbackPlanAmount: 0, Now: now,
	}
	first, err := svc.ReleaseCombinedConsume(ctx, req)
	require.NoError(t, err)
	assert.False(t, first.Replay)
	assert.Equal(t, int64(2), first.PlanReleased)

	replay, err := svc.ReleaseCombinedConsume(ctx, req)
	require.NoError(t, err)
	assert.True(t, replay.Replay)
	assert.Equal(t, int64(2), replay.PlanReleased)

	otherKey := req
	otherKey.Key = "storage_gb"
	requireCreditConflict(t, func() error {
		_, err := svc.ReleaseCombinedConsume(ctx, otherKey)
		return err
	}(), "cross key")

	otherFallback := req
	otherFallback.FallbackPlanAmount = 1
	requireCreditConflict(t, func() error {
		_, err := svc.ReleaseCombinedConsume(ctx, otherFallback)
		return err
	}(), "cross fallback_plan_amount")

	st, err := svc.Check(ctx, ws, "tasks_monthly", now)
	require.NoError(t, err)
	assert.Zero(t, st.Used, "conflicting release replays must not release again")
}
