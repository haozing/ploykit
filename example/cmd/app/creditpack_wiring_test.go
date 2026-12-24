package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	billingpg "github.com/haozing/ploykit/billing/adapters/pgrepo"
	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/webx"

	"myproduct/internal/pricing"
)

func creditPackScratchPool(t *testing.T) *pgxpool.Pool {
	return scratchDBPool(t, "example_creditpack")
}

// scratchDBPool creates a uniquely named database on TEST_DATABASE_URL's
// server and applies the framework migrations to it, dropping it on cleanup.
// DB-touching tests use this instead of mutating the shared test database.
func scratchDBPool(t *testing.T, prefix string) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	scratch := prefix + "_" + uuid.NewString()[:8]
	_, err = admin.Exec(ctx, "CREATE DATABASE "+scratch)
	require.NoError(t, err)

	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.Path = "/" + scratch
	pool, err := pgxpool.New(ctx, u.String())
	require.NoError(t, err)
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."))

	t.Cleanup(func() {
		pool.Close()
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer dropCancel()
		_, _ = admin.Exec(dropCtx, fmt.Sprintf("DROP DATABASE %s WITH (FORCE)", scratch))
		admin.Close()
	})
	return pool
}

type creditPackRow struct {
	Name     string
	Currency string
	SortNo   int
	Limits   map[string]int
}

func readCreditPackRow(t *testing.T, pool *pgxpool.Pool) creditPackRow {
	t.Helper()
	var (
		row       creditPackRow
		limitsRaw []byte
	)
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT name, currency, sort_no, limits FROM plan WHERE code = $1`, pricing.CreditPackCode).
		Scan(&row.Name, &row.Currency, &row.SortNo, &limitsRaw))
	require.NoError(t, json.Unmarshal(limitsRaw, &row.Limits))
	return row
}

func TestSeedCreditPackPlans_InsertOnlySurvivesAdminEditsDB(t *testing.T) {
	pool := creditPackScratchPool(t)
	ctx := context.Background()
	log := slog.Default()

	// Fresh database: the seed inserts the baseline row.
	require.NoError(t, seedCreditPackPlans(ctx, pool, log, "USD"))
	assert.Equal(t, creditPackRow{
		Name:     pricing.CreditPackName,
		Currency: "USD",
		SortNo:   3,
		Limits: map[string]int{
			"price_one_time_cents": pricing.CreditPackPriceCents,
			"tasks_monthly":        pricing.CreditPackAmount,
		},
	}, readCreditPackRow(t, pool))

	repo := billingpg.New(pool)
	core := billingapp.NewBillingService(repo, billingapp.NewChannelRegistry(),
		billingapp.Config{Currency: "USD"}, billingapp.BillingHooks{}, nil,
		func() time.Time { return time.Now().UTC() }, nil).
		WithPlanCatalog(pricing.CatalogOptions())
	admin := billingapp.NewBillingAdminService(core, repo, func() time.Time { return time.Now().UTC() }, nil)
	adminP := &webx.Principal{UserID: "op_creditpack_test", IsPlatformAdmin: true}

	// Admin edits price/name and adds a consistent limit key.
	view, err := admin.AdminUpdatePlan(ctx, adminP, pricing.CreditPackCode, billingapp.PlanUpdateInput{
		Name:     "自定义积分包",
		Currency: "USD",
		SortNo:   7,
		Limits: map[string]int{
			"price_one_time_cents": 2500,
			"tasks_monthly":        pricing.CreditPackAmount,
			"bonus_tasks":          10,
		},
	})
	require.NoError(t, err)
	assert.Equal(t, "自定义积分包", view.Name)
	assert.Equal(t, 2500, view.OneTime)

	afterAdmin := readCreditPackRow(t, pool)
	assert.Equal(t, creditPackRow{
		Name:     "自定义积分包",
		Currency: "USD",
		SortNo:   7,
		Limits: map[string]int{
			"price_one_time_cents": 2500,
			"tasks_monthly":        pricing.CreditPackAmount,
			"bonus_tasks":          10,
		},
	}, afterAdmin)

	// "Restart": re-running the startup seed must leave admin edits intact.
	require.NoError(t, seedCreditPackPlans(ctx, pool, log, "USD"))
	assert.Equal(t, afterAdmin, readCreditPackRow(t, pool), "insert-only seed preserves admin price/name/limits across restarts")

	// Admin cannot drift the quantity away from the offer mapping.
	_, err = admin.AdminUpdatePlan(ctx, adminP, pricing.CreditPackCode, billingapp.PlanUpdateInput{
		Name:     "自定义积分包",
		Currency: "USD",
		SortNo:   7,
		Limits: map[string]int{
			"price_one_time_cents": 2500,
			"tasks_monthly":        900,
		},
	})
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status)
	assert.Equal(t, afterAdmin, readCreditPackRow(t, pool), "inconsistent admin edit rejected without partial write")
}
