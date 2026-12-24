package pgpart

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/pg"
)

func TestMonthStartUTC(t *testing.T) {

	in := time.Date(2026, 11, 1, 2, 30, 0, 0, time.FixedZone("CST", 8*3600))
	got := MonthStart(in)
	assert.Equal(t, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), got,
		"2026-11-01 02:30+08 = 2026-10-31 18:30Z，应归 2026-10 月")
}

func TestPartitionNameRoundTrip(t *testing.T) {
	parent := "audit_event"
	for _, m := range []time.Time{
		time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2099, 12, 1, 0, 0, 0, 0, time.UTC),
	} {
		name := partitionName(parent, m)
		back, ok := parsePartitionMonth(parent, name)
		assert.True(t, ok)
		assert.Equal(t, m, back, "命名契约应无损往返: %s", name)
	}

	for _, bad := range []string{"audit_event_old035", "audit_event_2026_1", "other_2026_10"} {
		_, ok := parsePartitionMonth(parent, bad)
		assert.False(t, ok, "非契约名 %s 不应被识别", bad)
	}
}

func TestRetentionDefault(t *testing.T) {
	assert.Equal(t, DefaultRetentionMonths, (&Table{RetentionMonths: 0}).retention(),
		"env 未写（0 值）回落缺省 12（ADR 0009）")
	assert.Equal(t, 3, (&Table{RetentionMonths: 3}).retention())
}

func partTestDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	db, err := pg.Connect(ctx, dsn, pg.Options{})
	require.NoError(t, err)
	t.Cleanup(db.Close)
	pool := db.Pool()
	_, err = pool.Exec(ctx, `
		DROP TABLE IF EXISTS pgpart_test_tbl CASCADE;
		DROP TABLE IF EXISTS pgpart_test_tbl_2020_09;
		DROP TABLE IF EXISTS pgpart_test_tbl_default;`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		CREATE TABLE pgpart_test_tbl (
			k          int NOT NULL,
			created_at timestamptz NOT NULL,
			PRIMARY KEY (k, created_at)
		) PARTITION BY RANGE (created_at)`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `
			DROP TABLE IF EXISTS pgpart_test_tbl CASCADE;
			DROP TABLE IF EXISTS pgpart_test_tbl_2020_09;
			DROP TABLE IF EXISTS pgpart_test_tbl_default;`)
	})
	return pool
}

func attachedNames(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `
		SELECT c.relname FROM pg_inherits i
		JOIN pg_class c ON c.oid = i.inhrelid
		WHERE i.inhparent = 'pgpart_test_tbl'::regclass ORDER BY c.relname`)
	require.NoError(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		require.NoError(t, rows.Scan(&n))
		out = append(out, n)
	}
	require.NoError(t, rows.Err())
	return out
}

func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 10, 0, 0, 0, time.UTC)
}

func TestEnsureForward_Idempotent(t *testing.T) {
	pool := partTestDB(t)
	ctx := context.Background()
	tbl := &Table{Pool: pool, Parent: "pgpart_test_tbl", RetentionMonths: 12}

	created, err := tbl.EnsureForward(ctx, day(2020, 9, 15))
	require.NoError(t, err)
	assert.Equal(t,
		[]string{"pgpart_test_tbl_2020_09", "pgpart_test_tbl_2020_10", "pgpart_test_tbl_2020_11"},
		created, "应预建当前月+未来 2 月（ADR 0009 worker 义务）")

	created, err = tbl.EnsureForward(ctx, day(2020, 9, 20))
	require.NoError(t, err)
	assert.Empty(t, created, "同月重复轮应零新建（attached 检查短路）")
	assert.Len(t, attachedNames(t, pool), 3)
}

func TestDropExpired_RetentionWindow(t *testing.T) {
	pool := partTestDB(t)
	ctx := context.Background()
	tbl := &Table{Pool: pool, Parent: "pgpart_test_tbl", RetentionMonths: 12}
	_, err := tbl.EnsureForward(ctx, day(2020, 9, 15))
	require.NoError(t, err)

	dropped, err := tbl.DropExpired(ctx, day(2021, 9, 15))
	require.NoError(t, err)
	assert.Equal(t, []string{"pgpart_test_tbl_2020_09"}, dropped)
	assert.Equal(t, []string{"pgpart_test_tbl_2020_10", "pgpart_test_tbl_2020_11"}, attachedNames(t, pool))

	dropped, err = tbl.DropExpired(ctx, day(2021, 10, 15))
	require.NoError(t, err)
	assert.Equal(t, []string{"pgpart_test_tbl_2020_10"}, dropped)
	assert.Equal(t, []string{"pgpart_test_tbl_2020_11"}, attachedNames(t, pool))

	_, err = pool.Exec(ctx, `INSERT INTO pgpart_test_tbl (k, created_at) VALUES (1, $1)`, day(2020, 11, 5))
	require.NoError(t, err, "清理后母表写入应路由到存活分区")
	var n int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM pgpart_test_tbl`).Scan(&n))
	assert.Equal(t, 1, n)
}

