package pg

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

func TestAsNotFound_UTPG02(t *testing.T) {
	fk := &pgconn.PgError{Code: "23503", Message: "foreign key violation"}
	got := AsNotFound(fk, "row referenced elsewhere")
	var we *webx.Error
	if !errors.As(got, &we) || we.Status != 404 || we.Code != webx.CodeNotFound || we.Message != "row referenced elsewhere" {
		t.Errorf("23503 应映射为 404 *webx.Error, got %v", got)
	}

	wrapped := fmt.Errorf("insert: %w", fk)
	if got := AsNotFound(wrapped, "missing"); !errors.As(got, &we) || we.Status != 404 {
		t.Errorf("wrapped 23503 也应映射为 404, got %v", got)
	}

	unique := &pgconn.PgError{Code: "23505"}
	if got := AsNotFound(unique, "x"); !errors.As(got, new(*pgconn.PgError)) {
		t.Errorf("非 23503 应透传原始 pg 错误, got %v", got)
	}

	plain := errors.New("boom")
	if got := AsNotFound(plain, "x"); !errors.Is(got, plain) {
		t.Errorf("普通错误应透传, got %v", got)
	}

	if got := AsNotFound(nil, "x"); got != nil {
		t.Errorf("nil 应透传, got %v", got)
	}
}

func TestIsUniqueViolation(t *testing.T) {
	fk := &pgconn.PgError{Code: "23503"}
	if IsUniqueViolation(fk, "") {
		t.Error("23503 不是唯一冲突")
	}
	dup := &pgconn.PgError{Code: "23505", ConstraintName: "task_ws_idem_key"}
	if !IsUniqueViolation(dup, "") {
		t.Error("23505 且不带约束过滤应命中")
	}
	if !IsUniqueViolation(dup, "task_ws_idem_key") {
		t.Error("约束名精确匹配应命中")
	}
	if IsUniqueViolation(dup, "task_ws_number_key") {
		t.Error("约束名不匹配不应命中")
	}
	wrapped := fmt.Errorf("insert task: %w", dup)
	if !IsUniqueViolation(wrapped, "task_ws_idem_key") {
		t.Error("wrapped 23505 应经 errors.As 命中")
	}
	if IsUniqueViolation(nil, "") || IsUniqueViolation(errors.New("boom"), "") {
		t.Error("nil 与普通错误应恒 false")
	}
}

func TestAsDuplicate(t *testing.T) {
	sentinel := errors.New("duplicate resource")
	dup := &pgconn.PgError{Code: "23505"}
	if got := AsDuplicate(dup, sentinel); !errors.Is(got, sentinel) {
		t.Errorf("23505 应翻译为调用方语义错误, got %v", got)
	}
	plain := errors.New("boom")
	if got := AsDuplicate(plain, sentinel); !errors.Is(got, plain) {
		t.Errorf("非 23505 应原样透传, got %v", got)
	}
	if got := AsDuplicate(nil, sentinel); got != nil {
		t.Errorf("nil 应透传, got %v", got)
	}
}

func TestBreaker_UTPG03(t *testing.T) {
	now := time.Unix(1700000000, 0)
	clock := now
	b := breaker{openFor: time.Minute, now: func() time.Time { return clock }}

	if ok, _ := b.Allow(); !ok {
		t.Fatal("初始应放行")
	}
	b.Trip()
	if ok, _ := b.Allow(); ok {
		t.Fatal("Trip 后应拒绝")
	}

	clock = now.Add(30 * time.Second)
	if ok, _ := b.Allow(); ok {
		t.Fatal("冷却未到应仍拒绝")
	}

	clock = now.Add(time.Minute)
	if ok, _ := b.Allow(); !ok {
		t.Fatal("冷却过期应放行")
	}

	clock = now
	b.Trip()
	b.reset()
	if ok, _ := b.Allow(); !ok {
		t.Fatal("reset 应复位熔断")
	}
}

