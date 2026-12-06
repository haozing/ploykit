package blog

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// productMigrationsFS is the product chain (1001+) exactly as the app boots it.
func productMigrationsFS(t *testing.T) fs.FS {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "cmd", "app", "migrations"))
	require.NoError(t, err)
	return os.DirFS(dir)
}

// withoutPrefix hides migration files whose name starts with prefix, so a test
// can freeze a database at an earlier point of the chain.
type withoutPrefix struct {
	fs.FS
	prefix string
}

func (f withoutPrefix) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(f.FS, name)
	if err != nil {
		return nil, err
	}
	out := make([]fs.DirEntry, 0, len(entries))
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), f.prefix) {
			out = append(out, e)
		}
	}
	return out, nil
}

func blogColumns(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT column_name FROM information_schema.columns
		 WHERE table_schema = current_schema() AND table_name = 'blog_post'
		 ORDER BY ordinal_position`)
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

// TestMigration1016UpgradesExistingBlog replays a real upgrade: a database
// last migrated before the AI-blog work (blog_post keyed by slug, five
// columns, every row public) is upgraded in place. Existing URLs must keep
// resolving and the seed must not overwrite what is already there.
func TestMigration1016UpgradesExistingBlog(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(admin.Close)

	scratch := fmt.Sprintf("blog_upgrade_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+scratch); err != nil {
		t.Skipf("scratch database (needs CREATEDB privilege): %v", err)
	}
	t.Cleanup(func() {
		dropCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = admin.Exec(dropCtx, "DROP DATABASE "+scratch+" WITH (FORCE)")
	})
	poolCfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	// The pool must be built from the modified config: ConnConfig.ConnString()
	// returns the string the config was parsed from, so a rewritten DSN would
	// silently keep pointing at the caller's database.
	poolCfg.ConnConfig.Database = scratch
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	product := productMigrationsFS(t)
	legacyColumns := []string{"slug", "title", "excerpt", "content", "created_at"}

	// 1) Freeze the schema one step before 1016 and prove it is the old shape.
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."), "framework migrations")
	require.NoError(t, pgmigrate.Up(ctx, pool, withoutPrefix{product, "1016_"}, "."), "product migrations before 1016")
	require.Equal(t, legacyColumns, blogColumns(t, pool))

	// 2) Legacy content, including a row that collides with a seed slug.
	_, err = pool.Exec(ctx, `INSERT INTO blog_post (slug, title, excerpt, content, created_at) VALUES
		('legacy-post', 'Legacy post', 'Written before the upgrade', '# Legacy body', '2026-01-15T10:00:00Z'),
		('hello-renderx', 'Legacy hello', 'Kept, not replaced by the seed', 'legacy body', '2026-02-01T10:00:00Z')`)
	require.NoError(t, err)

	// 3) The upgrade itself.
	require.NoError(t, pgmigrate.Up(ctx, pool, product, "."), "product migrations through 1016")

	// 4) Old URLs keep resolving: legacy rows surface as published posts in
	//    the default language, with the list card's fields backfilled.
	for _, slug := range []string{"legacy-post", "hello-renderx"} {
		p, found, err := BySlugPublished(ctx, pool, DefaultLang, slug)
		require.NoError(t, err)
		require.True(t, found, "%s must stay public after the upgrade", slug)
		assert.Equal(t, StatusPublished, p.Status)
		assert.Equal(t, DefaultLang, p.Lang)
		assert.NotNil(t, p.PublishedAt)
		assert.NotZero(t, p.ID)
		assert.Equal(t, p.Excerpt, p.Description, "description backfilled from excerpt")
	}
	var same bool
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT published_at = created_at FROM blog_post WHERE lang=$1 AND slug='legacy-post'`,
		DefaultLang).Scan(&same))
	assert.True(t, same, "published_at backfilled from created_at")

	// 5) The seed fills the untouched legacy demo row's tags/SEO once, while
	//    the content an admin wrote stays.
	require.NoError(t, Seed(ctx, pool))
	kept, found, err := AdminGet(ctx, pool, DefaultLang, "hello-renderx")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "Legacy hello", kept.Title)
	assert.ElementsMatch(t, []string{"renderx", "ssr"}, kept.Tags,
		"a legacy seed row is backfilled by source='seed'")
	assert.NotEmpty(t, kept.SeoTitle)
	_, found, err = BySlugPublished(ctx, pool, DefaultLang, "quickjs-inside")
	require.NoError(t, err)
	assert.True(t, found, "the non-colliding seed post is inserted")

	// A seed row that was edited in the admin console is left alone on later
	// starts.
	_, err = pool.Exec(ctx,
		`UPDATE blog_post SET tags='{edited}' WHERE lang=$1 AND slug='hello-renderx'`, DefaultLang)
	require.NoError(t, err)
	require.NoError(t, Seed(ctx, pool))
	var tags []string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT tags FROM blog_post WHERE lang=$1 AND slug='hello-renderx'`, DefaultLang).Scan(&tags))
	assert.Equal(t, []string{"edited"}, tags)

	// A row inserted without status lands in draft (the fail-closed default).
	_, err = pool.Exec(ctx,
		`INSERT INTO blog_post (slug, title, excerpt, content, lang) VALUES ('raw-default','T','e','b',$1)`,
		DefaultLang)
	require.NoError(t, err)
	var rawStatus string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT status FROM blog_post WHERE slug='raw-default'`).Scan(&rawStatus))
	assert.Equal(t, StatusDraft, rawStatus)

	// 6) The upgraded identity allows the same slug in another language and
	//    still rejects a duplicate within one.
	other := PostInput{Title: "Legacy post (en)", Slug: "legacy-post", Content: "body", BodyFormat: "markdown", Lang: "en"}
	_, err = Create(ctx, pool, other, "test")
	require.NoError(t, err, "the same slug in another language")
	dup := PostInput{Title: "Dup", Slug: "legacy-post", Content: "body", BodyFormat: "markdown", Lang: DefaultLang}
	_, err = Create(ctx, pool, dup, "test")
	require.Error(t, err, "UNIQUE (lang, slug)")

	// 7) Rollback drill, as documented in 1016_blog_i18n.down.sql: it refuses
	//    once slugs are shared across languages (and leaves nothing
	//    half-dropped), and succeeds on single-language data.
	_, err = pgmigrate.New(pool, product, ".").Down(ctx, 1)
	require.Error(t, err, "down must refuse shared slugs")
	assert.Contains(t, blogColumns(t, pool), "lang", "a refused down must roll back entirely")
	_, err = pool.Exec(ctx, `DELETE FROM blog_post WHERE lang='en' AND slug='legacy-post'`)
	require.NoError(t, err)
	_, err = pgmigrate.New(pool, product, ".").Down(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, legacyColumns, blogColumns(t, pool))
	var title string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT title FROM blog_post WHERE slug='legacy-post'`).Scan(&title))
	assert.Equal(t, "Legacy post", title)
}
