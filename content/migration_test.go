package content

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
)

func scratchPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(admin.Close)
	scratch := fmt.Sprintf("content_mig_%d", time.Now().UnixNano())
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
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

func tableColumns(t *testing.T, pool *pgxpool.Pool, table string) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT column_name FROM information_schema.columns
		 WHERE table_schema = current_schema() AND table_name = $1
		 ORDER BY ordinal_position`, table)
	require.NoError(t, err)
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		require.NoError(t, rows.Scan(&c))
		cols = append(cols, c)
	}
	require.NoError(t, rows.Err())
	return cols
}

func tableExists(t *testing.T, pool *pgxpool.Pool, table string) bool {
	t.Helper()
	var exists bool
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT EXISTS(SELECT 1 FROM information_schema.tables
		 WHERE table_schema = current_schema() AND table_name = $1)`, table).Scan(&exists))
	return exists
}

func indexExists(t *testing.T, pool *pgxpool.Pool, name string) bool {
	t.Helper()
	var exists bool
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT EXISTS(SELECT 1 FROM pg_indexes
		 WHERE schemaname = current_schema() AND indexname = $1)`, name).Scan(&exists))
	return exists
}

// TestMigration056UpDown replays migration 056 on a scratch database and
// exercises its schema contracts (columns, partial unique indexes, check
// constraints) before drilling the down/up round trip.
func TestMigration056UpDown(t *testing.T) {
	pool := scratchPool(t)
	ctx := context.Background()

	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."), "framework migrations")
	require.True(t, tableExists(t, pool, "content_entry"))
	require.True(t, tableExists(t, pool, "content_redirect"))

	assert.Equal(t, []string{
		"id", "collection", "slug", "lang", "translation_key", "status",
		"title", "excerpt", "content", "body_format", "seo_title", "keywords",
		"description", "cover_url", "tags", "template", "data", "source",
		"external_id", "content_hash", "redirect_from", "published_at",
		"created_at", "updated_at",
	}, tableColumns(t, pool, "content_entry"))
	assert.Equal(t, []string{"collection", "lang", "from_slug", "to_slug", "created_at"},
		tableColumns(t, pool, "content_redirect"))

	for _, idx := range []string{
		"uq_content_entry_source", "uq_content_entry_translation",
		"idx_content_entry_pub", "idx_content_entry_tags", "idx_content_redirect_to",
	} {
		assert.True(t, indexExists(t, pool, idx), idx)
	}

	// Partial unique indexes:
	// - translation_key NULL and '' are both "no translation group".
	_, err := pool.Exec(ctx, `INSERT INTO content_entry (collection, slug, lang, translation_key, title) VALUES
		('blog','n1','en',NULL,'a'),('blog','n2','en',NULL,'b'),
		('blog','e1','en','','c'),('blog','e2','en','','d')`)
	require.NoError(t, err)
	// - same non-empty translation key in one language conflicts.
	_, err = pool.Exec(ctx, `INSERT INTO content_entry (collection, slug, lang, translation_key, title) VALUES
		('blog','k1','en','key-1','a'),('blog','k2','en','key-1','b')`)
	require.Error(t, err)
	// - same key in another language / collection is allowed.
	_, err = pool.Exec(ctx, `INSERT INTO content_entry (collection, slug, lang, translation_key, title) VALUES
		('blog','k3','zh-CN','key-1','c'),('guides','k4','en','key-1','d')`)
	require.NoError(t, err)

	// - (collection, source, external_id, lang) is unique only for non-empty external_id.
	_, err = pool.Exec(ctx, `INSERT INTO content_entry (collection, slug, lang, source, external_id, title) VALUES
		('blog','s1','en','pat:1','ext-1','a'),('blog','s2','en','pat:1','ext-1','b')`)
	require.Error(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO content_entry (collection, slug, lang, source, external_id, title) VALUES
		('blog','s3','en','pat:1','','a'),('blog','s4','en','pat:1','','b')`)
	require.NoError(t, err)

	// - unique (collection, lang, slug).
	_, err = pool.Exec(ctx, `INSERT INTO content_entry (collection, slug, lang, title) VALUES
		('blog','dup','en','a'),('blog','dup','en','b')`)
	require.Error(t, err)

	// Check constraints.
	badInserts := []struct {
		name string
		sql  string
	}{
		{"bad collection", `INSERT INTO content_entry (collection, slug, lang, title) VALUES ('Bad','ok','en','t')`},
		{"bad lang", `INSERT INTO content_entry (collection, slug, lang, title) VALUES ('blog','c-lang','zh-cn','t')`},
		{"bad slug", `INSERT INTO content_entry (collection, slug, lang, title) VALUES ('blog','Bad_Slug','en','t')`},
		{"bad body format", `INSERT INTO content_entry (collection, slug, lang, title, body_format) VALUES ('blog','c-fmt','en','t','rtf')`},
		{"bad status", `INSERT INTO content_entry (collection, slug, lang, title, status) VALUES ('blog','c-status','en','t','archived')`},
		{"too many tags", `INSERT INTO content_entry (collection, slug, lang, title, tags) VALUES ('blog','c-tags','en','t','{a,b,c,d,e,f,g,h,i}')`},
		{"empty template", `INSERT INTO content_entry (collection, slug, lang, title, template) VALUES ('blog','c-tpl','en','t','')`},
	}
	for _, c := range badInserts {
		_, err := pool.Exec(ctx, c.sql)
		assert.Error(t, err, c.name)
	}

	// Down removes both tables; Up recreates them. Roll back every framework
	// migration newer than 056 as well, so adding 057+ never makes this test
	// silently roll back the wrong version.
	m := pgmigrate.New(pool, migrations.FS, ".")
	st, err := m.Status(ctx)
	require.NoError(t, err)
	newer := 0
	for _, row := range st {
		if !row.Applied || row.Orphan {
			continue
		}
		if n := migrationVersionNum(row.Version); n >= 56 && n < 1000 {
			newer++
		}
	}
	require.GreaterOrEqual(t, newer, 1, "056 must be among the applied framework migrations")
	rolled, err := m.Down(ctx, newer)
	require.NoError(t, err)
	require.Contains(t, rolled, "056_content")
	assert.False(t, tableExists(t, pool, "content_entry"))
	assert.False(t, tableExists(t, pool, "content_redirect"))
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."))
	assert.True(t, tableExists(t, pool, "content_entry"))
	assert.True(t, tableExists(t, pool, "content_redirect"))
}

func migrationVersionNum(version string) int {
	i := 0
	for i < len(version) && version[i] >= '0' && version[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0
	}
	n, _ := strconv.Atoi(version[:i])
	return n
}