func TestMaintain_AdvisoryLockSkips(t *testing.T) {
	pool := partTestDB(t)
	ctx := context.Background()

	conn, err := pool.Acquire(ctx)
	require.NoError(t, err)
	defer conn.Release()
	var locked bool
	require.NoError(t, conn.QueryRow(ctx,
		`SELECT pg_try_advisory_lock(hashtext($1))`, "ploykit_pgpart:pgpart_test_tbl").Scan(&locked))
	require.True(t, locked)
	defer func() {
		_, _ = conn.Exec(context.Background(),
			`SELECT pg_advisory_unlock(hashtext($1))`, "ploykit_pgpart:pgpart_test_tbl")
	}()

	tbl := &Table{Pool: pool, Parent: "pgpart_test_tbl", RetentionMonths: 12}
	r, err := tbl.Maintain(ctx, day(2020, 9, 15))
	require.NoError(t, err)
	assert.True(t, r.Skipped, "锁被占时应让位而非排队/报错")
	assert.Empty(t, r.Created)
	assert.Empty(t, attachedNames(t, pool), "让位轮不得建任何分区")
}

func TestMaintain_NonContractPartitionUntouched(t *testing.T) {
	pool := partTestDB(t)
	ctx := context.Background()
	tbl := &Table{Pool: pool, Parent: "pgpart_test_tbl", RetentionMonths: 12}

	_, err := pool.Exec(ctx, `
		CREATE TABLE pgpart_test_tbl_legacy PARTITION OF pgpart_test_tbl
		FOR VALUES FROM ('2020-05-01T00:00:00+00') TO ('2020-06-01T00:00:00+00')`)
	require.NoError(t, err)

	_, err = tbl.Maintain(ctx, day(2020, 9, 15))
	require.NoError(t, err)

	r, err := tbl.Maintain(ctx, day(2021, 10, 15))
	require.NoError(t, err)
	assert.Equal(t, []string{"pgpart_test_tbl_2020_09", "pgpart_test_tbl_2020_10"}, r.Dropped)
	names := attachedNames(t, pool)
	assert.True(t, slices.Contains(names, "pgpart_test_tbl_legacy"),
		"非契约命名分区不应被滚动清理触及")
	assert.True(t, slices.Contains(names, "pgpart_test_tbl_2020_11"), "窗口内契约分区留存")
}