func TestDialWithRetryFailures_UTPG07(t *testing.T) {
	_, err := dialWithRetry(context.Background(), "://bad", Options{ConnectTimeout: time.Second})
	require.Error(t, err)
	require.Contains(t, err.Error(), "parse dsn")

	start := time.Now()
	_, err = dialWithRetry(context.Background(), "postgres://pk:pk@127.0.0.1:1/none",
		Options{StartupTimeout: 300 * time.Millisecond, ConnectTimeout: 200 * time.Millisecond})
	require.Error(t, err)
	require.Contains(t, err.Error(), "startup budget exhausted")
	require.Less(t, time.Since(start), 900*time.Millisecond,
		"退避睡眠必须被剩余 startup budget 截断（旧实现会睡满 1.0-1.5s）")
}

func TestJitter_UTPG04(t *testing.T) {
	base := time.Second
	for i := 0; i < 200; i++ {
		got := jitter(base)
		if got < base || got > base+base/2 {
			t.Fatalf("jitter(%v)=%v 越界 [%v, %v]", base, got, base, base+base/2)
		}
	}
	if jitter(0) != 0 {
		t.Error("jitter(0) 应为 0")
	}
}

type logSink struct {
	mu   sync.Mutex
	msgs []string
}

func (l *logSink) Enabled(context.Context, slog.Level) bool { return true }

func (l *logSink) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.msgs = append(l.msgs, r.Message)
	return nil
}

func (l *logSink) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *logSink) WithGroup(string) slog.Handler      { return l }

func (l *logSink) contains(sub string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, m := range l.msgs {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}

func (l *logSink) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, len(l.msgs))
	copy(out, l.msgs)
	return out
}

type fakeNetErr struct{}

func (fakeNetErr) Error() string   { return "fake transient connect failure" }
func (fakeNetErr) Timeout() bool   { return true }
func (fakeNetErr) Temporary() bool { return true }

func TestIsConnectTransientCtxExclusion_UTPG08(t *testing.T) {

	require.False(t, isDialRetryable(context.Canceled))
	require.False(t, isDialRetryable(context.DeadlineExceeded))
	require.False(t, isDialRetryable(fmt.Errorf("query aborted: %w", context.Canceled)))
	require.False(t, isDialRetryable(fmt.Errorf("query aborted: %w", context.DeadlineExceeded)))

	require.True(t, isDialRetryable(&pgconn.ConnectError{}))
	require.True(t, isDialRetryable(fakeNetErr{}))
	require.True(t, isDialRetryable(os.ErrDeadlineExceeded))

	require.False(t, isDialRetryable(nil))
	require.False(t, isDialRetryable(errors.New("forced")))

	// Replica-failure classification excludes caller context errors, even when
	// pgx wrapped them in a transport ConnectError: a canceled dial is not a
	// broken replica.
	require.False(t, isReplicaConnFailure(context.Canceled))
	require.False(t, isReplicaConnFailure(context.DeadlineExceeded))
	require.False(t, isReplicaConnFailure(fmt.Errorf("query aborted: %w", context.Canceled)))
	require.False(t, isReplicaConnFailure(fmt.Errorf("query aborted: %w", context.DeadlineExceeded)))
	require.False(t, isReplicaConnFailure(nil))
	require.False(t, isReplicaConnFailure(errors.New("forced")))
}

// A real pgconn.ConnectError wrapping context.Canceled (produced by a dial
// canceled through the caller's context) must not be treated as a replica
// transport failure.
func TestReplicaConnFailureCanceledDial_UTPG08B(t *testing.T) {
	cfg, err := pgconn.ParseConfig("postgres://u:p@127.0.0.1:1/db?sslmode=disable")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cfg.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	_, err = pgconn.ConnectConfig(ctx, cfg)
	require.Error(t, err)
	var connectErr *pgconn.ConnectError
	require.ErrorAs(t, err, &connectErr)
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, isReplicaConnFailure(err), "ConnectError wrapping context.Canceled must not trip the breaker")
}

