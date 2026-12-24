package quota

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

func setWorkspacePlan(t *testing.T, pool *pgxpool.Pool, wsID string, limits map[string]int) {
	t.Helper()
	ctx := context.Background()
	code := "qtest_" + uuid.NewString()[:8]
	raw, err := json.Marshal(limits)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		INSERT INTO plan (code, name, limits, sort_no, currency)
		VALUES ($1, $2, $3::jsonb, 99, 'USD')`, code, code, raw)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE workspace SET plan_code = $2 WHERE id = $1`, wsID, code)
	require.NoError(t, err)
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pool.Exec(cctx, `UPDATE workspace SET plan_code = 'free' WHERE id = $1`, wsID)
		_, _ = pool.Exec(cctx, `DELETE FROM plan WHERE code = $1`, code)
	})
}

func setWorkspaceSoftPlan(t *testing.T, pool *pgxpool.Pool, wsID string, limit int) {
	t.Helper()
	ctx := context.Background()
	code := "qsoft_" + uuid.NewString()[:8]
	_, err := pool.Exec(ctx, `
		INSERT INTO plan (code, name, limits, sort_no, currency)
		VALUES ($1, $2, $3::jsonb, 99, 'USD')`,
		code, code, `{"tasks_monthly":`+itoaInt(limit)+`,"limit_mode":"soft"}`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE workspace SET plan_code = $2 WHERE id = $1`, wsID, code)
	require.NoError(t, err)
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pool.Exec(cctx, `UPDATE workspace SET plan_code = 'free' WHERE id = $1`, wsID)
		_, _ = pool.Exec(cctx, `DELETE FROM plan WHERE code = $1`, code)
	})
}

func itoaInt(v int) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func mustBalance(t *testing.T, svc *Service, ws, key string, now time.Time) CreditBalance {
	t.Helper()
	bal, err := svc.CreditBalance(context.Background(), ws, key, now)
	require.NoError(t, err)
	return bal
}

func TestCreditWallet_GrantSpendReleaseRefund_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	expA := now.Add(2 * time.Hour)
	ga, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 5,
		Reason: "credit_pack", RefID: "order-A", IdemKey: "grant-A", ExpiresAt: &expA, Now: now,
	})
	require.NoError(t, err)
	require.True(t, ga.Granted)
	g, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-B", IdemKey: "grant-B", Now: now,
	})
	require.NoError(t, err)
	require.True(t, g.Granted)

	// Grant replay: same idem key returns existing lot without granting again.
	replay, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 5,
		Reason: "credit_pack", RefID: "order-A", IdemKey: "grant-A", ExpiresAt: &expA, Now: now,
	})
	require.NoError(t, err)
	assert.True(t, replay.Replay)
	assert.False(t, replay.Granted)
	assert.Equal(t, ga.Lot.ID, replay.Lot.ID)
	// Natural-key replay with a new idem key also returns the existing lot.
	natural, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 5,
		Reason: "credit_pack", RefID: "order-A", IdemKey: "grant-A-other", ExpiresAt: &expA, Now: now,
	})
	require.NoError(t, err)
	assert.True(t, natural.Replay)
	assert.Equal(t, ga.Lot.ID, natural.Lot.ID)

	bal := mustBalance(t, svc, ws, "tasks_monthly", now)
	assert.Equal(t, int64(15), bal.Available)
	require.NotNil(t, bal.EarliestExpiry)
	assert.True(t, bal.EarliestExpiry.Equal(expA))
	assert.Len(t, bal.Lots, 2)

	// FEFO spend: earliest expiry first then permanent.
	sp, err := svc.CreditSpend(ctx, CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 7, IdemKey: "spend-1", Now: now,
	})
	require.NoError(t, err)
	require.Len(t, sp.Allocations, 2)
	assert.Equal(t, ga.Lot.ID, sp.Allocations[0].LotID)
	assert.Equal(t, int64(5), sp.Allocations[0].Amount)
	assert.Equal(t, g.Lot.ID, sp.Allocations[1].LotID)
	assert.Equal(t, int64(2), sp.Allocations[1].Amount)
	assert.Equal(t, int64(8), sp.Available)
	assert.Equal(t, int64(8), mustBalance(t, svc, ws, "tasks_monthly", now).Available)

	// Spend replay: same key returns stored result, no second deduction.
	spReplay, err := svc.CreditSpend(ctx, CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 7, IdemKey: "spend-1", Now: now,
	})
	require.NoError(t, err)
	assert.True(t, spReplay.Replay)
	assert.Equal(t, sp.Allocations, spReplay.Allocations)
	assert.Equal(t, int64(8), mustBalance(t, svc, ws, "tasks_monthly", now).Available)
	var spendEntries int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM quota_credit_entry WHERE workspace_id=$1 AND kind='spend'`, ws).Scan(&spendEntries))
	assert.Equal(t, 2, spendEntries, "replay must not write duplicate ledger entries")

	// Release returns spent units to their ORIGINAL lots.
	rel, err := svc.CreditRelease(ctx, CreditReleaseRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefKey: "spend-1", IdemKey: "release-1", Now: now,
	})
	require.NoError(t, err)
	assert.False(t, rel.Replay)
	assert.Equal(t, int64(7), rel.ReleasedAmount)
	assert.Zero(t, rel.ExpiredAmount)
	require.Len(t, rel.Allocations, 2)
	assert.Equal(t, int64(15), mustBalance(t, svc, ws, "tasks_monthly", now).Available)

	relReplay, err := svc.CreditRelease(ctx, CreditReleaseRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefKey: "spend-1", IdemKey: "release-1", Now: now,
	})
	require.NoError(t, err)
	assert.True(t, relReplay.Replay)
	assert.Equal(t, int64(7), relReplay.ReleasedAmount)
	// Different release key cannot double-release the same allocation.
	relAgain, err := svc.CreditRelease(ctx, CreditReleaseRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefKey: "spend-1", IdemKey: "release-1-b", Now: now,
	})
	require.NoError(t, err)
	assert.Zero(t, relAgain.ReleasedAmount)
	assert.Equal(t, int64(15), mustBalance(t, svc, ws, "tasks_monthly", now).Available)

	// Partial spend then refund: unspent revoked, consumed reported (not clawed).
	_, err = svc.CreditSpend(ctx, CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 3, IdemKey: "spend-2", Now: now,
	})
	require.NoError(t, err)
	rf, err := svc.CreditRefund(ctx, CreditRefundRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefID: "order-A", IdemKey: "refund-A", Now: now,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), rf.RefundedAmount)
	assert.Equal(t, int64(3), rf.ConsumedAmount)
	assert.Zero(t, rf.ClawedBackAmount)
	assert.Equal(t, int64(10), mustBalance(t, svc, ws, "tasks_monthly", now).Available)
	rfReplay, err := svc.CreditRefund(ctx, CreditRefundRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefID: "order-A", IdemKey: "refund-A", Now: now,
	})
	require.NoError(t, err)
	assert.True(t, rfReplay.Replay)
	assert.Equal(t, int64(2), rfReplay.RefundedAmount)
	assert.Equal(t, int64(10), mustBalance(t, svc, ws, "tasks_monthly", now).Available)

	rec, err := svc.ReconcileCreditWallet(ctx, ws, "tasks_monthly", now)
	require.NoError(t, err)
	assert.True(t, rec.OK, "mismatches: %+v", rec.Mismatches)
	assert.Equal(t, rec.UnexpiredRemaining, rec.LedgerAvailable)
	assert.Equal(t, int64(10), rec.UnexpiredRemaining)
}