func TestMaintain_LockReleasedAfterReturn(t *testing.T) {
	pool := partTestDB(t)
	ctx := context.Background()
	tbl := &Table{Pool: pool, Parent: "pgpart_test_tbl", RetentionMonths: 12}

	_, err := tbl.Maintain(ctx, day(2020, 9, 15))
	require.NoError(t, err, "首轮维护成功（正常拿锁）")

	conn, err := pool.Acquire(ctx)
	require.NoError(t, err)
	defer conn.Release()
	var locked bool
	require.NoError(t, conn.QueryRow(ctx,
		`SELECT pg_try_advisory_lock(hashtext($1))`, "ploykit_pgpart:pgpart_test_tbl").Scan(&locked))
	require.True(t, locked, "Maintain 返回后锁必须已释放（否则后续轮永久 Skipped）")
	_, _ = conn.Exec(ctx, `SELECT pg_advisory_unlock(hashtext($1))`, "ploykit_pgpart:pgpart_test_tbl")

	r, err := tbl.Maintain(ctx, day(2020, 9, 20))
	require.NoError(t, err)
	assert.False(t, r.Skipped, "外部会话已解锁，第二轮应正常维护")
	assert.Empty(t, r.Created, "同月重复轮零新建")
}

func TestEnsureForward_DetachedResidualSkipsCreate(t *testing.T) {
	pool := partTestDB(t)
	ctx := context.Background()
	tbl := &Table{Pool: pool, Parent: "pgpart_test_tbl", RetentionMonths: 12}

	_, err := pool.Exec(ctx, `CREATE TABLE pgpart_test_tbl_2020_09 (k int)`)
	require.NoError(t, err)

	created, err := tbl.EnsureForward(ctx, day(2020, 9, 15))
	require.NoError(t, err, "残留导致跳过建表不是错误（降级可观测）")
	assert.NotContains(t, created, "pgpart_test_tbl_2020_09",
		"未真正挂上母表的月份不得虚报进 created（P3-34）")
	assert.Equal(t, []string{"pgpart_test_tbl_2020_10", "pgpart_test_tbl_2020_11"}, created,
		"其余月份正常预建")

	_, err = pool.Exec(ctx, `INSERT INTO pgpart_test_tbl (k, created_at) VALUES (1, $1)`, day(2020, 9, 20))
	require.Error(t, err, "残留月份缺分区，写入必须失败（可观测降级）")
}

// veilgateai issue 4 / ADR-0009-revision regression: the worker was dark for
// months, rows piled up in the DEFAULT partition — one Maintain round must
// backfill every missing month, absorb the rows, keep future-dated strays in
// the default, and prune past-retention rows.
func TestMaintain_AbsorbsDefaultRowsAndBackfillsGaps(t *testing.T) {
	pool := partTestDB(t)
	ctx := context.Background()
	tbl := &Table{Pool: pool, Parent: "pgpart_test_tbl", RetentionMonths: 12}

	// Initial provision (worker obligation): 2020-09 .. 2020-11.
	_, err := tbl.EnsureForward(ctx, day(2020, 9, 15))
	require.NoError(t, err)

	// 054/055 shape: safety-net default arrives.
	_, err = pool.Exec(ctx, `CREATE TABLE pgpart_test_tbl_default PARTITION OF pgpart_test_tbl DEFAULT`)
	require.NoError(t, err)

	// Worker dark for months: writes beyond the 2020-11 horizon land in the
	// default instead of failing; one past-retention stray (2019) lands there
	// too (pre-054 it would have ERRORED — that failure mode is the issue).
	for k, at := range map[int]time.Time{
		1: day(2021, 1, 10),
		2: day(2021, 2, 10),
		3: day(2019, 1, 10),
	} {
		_, err = pool.Exec(ctx,
			`INSERT INTO pgpart_test_tbl (k, created_at) VALUES ($1, $2)`, k, at)
		require.NoError(t, err, "with the default partition, writes must not fail")
	}

	// Worker wakes up in 2021-03.
	round, err := tbl.Maintain(ctx, day(2021, 3, 15))
	require.NoError(t, err)
	assert.Equal(t, int64(2), round.Absorbed, "the two in-window rows move into month partitions")
	assert.Equal(t, []string{
		"pgpart_test_tbl_2020_12", "pgpart_test_tbl_2021_01", "pgpart_test_tbl_2021_02",
		"pgpart_test_tbl_2021_03", "pgpart_test_tbl_2021_04", "pgpart_test_tbl_2021_05",
	}, round.Created, "gaps between the old horizon and now are backfilled, not just now+2")

	var n int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM pgpart_test_tbl`).Scan(&n))
	assert.Equal(t, 2, n, "absorbed rows stay visible through the parent; past-retention row pruned")
	var inDefault int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM pgpart_test_tbl_default`).Scan(&inDefault))
	assert.Zero(t, inDefault, "in-window rows fully drained from the default")
	assert.Contains(t, attachedNames(t, pool), "pgpart_test_tbl_default",
		"the safety net re-attaches and keeps catching writes")

	// Writes route into real partitions again; future-dated strays sit in
	// the default without failing.
	_, err = pool.Exec(ctx,
		`INSERT INTO pgpart_test_tbl (k, created_at) VALUES (4, $1)`, day(2021, 3, 20))
	require.NoError(t, err)
	_, err = pool.Exec(ctx,
		`INSERT INTO pgpart_test_tbl (k, created_at) VALUES (5, $1)`, day(2030, 1, 1))
	require.NoError(t, err, "far-future stray lands in the default instead of erroring")
}

