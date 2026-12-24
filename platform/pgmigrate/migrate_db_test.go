package pgmigrate

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"sort"
	"testing"
	"testing/fstest"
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

// frameworkFSBelow copies the embedded framework migrations whose numeric
// prefix is below version into a fresh FS, simulating a database still on an
// older framework release.
func frameworkFSBelow(t *testing.T, version uint64) fstest.MapFS {
	t.Helper()
	entries, err := fs.ReadDir(migrations.FS, ".")
	require.NoError(t, err)
	out := fstest.MapFS{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if leadingNum(name) >= version {
			continue
		}
		data, err := fs.ReadFile(migrations.FS, name)
		require.NoError(t, err)
		out[name] = &fstest.MapFile{Data: data}
	}
	return out
}

func relkind(t *testing.T, pool *pgxpool.Pool, name string) string {
	t.Helper()
	var k string
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT relkind FROM pg_class WHERE relname = $1`, name).Scan(&k))
	return k
}

// C-048 regression: a product on an older framework already added x_* columns
// (and booked its 1001+ migration) before the framework upgrade supplies
// 035/036. The partition rebuild must carry the product columns, their data
// and plain product indexes through up, down and up again — never dropping
// them with the old table.
func TestPartitionRebuildPreservesProductXColumns_C048(t *testing.T) {
	pool := testPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	oldFS := frameworkFSBelow(t, 35)
	_, err := New(pool, oldFS, ".").Up(ctx, 0)
	require.NoError(t, err, "old framework baseline (through 034)")

	prodFS := fstest.MapFS{
		"1001_product_x_cols.up.sql": &fstest.MapFile{Data: []byte(`
ALTER TABLE audit_event ADD COLUMN x_recipient text NOT NULL DEFAULT 'n/a';
CREATE INDEX idx_audit_x_recipient ON audit_event (x_recipient);
ALTER TABLE analytics_event ADD COLUMN x_work_item text;
CREATE INDEX idx_analytics_x_work_item ON analytics_event (x_work_item);`)},
	}
	require.NoError(t, Up(ctx, pool, prodFS, "."), "product 1001 migration already applied before the framework upgrade")

	auditID := ids.NewV4().String()
	_, err = pool.Exec(ctx, `
		INSERT INTO audit_event (id, actor_type, action, resource_type, created_at, x_recipient)
		VALUES ($1, 'system', 'c048', 'test', now(), 'owner-1')`, auditID)
	require.NoError(t, err)
	var analyticsID int64
	require.NoError(t, pool.QueryRow(ctx, `
		INSERT INTO analytics_event (event_type, entity_id, x_work_item, created_at)
		VALUES ('c048', 'e1', 'wi-1', now()) RETURNING id`).Scan(&analyticsID))

	full := New(pool, migrations.FS, ".")
	_, err = full.Up(ctx, 0)
	require.NoError(t, err, "cross-version upgrade over product x_ columns must succeed")

	check := func(phase string) {
		t.Helper()
		var rec string
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT x_recipient FROM audit_event WHERE id = $1`, auditID).Scan(&rec), phase)
		assert.Equal(t, "owner-1", rec, phase+": audit x_ value preserved")
		var work string
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT x_work_item FROM analytics_event WHERE id = $1`, analyticsID).Scan(&work), phase)
		assert.Equal(t, "wi-1", work, phase+": analytics x_ value preserved")
		var def *string
		require.NoError(t, pool.QueryRow(ctx, `
			SELECT column_default FROM information_schema.columns
			WHERE table_name = 'audit_event' AND column_name = 'x_recipient'`).Scan(&def), phase)
		require.NotNil(t, def, phase+": audit x_ default preserved")
		assert.Contains(t, *def, "n/a", phase+": audit x_ default value")
		var has bool
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT to_regclass('idx_audit_x_recipient') IS NOT NULL`).Scan(&has))
		assert.True(t, has, phase+": audit product index preserved")
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT to_regclass('idx_analytics_x_work_item') IS NOT NULL`).Scan(&has))
		assert.True(t, has, phase+": analytics product index preserved")
	}
	check("up")
	assert.Equal(t, "p", relkind(t, pool, "audit_event"))
	assert.Equal(t, "p", relkind(t, pool, "analytics_event"))

	// Roll the framework back to 034: the down rebuild must carry product
	// columns/data/indexes too.
	st, err := full.Status(ctx)
	require.NoError(t, err)
	newer := 0
	for _, r := range st {
		if r.Applied && !r.Orphan && leadingNum(r.Version) > 34 && leadingNum(r.Version) < 1000 {
			newer++
		}
	}
	require.Greater(t, newer, 0)
	rolled, err := full.Down(ctx, newer)
	require.NoError(t, err)
	require.Contains(t, rolled, "036_analytics_event_partition")
	require.Contains(t, rolled, "035_audit_event_partition")
	assert.Equal(t, "r", relkind(t, pool, "audit_event"))
	assert.Equal(t, "r", relkind(t, pool, "analytics_event"))
	check("down")

	_, err = full.Up(ctx, 0)
	require.NoError(t, err)
	check("up-again")
	assert.Equal(t, "p", relkind(t, pool, "audit_event"))
	assert.Equal(t, "p", relkind(t, pool, "analytics_event"))
}

// C-048 guard: an object the rebuild cannot carry over (here a product
// trigger) aborts the migration with an explicit error while leaving the old
// table intact, instead of silently dropping it with DROP TABLE.
func TestPartitionRebuildAbortsOnProductTrigger_C048(t *testing.T) {
	pool := testPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	oldFS := frameworkFSBelow(t, 35)
	_, err := New(pool, oldFS, ".").Up(ctx, 0)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, `
		CREATE FUNCTION c048_guard() RETURNS trigger AS $$
		BEGIN RETURN NEW; END $$ LANGUAGE plpgsql`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		CREATE TRIGGER c048_guard_trg BEFORE INSERT ON audit_event
		FOR EACH ROW EXECUTE FUNCTION c048_guard()`)
	require.NoError(t, err)

	full := New(pool, migrations.FS, ".")
	_, err = full.Up(ctx, 0)
	require.Error(t, err, "a product trigger must abort the rebuild instead of being dropped")
	assert.Contains(t, err.Error(), "c048_guard_trg")
	assert.Equal(t, "r", relkind(t, pool, "audit_event"),
		"aborted migration must leave the original table intact")

	_, err = pool.Exec(ctx, `DROP TRIGGER c048_guard_trg ON audit_event`)
	require.NoError(t, err)
	_, err = full.Up(ctx, 0)
	require.NoError(t, err)
	assert.Equal(t, "p", relkind(t, pool, "audit_event"))
}