func TestCreditWallet_FEFOExpiryAndExpiredLotRelease_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	exp1 := now.Add(time.Hour)
	exp3 := now.Add(3 * time.Hour)
	l1, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 3, Reason: "credit_pack",
		RefID: "o1", IdemKey: "g1", ExpiresAt: &exp1, Now: now,
	})
	require.NoError(t, err)
	l3, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 4, Reason: "credit_pack",
		RefID: "o3", IdemKey: "g3", ExpiresAt: &exp3, Now: now,
	})
	require.NoError(t, err)
	l2, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 5, Reason: "credit_pack",
		RefID: "o2", IdemKey: "g2", Now: now,
	})
	require.NoError(t, err)

	// FEFO: exp1 (3), exp3 (take 2), permanent last.
	sp, err := svc.CreditSpend(ctx, CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 5, IdemKey: "s1", Now: now,
	})
	require.NoError(t, err)
	require.Len(t, sp.Allocations, 2)
	assert.Equal(t, l1.Lot.ID, sp.Allocations[0].LotID)
	assert.Equal(t, int64(3), sp.Allocations[0].Amount)
	assert.Equal(t, l3.Lot.ID, sp.Allocations[1].LotID)
	assert.Equal(t, int64(2), sp.Allocations[1].Amount)

	// Expired lot lazily skipped by balance and spend.
	past := now.Add(-time.Hour)
	expiredLot, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 7, Reason: "credit_pack",
		RefID: "o4", IdemKey: "g4", ExpiresAt: &past, Now: now,
	})
	require.NoError(t, err)
	bal := mustBalance(t, svc, ws, "tasks_monthly", now)
	assert.Equal(t, int64(7), bal.Available, "expired lot excluded from available balance")

	sp2, err := svc.CreditSpend(ctx, CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 4, IdemKey: "s2", Now: now,
	})
	require.NoError(t, err)
	require.Len(t, sp2.Allocations, 2)
	assert.Equal(t, l3.Lot.ID, sp2.Allocations[0].LotID, "exp3 remaining 2 consumed before permanent")
	assert.Equal(t, int64(2), sp2.Allocations[0].Amount)
	assert.Equal(t, l2.Lot.ID, sp2.Allocations[1].LotID)
	assert.Equal(t, int64(2), sp2.Allocations[1].Amount)
	assert.Equal(t, int64(3), mustBalance(t, svc, ws, "tasks_monthly", now).Available)

	// Cleanup writes expire entry for the past lot.
	ex, err := svc.ExpireDueCredits(ctx, now, 10)
	require.NoError(t, err)
	assert.Equal(t, 1, ex.LotsExpired)
	assert.Equal(t, int64(7), ex.AmountExpired)
	var still int64
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT remaining FROM quota_credit_lot WHERE id=$1`, expiredLot.Lot.ID).Scan(&still))
	assert.Zero(t, still)
	assert.Equal(t, int64(3), mustBalance(t, svc, ws, "tasks_monthly", now).Available)

	// Release after the original lots expired: no revival, release + paired
	// expire write-off entries, reported as expired/lost.
	later := now.Add(4 * time.Hour)
	rel, err := svc.CreditRelease(ctx, CreditReleaseRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefKey: "s1", IdemKey: "rel-late", Now: later,
	})
	require.NoError(t, err)
	assert.Zero(t, rel.ReleasedAmount)
	assert.Equal(t, int64(5), rel.ExpiredAmount)
	require.Len(t, rel.Allocations, 2)
	for _, a := range rel.Allocations {
		assert.True(t, a.Expired)
		assert.NotEmpty(t, a.Note)
	}
	// remaining unchanged for both expired lots (l1=0, l3=0 after full spend)
	var l1Rem, l3Rem int64
	require.NoError(t, pool.QueryRow(ctx, `SELECT remaining FROM quota_credit_lot WHERE id=$1`, l1.Lot.ID).Scan(&l1Rem))
	require.NoError(t, pool.QueryRow(ctx, `SELECT remaining FROM quota_credit_lot WHERE id=$1`, l3.Lot.ID).Scan(&l3Rem))
	assert.Zero(t, l1Rem)
	assert.Zero(t, l3Rem)
	// Paired release/expire entries exist for the expired allocation.
	var relEntries, expEntries int
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE kind='release'), count(*) FILTER (WHERE kind='expire')
		FROM quota_credit_entry WHERE workspace_id=$1 AND ref_key='s1'`, ws).Scan(&relEntries, &expEntries))
	assert.Equal(t, 2, relEntries)
	assert.Equal(t, 2, expEntries)

	rec, err := svc.ReconcileCreditWallet(ctx, ws, "tasks_monthly", later)
	require.NoError(t, err)
	assert.True(t, rec.OK, "mismatches: %+v", rec.Mismatches)
	assert.Equal(t, int64(3), rec.UnexpiredRemaining)
	assert.Equal(t, int64(3), rec.LedgerAvailable)
}