func TestPartitionColumnDefault(t *testing.T) {
	assert.Equal(t, "created_at", (&Table{}).partitionColumn())
	assert.Equal(t, "occurred_at", (&Table{PartitionColumn: "occurred_at"}).partitionColumn())
}

func TestAbsorbSQLGeneratedAlwaysIdentity(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	q := absorbSQL("analytics_event_default", "analytics_event",
		[]string{"id", "event_type", "created_at"}, true, "created_at", start, end)
	assert.Contains(t, q,
		`INSERT INTO "analytics_event" ("id", "event_type", "created_at") OVERRIDING SYSTEM VALUE SELECT "id", "event_type", "created_at" FROM del`)
	assert.Contains(t, q,
		`DELETE FROM "analytics_event_default" WHERE "created_at" >= '2026-01-01T00:00:00+00:00' AND "created_at" < '2026-04-01T00:00:00+00:00' RETURNING "id", "event_type", "created_at"`)

	q2 := absorbSQL("pgpart_test_tbl_default", "pgpart_test_tbl",
		[]string{"k", "created_at"}, false, "created_at", start, end)
	assert.NotContains(t, q2, "OVERRIDING SYSTEM VALUE", "no GENERATED ALWAYS column -> no override clause")
}

func TestMaintain_AbsorbsDefaultRowsGeneratedAlwaysIdentity(t *testing.T) {
	pool := partTestDB(t)
	ctx := context.Background()
	_, err := pool.Exec(ctx, `DROP TABLE IF EXISTS pgpart_gen_tbl CASCADE`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		CREATE TABLE pgpart_gen_tbl (
			id bigint GENERATED ALWAYS AS IDENTITY,
			k int NOT NULL,
			created_at timestamptz NOT NULL,
			PRIMARY KEY (id, created_at)
		) PARTITION BY RANGE (created_at)`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DROP TABLE IF EXISTS pgpart_gen_tbl CASCADE`)
	})

	tbl := &Table{Pool: pool, Parent: "pgpart_gen_tbl", RetentionMonths: 12}
	_, err = tbl.EnsureForward(ctx, day(2020, 9, 15))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `CREATE TABLE pgpart_gen_tbl_default PARTITION OF pgpart_gen_tbl DEFAULT`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO pgpart_gen_tbl (k, created_at) VALUES (1, $1)`, day(2021, 1, 10))
	require.NoError(t, err)
	var beforeID int64
	require.NoError(t, pool.QueryRow(ctx, `SELECT id FROM pgpart_gen_tbl_default`).Scan(&beforeID))

	round, err := tbl.Maintain(ctx, day(2021, 3, 15))
	require.NoError(t, err, "GENERATED ALWAYS id must not fail absorption with 428C9")
	assert.Equal(t, int64(1), round.Absorbed)

	var afterID int64
	require.NoError(t, pool.QueryRow(ctx, `SELECT id FROM pgpart_gen_tbl WHERE k = 1`).Scan(&afterID))
	assert.Equal(t, beforeID, afterID, "absorbed row keeps its identity id")

	var attached bool
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
			WHERE i.inhparent = 'pgpart_gen_tbl'::regclass AND c.relname = 'pgpart_gen_tbl_default')`).Scan(&attached))
	assert.True(t, attached, "default must be re-attached after a successful absorption")
}

