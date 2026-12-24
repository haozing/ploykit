package devtenant

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
)

// 幂等合同：两次 Ensure 结论一致、只建一份；第二次命中"已存在"路径。
func TestEnsure_Idempotent(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	pool := newPool(t, dsn)
	ctx := context.Background()
	suffix := wsSuffix()
	email := "dt-" + suffix + "@test.local"
	slug := "dt-" + suffix
	displayName := "DT " + suffix

	r1, err := Ensure(ctx, pool, nil, &Options{
		Email:         email,
		DisplayName:   displayName,
		WorkspaceSlug: slug,
		WorkspaceName: "DT " + suffix,
	})
	require.NoError(t, err)
	t.Cleanup(func() { cleanup(t, pool, r1.UserID, r1.WorkspaceID) })
	assert.NotEmpty(t, r1.UserID)
	assert.NotEmpty(t, r1.WorkspaceID)
	assert.False(t, r1.WorkspaceExist, "首次应新建")
	assert.Equal(t, email, r1.Email)
	assert.Equal(t, slug, r1.WorkspaceSlug)

	r2, err := Ensure(ctx, pool, nil, &Options{
		Email:         email,
		DisplayName:   displayName,
		WorkspaceSlug: slug,
	})
	require.NoError(t, err)
	assert.True(t, r2.WorkspaceExist, "第二次应命中已存在")
	assert.Equal(t, r1.UserID, r2.UserID, "user 幂等")
	assert.Equal(t, r1.WorkspaceID, r2.WorkspaceID, "workspace 幂等")
	assert.Equal(t, r1.Email, r2.Email, "email 幂等")
	assert.Equal(t, email, r2.Email)

	var gotEmail, gotSlug, gotDisplay string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT u.email, u.display_name, w.slug FROM "user" u JOIN workspace w ON w.created_by = u.id WHERE u.id = $1 AND w.id = $2`,
		r1.UserID, r1.WorkspaceID).Scan(&gotEmail, &gotDisplay, &gotSlug))
	assert.Equal(t, email, gotEmail)
	assert.Equal(t, slug, gotSlug)
	assert.Equal(t, displayName, gotDisplay, "DisplayName must be honored on the default credential-less path")
}

// owner 语义：置备出的 workspace 的唯一成员是 owner 角色的默认用户。
func TestEnsure_OwnerMembership(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	pool := newPool(t, dsn)
	ctx := context.Background()
	suffix := wsSuffix()

	r, err := Ensure(ctx, pool, nil, &Options{
		Email:         "dtown-" + suffix + "@test.local",
		WorkspaceSlug: "dtown-" + suffix,
	})
	require.NoError(t, err)
	t.Cleanup(func() { cleanup(t, pool, r.UserID, r.WorkspaceID) })

	var role string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT role FROM member WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL`,
		r.WorkspaceID, r.UserID).Scan(&role))
	assert.Equal(t, "owner", role)

	var members int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM member WHERE workspace_id = $1 AND removed_at IS NULL`,
		r.WorkspaceID).Scan(&members))
	assert.Equal(t, 1, members, "workspace must have exactly one active member")
}

// Default-value contract on a fresh scratch database: Ensure with no overrides
// lands on DefaultEmail / DefaultWorkspace / DefaultUserName, and a second
// email reusing the default slug is rejected instead of pairing the new user
// with a workspace they do not belong to.
func TestEnsure_DefaultsAndSlugOwnership(t *testing.T) {
	pool := newScratchPool(t)
	ctx := context.Background()

	r, err := Ensure(ctx, pool, nil, &Options{})
	require.NoError(t, err)
	assert.Equal(t, DefaultEmail, r.Email)
	assert.Equal(t, DefaultWorkspace, r.WorkspaceSlug)
	assert.NotEmpty(t, r.UserID)
	assert.NotEmpty(t, r.WorkspaceID)
	assert.False(t, r.WorkspaceExist)

	var displayName, slug, wsName string
	var verifiedAt *time.Time
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT display_name, email_verified_at FROM "user" WHERE id = $1`, r.UserID).
		Scan(&displayName, &verifiedAt))
	assert.Equal(t, DefaultUserName, displayName)
	assert.NotNil(t, verifiedAt, "default dev seed keeps the mailbox pre-verified")
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT slug, name FROM workspace WHERE id = $1`, r.WorkspaceID).
		Scan(&slug, &wsName))
	assert.Equal(t, DefaultWorkspace, slug)
	assert.Equal(t, DefaultWSName, wsName)

	var role string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT role FROM member WHERE workspace_id = $1 AND user_id = $2`,
		r.WorkspaceID, r.UserID).Scan(&role))
	assert.Equal(t, "owner", role)

	// Another email cannot silently reuse the existing slug.
	_, err = Ensure(ctx, pool, nil, &Options{Email: "other@test.local"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), DefaultWorkspace)
	assert.Contains(t, err.Error(), "another owner")

	// Explicit Unverified + DisplayName apply on the default branch too.
	r2, err := Ensure(ctx, pool, nil, &Options{
		Email:         "unverified@test.local",
		DisplayName:   "Unverified Seed",
		WorkspaceSlug: "dev-tenant-unverified",
		Unverified:    true,
	})
	require.NoError(t, err)
	var verified2 *time.Time
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT display_name, email_verified_at FROM "user" WHERE id = $1`, r2.UserID).
		Scan(&displayName, &verified2))
	assert.Equal(t, "Unverified Seed", displayName)
	assert.Nil(t, verified2, "Unverified requests must not stamp email_verified_at")
}

func TestEnsureRejectsInvalidIdentityBeforeWrites(t *testing.T) {
	ctx := context.Background()
	_, err := Ensure(ctx, nil, nil, &Options{Email: "not-an-email"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid email")

	for _, slug := range []string{"ab", "UPPER", "api"} {
		_, err := Ensure(ctx, nil, nil, &Options{Email: "ok@test.local", WorkspaceSlug: slug})
		require.Error(t, err, "slug %q", slug)
		assert.Contains(t, err.Error(), "invalid workspace slug")
	}
}

func newPool(t *testing.T, dsn string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

// newScratchPool creates and migrates an isolated database so the default
// identifiers (fixed email/slug) never touch a shared test database.
func newScratchPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	scratch := "devtenant_" + uuid.NewString()[:8]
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

func cleanup(t *testing.T, pool *pgxpool.Pool, userID, wsID string) {
	t.Helper()
	if userID == "" && wsID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if wsID != "" {
		_, _ = pool.Exec(ctx, `DELETE FROM member WHERE workspace_id = $1`, wsID)
	}
	_, _ = pool.Exec(ctx, `DELETE FROM workspace WHERE id = $1`, wsID)
	_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID)
}

// wsSuffix is a unique, lowercase-alphanumeric slug fragment (valid under the
// slug CHECK [a-z0-9][a-z0-9-]{2,38}[a-z0-9], safe across concurrent runs).
func wsSuffix() string { return strconv.FormatInt(time.Now().UnixNano(), 36) }