// 永久性服务端错误必须 fail-fast：重试不会自愈，只会把 50ms 的失败拖成
// startup-timeout（risk-engine 实测：库不存在时进程静默挂 3 分钟）。
func TestIsConnectTransientPermanentSQLState_UTPG09(t *testing.T) {
	// 3D000 invalid_catalog_name（库不存在）
	require.False(t, isDialRetryable(&pgconn.PgError{Code: "3D000", Message: "database \"x\" does not exist"}))
	// 28P01 invalid_password（认证失败）
	require.False(t, isDialRetryable(&pgconn.PgError{Code: "28P01", Message: "password authentication failed"}))
	// 42501 insufficient_privilege
	require.False(t, isDialRetryable(&pgconn.PgError{Code: "42501", Message: "permission denied"}))
	// 纯运输层 ConnectError（无 PgError）仍按瞬时处理
	require.True(t, isDialRetryable(fmt.Errorf("failed to connect: %w", &pgconn.ConnectError{})))

	// 服务端启动中 / 连接数满 → 值得重试
	require.True(t, isDialRetryable(&pgconn.PgError{Code: "57P03", Message: "the database system is starting up"}))
	require.True(t, isDialRetryable(&pgconn.PgError{Code: "53300", Message: "too many connections"}))
}

func TestIsTransientSQLState_UTPG10(t *testing.T) {
	for _, code := range []string{"53300", "57P03", "08006", "08003", "08000"} {
		require.True(t, isDialTransientSQLState(code), code)
	}
	// 08P01 protocol_violation 是编程错误，重试无意义；40001/40P01 是事务级错误，
	// 不会出现在连接握手阶段，不得作为拨号重试或副本连接故障的判据。
	for _, code := range []string{"3D000", "28P01", "42501", "08P01", "40001", "40P01", ""} {
		require.False(t, isDialTransientSQLState(code), code)
	}

	require.True(t, isReplicaConnFailure(&pgconn.PgError{Code: "08006"}))
	for _, code := range []string{"40001", "40P01", "08P01", "42601", ""} {
		require.False(t, isReplicaConnFailure(&pgconn.PgError{Code: code}), code)
	}
}

func TestBreakerHalfOpenConcurrentSingleProbe_UTPG09(t *testing.T) {
	base := time.Unix(1780000000, 0)
	now := base
	b := &breaker{openFor: time.Minute, now: func() time.Time { return now }}
	b.Trip()
	now = now.Add(time.Minute)

	var passed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, _ := b.Allow(); ok {
				passed.Add(1)
			}
		}()
	}
	wg.Wait()
	require.Equal(t, int32(1), passed.Load(), "半开并发恰好放行一个探测者")
}

func TestBreakerGenerationProtection(t *testing.T) {
	base := time.Unix(1780000000, 0)
	now := base
	b := &breaker{openFor: 2 * time.Second, now: func() time.Time { return now }}

	t.Run("stale closed-state success cannot close a newer probe", func(t *testing.T) {
		ok, t0 := b.Allow()
		require.True(t, ok)
		require.Zero(t, t0, "closed-state callers are not probes")

		b.Trip()
		now = now.Add(2 * time.Second)
		ok, probe := b.Allow()
		require.True(t, ok)
		require.NotZero(t, probe)

		b.finishProbe(t0, true)
		if ok, _ := b.Allow(); ok {
			t.Fatal("a late ordinary success must not release the new probe slot")
		}
		b.release(t0)
		if ok, _ := b.Allow(); ok {
			t.Fatal("a late ordinary release must not clear probing")
		}

		b.finishProbe(probe, true)
		if ok, _ := b.Allow(); !ok {
			t.Fatal("probe success closes the breaker")
		}
	})

	t.Run("stale probe result cannot clear a newer generation's reservation", func(t *testing.T) {
		b.Trip()
		now = now.Add(2 * time.Second)
		ok, t1 := b.Allow()
		require.True(t, ok)
		require.NotZero(t, t1)

		b.Trip() // a concurrent failure reopens and bumps the generation
		now = now.Add(2 * time.Second)
		ok, t2 := b.Allow()
		require.True(t, ok)
		require.NotZero(t, t2)
		require.NotEqual(t, t1, t2)

		b.finishProbe(t1, true)
		if ok, _ := b.Allow(); ok {
			t.Fatal("stale probe success must not release the newer probe slot")
		}
		b.finishProbe(t2, true)
		if ok, _ := b.Allow(); !ok {
			t.Fatal("current probe success should close the breaker")
		}
	})
}