func TestMaintain_ReattachesDetachedDefaultWithoutMissingMonths(t *testing.T) {
	pool := partTestDB(t)
	ctx := context.Background()
	tbl := &Table{Pool: pool, Parent: "pgpart_test_tbl", RetentionMonths: 12}

	_, err := tbl.EnsureForward(ctx, day(2021, 3, 15))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `CREATE TABLE pgpart_test_tbl_default PARTITION OF pgpart_test_tbl DEFAULT`)
	require.NoError(t, err)
	// Simulate the pre-fix failure shape: default detached and holding a row
	// whose month partition already exists. Maintenance must absorb that row
	// and re-attach the default even though no months are missing.
	_, err = pool.Exec(ctx, `ALTER TABLE pgpart_test_tbl DETACH PARTITION pgpart_test_tbl_default`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO pgpart_test_tbl_default (k, created_at) VALUES (7, $1)`, day(2021, 4, 5))
	require.NoError(t, err)

	round, err := tbl.Maintain(ctx, day(2021, 3, 15))
	require.NoError(t, err)
	assert.Empty(t, round.Created)
	assert.Equal(t, int64(1), round.Absorbed)
	assert.Contains(t, attachedNames(t, pool), "pgpart_test_tbl_default",
		"detached orphan default must be re-attached even when nothing is missing")
	var n int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM pgpart_test_tbl_2021_04 WHERE k = 7`).Scan(&n))
	assert.Equal(t, 1, n, "row from the detached default must land in its month partition")
}

func TestMaintain_AbsorbFailureRollsBackDetach(t *testing.T) {
	pool := partTestDB(t)
	ctx := context.Background()
	tbl := &Table{Pool: pool, Parent: "pgpart_test_tbl", RetentionMonths: 12}

	_, err := tbl.EnsureForward(ctx, day(2020, 9, 15))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `CREATE TABLE pgpart_test_tbl_default PARTITION OF pgpart_test_tbl DEFAULT`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO pgpart_test_tbl (k, created_at) VALUES (9, $1)`, day(2021, 1, 10))
	require.NoError(t, err)

	_, err = pool.Exec(ctx, `
		CREATE OR REPLACE FUNCTION pgpart_test_reject() RETURNS trigger AS $$
		BEGIN
			IF NEW.k = 9 THEN RAISE EXCEPTION 'pgpart test reject'; END IF;
			RETURN NEW;
		END $$ LANGUAGE plpgsql`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		CREATE TRIGGER pgpart_test_reject_trg BEFORE INSERT ON pgpart_test_tbl
		FOR EACH ROW EXECUTE FUNCTION pgpart_test_reject()`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DROP TABLE IF EXISTS pgpart_test_tbl CASCADE`)
		_, _ = pool.Exec(context.Background(), `DROP FUNCTION IF EXISTS pgpart_test_reject()`)
	})

	_, err = tbl.Maintain(ctx, day(2021, 3, 15))
	require.Error(t, err, "absorption failure must be surfaced")
	assert.Contains(t, err.Error(), "pgpart test reject")

	assert.Contains(t, attachedNames(t, pool), "pgpart_test_tbl_default",
		"failed absorption must roll back the DETACH (default stays attached)")
	var n int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM pgpart_test_tbl_default WHERE k = 9`).Scan(&n))
	assert.Equal(t, 1, n, "unabsorbed row must remain in the attached default")
}
