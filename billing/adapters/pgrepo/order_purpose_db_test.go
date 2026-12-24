package pgrepo

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
)

func TestOrderPurpose_InvalidCreationRejectedWithoutDB(t *testing.T) {
	repo := New(nil)
	ctx := context.Background()

	for _, purpose := range []domain.OrderPurpose{"", "bogus"} {
		_, err := repo.CreateOrder(ctx, domain.Order{
			WorkspaceID: "ws", UserID: "usr", PlanCode: "pro", Interval: domain.IntervalMonthly,
			Purpose: purpose, AmountCents: 100, Currency: "CNY", Channel: "manual", Status: domain.OrderPending,
		})
		require.Error(t, err, "CreateOrder purpose=%q", purpose)
		assert.ErrorIs(t, err, domain.ErrInvalidOrderPurpose)

		_, _, err = repo.InsertOverageOrder(ctx, domain.Order{
			WorkspaceID: "ws", Interval: domain.IntervalOneTime,
			Purpose: purpose, AmountCents: 100, Currency: "CNY", Channel: "manual", Status: domain.OrderPending,
			Metadata: map[string]any{"overage_period": "2026-09"},
		})
		require.Error(t, err, "InsertOverageOrder purpose=%q", purpose)
		assert.ErrorIs(t, err, domain.ErrInvalidOrderPurpose)
	}

	_, _, err := repo.InsertOverageOrder(ctx, domain.Order{
		WorkspaceID: "ws", Interval: domain.IntervalOneTime,
		Purpose: domain.OrderPurposeSubscription, AmountCents: 100, Currency: "CNY", Channel: "manual",
		Status: domain.OrderPending, Metadata: map[string]any{"overage_period": "2026-09"},
	})
	require.Error(t, err, "InsertOverageOrder must require metered_overage explicitly")
	assert.ErrorIs(t, err, domain.ErrInvalidOrderPurpose)
}

func TestOrderPurpose_PersistedAndValidated_DB(t *testing.T) {
	pool := newBillingScratchPool(t)
	repo := New(pool)
	ctx := context.Background()
	ws := seedWS(t, repo, "pro", "", nil)

	var uid string
	require.NoError(t, pool.QueryRow(ctx, `SELECT created_by FROM workspace WHERE id = $1`, ws).Scan(&uid))

	cases := []struct {
		interval domain.BillingInterval
		purpose  domain.OrderPurpose
	}{
		{domain.IntervalMonthly, domain.OrderPurposeSubscription},
		{domain.IntervalYearly, domain.OrderPurposeSubscription},
		{domain.IntervalOneTime, domain.OrderPurposeCreditPack},
		{domain.IntervalOneTime, domain.OrderPurposeMeteredOverage},
	}
	for _, tc := range cases {
		created, err := repo.CreateOrder(ctx, domain.Order{
			WorkspaceID: ws, UserID: uid, PlanCode: "pro", Interval: tc.interval, Purpose: tc.purpose,
			AmountCents: 4200, Currency: "CNY", Channel: "manual", Status: domain.OrderPending,
		})
		require.NoError(t, err)
		assert.Equal(t, tc.purpose, created.Purpose)

		got, ok, err := repo.GetOrder(ctx, created.ID)
		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, tc.purpose, got.Purpose, "GetOrder must scan persisted purpose")
		assert.Equal(t, tc.interval, got.Interval)
	}

	orders, err := repo.ListOrdersByWorkspace(ctx, ws, 20)
	require.NoError(t, err)
	require.Len(t, orders, len(cases))
	for _, o := range orders {
		assert.True(t, o.Purpose.Valid(), "listed order purpose must be persisted, got %q", o.Purpose)
	}

	// Admin list view scans purpose too.
	adminOrders, total, err := repo.ListAllOrders(ctx, app.AdminOrderFilter{WorkspaceID: ws}, 20, 0)
	require.NoError(t, err)
	require.Equal(t, len(cases), total)
	require.NotEmpty(t, adminOrders)
	for _, o := range adminOrders {
		assert.True(t, o.Purpose.Valid())
	}

	// Empty/unknown purpose rejected by CreateOrder without inserting a row.
	var before int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "order" WHERE workspace_id = $1`, ws).Scan(&before))
	for _, purpose := range []domain.OrderPurpose{"", "mystery"} {
		_, err := repo.CreateOrder(ctx, domain.Order{
			WorkspaceID: ws, UserID: uid, PlanCode: "pro", Interval: domain.IntervalMonthly,
			Purpose: purpose, AmountCents: 100, Currency: "CNY", Channel: "manual", Status: domain.OrderPending,
		})
		require.Error(t, err)
		assert.ErrorIs(t, err, domain.ErrInvalidOrderPurpose)
	}
	var after int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "order" WHERE workspace_id = $1`, ws).Scan(&after))
	assert.Equal(t, before, after, "rejected creation must not insert a row")

	// InsertOverageOrder rejects empty/wrong purpose without inserting.
	_, _, err = repo.InsertOverageOrder(ctx, domain.Order{
		WorkspaceID: ws, Interval: domain.IntervalOneTime,
		AmountCents: 200, Currency: "CNY", Channel: "manual", Status: domain.OrderPending,
		Metadata: map[string]any{"overage_period": "2026-09"},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, domain.ErrInvalidOrderPurpose)

	ov, created, err := repo.InsertOverageOrder(ctx, domain.Order{
		WorkspaceID: ws, Interval: domain.IntervalOneTime, Purpose: domain.OrderPurposeMeteredOverage,
		AmountCents: 200, Currency: "CNY", Channel: "manual", Status: domain.OrderPending,
		Metadata: map[string]any{"overage_period": "2026-09"},
	})
	require.NoError(t, err)
	require.True(t, created)
	assert.Equal(t, domain.OrderPurposeMeteredOverage, ov.Purpose)
	assert.Equal(t, "pro", ov.PlanCode, "InsertOverageOrder still backfills workspace plan_code")
	assert.Equal(t, uid, ov.UserID, "InsertOverageOrder still backfills workspace creator")

	// Schema-level guards: raw inserts without purpose fail NOT NULL; unknown
	// values fail the CHECK constraint.
	_, err = pool.Exec(ctx, `
		INSERT INTO "order" (workspace_id, user_id, plan_code, interval, amount_cents, currency, channel, status)
		VALUES ($1, $2, 'pro', 'monthly', 100, 'CNY', 'manual', 'pending')`, ws, uid)
	require.Error(t, err, "purpose must be NOT NULL")
	_, err = pool.Exec(ctx, `
		INSERT INTO "order" (workspace_id, user_id, plan_code, interval, purpose, amount_cents, currency, channel, status)
		VALUES ($1, $2, 'pro', 'monthly', 'mystery', 100, 'CNY', 'manual', 'pending')`, ws, uid)
	require.Error(t, err, "purpose must satisfy values CHECK")
}