func TestReadHalfOpenOthersFallBackToPrimary_UTPG10(t *testing.T) {
	base := time.Unix(1780000000, 0)
	now := base
	primaryMark := &pgxpool.Pool{}
	replicaMark := &pgxpool.Pool{}
	d := &DB{primary: primaryMark, breaker: breaker{openFor: time.Minute, now: func() time.Time { return now }}}
	d.replica.Store(replicaMark)

	d.breaker.Trip()
	now = now.Add(time.Minute)

	inReplica := make(chan struct{}, 1)
	releaseProbe := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(releaseProbe) }) }
	t.Cleanup(unblock)

	var replicaCalls, primaryCalls atomic.Int32
	fn := func(_ context.Context, q DBTX) error {
		if q == DBTX(replicaMark) {
			replicaCalls.Add(1)
			inReplica <- struct{}{}
			<-releaseProbe
			return fakeNetErr{}
		}
		primaryCalls.Add(1)
		return nil
	}

	probeDone := make(chan error, 1)
	go func() { probeDone <- d.Read(context.Background(), fn) }()
	<-inReplica

	require.NoError(t, d.Read(context.Background(), fn))
	require.Equal(t, int32(1), replicaCalls.Load(), "半开窗口只放一个探测，其余并发不得再碰副本")
	require.Equal(t, int32(1), primaryCalls.Load())

	unblock()
	require.NoError(t, <-probeDone, "探测失败 → 探测者回落主库成功")
	require.Equal(t, int32(1), replicaCalls.Load())
	require.Equal(t, int32(2), primaryCalls.Load(), "探测者在主库重放整个 fn（契约见 Read 注释）")
	if ok, _ := d.breaker.Allow(); ok {
		t.Fatal("探测失败才 re-Trip（PG2①）")
	}
}

func TestReadCtxErrNoTripNoReplay_UTPG11(t *testing.T) {
	base := time.Unix(1780000000, 0)
	now := base
	d := &DB{primary: &pgxpool.Pool{}, breaker: breaker{openFor: time.Minute, now: func() time.Time { return now }}}
	d.replica.Store(&pgxpool.Pool{})
	d.breaker.Trip()
	now = now.Add(time.Minute)

	for _, ctxErr := range []error{context.Canceled, context.DeadlineExceeded} {
		calls := 0
		err := d.Read(context.Background(), func(_ context.Context, q DBTX) error {
			calls++
			return fmt.Errorf("query aborted: %w", ctxErr)
		})
		require.ErrorIs(t, err, ctxErr, "调用方 ctx 错误原样返回")
		require.Equal(t, 1, calls, "ctx 错误不得在主库重放 fn（同一 ctx 重放必然同样失败）")

		ok, ticket := d.breaker.Allow()
		require.True(t, ok, "ctx 取消不得 Trip；本 Allow 即下一个探测者")
		d.breaker.release(ticket)
	}
}

// A canceled caller context can surface wrapped in *pgconn.ConnectError (the
// replica pool dialing a fresh connection with the request context). Read must
// check ctx.Err()/ctx errors before classifying it as a replica failure: no
// trip, no replay on the dead context.
func TestReadCanceledCtxNoTripNoReplay_UTPG11B(t *testing.T) {
	base := time.Unix(1780000000, 0)
	now := base
	d := &DB{primary: &pgxpool.Pool{}, breaker: breaker{openFor: time.Minute, now: func() time.Time { return now }}}
	d.replica.Store(&pgxpool.Pool{})
	d.breaker.Trip()
	now = now.Add(time.Minute)

	cfg, err := pgconn.ParseConfig("postgres://u:p@127.0.0.1:1/db?sslmode=disable")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cfg.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	_, dialectErr := pgconn.ConnectConfig(ctx, cfg)
	require.Error(t, dialectErr)
	var connectErr *pgconn.ConnectError
	require.ErrorAs(t, dialectErr, &connectErr)

	calls := 0
	err = d.Read(ctx, func(_ context.Context, q DBTX) error {
		calls++
		return dialectErr
	})
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 1, calls, "ctx 取消不得在主库重放 fn")
	ok, ticket := d.breaker.Allow()
	require.True(t, ok, "ctx 取消不得 Trip 熔断器")
	d.breaker.release(ticket)
}

