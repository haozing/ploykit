package app

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	identitypg "github.com/haozing/ploykit/identity/adapters/pgrepo"
	identityapp "github.com/haozing/ploykit/identity/app"
)

// adminCLIScratchDSN creates a throwaway database and returns its DSN; the
// CLI itself runs the migrations, so this exercises the fresh-database path
// (no prior server boot) without touching the shared test database.
func adminCLIScratchDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(admin.Close)

	name := fmt.Sprintf("app_admin_cli_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Skipf("scratch database (needs CREATEDB privilege): %v", err)
	}
	t.Cleanup(func() {
		dropCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = admin.Exec(dropCtx, "DROP DATABASE "+name+" WITH (FORCE)")
	})
	parsed.Path = "/" + name
	return parsed.String()
}

func TestAdminCLI_DB_EndToEnd(t *testing.T) {
	scratch := adminCLIScratchDSN(t)
	ctx := context.Background()
	cfg := Config{
		DatabaseURL: scratch,
		SiteURL:     "http://localhost:5173",
		AuthSecret:  "test-pepper",
	}
	const adminPW = "AdminPassw0rd!"

	// Fresh database → RunAdminCLI runs framework migrations then creates the
	// first platform admin.
	var out, errOut bytes.Buffer
	code := RunAdminCLI(ctx, cfg, []string{"create", "--email", "admin@example.com", "--password-stdin", "--admin"},
		strings.NewReader(adminPW+"\n"), &out, &errOut)
	require.Equal(t, 0, code, errOut.String())
	assert.Contains(t, out.String(), "admin@example.com")
	assert.Contains(t, out.String(), "promoted=true")
	assert.NotContains(t, out.String(), adminPW, "password never echoed")
	assert.NotContains(t, errOut.String(), adminPW)

	pool, err := pgxpool.New(ctx, scratch)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	var id, email, display, phc string
	var isAdmin bool
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT id, email, display_name, password_hash, is_platform_admin FROM "user" WHERE email = $1`,
		"admin@example.com").Scan(&id, &email, &display, &phc, &isAdmin))
	assert.True(t, isAdmin, "row promoted to platform admin")
	assert.Equal(t, "admin", display, "display name defaults to email local part")
	assert.True(t, identityapp.VerifyPassword(adminPW, phc), "stored hash verifies the stdin password")

	// The created admin can log in through the identity session service.
	repo := identitypg.New(pool, identitypg.Config{})
	sessSvc := identityapp.NewSessionService(repo, identityapp.NoopEmailSender{}, identityapp.SessionConfig{
		SecretPepper: "test-pepper",
	}, time.Hour, 0, time.Now)
	login, err := sessSvc.LoginWithPassword(ctx, "ip-hash", "cli-test", "admin@example.com", adminPW)
	require.NoError(t, err, "first admin login")
	assert.True(t, login.User.IsPlatformAdmin)
	assert.Equal(t, id, login.User.ID)

	// Duplicate email → exit 1, generic failure copy, no DB internals.
	var out2, err2 bytes.Buffer
	code = RunAdminCLI(ctx, cfg, []string{"create", "--email", "admin@example.com", "--password-stdin", "--admin"},
		strings.NewReader(adminPW+"\n"), &out2, &err2)
	assert.Equal(t, 1, code)
	assert.Contains(t, err2.String(), "could not create user")
	assert.NotContains(t, err2.String(), "duplicate key", "no DB internals leak")
	assert.NotContains(t, err2.String(), adminPW)
	assert.Empty(t, out2.String())

	// Weak password → exit 1 with the identity validation message; no row.
	var out3, err3 bytes.Buffer
	code = RunAdminCLI(ctx, cfg, []string{"create", "--email", "weak@example.com", "--password-stdin", "--admin"},
		strings.NewReader("short\n"), &out3, &err3)
	assert.Equal(t, 1, code)
	assert.Contains(t, err3.String(), "password too weak")
	assert.Empty(t, out3.String())

	var users, admins int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "user"`).Scan(&users))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "user" WHERE is_platform_admin`).Scan(&admins))
	assert.Equal(t, 1, users)
	assert.Equal(t, 1, admins)

	// Without --admin: ordinary user with an explicit display name.
	var out4, err4 bytes.Buffer
	code = RunAdminCLI(ctx, cfg, []string{"create", "--email", "member@example.com", "--password-stdin", "--display-name", "Member One"},
		strings.NewReader("MemberPassw0rd!\n"), &out4, &err4)
	require.Equal(t, 0, code, err4.String())
	assert.Contains(t, out4.String(), "promoted=false")
	var memberAdmin bool
	var memberDisplay string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT is_platform_admin, display_name FROM "user" WHERE email = $1`, "member@example.com").
		Scan(&memberAdmin, &memberDisplay))
	assert.False(t, memberAdmin)
	assert.Equal(t, "Member One", memberDisplay)

	// --admin with an existing admin creates a normal user (promoted=false).
	var out5, err5 bytes.Buffer
	code = RunAdminCLI(ctx, cfg, []string{"create", "--email", "second-admin@example.com", "--password-stdin", "--admin"},
		strings.NewReader("SecondPassw0rd!\n"), &out5, &err5)
	require.Equal(t, 0, code, err5.String())
	assert.Contains(t, out5.String(), "promoted=false")
	var secondAdmin bool
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT is_platform_admin FROM "user" WHERE email = $1`, "second-admin@example.com").Scan(&secondAdmin))
	assert.False(t, secondAdmin)
}

func TestAdminCLI_DB_EnsureOutcomes(t *testing.T) {
	scratch := adminCLIScratchDSN(t)
	ctx := context.Background()
	cfg := Config{
		DatabaseURL: scratch,
		SiteURL:     "http://localhost:5173",
		AuthSecret:  "test-pepper",
	}
	const adminPW = "EnsurePassw0rd!"
	runEnsure := func(email, pw string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, cfg, []string{"ensure", "--email", email, "--password-stdin"},
			strings.NewReader(pw+"\n"), &out, &errOut)
		return code, out.String(), errOut.String()
	}

	// Fresh database: ensure creates and promotes the first platform admin.
	code, out, errOut := runEnsure("admin@example.com", adminPW)
	require.Equal(t, AdminEnsureExitCreated, code, errOut)
	assert.Contains(t, out, "created user admin@example.com")
	assert.Contains(t, out, "promoted=true")
	assert.NotContains(t, out, adminPW, "password never echoed")
	assert.NotContains(t, errOut, adminPW)

	pool, err := pgxpool.New(ctx, scratch)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	var adminID, hash string
	var isAdmin bool
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT id, password_hash, is_platform_admin FROM "user" WHERE email = $1`, "admin@example.com").
		Scan(&adminID, &hash, &isAdmin))
	assert.True(t, isAdmin)
	assert.True(t, identityapp.VerifyPassword(adminPW, hash))

	// Same email rerun: already platform admin (exit 10), no password reset.
	code, out, errOut = runEnsure("admin@example.com", "DifferentPassw0rd!")
	assert.Equal(t, AdminEnsureExitAlreadyAdmin, code, errOut)
	assert.Contains(t, out, "existing platform admin admin@example.com")
	assert.NotContains(t, out, "DifferentPassw0rd!")
	var hashAfter string
	require.NoError(t, pool.QueryRow(ctx, `SELECT password_hash FROM "user" WHERE email = $1`, "admin@example.com").Scan(&hashAfter))
	assert.Equal(t, hash, hashAfter, "existing admin password must not change")

	// Different email while an admin exists: exit 21 and creates nothing.
	code, out, errOut = runEnsure("second@example.com", adminPW)
	assert.Equal(t, AdminEnsureExitOtherAdminOnly, code)
	assert.Empty(t, out)
	assert.Contains(t, errOut, "another platform admin already exists")
	var secondCount int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "user" WHERE email = $1`, "second@example.com").Scan(&secondCount))
	assert.Zero(t, secondCount, "ensure must not create an ordinary user behind the caller's back")

	// Ordinary user: create without --admin, then ensure reports existing_user
	// (exit 20), changes nothing, and never promotes it.
	var createOut, createErr bytes.Buffer
	createCode := RunAdminCLI(ctx, cfg, []string{"create", "--email", "member@example.com", "--password-stdin"},
		strings.NewReader("MemberPassw0rd!\n"), &createOut, &createErr)
	require.Equal(t, 0, createCode, createErr.String())
	var memberID, memberHash string
	require.NoError(t, pool.QueryRow(ctx, `SELECT id, password_hash FROM "user" WHERE email = $1`, "member@example.com").
		Scan(&memberID, &memberHash))
	code, out, errOut = runEnsure("member@example.com", "AnotherPassw0rd!")
	assert.Equal(t, AdminEnsureExitExistingUser, code)
	assert.Empty(t, out)
	assert.Contains(t, errOut, "not a platform admin")
	var memberAdmin bool
	var memberHashAfter string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT is_platform_admin, password_hash FROM "user" WHERE email = $1`, "member@example.com").
		Scan(&memberAdmin, &memberHashAfter))
	assert.False(t, memberAdmin, "ordinary user must not be silently promoted")
	assert.Equal(t, memberHash, memberHashAfter, "ordinary user password must not change")

	var users, admins int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "user"`).Scan(&users))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "user" WHERE is_platform_admin`).Scan(&admins))
	assert.Equal(t, 2, users)
	assert.Equal(t, 1, admins)
}

