package migrations

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/pgmigrate"
)

func orderPurposeScratch(t *testing.T) (*pgxpool.Pool, *pgmigrate.Migrator) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	scratch := "mig057_" + uuid.NewString()[:8]
	_, err = admin.Exec(ctx, "CREATE DATABASE "+scratch)
	require.NoError(t, err)

	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.Path = "/" + scratch
	pool, err := pgxpool.New(ctx, u.String())
	require.NoError(t, err)
	require.NoError(t, pgmigrate.Up(ctx, pool, FS, "."))

	t.Cleanup(func() {
		pool.Close()
		cctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		_, _ = admin.Exec(cctx, fmt.Sprintf("DROP DATABASE %s WITH (FORCE)", scratch))
		admin.Close()
	})
	return pool, pgmigrate.New(pool, FS, ".")
}

func orderPurposeSeedUserWS(t *testing.T, pool *pgxpool.Pool) (userID, wsID string) {
	t.Helper()
	ctx := context.Background()
	uid, ws := uuid.NewString(), uuid.NewString()
	_, err := pool.Exec(ctx, `INSERT INTO "user" (id, email) VALUES ($1, $2)`, uid, uid[:8]+"@mig057.test")
	require.NoError(t, err)
	_, err = pool.Exec(ctx,
		`INSERT INTO workspace (id, slug, name, plan_code, created_by) VALUES ($1, $2, 'mig057', 'free', $3)`,
		ws, "mig057-"+ws[:12], uid)
	require.NoError(t, err)
	return uid, ws
}

func TestOrderPurpose_BackfillAndConstraints_057(t *testing.T) {
	pool, m := orderPurposeScratch(t)
	ctx := context.Background()

	colExists := func() bool {
		var exists bool
		require.NoError(t, pool.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM information_schema.columns
				WHERE table_name = 'order' AND column_name = 'purpose')`).Scan(&exists))
		return exists
	}
	assert.True(t, colExists(), "057 up 后 order 应有 purpose 列")

	// Roll back 057 to recreate the pre-057 table shape, then seed legacy rows.
	rolled := rollbackAbove(t, m, pool, "056")
	require.Contains(t, rolled, "057_order_purpose")
	assert.False(t, colExists(), "057 down 应删除 purpose 列")

	uid, ws := orderPurposeSeedUserWS(t, pool)
	insert := func(id, interval, metadata string) {
		_, err := pool.Exec(ctx, `
			INSERT INTO "order" (id, workspace_id, user_id, plan_code, interval, amount_cents, currency, channel, status, metadata)
			VALUES ($1, $2, $3, 'free', $4, 100, 'CNY', 'manual', 'paid', $5::jsonb)`,
			id, ws, uid, interval, metadata)
		require.NoError(t, err)
	}
	monthlyID, yearlyID := uuid.NewString(), uuid.NewString()
	oneTimeID, overageID := uuid.NewString(), uuid.NewString()
	overageMonthlyID := uuid.NewString()
	insert(monthlyID, "monthly", `{}`)
	insert(yearlyID, "yearly", `{}`)
	insert(oneTimeID, "one_time", `{}`)
	insert(overageID, "one_time", `{"overage_period":"2026-09","items":[]}`)
	insert(overageMonthlyID, "monthly", `{"overage_period":"2026-10","items":[]}`)

	_, err := m.Up(ctx, 0)
	require.NoError(t, err)
	assert.True(t, colExists())

	want := map[string]string{
		monthlyID:        "subscription",
		yearlyID:         "subscription",
		oneTimeID:        "credit_pack",
		overageID:        "metered_overage",
		overageMonthlyID: "metered_overage", // overage source wins over interval
	}
	for id, wantPurpose := range want {
		var got string
		require.NoError(t, pool.QueryRow(ctx, `SELECT purpose FROM "order" WHERE id = $1`, id).Scan(&got))
		assert.Equal(t, wantPurpose, got, "order %s", id)
	}

	// The migrated column is NOT NULL + CHECK constrained.
	_, err = pool.Exec(ctx, `
		INSERT INTO "order" (workspace_id, user_id, plan_code, interval, amount_cents, currency, channel, status)
		VALUES ($1, $2, 'free', 'monthly', 100, 'CNY', 'manual', 'pending')`, ws, uid)
	require.Error(t, err, "raw insert without purpose must fail NOT NULL")
	_, err = pool.Exec(ctx, `
		INSERT INTO "order" (workspace_id, user_id, plan_code, interval, purpose, amount_cents, currency, channel, status)
		VALUES ($1, $2, 'free', 'monthly', 'mystery', 100, 'CNY', 'manual', 'pending')`, ws, uid)
	require.Error(t, err, "unknown purpose must fail CHECK")
}

func TestOrderPurpose_MigrationFailsOnUnclassifiableRows_057(t *testing.T) {
	pool, m := orderPurposeScratch(t)
	ctx := context.Background()

	rolled := rollbackAbove(t, m, pool, "056")
	require.Contains(t, rolled, "057_order_purpose")

	// Simulate an unknown interval (the base schema's interval CHECK normally
	// prevents one) so the backfill guard has an unclassifiable row to report.
	var conname string
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT conname FROM pg_constraint
		WHERE conrelid = '"order"'::regclass AND contype = 'c'
		  AND pg_get_constraintdef(oid) LIKE '%one_time%'
		LIMIT 1`).Scan(&conname))
	_, err := pool.Exec(ctx, fmt.Sprintf(`ALTER TABLE "order" DROP CONSTRAINT %q`, conname))
	require.NoError(t, err)

	uid, ws := orderPurposeSeedUserWS(t, pool)
	badID := uuid.NewString()
	_, err = pool.Exec(ctx, `
		INSERT INTO "order" (id, workspace_id, user_id, plan_code, interval, amount_cents, currency, channel, status)
		VALUES ($1, $2, $3, 'free', 'lifetime', 100, 'CNY', 'manual', 'paid')`, badID, ws, uid)
	require.NoError(t, err)

	_, err = m.Up(ctx, 0)
	require.Error(t, err, "unclassifiable rows must abort migration 057")
	assert.Contains(t, err.Error(), "could not be classified")
	assert.Contains(t, err.Error(), badID, "error must include an auditable offending row list")
	assert.Contains(t, err.Error(), "lifetime")
}