func TestReadNonTransientClosesNoReplay_UTPG12(t *testing.T) {
	base := time.Unix(1780000000, 0)
	now := base
	d := &DB{primary: &pgxpool.Pool{}, breaker: breaker{openFor: time.Minute, now: func() time.Time { return now }}}
	d.replica.Store(&pgxpool.Pool{})
	d.breaker.Trip()
	now = now.Add(time.Minute)

	sqlErr := errors.New("42601 syntax error")
	calls := 0
	err := d.Read(context.Background(), func(_ context.Context, q DBTX) error {
		calls++
		return sqlErr
	})
	require.ErrorIs(t, err, sqlErr)
	require.Equal(t, 1, calls, "非连接类错误不重放（主库上同样失败，重放无意义）")
	if ok, _ := d.breaker.Allow(); !ok {
		t.Fatal("server-answered error should close the half-open probe")
	}
	if ok, _ := d.breaker.Allow(); !ok {
		t.Fatal("连续两次放行 = 已关闭（半开时第二次会被保留位拦下）")
	}
}

// 40001/40P01 are transaction-level failures from the query on a healthy
// replica connection: they must not open the circuit breaker or replay fn on
// the primary.
func TestReadTransactionLevelSQLStateNoTripNoReplay_UTPG12B(t *testing.T) {
	for _, code := range []string{"40001", "40P01"} {
		t.Run(code, func(t *testing.T) {
			base := time.Unix(1780000000, 0)
			now := base
			d := &DB{primary: &pgxpool.Pool{}, breaker: breaker{openFor: time.Minute, now: func() time.Time { return now }}}
			d.replica.Store(&pgxpool.Pool{})
			d.breaker.Trip()
			now = now.Add(time.Minute)

			sqlErr := &pgconn.PgError{Code: code}
			calls := 0
			err := d.Read(context.Background(), func(_ context.Context, q DBTX) error {
				calls++
				return sqlErr
			})
			require.ErrorIs(t, err, sqlErr)
			require.Equal(t, 1, calls, "事务级错误不得重放 fn")
			if ok, _ := d.breaker.Allow(); !ok {
				t.Fatal("事务级错误不得 Trip 熔断器（副本连接仍健康）")
			}
			if ok, _ := d.breaker.Allow(); !ok {
				t.Fatal("熔断器应已关闭")
			}
		})
	}
}

// G0 entered Read in the closed state; G1 tripped the breaker; G2 became the
// single half-open probe; G0's late success must not clear G2's probe slot.
func TestReadStaleClientCannotClearNewProbe_UTPG12C(t *testing.T) {
	base := time.Unix(1780000000, 0)
	var clockMu sync.Mutex
	now := base
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	setNow := func(t time.Time) {
		clockMu.Lock()
		now = t
		clockMu.Unlock()
	}

	primaryMark := &pgxpool.Pool{}
	replicaMark := &pgxpool.Pool{}
	d := &DB{primary: primaryMark, breaker: breaker{openFor: time.Minute, now: getNow}}
	d.replica.Store(replicaMark)

	g0Entered := make(chan struct{})
	g0Release := make(chan struct{})
	g0Done := make(chan error, 1)
	go func() {
		g0Done <- d.Read(context.Background(), func(_ context.Context, q DBTX) error {
			if q != DBTX(replicaMark) {
				return errors.New("G0 must start on the replica")
			}
			close(g0Entered)
			<-g0Release
			return nil
		})
	}()
	<-g0Entered

	// G1: replica failure trips the breaker.
	d.breaker.Trip()
	setNow(base.Add(time.Minute))

	// G2: becomes the single half-open probe and stays in flight.
	g2Entered := make(chan struct{})
	g2Release := make(chan struct{})
	g2Done := make(chan error, 1)
	go func() {
		g2Done <- d.Read(context.Background(), func(_ context.Context, q DBTX) error {
			if q != DBTX(replicaMark) {
				return errors.New("G2 probe must run on the replica")
			}
			close(g2Entered)
			<-g2Release
			return nil
		})
	}()
	<-g2Entered

	// G0 finally returns success (stale generation, ticket 0).
	close(g0Release)
	require.NoError(t, <-g0Done)

	// G3 must still fall back to primary: G2 holds the probe slot.
	primaryCalls := 0
	require.NoError(t, d.Read(context.Background(), func(_ context.Context, q DBTX) error {
		if q == DBTX(replicaMark) {
			t.Error("G3 must not become a second concurrent probe")
		}
		primaryCalls++
		return nil
	}))
	require.Equal(t, 1, primaryCalls)

	close(g2Release)
	require.NoError(t, <-g2Done)
	if ok, _ := d.breaker.Allow(); !ok {
		t.Fatal("probe success should close the breaker")
	}
	if ok, _ := d.breaker.Allow(); !ok {
		t.Fatal("closed breaker must admit all callers")
	}
}