func TestAdminCLI_DB_ConcurrentFirstAdmin(t *testing.T) {
	scratch := adminCLIScratchDSN(t)
	ctx := context.Background()
	cfg := Config{
		DatabaseURL: scratch,
		SiteURL:     "http://localhost:5173",
		AuthSecret:  "test-pepper",
	}
	type result struct {
		code   int
		stdout string
		stderr string
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		email := fmt.Sprintf("race%d@example.com", i)
		wg.Add(1)
		go func(email string) {
			defer wg.Done()
			<-start
			var out, errOut bytes.Buffer
			code := RunAdminCLI(ctx, cfg, []string{"create", "--email", email, "--password-stdin", "--admin"},
				strings.NewReader("RacePassw0rd!\n"), &out, &errOut)
			results <- result{code: code, stdout: out.String(), stderr: errOut.String()}
		}(email)
	}
	close(start)
	wg.Wait()
	close(results)

	var got []result
	for r := range results {
		require.Equal(t, 0, r.code, r.stderr)
		got = append(got, r)
	}
	require.Len(t, got, 2)
	promotedCount := 0
	for _, r := range got {
		if strings.Contains(r.stdout, "promoted=true") {
			promotedCount++
		}
	}
	assert.Equal(t, 1, promotedCount, "exactly one concurrent CLI becomes admin")

	pool, err := pgxpool.New(ctx, scratch)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	var users, admins int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "user"`).Scan(&users))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM "user" WHERE is_platform_admin`).Scan(&admins))
	assert.Equal(t, 2, users)
	assert.Equal(t, 1, admins)
}
