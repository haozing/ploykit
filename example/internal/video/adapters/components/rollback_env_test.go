package components

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
)

// newRollbackEnv is newComponentsEnv inside a throwaway SCHEMA, for the
// tests that really roll migrations back (delivery audit R-12, 2026-12-05).
//
// `go test ./internal/video/...` runs every package in parallel against the
// ONE scratch database. A Down() on the shared schema takes the component
// tables (1012) and the binding columns (1014) away for the duration of the
// test, and whatever another package is doing at that moment fails with
// `column "assets" does not exist` — the whole lane went red while every
// package passed on its own. The migrator uses unqualified names and
// current_schema(), so pointing a dedicated pool's search_path at a fresh
// schema replays both chains there and the shared schema never moves.
//
// Returns the pool and a workspace id usable by the store roundtrips. Skips
// (rather than touching the shared schema) when the role cannot CREATE SCHEMA.
func newRollbackEnv(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(admin.Close)
	schema := fmt.Sprintf("rollback_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Skipf("cannot create an isolated schema for the rollback proof (%v); refusing to roll the shared database back under other packages", err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`) })
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."), "framework migration chain")
	require.NoError(t, pgmigrate.Up(ctx, pool, os.DirFS(productMigrationsDir), "."), "product migration chain 1001+")

	uniq := time.Now().UnixNano()
	var uid, wsMain string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'rollback test') RETURNING id`,
		fmt.Sprintf("rollback-%d@test.local", uniq)).Scan(&uid))
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, 'rollback', $2) RETURNING id`,
		fmt.Sprintf("rollback-%d", uniq), uid).Scan(&wsMain))
	return pool, wsMain
}
