package quota

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

type quotaQueryCounter struct {
	mu    sync.Mutex
	count int
	sqls  []string
}

func (q *quotaQueryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	q.mu.Lock()
	q.count++
	q.sqls = append(q.sqls, data.SQL)
	q.mu.Unlock()
	return ctx
}

func (q *quotaQueryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (q *quotaQueryCounter) reset() {
	q.mu.Lock()
	q.count = 0
	q.sqls = nil
	q.mu.Unlock()
}

func (q *quotaQueryCounter) snapshot() (int, []string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	sqls := make([]string, len(q.sqls))
	copy(sqls, q.sqls)
	return q.count, sqls
}

func testPoolWithTracer(t *testing.T, tracer pgx.QueryTracer) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

func insertHistoricalCreditLots(t *testing.T, pool *pgxpool.Pool, ws, key string, zeroLots, expiredLots int, now time.Time) {
	t.Helper()
	ctx := context.Background()
	if zeroLots > 0 {
		_, err := pool.Exec(ctx, `
			INSERT INTO quota_credit_lot
				(workspace_id, quota_key, amount, remaining, reason, ref_id, expires_at, created_at)
			SELECT $1, $2, 10, 0, 'credit_pack', $2 || '-spent-' || g, NULL,
			       $3::timestamptz - (g * interval '1 minute')
			FROM generate_series(1, $4::int) g`, ws, key, now, zeroLots)
		require.NoError(t, err)
	}
	if expiredLots > 0 {
		_, err := pool.Exec(ctx, `
			INSERT INTO quota_credit_lot
				(workspace_id, quota_key, amount, remaining, reason, ref_id, expires_at, created_at)
			SELECT $1, $2, 10, 5, 'credit_pack', $2 || '-expired-' || g,
			       $3::timestamptz - interval '1 hour', $3::timestamptz - interval '2 hours'
			FROM generate_series(1, $4::int) g`, ws, key, now, expiredLots)
		require.NoError(t, err)
	}
}

func assertActiveLotPredicate(t *testing.T, sqls []string) {
	t.Helper()
	sawLots, sawDebt := false, false
	for _, q := range sqls {
		if strings.Contains(q, "FROM quota_credit_lot") {
			sawLots = true
			assert.Contains(t, q, "remaining > 0", "lot query must push remaining predicate to SQL: %s", q)
			assert.Contains(t, q, "expires_at IS NULL OR expires_at >",
				"lot query must push expiry predicate to SQL: %s", q)
		}
		if strings.Contains(q, "FROM quota_credit_entry") {
			sawDebt = true
		}
	}
	assert.True(t, sawLots, "expected an active-lot query, got %v", sqls)
	assert.True(t, sawDebt, "expected a debt aggregate query, got %v", sqls)
}

func TestCreditBalances_BatchQueryCountAndActiveOnly_DB(t *testing.T) {
	tracer := &quotaQueryCounter{}
	pool := testPoolWithTracer(t, tracer)
	ws := seedWS(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	svc := NewService(pool)

	// Seed many historical (fully spent and expired) lots that balance queries
	// must not fetch or return.
	insertHistoricalCreditLots(t, pool, ws, "tasks_monthly", 150, 25, now)
	insertHistoricalCreditLots(t, pool, ws, "storage_gb", 100, 10, now)
	insertHistoricalCreditLots(t, pool, ws, "extra_a", 60, 5, now)
	insertHistoricalCreditLots(t, pool, ws, "zero_key", 40, 10, now)

	// Active lots: tasks_monthly has two lots (4 expiring in 2h, 6 permanent)
	// with 3 spent from the expiring lot -> available 7 across 2 lots.
	expTask := now.Add(2 * time.Hour)
	_, err := svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 4,
		Reason: "credit_pack", RefID: "active-task-exp", IdemKey: "g-active-task-exp",
		ExpiresAt: &expTask, Now: now,
	})
	require.NoError(t, err)
	_, err = svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 6,
		Reason: "credit_pack", RefID: "active-task-perm", IdemKey: "g-active-task-perm", Now: now,
	})
	require.NoError(t, err)
	_, err = svc.CreditSpend(ctx, CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "tasks_monthly", Amount: 3,
		IdemKey: "s-active-task", Now: now,
	})
	require.NoError(t, err)

	expStorage := now.Add(3 * time.Hour)
	_, err = svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "storage_gb", Amount: 9,
		Reason: "credit_pack", RefID: "active-storage", IdemKey: "g-active-storage",
		ExpiresAt: &expStorage, Now: now,
	})
	require.NoError(t, err)

	// extra_a carries real clawback debt of 4 (grant 4, spend 4, refund clawback).
	_, err = svc.CreditGrant(ctx, CreditGrantRequest{
		WorkspaceID: ws, QuotaKey: "extra_a", Amount: 4,
		Reason: "credit_pack", RefID: "order-debt-a", IdemKey: "g-debt-a", Now: now,
	})
	require.NoError(t, err)
	_, err = svc.CreditSpend(ctx, CreditSpendRequest{
		WorkspaceID: ws, QuotaKey: "extra_a", Amount: 4, IdemKey: "s-debt-a", Now: now,
	})
	require.NoError(t, err)
	_, err = svc.CreditRefund(ctx, CreditRefundRequest{
		WorkspaceID: ws, QuotaKey: "extra_a", RefID: "order-debt-a",
		Policy: CreditRefundPolicyClawbackConsumed, IdemKey: "rf-debt-a", Now: now,
	})
	require.NoError(t, err)

	// Single-key balance: fixed 2 queries, active lots only.
	tracer.reset()
	single, err := svc.CreditBalance(ctx, ws, "tasks_monthly", now)
	require.NoError(t, err)
	singleQueries, singleSQL := tracer.snapshot()
	assert.Equal(t, 2, singleQueries, "single balance must use one lot query + one debt aggregate")
	assertActiveLotPredicate(t, singleSQL)
	assert.Equal(t, int64(7), single.Available)
	require.Len(t, single.Lots, 2)
	require.NotNil(t, single.EarliestExpiry)
	assert.True(t, single.EarliestExpiry.Equal(expTask))
	for _, lot := range single.Lots {
		assert.Greater(t, lot.Remaining, int64(0), "only active positive-remaining lots returned")
		assert.NotContains(t, lot.RefID, "-spent-")
		assert.NotContains(t, lot.RefID, "-expired-")
	}

	// Batch balance across 5 keys: same 2 queries as the single-key call.
	keys := []string{"tasks_monthly", "storage_gb", "extra_a", "extra_b", "zero_key"}
	tracer.reset()
	got, err := svc.CreditBalances(ctx, ws, keys, now)
	require.NoError(t, err)
	batchQueries, batchSQL := tracer.snapshot()
	assert.Equal(t, singleQueries, batchQueries,
		"batch query count must not grow with key count (single=%d batch=%d)", singleQueries, batchQueries)
	assert.Equal(t, 2, batchQueries, "batch balance must use one lot query + one grouped debt aggregate")
	assertActiveLotPredicate(t, batchSQL)
	require.Len(t, got, len(keys))
	for _, k := range keys {
		bal, ok := got[k]
		require.True(t, ok, "batch result must contain requested key %q", k)
		assert.NotNil(t, bal.Lots, "lots must be an empty slice, never nil")
		assert.NotNil(t, bal.Sources, "sources must be an empty slice, never nil")
	}

	tasks := got["tasks_monthly"]
	assert.Equal(t, int64(7), tasks.Available)
	require.Len(t, tasks.Lots, 2)
	require.NotNil(t, tasks.EarliestExpiry)
	assert.True(t, tasks.EarliestExpiry.Equal(expTask))
	for _, lot := range tasks.Lots {
		assert.Greater(t, lot.Remaining, int64(0))
	}

	storage := got["storage_gb"]
	assert.Equal(t, int64(9), storage.Available)
	require.Len(t, storage.Lots, 1)
	require.NotNil(t, storage.EarliestExpiry)
	assert.True(t, storage.EarliestExpiry.Equal(expStorage))

	extraA := got["extra_a"]
	assert.Zero(t, extraA.Available)
	assert.Empty(t, extraA.Lots)
	assert.Equal(t, int64(4), extraA.Debt)

	for _, k := range []string{"extra_b", "zero_key"} {
		bal := got[k]
		assert.Zero(t, bal.Available, k)
		assert.Empty(t, bal.Lots, k)
		assert.Zero(t, bal.Debt, k)
	}

	totalActiveLots := 0
	for _, bal := range got {
		totalActiveLots += len(bal.Lots)
	}
	assert.Equal(t, 3, totalActiveLots, "only the 3 active lots are returned, not the historical stock")

	// Workspace-wide single balance keeps its aggregate semantics and uses the
	// same fixed query count with SQL-side predicates.
	tracer.reset()
	all, err := svc.CreditBalance(ctx, ws, "", now)
	require.NoError(t, err)
	allQueries, allSQL := tracer.snapshot()
	assert.Equal(t, 2, allQueries)
	assertActiveLotPredicate(t, allSQL)
	assert.Equal(t, int64(16), all.Available)
	assert.Equal(t, int64(4), all.Debt)
	assert.Len(t, all.Lots, 3)
}

func TestCreditBalances_ValidationAndEmptyKeys(t *testing.T) {
	svc := NewService(nil) // pool is never touched on validation/empty paths
	ctx := context.Background()
	now := time.Now().UTC()

	_, err := svc.CreditBalances(ctx, "", []string{"tasks_monthly"}, now)
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status)
	assert.Equal(t, webx.CodeValidation, we.Code)

	empty, err := svc.CreditBalances(ctx, "ws", nil, now)
	require.NoError(t, err)
	assert.Empty(t, empty)

	empty, err = svc.CreditBalances(ctx, "ws", []string{}, now)
	require.NoError(t, err)
	assert.Empty(t, empty)
}
