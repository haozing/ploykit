package pg

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubTx struct{ pgx.Tx }

type recordingBeginner struct{ begins atomic.Int32 }

func (b *recordingBeginner) Begin(context.Context) (pgx.Tx, error) {
	b.begins.Add(1)
	return nil, errors.New("recordingBeginner: Begin 不应被到达（守卫必须先拒）")
}

func TestWithTenantRejectsPlainTxScope(t *testing.T) {
	b := &recordingBeginner{}
	ctx := context.WithValue(context.Background(), txKey{}, &txScope{owner: b, tx: stubTx{}})
	err := WithTenant(ctx, b, Identity{WorkspaceID: uuid.New(), UserID: uuid.New()},
		func(context.Context, pgx.Tx) error { return nil })
	require.Error(t, err, "Within 事务内调 WithTenant 应被拒绝（P2-4）")
	assert.Contains(t, err.Error(), "inside an existing transaction")
	assert.Zero(t, b.begins.Load(), "守卫必须在 Begin 之前拒绝——跨连接第二事务是半提交+死锁源")
}

func TestWithServiceRejectsPlainTxScope(t *testing.T) {
	b := &recordingBeginner{}
	ctx := context.WithValue(context.Background(), txKey{}, &txScope{owner: b, tx: stubTx{}})
	err := WithService(ctx, b, func(context.Context, pgx.Tx) error { return nil })
	require.Error(t, err, "Within 事务内调 WithService 应被拒绝（P2-4）")
	assert.Contains(t, err.Error(), "inside an existing transaction")
	assert.Zero(t, b.begins.Load(), "守卫必须在 Begin 之前拒绝")
}

func TestReadInsideTxReusesTx(t *testing.T) {
	tx := stubTx{}
	d := &DB{primary: &pgxpool.Pool{}, breaker: newBreaker()}
	ctx := context.WithValue(context.Background(), txKey{}, &txScope{owner: d, tx: tx})
	var got DBTX
	require.NoError(t, d.Read(ctx, func(_ context.Context, q DBTX) error { got = q; return nil }))
	assert.Equal(t, DBTX(tx), got, "事务内 Read 必须复用当前事务而非直落池/副本")
}

// Ambient transactions are bound to their owning DB (or bare pool): another DB
// in the same process must not see or reuse them.
func TestTxScopeOwnedPerDB(t *testing.T) {
	dbA := &DB{}
	dbB := &DB{}
	tx := stubTx{}

	ctxA := withTxScope(context.Background(), dbA, tx)
	got, ok := dbA.txInContext(ctxA)
	require.True(t, ok)
	assert.Equal(t, DBTX(tx), got)
	_, ok = dbB.txInContext(ctxA)
	require.False(t, ok, "another DB must not reuse dbA's ambient transaction")
	_, ok = dbA.txInContext(context.Background())
	require.False(t, ok)

	// A bare pool passed as Beginner owns the scope for any *DB wrapping it.
	pool := &pgxpool.Pool{}
	dbC := &DB{primary: pool}
	ctxPool := withTxScope(context.Background(), pool, tx)
	_, ok = dbC.txInContext(ctxPool)
	require.True(t, ok, "a *DB wrapping the same pool sees the ambient transaction")
}

// The tenant nesting guards only reject nesting on the same physical DB; a
// different DB is an independent transaction.
func TestTenantNestingGuardsArePerDB(t *testing.T) {
	dbA := &DB{}
	ctx := withTenantScope(context.Background(), dbA, Identity{WorkspaceID: uuid.New(), UserID: uuid.New()})
	inner := Identity{WorkspaceID: uuid.New(), UserID: uuid.New()}

	err := WithTenant(ctx, dbA, inner, func(context.Context, pgx.Tx) error { return nil })
	require.Error(t, err, "same-DB nested WithTenant must be rejected")
	assert.Contains(t, err.Error(), "nested")

	b := &recordingBeginner{}
	err = WithTenant(ctx, b, inner, func(context.Context, pgx.Tx) error { return nil })
	require.Error(t, err, "the call must reach db.Begin on the other DB, not be rejected as nested")
	assert.Equal(t, int32(1), b.begins.Load(), "cross-DB WithTenant must proceed to Begin")
	assert.NotContains(t, err.Error(), "nested")
}

