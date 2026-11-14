package blog

// 集成测试（TEST_DATABASE_URL 未设时整文件 skip，约定同 internal/task）：
// 钉三件与 SEO 工单 1 相关的事——
//  1. 种子幂等且种子清单里没有两篇中文 demo（它们由迁移 1019 从存量 DB 删除）；
//  2. 迁移全应用后 blog.List 不再含 hello-renderx / quickjs-inside——sitemap
//     数据源就是这条链（renderx RegisterPaths("/blog/:slug") ← blog.List ←
//     blog_post），此断言即「sitemap 不再枚举 demo slug」的产品侧守卫；
//  3. 教程文完整入种：标题/摘要/正文非空、正文走 markdown 子集契约
//     （h2 分步 + 表格 + 站内 CTA 链接）、词量达标（>=1500）。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
)

var prodMigrationRe = regexp.MustCompile(`^(\d{3,})_[a-z0-9_]+\.up\.sql$`)

// applyProductMigrations 与 internal/task/rls_test.go 同款（各自持有副本是
// 既有模式）：从磁盘按号应用 cmd/app/migrations 1001+，已应用的跳过。
func applyProductMigrations(ctx context.Context, t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	const dir = "../../cmd/app/migrations"
	entries, err := os.ReadDir(dir)
	require.NoError(t, err, "read migrations dir")
	var names []string
	for _, e := range entries {
		if !e.IsDir() && prodMigrationRe.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		version := prodMigrationRe.FindStringSubmatch(name)[1]
		var applied bool
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = $1)`, version).Scan(&applied))
		if applied {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, err, "read migration %s", name)
		script := fmt.Sprintf("BEGIN;\n%s\nINSERT INTO schema_migrations(version) VALUES ('%s');\nCOMMIT;", string(body), version)
		conn, err := pool.Acquire(ctx)
		require.NoError(t, err)
		_, execErr := conn.Conn().PgConn().Exec(ctx, script).ReadAll()
		conn.Release()
		require.NoError(t, execErr, "apply migration %s", name)
	}
}

func newTestPool(ctx context.Context, t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."), "框架迁移链")
	applyProductMigrations(ctx, t, pool)
	return pool
}

func TestSeedAndList(t *testing.T) {
	ctx := context.Background()
	pool := newTestPool(ctx, t)

	require.NoError(t, Seed(ctx, pool), "首次种子")
	require.NoError(t, Seed(ctx, pool), "重复种子必须幂等")

	posts, err := List(ctx, pool)
	require.NoError(t, err)

	slugs := make(map[string]bool, len(posts))
	for _, p := range posts {
		slugs[p.Slug] = true
	}
	require.True(t, slugs["how-to-make-your-own-stickers"], "教程文必须在种子清单里")
	// GSC 复盘 P0（docs/seo-review-2026-11-14.md）：两篇中文 demo 下架。
	// 种子清单已删 + 迁移 1019 删行，迁移全应用后这里必须见不到它们；
	// sitemap 的 blog 枚举正是 List（renderx.go RegisterPaths）。
	require.False(t, slugs["hello-renderx"], "hello-renderx 已下架，不得复活")
	require.False(t, slugs["quickjs-inside"], "quickjs-inside 已下架，不得复活")

	// 列表投影：ListSummaries 与 List 同集合同排序口径，索引 Loader 数据源。
	sums, err := ListSummaries(ctx, pool)
	require.NoError(t, err)
	sumSlugs := make([]string, 0, len(sums))
	for _, s := range sums {
		sumSlugs = append(sumSlugs, s.Slug)
		require.NotEmpty(t, s.Title)
	}
	require.Len(t, sums, len(posts), "ListSummaries 与 List 行数一致")

	// 教程文内容契约：非空、词量、结构化标记与站内 CTA 链接。
	p, ok, err := BySlug(ctx, pool, "how-to-make-your-own-stickers")
	require.NoError(t, err)
	require.True(t, ok, "BySlug 必须取到教程文")
	require.NotEmpty(t, p.Excerpt)
	words := strings.Fields(p.Content)
	require.GreaterOrEqual(t, len(words), 1500, "教程文词量（SEO 工单 1 要求 1500+）")
	for _, marker := range []string{"## Step 1", "## FAQ", "| Paper |", "| --- | --- | --- |", "](/online)", "](/templates)"} {
		require.Contains(t, p.Content, marker, "教程文缺少结构化标记 %q", marker)
	}
}