func TestReplicaRetryTakesOver_UTPG13(t *testing.T) {
	oldEvery := replicaRetryEvery
	replicaRetryEvery = 5 * time.Millisecond
	defer func() { replicaRetryEvery = oldEvery }()

	sink := &logSink{}
	oldDefault := slog.Default()
	slog.SetDefault(slog.New(sink))
	defer slog.SetDefault(oldDefault)

	marker := &pgxpool.Pool{}
	var attempts atomic.Int32
	d := &DB{breaker: newBreaker()}
	d.replicaDial = func(context.Context, string, Options) (*pgxpool.Pool, error) {
		if attempts.Add(1) <= 2 {
			return nil, errors.New("replica still down")
		}
		return marker, nil
	}

	off := false
	startReplicaRetry(d, Options{ReplicaDSN: "fake://unused-by-fake-dial", SelfHeal: &off})

	require.Eventually(t, func() bool { return d.replica.Load() == marker },
		3*time.Second, 2*time.Millisecond, "重试成功后接管读流量（replica 换入）")
	require.True(t, sink.contains("pg: replica retry connect failed, still primary-only"),
		"重试失败须留 Warn 信号, got %v", sink.snapshot())
	require.True(t, sink.contains("pg: replica connected after retry, taking over read traffic"),
		"接管成功须留 Info 信号, got %v", sink.snapshot())
}

func TestReplicaRetryStopsOnStop_UTPG14(t *testing.T) {
	oldEvery := replicaRetryEvery
	replicaRetryEvery = 5 * time.Millisecond
	defer func() { replicaRetryEvery = oldEvery }()

	var attempts atomic.Int32
	d := &DB{breaker: newBreaker()}
	d.replicaDial = func(context.Context, string, Options) (*pgxpool.Pool, error) {
		attempts.Add(1)
		return nil, errors.New("down")
	}

	off := false
	startReplicaRetry(d, Options{SelfHeal: &off})
	require.Eventually(t, func() bool { return attempts.Load() >= 2 },
		3*time.Second, 2*time.Millisecond, "停机前重试应在跑")

	d.stopReplicaRetry()
	d.stopReplicaRetry()
	time.Sleep(30 * time.Millisecond)
	frozen := attempts.Load()
	time.Sleep(60 * time.Millisecond)
	require.Equal(t, frozen, attempts.Load(), "停机口关闭后不再重拨")
}

func TestReplicaWatchdogOnRetryTakeover_UTPG15(t *testing.T) {
	oldEvery := replicaRetryEvery
	replicaRetryEvery = 5 * time.Millisecond
	defer func() { replicaRetryEvery = oldEvery }()

	var mu sync.Mutex
	watched := []*pgxpool.Pool{}
	oldStart := watchdogStart
	watchdogStart = func(p *pgxpool.Pool, _ bool) func() {
		mu.Lock()
		watched = append(watched, p)
		mu.Unlock()
		return nil
	}
	defer func() { watchdogStart = oldStart }()

	marker := &pgxpool.Pool{}
	d := &DB{breaker: newBreaker()}
	d.replicaDial = func(context.Context, string, Options) (*pgxpool.Pool, error) {
		return marker, nil
	}
	startReplicaRetry(d, Options{})

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(watched) == 1 && watched[0] == marker
	}, 3*time.Second, 2*time.Millisecond, "重试接管的副本池必须挂看门狗（对齐主池）")

	off := false
	marker2 := &pgxpool.Pool{}
	d2 := &DB{breaker: newBreaker()}
	d2.replicaDial = func(context.Context, string, Options) (*pgxpool.Pool, error) {
		return marker2, nil
	}
	startReplicaRetry(d2, Options{SelfHeal: &off})
	require.Eventually(t, func() bool { return d2.replica.Load() == marker2 },
		3*time.Second, 2*time.Millisecond, "SelfHeal=false 不影响接管本身")
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, watched, 1, "SelfHeal=false 的副本池不得挂看门狗")
}