func TestDBBeginInsideWithinUsesSavepointDB(t *testing.T) {
	db := testDB(t)
	ensureUOWProbeTable(t, db)
	ctx := context.Background()

	require.NoError(t, db.Within(ctx, func(ctx context.Context) error {
		var pid1 int
		if err := db.Tx(ctx).QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid1); err != nil {
			return err
		}
		nested, err := db.Begin(ctx)
		if err != nil {
			return err
		}
		var pid2 int
		if err := nested.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid2); err != nil {
			return err
		}
		require.Equal(t, pid1, pid2, "DB.Begin inside Within must stay on the ambient connection")
		if _, err := nested.Exec(ctx, `INSERT INTO pg_uow_probe (v) VALUES ('nested-begin')`); err != nil {
			return err
		}
		if err := nested.Rollback(ctx); err != nil {
			return err
		}
		_, err = db.Tx(ctx).Exec(ctx, `INSERT INTO pg_uow_probe (v) VALUES ('outer-begin')`)
		return err
	}))

	var nestedCount, outerCount int
	require.NoError(t, db.Tx(ctx).QueryRow(ctx, `SELECT count(*) FROM pg_uow_probe WHERE v='nested-begin'`).Scan(&nestedCount))
	require.Zero(t, nestedCount, "nested Begin rollback must not commit")
	require.NoError(t, db.Tx(ctx).QueryRow(ctx, `SELECT count(*) FROM pg_uow_probe WHERE v='outer-begin'`).Scan(&outerCount))
	require.Equal(t, 1, outerCount, "outer transaction survives the nested rollback")
}

func TestTxScopePerDBIsolationDB(t *testing.T) {
	db1 := testDB(t)
	dsn := os.Getenv("TEST_DATABASE_URL")
	require.NotEmpty(t, dsn)
	ctx := context.Background()
	db2, err := Connect(ctx, dsn, Options{})
	require.NoError(t, err)
	t.Cleanup(db2.Close)

	err = db1.Within(ctx, func(ctx1 context.Context) error {
		var pid1 int
		if err := db1.Tx(ctx1).QueryRow(ctx1, `SELECT pg_backend_pid()`).Scan(&pid1); err != nil {
			return err
		}
		if err := db2.Within(ctx1, func(ctx2 context.Context) error {
			var pid2 int
			if err := db2.Tx(ctx2).QueryRow(ctx2, `SELECT pg_backend_pid()`).Scan(&pid2); err != nil {
				return err
			}
			require.NotEqual(t, pid1, pid2, "a different DB must open its own transaction, not reuse db1's")
			return nil
		}); err != nil {
			return err
		}
		var pidAfter int
		if err := db1.Tx(ctx1).QueryRow(ctx1, `SELECT pg_backend_pid()`).Scan(&pidAfter); err != nil {
			return err
		}
		require.Equal(t, pid1, pidAfter, "inner cross-DB scope must not disturb the outer DB's ambient tx")
		return nil
	})
	require.NoError(t, err)
}

type wdFake struct {
	probeErr error
	pingErr  error
	statVal  wdStat
	probes   int
	resets   int
	exits    int
}

func (f *wdFake) harness() *wdHarness {
	return &wdHarness{
		probe: func() error { f.probes++; return f.probeErr },
		ping:  func() error { return f.pingErr },
		stat:  func() wdStat { return f.statVal },
		reset: func() { f.resets++ },
		exit:  func() { f.exits++ },
	}
}