func TestCreditWallet_RefundClawbackConsumed_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	_, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-C", IdemKey: "gc", Now: now,
	})
	require.NoError(t, err)
	_, err = svc.CreditSpend(ctx, CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 4, IdemKey: "sc", Now: now,
	})
	require.NoError(t, err)

	rf, err := svc.CreditRefund(ctx, CreditRefundRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", RefID: "order-C",
		Policy: CreditRefundPolicyClawbackConsumed, IdemKey: "rc", Now: now,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(6), rf.RefundedAmount)
	assert.Equal(t, int64(4), rf.ConsumedAmount)
	assert.Equal(t, int64(4), rf.ClawedBackAmount)
	assert.Equal(t, CreditRefundPolicyClawbackConsumed, rf.Policy)

	bal := mustBalance(t, svc, ws, "tasks_monthly", now)
	assert.Zero(t, bal.Available)
	assert.Equal(t, int64(4), bal.Debt, "clawback is explicit debt, never a negative lot balance")

	rec, err := svc.ReconcileCreditWallet(ctx, ws, "tasks_monthly", now)
	require.NoError(t, err)
	assert.True(t, rec.OK, "mismatches: %+v", rec.Mismatches)
	assert.Equal(t, int64(4), rec.Debt)
}

func TestCreditWallet_CrossMonthPersistence_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	jan := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	feb := time.Date(2026, 2, 15, 12, 0, 0, 0, time.UTC)
	svc := NewService(pool)

	_, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-month", IdemKey: "gm", Now: jan,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(10), mustBalance(t, svc, ws, "tasks_monthly", feb).Available,
		"wallet balance persists across monthly periods")

	_, err = svc.CreditSpend(ctx, CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 3, IdemKey: "sm", Now: feb,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(7), mustBalance(t, svc, ws, "tasks_monthly", feb).Available)
	rec, err := svc.ReconcileCreditWallet(ctx, ws, "tasks_monthly", feb)
	require.NoError(t, err)
	assert.True(t, rec.OK)
}