func TestPoolConfigPoolSizing_UTPG16(t *testing.T) {
	cfg, err := poolConfig("postgres://u:p@127.0.0.1:1/db?sslmode=disable", Options{MaxConns: 7, MinConns: 2})
	require.NoError(t, err)
	require.Equal(t, int32(7), cfg.MaxConns, "MaxConns 应透传 pgxpool.Config")
	require.Equal(t, int32(2), cfg.MinConns, "MinConns 应透传 pgxpool.Config")

	cfg, err = poolConfig("postgres://u:p@127.0.0.1:1/db?sslmode=disable&pool_max_conns=9&pool_min_conns=3", Options{})
	require.NoError(t, err)
	require.Equal(t, int32(9), cfg.MaxConns, "零值 Options 不得覆盖 DSN 的 pool_max_conns")
	require.Equal(t, int32(3), cfg.MinConns, "零值 Options 不得覆盖 DSN 的 pool_min_conns")

	base, err := pgxpool.ParseConfig("postgres://u:p@127.0.0.1:1/db?sslmode=disable")
	require.NoError(t, err)
	cfg, err = poolConfig("postgres://u:p@127.0.0.1:1/db?sslmode=disable", Options{})
	require.NoError(t, err)
	require.Equal(t, base.MaxConns, cfg.MaxConns, "零值 = 库默认")
	require.Equal(t, base.MinConns, cfg.MinConns, "零值 = 库默认")
	require.Equal(t, defaultMaxConnLifetime, cfg.MaxConnLifetime, "未设置时保留框架 keep-alive 默认")
	require.Equal(t, defaultMaxConnIdleTime, cfg.MaxConnIdleTime)
	require.Equal(t, defaultHealthCheckEvery, cfg.HealthCheckPeriod)
	require.Equal(t, defaultConnectTimeout, cfg.ConnConfig.ConnectTimeout, "DSN 未设 connect_timeout 时套用框架默认")
}

func TestPoolConfigDSNPassthrough_UTPG16B(t *testing.T) {
	cfg, err := poolConfig("postgres://u:p@127.0.0.1:1/db?sslmode=disable"+
		"&connect_timeout=7&pool_max_conn_lifetime=2h&pool_max_conn_idle_time=11m&pool_health_check_period=13s", Options{})
	require.NoError(t, err)
	require.Equal(t, 7*time.Second, cfg.ConnConfig.ConnectTimeout, "DSN connect_timeout 不得被零值 Options 覆盖")
	require.Equal(t, 2*time.Hour, cfg.MaxConnLifetime, "DSN pool_max_conn_lifetime 不得被零值 Options 覆盖")
	require.Equal(t, 11*time.Minute, cfg.MaxConnIdleTime, "DSN pool_max_conn_idle_time 不得被零值 Options 覆盖")
	require.Equal(t, 13*time.Second, cfg.HealthCheckPeriod, "DSN pool_health_check_period 不得被零值 Options 覆盖")

	// Explicit Options still win over the DSN.
	cfg, err = poolConfig("postgres://u:p@127.0.0.1:1/db?sslmode=disable"+
		"&connect_timeout=7&pool_max_conn_lifetime=2h&pool_max_conn_idle_time=11m&pool_health_check_period=13s",
		Options{
			ConnectTimeout:   time.Second,
			MaxConnLifetime:  time.Hour,
			MaxConnIdleTime:  time.Minute,
			HealthCheckEvery: 2 * time.Second,
		})
	require.NoError(t, err)
	require.Equal(t, time.Second, cfg.ConnConfig.ConnectTimeout)
	require.Equal(t, time.Hour, cfg.MaxConnLifetime)
	require.Equal(t, time.Minute, cfg.MaxConnIdleTime)
	require.Equal(t, 2*time.Second, cfg.HealthCheckPeriod)
}
