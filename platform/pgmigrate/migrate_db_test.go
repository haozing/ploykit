package pgmigrate

import (
	"sort"

	"testing/fstest"

	"context"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/ids"
)

func scratchDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test（带库跑法：make -C example db-up && make test-db）")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	scratch := "pgm_it_" + ids.NewV4().String()[:8]
	_, err = admin.Exec(ctx, "CREATE DATABASE "+scratch)
	require.NoError(t, err, "scratch db (needs CREATEDB privilege; dev compose user pk 是 superuser)")
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.Path = "/" + scratch
	t.Cleanup(func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer dropCancel()
		_, _ = admin.Exec(dropCtx, fmt.Sprintf("DROP DATABASE %s WITH (FORCE)", scratch))
		admin.Close()
	})
	return u.String()
}

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), scratchDSN(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

func tableExists(t *testing.T, pool *pgxpool.Pool, name string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var reg *string
	require.NoError(t, pool.QueryRow(ctx, `SELECT to_regclass($1)`, fmt.Sprintf("public.%s", name)).Scan(&reg))
	return reg != nil
}

func TestUpDownNumericOrderLegacyDeleteAndFullRollback(t *testing.T) {
	pool := testPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	m := New(pool, testFS, "testdata")

	appliedList, err := m.Up(ctx, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"002_users", "500_notx", "999_legacy", "1001_product"}, appliedList)
	assert.True(t, tableExists(t, pool, "pgm_probe_users"), "002 建表应生效")

	// 模拟 stem 之前的存量库：把所有行改回纯数字（旧 release 的记账形态），
	// 再跑一次 Up —— 全部按 legacy 匹配跳过（不重复执行），且行被 claim 回
	// 完整 stem（veilgateai issue 1 的兼容路径）。
	_, err = pool.Exec(ctx, `UPDATE schema_migrations SET version = split_part(version, '_', 1)`)
	require.NoError(t, err)
	reList, err := m.Up(ctx, 0)
	require.NoError(t, err)
	assert.Empty(t, reList, "legacy 数字行必须按前缀匹配跳过，不得重跑")
	for _, stem := range []string{"002_users", "500_notx", "999_legacy", "1001_product"} {
		var n int
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT count(*) FROM schema_migrations WHERE version=$1`, stem).Scan(&n),
			"legacy 行应被 claim 回完整 stem: %s", stem)
		assert.Equal(t, 1, n)
	}

	rolled, err := m.Down(ctx, -1)
	require.NoError(t, err)
	assert.Equal(t, []string{"1001_product", "999_legacy", "500_notx", "002_users"}, rolled, "回滚按数值从新到旧")

	var n int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&n))
	assert.Zero(t, n, "全量回滚后记账表应为空")
	assert.False(t, tableExists(t, pool, "pgm_probe_users"), "探针表应随 002 回滚消失")

	_, err = m.Down(ctx, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "拒绝执行")
}

// veilgateai issue 1 的真库回归（报告中的原始复现）：两套迁移 FS 数字前缀
// 相同时，第二套 Up 必须真正执行且落表，而不是静默跳过。
func TestUpCrossFSSameNumericPrefixAppliesBoth(t *testing.T) {
	pool := testPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	fsa := fstest.MapFS{"001_veil_a.up.sql": &fstest.MapFile{Data: []byte("CREATE TABLE vg_a_t()")}}
	fsb := fstest.MapFS{"001_veil_b.up.sql": &fstest.MapFile{Data: []byte("CREATE TABLE vg_b_t()")}}
	require.NoError(t, Up(ctx, pool, fsa, "."))

	applied, err := New(pool, fsb, ".").Up(ctx, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"001_veil_b"}, applied, "第二套同前缀迁移必须执行（修复前为空+无错）")
	assert.True(t, tableExists(t, pool, "vg_b_t"), "b 表必须已创建（修复前静默缺失）")
}

func TestStatusReportsOrphans(t *testing.T) {
	pool := testPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	m := New(pool, testFS, "testdata")

	_, err := m.Up(ctx, 0)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO schema_migrations(version) VALUES ('777_ghost')`)
	require.NoError(t, err)

	rows, err := m.Status(ctx)
	require.NoError(t, err)
	var orphanSeen, applied002 bool
	for _, r := range rows {
		if r.Orphan {
			orphanSeen = true
			assert.Equal(t, "777_ghost", r.Version, "孤儿行以原始行值报出（stem 形态不再归一化截断）")
			assert.True(t, r.Applied)
			require.NotNil(t, r.AppliedAt)
		}
		if r.Version == "002_users" {
			applied002 = true
			assert.True(t, r.Applied)
			assert.False(t, r.Orphan)
		}
	}
	assert.True(t, orphanSeen, "Status 必须报出孤儿版本（对账最关键的漂移场景）")
	assert.True(t, applied002)

	_, err = m.Down(ctx, -1)
	require.NoError(t, err)
}

func TestMaxConns1NoSelfLock(t *testing.T) {
	dsn := scratchDSN(t)
	sep := "&"
	if !containsByte(dsn, '?') {
		sep = "?"
	}
	pool, err := pgxpool.New(context.Background(), dsn+sep+"pool_max_conns=1")
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.Equal(t, int32(1), pool.Stat().MaxConns())

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := New(pool, testFS, "testdata").Up(ctx, 0)
		done <- err
	}()
	select {
	case err := <-done:
		require.NoError(t, err, "MaxConns=1 下迁移不得自锁")
	case <-time.After(45 * time.Second):
		t.Fatal("MaxConns=1 下迁移疑似自锁（锁连接未被复用）")
	}

	_, err = New(pool, testFS, "testdata").Down(ctx, -1)
	require.NoError(t, err)
}

func containsByte(s string, b byte) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == b {
			return true
		}
	}
	return false
}

// P1-1: Tables must enumerate the live schema (framework + product tables
// alike) and exclude the bookkeeping table — the single source test-isolation
// TRUNCATE lists should be derived from.
func TestTables_ListsSchemaAndExcludesBookkeeping_P11(t *testing.T) {
	pool := testPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	require.NoError(t, Up(ctx, pool, migrations.FS, "."))

	// a product-style table via a second migrator (the 1001+ product range)
	prodFS := fstest.MapFS{"1100_pack_tool.up.sql": &fstest.MapFile{Data: []byte("CREATE TABLE pack_tool_x (id text PRIMARY KEY)")}}
	require.NoError(t, Up(ctx, pool, prodFS, "."))

	tables, err := Tables(ctx, pool)
	require.NoError(t, err)
	set := map[string]bool{}
	for _, name := range tables {
		set[name] = true
	}
	assert.True(t, set["workspace"], "framework table present")
	assert.True(t, set["notification"], "framework table present")
	assert.True(t, set["pack_tool_x"], "product table present")
	assert.False(t, set["schema_migrations"], "bookkeeping excluded")
	assert.True(t, sort.StringsAreSorted(tables), "sorted for stable consumption")
}