func TestCreditWallet_ConcurrentSpendNoOversell_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC()
	svc := NewService(pool)

	_, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-conc", IdemKey: "g-conc", Now: now,
	})
	require.NoError(t, err)

	const workers = 20
	var wg sync.WaitGroup
	var okCount, exhaustedCount atomic.Int64
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := svc.CreditSpend(ctx, CreditSpendRequest{
				WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 1,
				IdemKey: "spend-conc-" + uuid.NewString(), Now: now,
			})
			if err == nil {
				okCount.Add(1)
				return
			}
			var we *webx.Error
			if errors.As(err, &we) && we.Status == 402 {
				exhaustedCount.Add(1)
			}
		}(i)
	}
	wg.Wait()
	assert.Equal(t, int64(10), okCount.Load(), "exactly the granted 10 units may be spent")
	assert.Equal(t, int64(10), exhaustedCount.Load())
	assert.Zero(t, mustBalance(t, svc, ws, "tasks_monthly", now).Available)
	rec, err := svc.ReconcileCreditWallet(ctx, ws, "tasks_monthly", now)
	require.NoError(t, err)
	assert.True(t, rec.OK, "mismatches: %+v", rec.Mismatches)
}

func TestCreditWallet_ConcurrentSameIdemKeyNoDoubleSpend_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC()
	svc := NewService(pool)

	_, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 10,
		Reason: "credit_pack", RefID: "order-idem", IdemKey: "g-idem", Now: now,
	})
	require.NoError(t, err)

	const workers = 10
	var wg sync.WaitGroup
	var replayCount, firstCount atomic.Int64
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := svc.CreditSpend(ctx, CreditSpendRequest{
				WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 4, IdemKey: "same-spend", Now: now,
			})
			if err != nil {
				return
			}
			if res.Replay {
				replayCount.Add(1)
			} else {
				firstCount.Add(1)
			}
		}()
	}
	wg.Wait()
	assert.Equal(t, int64(1), firstCount.Load(), "exactly one first application")
	assert.Equal(t, int64(workers-1), replayCount.Load(), "replays return stored result")
	assert.Equal(t, int64(6), mustBalance(t, svc, ws, "tasks_monthly", now).Available)
}

