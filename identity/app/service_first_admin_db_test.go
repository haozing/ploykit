package app_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/identity"
	identitypg "github.com/haozing/ploykit/identity/adapters/pgrepo"
	"github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/webx"
)

// newFirstAdminScratchPool creates a throwaway database (following
// content/migration_test.go) and returns a migrated pool so the zero-admin
// assertions do not depend on the shared test database's ambient rows.
func newFirstAdminScratchPool(t *testing.T, migrated bool) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(admin.Close)

	scratch := fmt.Sprintf("identity_first_admin_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+scratch); err != nil {
		t.Skipf("scratch database (needs CREATEDB privilege): %v", err)
	}
	t.Cleanup(func() {
		dropCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = admin.Exec(dropCtx, "DROP DATABASE "+scratch+" WITH (FORCE)")
	})

	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.Database = scratch
	cfg.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	if migrated {
		require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."), "framework migrations")
	}
	return pool
}

func newFirstAdminService(pool *pgxpool.Pool) (*app.AccountService, *identitypg.Repo) {
	repo := identitypg.New(pool, identitypg.Config{})
	svc := app.NewAccountService(repo, app.NoopEmailSender{}, app.AccountConfig{
		SecretPepper: "test-pepper",
		LinkBaseURL:  "http://localhost:5173",
	}, time.Now)
	return svc, repo
}

// TestCreateFirstAdmin_DB_Concurrency is the 0→1 gate: two simultaneous
// first-admin provisions against a fresh database must serialize on the
// advisory lock — exactly one user becomes platform admin, the other is a
// regular user, and both rows exist.
func TestCreateFirstAdmin_DB_Concurrency(t *testing.T) {
	pool := newFirstAdminScratchPool(t, true)
	ctx := context.Background()
	svc, repo := newFirstAdminService(pool)

	type result struct {
		email    string
		user     app.User
		promoted bool
		err      error
	}
	const password = "StrongPassw0rd!1"
	start := make(chan struct{})
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		email := fmt.Sprintf("first%d@example.com", i)
		wg.Add(1)
		go func(email string) {
			defer wg.Done()
			<-start
			u, promoted, err := svc.CreateFirstAdmin(ctx, nil, email, "First Admin", password)
			results <- result{email: email, user: u, promoted: promoted, err: err}
		}(email)
	}
	close(start)
	wg.Wait()
	close(results)

	var got []result
	for r := range results {
		require.NoError(t, r.err)
		got = append(got, r)
	}
	require.Len(t, got, 2)

	promotedCount := 0
	var winner result
	for _, r := range got {
		if r.promoted {
			promotedCount++
			winner = r
			assert.True(t, r.user.IsPlatformAdmin, "promoted result reports admin")
		} else {
			assert.False(t, r.user.IsPlatformAdmin, "loser stays ordinary user")
		}
	}
	assert.Equal(t, 1, promotedCount, "exactly one concurrent caller is promoted")
	require.NotEmpty(t, winner.email)
	assert.NotEqual(t, got[0].user.ID, got[1].user.ID, "two distinct users created")

	var users, admins int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "user"`).Scan(&users))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "user" WHERE is_platform_admin`).Scan(&admins))
	assert.Equal(t, 2, users)
	assert.Equal(t, 1, admins)

	var adminID, adminEmail string
	require.NoError(t, pool.QueryRow(ctx, `SELECT id, email FROM "user" WHERE is_platform_admin`).Scan(&adminID, &adminEmail))
	assert.Equal(t, winner.user.ID, adminID)
	assert.Equal(t, winner.email, adminEmail)

	// The promoted account can sign in through the identity session service.
	sessSvc := app.NewSessionService(repo, app.NoopEmailSender{}, app.SessionConfig{SecretPepper: "test-pepper"}, time.Hour, 0, time.Now)
	login, err := sessSvc.LoginWithPassword(ctx, "ip-hash", "test-agent", winner.email, password)
	require.NoError(t, err, "first admin must be able to log in")
	assert.True(t, login.User.IsPlatformAdmin)

	// A further first-admin attempt sees the existing admin and creates an
	// ordinary account (promoted=false).
	third, promoted, err := svc.CreateFirstAdmin(ctx, nil, "third@example.com", "Third", password)
	require.NoError(t, err)
	assert.False(t, promoted)
	assert.False(t, third.IsPlatformAdmin)
}

func TestCreateFirstAdmin_DB_RollbackAndDuplicate(t *testing.T) {
	pool := newFirstAdminScratchPool(t, true)
	ctx := context.Background()
	svc, _ := newFirstAdminService(pool)

	t.Run("weak password → 400 before touching the database", func(t *testing.T) {
		_, promoted, err := svc.CreateFirstAdmin(ctx, nil, "weak@example.com", "Weak", "short")
		assertErrCode(t, err, http.StatusBadRequest, webx.CodeValidation)
		assert.False(t, promoted)
		var n int
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "user"`).Scan(&n))
		assert.Zero(t, n)
	})

	t.Run("OnRegisterTx 失败回滚用户与提权，后续调用仍可成为首个管理员", func(t *testing.T) {
		hookErr := errors.New("role bind failed")
		hooked := app.NewAccountService(identitypg.New(pool, identitypg.Config{}), app.NoopEmailSender{}, app.AccountConfig{}, time.Now).
			WithIdentityHooks(identity.IdentityHooks{
				OnRegisterTx: func(_ context.Context, _ pgx.Tx, _ string) error { return hookErr },
			})
		_, promoted, err := hooked.CreateFirstAdmin(ctx, nil, "hooked@example.com", "Hooked", "StrongPassw0rd!1")
		require.ErrorIs(t, err, hookErr)
		assert.False(t, promoted)

		var users, admins int
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "user"`).Scan(&users))
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "user" WHERE is_platform_admin`).Scan(&admins))
		assert.Zero(t, users, "hook failure rolled back the insert")
		assert.Zero(t, admins, "hook failure rolled back the promotion")

		// Retrying without the failing hook still observes zero admins (the
		// advisory lock is transaction-scoped and was released on rollback).
		u, promoted, err := svc.CreateFirstAdmin(ctx, nil, "hooked@example.com", "Hooked", "StrongPassw0rd!1")
		require.NoError(t, err)
		assert.True(t, promoted)
		assert.True(t, u.IsPlatformAdmin)
	})

	t.Run("duplicate email → 409 conflict", func(t *testing.T) {
		_, _, err := svc.CreateFirstAdmin(ctx, nil, "hooked@example.com", "Dup", "StrongPassw0rd!1")
		assertErrCode(t, err, http.StatusConflict, webx.CodeConflict)
		var n int
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "user"`).Scan(&n))
		assert.Equal(t, 1, n)
	})
}