func TestWatchdogTickMatrix(t *testing.T) {
	t.Run("合法满载_饱和且有周转_不计wedge不Reset", func(t *testing.T) {
		f := &wdFake{pingErr: errors.New("acquire timeout"), statVal: wdStat{acquired: 4, idle: 0, max: 4, emptyAcquires: 10}}
		h := f.harness()
		h.tick(false)
		assert.Equal(t, 0, f.resets, "满载不 Reset（回收不到 idle 只会打断在途查询）")
		assert.Equal(t, 0, h.wedges, "满载不计 wedge")

		f.statVal.emptyAcquires = 25
		h.tick(true)
		f.statVal.emptyAcquires = 40
		h.tick(true)
		assert.Equal(t, 0, f.resets)
		assert.Equal(t, 0, f.exits, "持续满载不得触发 ExitOnWedge 误杀（P2-5 主场景）")
	})

	t.Run("饱和但无周转_判楔死_计数加Reset", func(t *testing.T) {

		f := &wdFake{statVal: wdStat{acquired: 4, idle: 0, max: 4, emptyAcquires: 10}}
		h := f.harness()
		h.tick(false)
		f.pingErr = errors.New("acquire timeout")
		h.tick(false)
		assert.Equal(t, 1, h.wedges, "饱和+周转冻结 = 楔死")
		assert.Equal(t, 1, f.resets)
		assert.Equal(t, int64(10), h.lastEmptyAcq, "周转基线须更新（下轮比较依据）")
	})

	t.Run("未饱和的Ping失败_仍判楔死", func(t *testing.T) {

		f := &wdFake{pingErr: errors.New("conn refused"), statVal: wdStat{acquired: 2, idle: 0, max: 4, emptyAcquires: 10}}
		h := f.harness()
		h.tick(false)
		assert.Equal(t, 1, h.wedges)
		assert.Equal(t, 1, f.resets)
	})

	t.Run("连续wedgeThreshold轮且ExitOnWedge_退出恰好一次", func(t *testing.T) {
		f := &wdFake{statVal: wdStat{acquired: 4, idle: 0, max: 4, emptyAcquires: 10}}
		h := f.harness()
		h.tick(false)
		f.pingErr = errors.New("acquire timeout")
		for i := 0; i < 3; i++ {
			h.tick(true)
		}
		assert.Equal(t, 3, f.resets)
		assert.Equal(t, 1, f.exits, "连续 3 轮楔死 + ExitOnWedge → 退出")
		h.tick(true)
		assert.Equal(t, 1, f.exits)
	})

	t.Run("wedge未达阈值_ExitOnWedge不触发", func(t *testing.T) {
		f := &wdFake{statVal: wdStat{acquired: 4, idle: 0, max: 4, emptyAcquires: 10}}
		h := f.harness()
		h.tick(false)
		f.pingErr = errors.New("acquire timeout")
		h.tick(true)
		h.tick(true)
		assert.Equal(t, 2, h.wedges)
		assert.Equal(t, 0, f.exits)
	})

	t.Run("健康tick清零计数", func(t *testing.T) {
		f := &wdFake{statVal: wdStat{acquired: 4, idle: 0, max: 4, emptyAcquires: 10}}
		h := f.harness()
		h.tick(false)
		f.pingErr = errors.New("acquire timeout")
		h.tick(false)
		h.tick(false)
		f.pingErr = nil
		h.tick(true)
		assert.Equal(t, 0, h.wedges, "健康 tick 清零连续计数")
		h.tick(true)
		h.tick(true)
		assert.Equal(t, 0, f.exits, "2+健康穿插后不再连续，不得退出")
	})

	t.Run("DB不可达_Reset且计数清零", func(t *testing.T) {
		f := &wdFake{
			pingErr:  errors.New("dial tcp: refuse"),
			probeErr: errors.New("dial tcp: refuse"),
			statVal:  wdStat{acquired: 2, idle: 1, max: 4, emptyAcquires: 10},
		}
		h := f.harness()
		h.wedges = 2
		h.tick(true)
		assert.Equal(t, 1, f.resets, "DB 不可达 → Reset 清理池内半开连接")
		assert.Equal(t, 0, h.wedges, "不可达与楔死是不同故障，计数不串联")
		assert.Equal(t, 0, f.exits)
		assert.Equal(t, 1, f.probes, "Ping 失败后做一次池外诊断")
	})

	t.Run("健康_Ping成功不问诊不探针", func(t *testing.T) {
		f := &wdFake{statVal: wdStat{acquired: 2, idle: 1, max: 4, emptyAcquires: 10}}
		h := f.harness()
		h.tick(true)
		assert.Equal(t, 0, f.probes, "健康池不得做池外新连接")
		assert.Equal(t, 0, f.resets)
		assert.Equal(t, 0, h.wedges)
	})

	t.Run("池已关闭_不判楔死不Reset不探针", func(t *testing.T) {
		f := &wdFake{pingErr: errors.New("closed pool"), statVal: wdStat{acquired: 4, idle: 0, max: 4, emptyAcquires: 10}}
		h := f.harness()
		h.wedges = 2
		h.tick(true)
		assert.Equal(t, 0, f.probes)
		assert.Equal(t, 0, f.resets)
		assert.Equal(t, 0, f.exits, "closed pool must not trigger ExitOnWedge")
		assert.Equal(t, 2, h.wedges, "closed pool is not a business-code wedge")
	})

	t.Run("探针被服务器拒绝_53300不Reset不判楔死", func(t *testing.T) {
		f := &wdFake{
			pingErr:  errors.New("acquire timeout"),
			probeErr: &pgconn.PgError{Code: "53300", Message: "too many connections"},
			statVal:  wdStat{acquired: 2, idle: 1, max: 4, emptyAcquires: 10},
		}
		h := f.harness()
		h.tick(true)
		assert.Equal(t, 1, f.probes)
		assert.Equal(t, 0, f.resets, "服务器能应答时 Reset 只会杀掉健康空闲连接、放大连接风暴")
		assert.Equal(t, 0, h.wedges)
		assert.Equal(t, 0, f.exits)
	})

	t.Run("慢泄漏权衡_周转归零后仍被计wedge", func(t *testing.T) {

		f := &wdFake{pingErr: errors.New("acquire timeout"), statVal: wdStat{acquired: 4, idle: 0, max: 4, emptyAcquires: 10}}
		h := f.harness()
		f.statVal.emptyAcquires = 11
		h.tick(true)
		assert.Equal(t, 0, h.wedges, "慢泄漏窗口内暂判满载（知情权衡）")
		h.tick(true)
		assert.Equal(t, 1, h.wedges, "周转归零 → 判楔死")
	})
}