func TestCombinedAdmission_PlanFirstWalletFallbackAndHooks_DB(t *testing.T) {
	pool := testPool(t)
	ws := seedWS(t, pool)
	setWorkspacePlan(t, pool, ws, map[string]int{"tasks_monthly": 2})
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	var exhaustedCalls atomic.Int64
	svc := NewService(pool).WithHooks(QuotaHooks{
		OnExhausted: func(_ context.Context, _, _ string) error {
			exhaustedCalls.Add(1)
			return nil
		},
	})
	_, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 5,
		Reason: "credit_pack", RefID: "order-cp", IdemKey: "g-cp", Now: now,
	})
	require.NoError(t, err)

	// Plan has 2: request 3 uses plan 2 + wallet 1.
	res, err := svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
		WorkspaceID: ws, Key: "tasks_monthly", Amount: 3,
		Policy: WalletPolicyPlanFirst, IdemKey: "c1", Now: now,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), res.PlanAmount)
	assert.Equal(t, int64(1), res.WalletAmount)
	assert.Zero(t, res.PlanRemaining)
	assert.Equal(t, int64(4), res.WalletRemaining)
	assert.Zero(t, exhaustedCalls.Load(), "plan insufficient + wallet sufficient must NOT trigger OnExhausted")

	// Plan exhausted, wallet still sufficient: also not exhausted.
	res2, err := svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
		WorkspaceID: ws, Key: "tasks_monthly", Amount: 2,
		Policy: WalletPolicyPlanFirst, IdemKey: "c2", Now: now,
	})
	require.NoError(t, err)
	assert.Zero(t, res2.PlanAmount)
	assert.Equal(t, int64(2), res2.WalletAmount)
	assert.Equal(t, int64(2), res2.WalletRemaining)
	assert.Zero(t, exhaustedCalls.Load())

	// Both insufficient: hard error 402, post-rollback OnExhausted fires, no partial deduction.
	_, err = svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
		WorkspaceID: ws, Key: "tasks_monthly", Amount: 5,
		Policy: WalletPolicyPlanFirst, IdemKey: "c3", Now: now,
	})
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 402, we.Status)
	assert.Equal(t, int64(1), exhaustedCalls.Load(), "OnExhausted fires once after rollback when both insufficient")
	assert.Equal(t, int64(2), mustBalance(t, svc, ws, "tasks_monthly", now).Available, "failed admission must not deduct wallet")
	st, err := svc.Check(ctx, ws, "tasks_monthly", now)
	require.NoError(t, err)
	assert.Equal(t, int64(2), st.Used, "failed admission must not deduct plan")

	// Replay same key: no double deduction even if the calls happen after state changed.
	replay, err := svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
		WorkspaceID: ws, Key: "tasks_monthly", Amount: 3,
		Policy: WalletPolicyPlanFirst, IdemKey: "c1", Now: now,
	})
	require.NoError(t, err)
	assert.True(t, replay.Replay)
	assert.Equal(t, int64(2), replay.PlanAmount)
	assert.Equal(t, int64(1), replay.WalletAmount)
	assert.Equal(t, int64(2), mustBalance(t, svc, ws, "tasks_monthly", now).Available)
	st2, err := svc.Check(ctx, ws, "tasks_monthly", now)
	require.NoError(t, err)
	assert.Equal(t, int64(2), st2.Used)

	// Release reverses both plan share and wallet original lots, idempotently.
	rel, err := svc.ReleaseCombinedConsume(ctx, CombinedReleaseRequest{
		WorkspaceID: ws, Key: "tasks_monthly", IdemKey: "c1", Now: now,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), rel.PlanReleased)
	assert.Equal(t, int64(1), rel.WalletReleased)
	assert.Equal(t, int64(3), mustBalance(t, svc, ws, "tasks_monthly", now).Available)
	st3, err := svc.Check(ctx, ws, "tasks_monthly", now)
	require.NoError(t, err)
	assert.Zero(t, st3.Used)
	relReplay, err := svc.ReleaseCombinedConsume(ctx, CombinedReleaseRequest{
		WorkspaceID: ws, Key: "tasks_monthly", IdemKey: "c1", Now: now,
	})
	require.NoError(t, err)
	assert.True(t, relReplay.Replay)
	assert.Equal(t, int64(3), mustBalance(t, svc, ws, "tasks_monthly", now).Available)
	st4, err := svc.Check(ctx, ws, "tasks_monthly", now)
	require.NoError(t, err)
	assert.Zero(t, st4.Used)

	rec, err := svc.ReconcileCreditWallet(ctx, ws, "tasks_monthly", now)
	require.NoError(t, err)
	assert.True(t, rec.OK, "mismatches: %+v", rec.Mismatches)
}

func TestCombinedAdmission_WalletFirstAndConcurrentNoOversell_DB(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("wallet_first ordering and hard exhaustion", func(t *testing.T) {
		ws := seedWS(t, pool)
		setWorkspacePlan(t, pool, ws, map[string]int{"tasks_monthly": 2})
		svc := NewService(pool)
		_, err := svc.CreditGrant(ctx, CreditGrantRequest{
			WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 5,
			Reason: "credit_pack", RefID: "order-wf", IdemKey: "g-wf", Now: now,
		})
		require.NoError(t, err)

		r1, err := svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
			WorkspaceID: ws, Key: "tasks_monthly", Amount: 3,
			Policy: WalletPolicyWalletFirst, IdemKey: "wf1", Now: now,
		})
		require.NoError(t, err)
		assert.Zero(t, r1.PlanAmount)
		assert.Equal(t, int64(3), r1.WalletAmount)
		assert.Equal(t, int64(2), r1.WalletRemaining)

		r2, err := svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
			WorkspaceID: ws, Key: "tasks_monthly", Amount: 3,
			Policy: WalletPolicyWalletFirst, IdemKey: "wf2", Now: now,
		})
		require.NoError(t, err)
		assert.Equal(t, int64(1), r2.PlanAmount)
		assert.Equal(t, int64(2), r2.WalletAmount)

		_, err = svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
			WorkspaceID: ws, Key: "tasks_monthly", Amount: 2,
			Policy: WalletPolicyWalletFirst, IdemKey: "wf3", Now: now,
		})
		require.Error(t, err, "wallet 0 + plan remaining 1 cannot cover 2")
		st, err := svc.Check(ctx, ws, "tasks_monthly", now)
		require.NoError(t, err)
		assert.Equal(t, int64(1), st.Used)
	})

	t.Run("concurrent combined no oversell", func(t *testing.T) {
		ws := seedWS(t, pool)
		setWorkspacePlan(t, pool, ws, map[string]int{"tasks_monthly": 3})
		svc := NewService(pool)
		_, err := svc.CreditGrant(ctx, CreditGrantRequest{
			WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 3,
			Reason: "credit_pack", RefID: "order-cc", IdemKey: "g-cc", Now: now,
		})
		require.NoError(t, err)

		const workers = 20
		var wg sync.WaitGroup
		var okCount, exhaustedCount atomic.Int64
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
					WorkspaceID: ws, Key: "tasks_monthly", Amount: 1,
					Policy: WalletPolicyPlanFirst, IdemKey: "cc-" + uuid.NewString(), Now: now,
				})
				if err == nil {
					okCount.Add(1)
					return
				}
				var we *webx.Error
				if errors.As(err, &we) && we.Status == 402 {
					exhaustedCount.Add(1)
				}
			}()
		}
		wg.Wait()
		assert.Equal(t, int64(6), okCount.Load(), "plan 3 + wallet 3 admits exactly 6")
		assert.Equal(t, int64(14), exhaustedCount.Load())
		st, err := svc.Check(ctx, ws, "tasks_monthly", now)
		require.NoError(t, err)
		assert.Equal(t, int64(3), st.Used)
		assert.Zero(t, mustBalance(t, svc, ws, "tasks_monthly", now).Available)
		rec, err := svc.ReconcileCreditWallet(ctx, ws, "tasks_monthly", now)
		require.NoError(t, err)
		assert.True(t, rec.OK, "mismatches: %+v", rec.Mismatches)
	})

	t.Run("concurrent same idempotency key charges once", func(t *testing.T) {
		ws := seedWS(t, pool)
		setWorkspacePlan(t, pool, ws, map[string]int{"tasks_monthly": 5})
		svc := NewService(pool)
		const workers = 10
		var wg sync.WaitGroup
		var first, replay atomic.Int64
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				res, err := svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
					WorkspaceID: ws, Key: "tasks_monthly", Amount: 2,
					Policy: WalletPolicyPlanFirst, IdemKey: "same-combined", Now: now,
				})
				if err != nil {
					return
				}
				if res.Replay {
					replay.Add(1)
				} else {
					first.Add(1)
				}
			}()
		}
		wg.Wait()
		assert.Equal(t, int64(1), first.Load())
		assert.Equal(t, int64(workers-1), replay.Load())
		st, err := svc.Check(ctx, ws, "tasks_monthly", now)
		require.NoError(t, err)
		assert.Equal(t, int64(2), st.Used, "single-key replay must not double deduct the plan")
	})
}