func TestWatchdogLoopStopsAndNeverProbesHealthyPool(t *testing.T) {
	var mu sync.Mutex
	ticks, probes := 0, 0
	h := &wdHarness{
		ping: func() error {
			mu.Lock()
			ticks++
			mu.Unlock()
			return nil
		},
		probe: func() error {
			mu.Lock()
			probes++
			mu.Unlock()
			return nil
		},
		stat:  func() wdStat { return wdStat{} },
		reset: func() { t.Error("healthy pool must not be reset") },
		exit:  func() { t.Error("watchdog must not exit") },
	}
	stop := startWatchdogLoop(2*time.Millisecond, h, true)
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return ticks >= 2
	}, time.Second, time.Millisecond, "watchdog should tick before stop")

	stop()
	mu.Lock()
	frozenTicks, frozenProbes := ticks, probes
	mu.Unlock()
	time.Sleep(25 * time.Millisecond)
	mu.Lock()
	afterTicks, afterProbes := ticks, probes
	mu.Unlock()
	require.Equal(t, frozenTicks, afterTicks, "no ticks may run after stop returns")
	require.Equal(t, frozenProbes, afterProbes)
	require.Zero(t, afterProbes, "a healthy ping must never trigger an out-of-pool probe")
	stop() // idempotent
}

func TestDBCloseStopsWatchdogs(t *testing.T) {
	oldStart := watchdogStart
	var started, stopped atomic.Int32
	watchdogStart = func(*pgxpool.Pool, bool) func() {
		started.Add(1)
		return func() { stopped.Add(1) }
	}
	defer func() { watchdogStart = oldStart }()

	d := &DB{}
	d.watchPool(&pgxpool.Pool{}, Options{})
	d.watchPool(&pgxpool.Pool{}, Options{})
	require.Equal(t, int32(2), started.Load())
	d.Close()
	require.Equal(t, int32(2), stopped.Load(), "Close must stop every registered watchdog")
	d.Close()
	require.Equal(t, int32(2), stopped.Load(), "Close is idempotent and stops each watchdog once")
}

func TestReplicaRetryCloseRaceNoPoolLeak_UTPG17(t *testing.T) {
	oldEvery := replicaRetryEvery
	replicaRetryEvery = time.Millisecond
	defer func() { replicaRetryEvery = oldEvery }()

	// A closable pool (lazy, no connection attempt).
	pool, err := pgxpool.New(context.Background(), "postgres://127.0.0.1:1/none?sslmode=disable")
	require.NoError(t, err)

	started := make(chan struct{})
	release := make(chan struct{})
	d := &DB{breaker: newBreaker()}
	d.replicaDial = func(context.Context, string, Options) (*pgxpool.Pool, error) {
		close(started)
		<-release // ignore ctx cancellation to hit the post-dial closed check
		return pool, nil
	}
	off := false
	startReplicaRetry(d, Options{ReplicaDSN: "fake://unused", SelfHeal: &off})
	<-started

	closed := make(chan struct{})
	go func() {
		d.Close()
		close(closed)
	}()
	require.Eventually(t, func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.closed
	}, time.Second, time.Millisecond, "Close marks the DB closed")
	close(release)
	<-closed

	require.Nil(t, d.replica.Load(), "a pool dialed while Close is in progress must not be published")
	pingCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	require.Error(t, pool.Ping(pingCtx), "the orphaned pool must be closed")
}

func TestWithinWithTenantInteractionDB(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	err := db.Within(ctx, func(ctx context.Context) error {
		return WithTenant(ctx, db, Identity{WorkspaceID: uuid.New(), UserID: uuid.New()},
			func(context.Context, pgx.Tx) error { return nil })
	})
	require.Error(t, err, "Within 内的 WithTenant 必须被拒绝（P2-4 端到端）")
	assert.Contains(t, err.Error(), "inside an existing transaction")

	require.NoError(t, db.Within(ctx, func(ctx context.Context) error {
		_, err := db.Tx(ctx).Exec(ctx, `SELECT 1`)
		return err
	}))
}

func TestReadInsideWithTenantSeesGUCDB(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	id := Identity{WorkspaceID: uuid.New(), UserID: uuid.New()}
	var got string

	require.NoError(t, WithTenant(ctx, db, id, func(ctx context.Context, tx pgx.Tx) error {
		return db.Read(ctx, func(ctx context.Context, q DBTX) error {
			return q.QueryRow(ctx, `SELECT current_setting('`+gucWorkspaceID+`', true)`).Scan(&got)
		})
	}), "事务内 Read 应复用事务而非直落池（直落池时 GUC 丢失、RLS fail-closed 0 行）")
	assert.Equal(t, id.WorkspaceID.String(), got, "Read 在租户事务内必须看得见 GUC")
}