func TestCombinedAdmission_SoftMode_DB(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("soft honors wallet share before plan overrun", func(t *testing.T) {
		ws := seedWS(t, pool)
		setWorkspaceSoftPlan(t, pool, ws, 1)
		svc := NewService(pool)
		_, err := svc.CreditGrant(ctx, CreditGrantRequest{
			WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 2,
			Reason: "credit_pack", RefID: "order-soft", IdemKey: "g-soft", Now: now,
		})
		require.NoError(t, err)

		r1, err := svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
			WorkspaceID: ws, Key: "tasks_monthly", Amount: 1,
			Policy: WalletPolicyPlanFirst, IdemKey: "s1", Now: now,
		})
		require.NoError(t, err)
		assert.Equal(t, int64(1), r1.PlanAmount)
		assert.Zero(t, r1.WalletAmount)
		assert.True(t, r1.Soft)

		// Plan available 0, wallet 2: policy still charges wallet, not a plan overrun.
		r2, err := svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
			WorkspaceID: ws, Key: "tasks_monthly", Amount: 2,
			Policy: WalletPolicyPlanFirst, IdemKey: "s2", Now: now,
		})
		require.NoError(t, err)
		assert.Zero(t, r2.PlanAmount, "soft must not skip the wallet's required share")
		assert.Equal(t, int64(2), r2.WalletAmount)
		assert.False(t, r2.PlanOverrun)

		// Both zero: soft relaxes plan rejection and admits via overrun.
		r3, err := svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
			WorkspaceID: ws, Key: "tasks_monthly", Amount: 1,
			Policy: WalletPolicyPlanFirst, IdemKey: "s3", Now: now,
		})
		require.NoError(t, err)
		assert.Equal(t, int64(1), r3.PlanAmount)
		assert.Zero(t, r3.WalletAmount)
		assert.True(t, r3.PlanOverrun)
		st, err := svc.Check(ctx, ws, "tasks_monthly", now)
		require.NoError(t, err)
		assert.Equal(t, int64(2), st.Used)
		assert.True(t, st.OverLimit)
	})

	t.Run("soft explicit plan-overage bypass skips wallet", func(t *testing.T) {
		ws := seedWS(t, pool)
		setWorkspaceSoftPlan(t, pool, ws, 1)
		svc := NewService(pool)
		_, err := svc.CreditGrant(ctx, CreditGrantRequest{
			WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 5,
			Reason: "credit_pack", RefID: "order-soft2", IdemKey: "g-soft2", Now: now,
		})
		require.NoError(t, err)

		r, err := svc.ConsumeWithWallet(ctx, CombinedConsumeRequest{
			WorkspaceID: ws, Key: "tasks_monthly", Amount: 2,
			Policy: WalletPolicyPlanFirst, AllowSoftPlanOverrun: true, IdemKey: "sb1", Now: now,
		})
		require.NoError(t, err)
		assert.Equal(t, int64(2), r.PlanAmount)
		assert.Zero(t, r.WalletAmount)
		assert.True(t, r.WalletBypassed)
		assert.True(t, r.PlanOverrun)
		assert.Equal(t, int64(5), mustBalance(t, svc, ws, "tasks_monthly", now).Available,
			"declared soft bypass leaves wallet untouched")
	})
}
