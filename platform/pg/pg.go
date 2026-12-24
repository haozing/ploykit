package pg

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"net"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DBTX is the query surface shared by a pool and a transaction.
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type txKey struct{}

// txScope binds an ambient transaction to the DB (or pool) that owns it. A
// context carrying a scope only satisfies methods on the same physical DB;
// another DB in the same process opens its own transaction instead of silently
// writing through the wrong pool.
type txScope struct {
	owner any
	tx    pgx.Tx
}

func txScopeFromContext(ctx context.Context) (*txScope, bool) {
	scope, ok := ctx.Value(txKey{}).(*txScope)
	return scope, ok && scope != nil
}

func (d *DB) txInContext(ctx context.Context) (pgx.Tx, bool) {
	scope, ok := txScopeFromContext(ctx)
	if !ok || scope.tx == nil || !ownerMatchesDB(scope.owner, d) {
		return nil, false
	}
	return scope.tx, true
}

func withTxScope(ctx context.Context, owner any, tx pgx.Tx) context.Context {
	return context.WithValue(ctx, txKey{}, &txScope{owner: owner, tx: tx})
}

func beginnerOwner(b Beginner) any {
	if b == nil {
		return nil
	}
	return b
}

func ownerMatchesDB(owner any, d *DB) bool {
	if owner == nil || d == nil {
		return false
	}
	switch o := owner.(type) {
	case *DB:
		return o == d
	case *pgxpool.Pool:
		return d.primary != nil && o == d.primary
	default:
		return sameOwner(owner, d)
	}
}

func ownerMatchesBeginner(owner any, b Beginner) bool {
	if owner == nil || b == nil {
		return false
	}
	switch bv := b.(type) {
	case *DB:
		return ownerMatchesDB(owner, bv)
	case *pgxpool.Pool:
		switch o := owner.(type) {
		case *DB:
			return o.primary != nil && o.primary == bv
		case *pgxpool.Pool:
			return o == bv
		default:
			return sameOwner(owner, bv)
		}
	default:
		return sameOwner(owner, b)
	}
}

func sameOwner(a, b any) bool {
	if a == nil || b == nil {
		return false
	}
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Type() != vb.Type() || !va.Comparable() {
		return false
	}
	return a == b
}

// Options configures Connect.
type Options struct {
	// StartupTimeout bounds the primary dial retry loop. Zero defaults to 3
	// minutes.
	StartupTimeout time.Duration

	// ConnectTimeout is the per-dial setup timeout. Zero keeps a
	// connect_timeout from the DSN, or applies the 5 second default when the
	// DSN sets none.
	ConnectTimeout time.Duration

	// ReplicaDSN enables replica reads. The replica is dialed once at startup,
	// bounded by ConnectTimeout, and retried in the background when unavailable.
	ReplicaDSN string

	// MaxConns and MinConns override the pool size when > 0; zero keeps the
	// DSN's pool_max_conns / pool_min_conns setting (or pgxpool's default).
	MaxConns int32
	MinConns int32

	// MaxConnLifetime, MaxConnIdleTime and HealthCheckEvery override the pool
	// keep-alive settings when > 0; zero keeps the DSN's pool_* setting (or
	// the framework defaults: 30m / 5m / 30s).
	MaxConnLifetime  time.Duration
	MaxConnIdleTime  time.Duration
	HealthCheckEvery time.Duration

	// SelfHeal enables the pool watchdog: nil means enabled. The watchdog ticks
	// at HealthCheckEvery (minimum 5s), pings the pool, and only resets the
	// pool after an out-of-pool probe confirms the database is reachable while
	// the pool's own connections are not. Set false to disable it.
	SelfHeal *bool

	// ExitOnWedge exits the process (os.Exit(1)) after the watchdog reports the
	// pool wedged on wedgeThreshold consecutive ticks. Only meaningful when
	// SelfHeal is enabled.
	ExitOnWedge bool
}

const (
	defaultStartupTimeout   = 3 * time.Minute
	defaultConnectTimeout   = 5 * time.Second
	defaultMaxConnLifetime  = 30 * time.Minute
	defaultMaxConnIdleTime  = 5 * time.Minute
	defaultHealthCheckEvery = 30 * time.Second
)

func (o Options) startupTimeout() time.Duration {
	if o.StartupTimeout > 0 {
		return o.StartupTimeout
	}
	return defaultStartupTimeout
}

// DB is a primary pool with optional replica reads, an ambient-transaction
// channel and a self-healing watchdog.
type DB struct {
	primary     *pgxpool.Pool
	ownsPrimary bool

	replica atomic.Pointer[pgxpool.Pool]

	breaker breaker

	replicaDial func(ctx context.Context, dsn string, opt Options) (*pgxpool.Pool, error)

	mu        sync.Mutex
	closed    bool
	closeOnce sync.Once
	watchdogs []func()

	replicaRetryStarted bool
	replicaRetryCancel  context.CancelFunc
	replicaRetryWG      sync.WaitGroup
}

// breaker is the replica circuit breaker. openUntil is zero while closed and a
// deadline while open. After the deadline the breaker is half-open: Allow hands
// out exactly one probe ticket (the current generation) and rejects concurrent
// callers until the probe resolves. Trip bumps the generation, so a probe from
// an older generation can never close or release a newer probe's slot.
type breaker struct {
	openFor time.Duration
	now     func() time.Time

	mu        sync.Mutex
	openUntil time.Time
	gen       uint64
	probing   bool
	probeGen  uint64
}

// Allow reports whether a replica call may proceed. In the closed state every
// caller is admitted with ticket 0. In the half-open state the first caller
// past the open window becomes the single probe and receives a non-zero ticket;
// concurrent callers are rejected until that probe resolves.
func (b *breaker) Allow() (allowed bool, ticket uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if now.Before(b.openUntil) {
		return false, 0
	}
	if b.openUntil.IsZero() {
		return true, 0
	}
	if b.probing {
		return false, 0
	}
	b.probing = true
	b.probeGen = b.gen
	return true, b.probeGen
}

// Trip opens the breaker for openFor and invalidates any in-flight probe.
func (b *breaker) Trip() {
	b.mu.Lock()
	b.gen++
	b.openUntil = b.now().Add(b.openFor)
	b.probing = false
	b.mu.Unlock()
}

// finishProbe applies the outcome of a probe ticket. Ticket 0 (an ordinary
// closed-state request) and tickets from older generations are ignored.
func (b *breaker) finishProbe(ticket uint64, healthy bool) {
	if ticket == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.probing || b.probeGen != ticket {
		return
	}
	b.probing = false
	if healthy {
		b.gen++
		b.openUntil = time.Time{}
	}
}

// release releases the half-open probe slot without declaring the replica
// healthy (caller-context errors leave the breaker half-open for the next
// caller to probe).
func (b *breaker) release(ticket uint64) { b.finishProbe(ticket, false) }

// reset closes the breaker unconditionally, e.g. after the background replica
// retry establishes a fresh connection.
func (b *breaker) reset() {
	b.mu.Lock()
	b.gen++
	b.probing = false
	b.openUntil = time.Time{}
	b.mu.Unlock()
}

func newBreaker() breaker { return breaker{openFor: 2 * time.Second, now: time.Now} }

// Connect dials the primary (retrying transient failures within
// StartupTimeout), then attempts the replica once (bounded by ConnectTimeout).
// A failed replica degrades to primary-only and is retried in the background.
// Pool watchdogs start after the pools are established and are stopped by
// DB.Close.
func Connect(ctx context.Context, dsn string, opt Options) (*DB, error) {
	primary, err := dialWithRetry(ctx, dsn, opt)
	if err != nil {
		return nil, fmt.Errorf("pg: connect primary: %w", err)
	}
	if err := ctx.Err(); err != nil {
		primary.Close()
		return nil, err
	}

	db := &DB{primary: primary, ownsPrimary: true, breaker: newBreaker()}

	replicaFailed := false
	if opt.ReplicaDSN != "" {
		rp, rerr := dialOnce(ctx, opt.ReplicaDSN, opt)
		switch {
		case rerr == nil:
			if cerr := ctx.Err(); cerr != nil {
				rp.Close()
				primary.Close()
				return nil, cerr
			}
			db.replica.Store(rp)
		case ctx.Err() != nil:
			primary.Close()
			return nil, ctx.Err()
		default:
			slog.Error("pg: replica connect failed, running primary-only", "err", rerr)
			replicaFailed = true
		}
	}

	db.watchPool(primary, opt)
	if rp := db.replica.Load(); rp != nil {
		db.watchPool(rp, opt)
	}
	if replicaFailed {
		startReplicaRetry(db, opt)
	}
	return db, nil
}

var replicaRetryEvery = 30 * time.Second

func startReplicaRetry(d *DB, opt Options) {
	stopCtx, cancel := context.WithCancel(context.Background())
	d.mu.Lock()
	if d.closed || d.replicaRetryStarted {
		d.mu.Unlock()
		cancel()
		return
	}
	d.replicaRetryStarted = true
	d.replicaRetryCancel = cancel
	d.replicaRetryWG.Add(1)
	d.mu.Unlock()

	dial := d.replicaDial
	if dial == nil {
		dial = dialOnce
	}
	go func() {
		defer d.replicaRetryWG.Done()
		t := time.NewTicker(replicaRetryEvery)
		defer t.Stop()
		for {
			select {
			case <-stopCtx.Done():
				return
			case <-t.C:
			}
			rp, err := dial(stopCtx, opt.ReplicaDSN, opt)
			if err != nil {
				if stopCtx.Err() != nil {
					return
				}
				slog.Warn("pg: replica retry connect failed, still primary-only", "err", err)
				continue
			}
			if stopCtx.Err() != nil || !d.adoptReplica(rp, opt) {
				rp.Close()
				return
			}
			d.breaker.reset()
			slog.Info("pg: replica connected after retry, taking over read traffic")
			return
		}
	}()
}

// adoptReplica publishes a reconnected replica pool unless the DB has closed
// concurrently. The closed check and the store are serialized with Close so a
// pool can never land after Close has already swept the replica slot.
func (d *DB) adoptReplica(rp *pgxpool.Pool, opt Options) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return false
	}
	d.replica.Store(rp)
	if watchdogEnabled(opt) {
		if stop := watchdogStart(rp, opt.ExitOnWedge); stop != nil {
			d.watchdogs = append(d.watchdogs, stop)
		}
	}
	return true
}

func poolConfig(dsn string, opt Options) (*pgxpool.Config, error) {
	// Parse once with pgx to see which pool_* parameters the DSN explicitly
	// set: pgxpool.ParseConfig consumes them and falls back to its own
	// defaults, which would otherwise make a DSN value indistinguishable from
	// an omitted one.
	raw, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("pg: parse dsn: %w", err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("pg: parse dsn: %w", err)
	}
	dsnSet := func(key string) bool {
		_, ok := raw.RuntimeParams[key]
		return ok
	}

	switch {
	case opt.ConnectTimeout > 0:
		cfg.ConnConfig.ConnectTimeout = opt.ConnectTimeout
		cfg.ConnConfig.DialFunc = (&net.Dialer{Timeout: opt.ConnectTimeout}).DialContext
	case cfg.ConnConfig.ConnectTimeout <= 0:
		cfg.ConnConfig.ConnectTimeout = defaultConnectTimeout
		cfg.ConnConfig.DialFunc = (&net.Dialer{Timeout: defaultConnectTimeout}).DialContext
	}

	if opt.MaxConns > 0 {
		cfg.MaxConns = opt.MaxConns
	}
	if opt.MinConns > 0 {
		cfg.MinConns = opt.MinConns
	}
	if opt.MaxConnLifetime > 0 {
		cfg.MaxConnLifetime = opt.MaxConnLifetime
	} else if !dsnSet("pool_max_conn_lifetime") {
		cfg.MaxConnLifetime = defaultMaxConnLifetime
	}
	if opt.MaxConnIdleTime > 0 {
		cfg.MaxConnIdleTime = opt.MaxConnIdleTime
	} else if !dsnSet("pool_max_conn_idle_time") {
		cfg.MaxConnIdleTime = defaultMaxConnIdleTime
	}
	if opt.HealthCheckEvery > 0 {
		cfg.HealthCheckPeriod = opt.HealthCheckEvery
	} else if !dsnSet("pool_health_check_period") {
		cfg.HealthCheckPeriod = defaultHealthCheckEvery
	}
	return cfg, nil
}

func dialOnce(ctx context.Context, dsn string, opt Options) (*pgxpool.Pool, error) {
	cfg, err := poolConfig(dsn, opt)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func dialWithRetry(ctx context.Context, dsn string, opt Options) (*pgxpool.Pool, error) {
	budget := opt.startupTimeout()
	budgetCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	deadline := time.Now().Add(budget)
	delay := time.Second
	for attempt := 1; ; attempt++ {
		pool, err := dialOnce(budgetCtx, dsn, opt)
		if err == nil {
			if attempt > 1 {
				slog.Info("pg: connected after retries", "attempt", attempt)
			}
			return pool, nil
		}
		if !isDialRetryable(err) && !(budgetCtx.Err() != nil && isCallerCtxErr(err)) {
			// Permanent fault (bad catalog, bad credentials, bad DSN): fail now and
			// say why. Retrying cannot fix it, and the silent-retry window read as a
			// hang (risk-engine field report: 3 minutes of no output on a missing
			// database — process alive, port never bound).
			slog.Error("pg: connect failed permanently, not retrying",
				"attempt", attempt, "err", err)
			return nil, fmt.Errorf("pg: attempt %d: %w", attempt, err)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if budgetCtx.Err() != nil || time.Now().After(deadline) {
			slog.Error("pg: startup budget exhausted", "attempts", attempt, "err", err)
			return nil, fmt.Errorf("pg: startup budget exhausted after %d attempts: %w", attempt, err)
		}
		// One line per retry: the first attempt's cause is usually the whole story,
		// and without it operators see a live process that prints nothing.
		slog.Warn("pg: connect attempt failed, retrying",
			"attempt", attempt, "backoff", delay, "err", err)
		remaining := time.Until(deadline)
		if remaining <= 0 {
			slog.Error("pg: startup budget exhausted", "attempts", attempt, "err", err)
			return nil, fmt.Errorf("pg: startup budget exhausted after %d attempts: %w", attempt, err)
		}
		sleep := jitter(delay)
		if sleep > remaining {
			sleep = remaining
		}
		timer := time.NewTimer(sleep)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-budgetCtx.Done():
			timer.Stop()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			slog.Error("pg: startup budget exhausted", "attempts", attempt, "err", err)
			return nil, fmt.Errorf("pg: startup budget exhausted after %d attempts: %w", attempt, err)
		case <-timer.C:
		}
		if delay *= 2; delay > 30*time.Second {
			delay = 30 * time.Second
		}
	}
}

// isCallerCtxErr reports whether the error came from the caller's context rather than
// from the connection target.
func isCallerCtxErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// isDialRetryable reports whether retrying a connection attempt could plausibly
// succeed.
//
// Precedence matters and is locked by tests:
//  1. A PgError means the server answered — judge by SQLSTATE. Auth failures and
//     missing databases are permanent even though pgx wraps them in ConnectError.
//  2. A ConnectError without a PgError is transport-level (refused, DNS, dial
//     timeout) and is retryable — including a dial timeout that surfaces as
//     context.DeadlineExceeded from our own connect_timeout (PG2). Caller
//     context cancellation is checked by dialWithRetry before sleeping.
//  3. Only then does a bare caller-context error mean "stop".
func isDialRetryable(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return isDialTransientSQLState(pgErr.Code)
	}
	var connectErr *pgconn.ConnectError
	if errors.As(err, &connectErr) {
		return true
	}
	if isCallerCtxErr(err) {
		return false
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

// isDialTransientSQLState lists the server-side SQLSTATEs worth retrying a
// connection attempt for. Everything else the server rejects
// (invalid_catalog_name 3D000, invalid_password 28P01,
// insufficient_privilege 42501) is a deployment/configuration mistake:
// retrying turns a 50 ms failure into a startup-timeout one with no extra
// information. 40001/40P01 are transaction-level errors and never appear in a
// connection handshake, so they are not retryable here.
func isDialTransientSQLState(code string) bool {
	// Class 08 — connection exception (08P01 protocol violation aside, all are
	// transport-level and retryable).
	if isConnectionExceptionSQLState(code) {
		return true
	}
	switch code {
	case "53300", // too_many_connections
		"57P03": // cannot_connect_now (server starting up / shutting down)
		return true
	}
	return false
}

func isConnectionExceptionSQLState(code string) bool {
	return strings.HasPrefix(code, "08") && code != "08P01"
}

// isReplicaConnFailure reports whether err is evidence that the replica
// connection failed (as opposed to a query error returned by a healthy
// replica, or the caller's own context ending).
//
// A bare caller-context error means "stop" (no trip, no replay). A
// ConnectError wrapping context.Canceled also means stop, while a
// ConnectError wrapping an internal dial timeout is a connection failure:
// Read checks ctx.Err() before classifying, so a live caller context
// distinguishes our own connect_timeout from a caller deadline. Transaction
// errors such as 40001 serialization_failure and 40P01 deadlock_detected are
// NOT connection failures: tripping the whole replica pool and replaying an
// arbitrary fn for them would amplify one query's conflict into a primary
// failover (and duplicate non-idempotent side effects).
func isReplicaConnFailure(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return isConnectionExceptionSQLState(pgErr.Code)
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var connectErr *pgconn.ConnectError
	if errors.As(err, &connectErr) {
		return true
	}
	if isCallerCtxErr(err) {
		return false
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

func jitter(d time.Duration) time.Duration {
	return d + time.Duration(rand.Int63n(int64(d/2)+1))
}

// Ping pings the primary pool.
func (d *DB) Ping(ctx context.Context) error { return d.primary.Ping(ctx) }

// Pool returns the primary pool.
func (d *DB) Pool() *pgxpool.Pool { return d.primary }

// Reset closes every connection in the primary pool while leaving the pool
// open (in-flight connections are closed when returned).
func (d *DB) Reset() { d.primary.Reset() }

func watchdogEnabled(opt Options) bool {
	return opt.SelfHeal == nil || *opt.SelfHeal
}

// watchdogStart is swapped in tests; it returns a stop function that unblocks
// and waits for the watchdog goroutine.
var watchdogStart = startWatchdog

func startWatchdog(pool *pgxpool.Pool, exitOnWedge bool) func() {
	interval := pool.Config().HealthCheckPeriod
	if interval < 5*time.Second {
		interval = 5 * time.Second
	}
	h := &wdHarness{
		ping: func() error {
			pingCtx, pingCancel := probeCtx()
			defer pingCancel()
			return pool.Ping(pingCtx)
		},
		probe: func() error { return probeDB(pool) },
		stat: func() wdStat {
			st := pool.Stat()
			return wdStat{acquired: st.AcquiredConns(), idle: st.IdleConns(), max: st.MaxConns(), emptyAcquires: st.EmptyAcquireCount()}
		},
		reset: pool.Reset,
		exit:  func() { os.Exit(1) },
	}
	return startWatchdogLoop(interval, h, exitOnWedge)
}

func startWatchdogLoop(interval time.Duration, h *wdHarness, exitOnWedge bool) func() {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				select {
				case <-stop:
					return
				default:
				}
				h.tick(exitOnWedge)
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() { close(stop) })
		<-done
	}
}

type wdStat struct {
	acquired, idle, max int32
	emptyAcquires       int64
}

func (s wdStat) saturated() bool { return s.max > 0 && s.idle == 0 && s.acquired >= s.max }

const wedgeThreshold = 3

type wdHarness struct {
	probe func() error
	ping  func() error
	stat  func() wdStat
	reset func()
	exit  func()

	wedges       int
	lastEmptyAcq int64
	exited       bool
}

func (h *wdHarness) tick(exitOnWedge bool) {
	if err := h.ping(); err != nil {
		if isClosedPoolError(err) {
			// The pool was closed outside DB.Close (or Close is racing); a
			// closed pool is not a business-code connection leak.
			return
		}
		cur := h.stat()
		if cur.saturated() && cur.emptyAcquires > h.lastEmptyAcq {
			slog.Warn("pg: pool saturated under load (acquired==max, conns still turning over); not treating as wedge",
				"acquired", cur.acquired, "idle", cur.idle, "max", cur.max, "emptyAcquires", cur.emptyAcquires)
			h.rebaseAt(cur)
			return
		}
		// The pool-internal ping failed and the pool is not merely saturated.
		// Probe with a fresh out-of-pool connection to tell "database
		// unreachable" from "pool connections wedged". A healthy pool is never
		// probed this way, so an idle service no longer opens a throwaway
		// backend connection every tick.
		if perr := h.probe(); perr != nil {
			if isProbeServerRejection(perr) {
				// The server answered (e.g. 53300 too_many_connections): the
				// database is reachable, and Reset would destroy healthy idle
				// connections exactly when new connections are being refused,
				// amplifying the connection storm.
				slog.Warn("pg: watchdog probe rejected by server, leaving pool intact", "err", perr)
				h.wedges = 0
				h.rebaseAt(cur)
				return
			}
			slog.Error("pg: watchdog probe failed (db unreachable), resetting pool", "err", perr)
			h.reset()
			h.wedges = 0
			h.rebaseAt(cur)
			return
		}
		h.wedges++
		slog.Error("pg: pool wedged (acquired conns never returned); Reset cannot reclaim them",
			"wedges", h.wedges, "acquired", cur.acquired, "idle", cur.idle, "total", cur.acquired+cur.idle,
			"hint", "likely unclosed pgx Rows / unscanned Row in business code")
		h.reset()
		if exitOnWedge && h.wedges >= wedgeThreshold {
			slog.Error("pg: pool wedged persistently, exiting for supervisor restart")
			if !h.exited {
				h.exited = true
				h.exit()
			}
		}
		h.rebaseAt(cur)
		return
	}
	h.wedges = 0
	h.rebase()
}

func (h *wdHarness) rebase() { h.rebaseAt(h.stat()) }

func (h *wdHarness) rebaseAt(s wdStat) { h.lastEmptyAcq = s.emptyAcquires }

// isClosedPoolError matches puddle's unexported ErrClosedPool ("closed pool"),
// returned by pgxpool.Ping/Acquire after a pool is closed.
func isClosedPoolError(err error) bool {
	return err != nil && err.Error() == "closed pool"
}

// isProbeServerRejection reports whether the probe reached the server and got
// an application-level rejection rather than a transport failure.
func isProbeServerRejection(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr)
}

func probeCtx() (ctx context.Context, cancel context.CancelFunc) {
	return context.WithTimeout(context.Background(), 3*time.Second)
}

func probeDB(pool *pgxpool.Pool) error {
	ctx, cancel := probeCtx()
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, pool.Config().ConnConfig.Copy())
	if err != nil {
		return err
	}
	if err := conn.Ping(ctx); err != nil {
		_ = conn.Close(context.Background())
		return err
	}
	return conn.Close(context.Background())
}

func startPoolWatchdog(pool *pgxpool.Pool, opt Options) func() {
	if !watchdogEnabled(opt) {
		return nil
	}
	return watchdogStart(pool, opt.ExitOnWedge)
}

// watchPool registers a watchdog for pool so Close can stop it. If Close has
// already run, no watchdog is started.
func (d *DB) watchPool(pool *pgxpool.Pool, opt Options) {
	if !watchdogEnabled(opt) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	if stop := watchdogStart(pool, opt.ExitOnWedge); stop != nil {
		d.watchdogs = append(d.watchdogs, stop)
	}
}

// WrapPool wraps a bare pool into a DB (for tests / external assembly). The DB
// does not own the pool: Close stops the DB's own goroutines but leaves the
// external pool open.
func WrapPool(pool *pgxpool.Pool) *DB {
	return &DB{primary: pool, breaker: newBreaker()}
}

// Acquire borrows a connection from the primary pool.
func (d *DB) Acquire(ctx context.Context) (*pgxpool.Conn, error) {
	return d.primary.Acquire(ctx)
}

// Close stops the replica retry loop and pool watchdogs, then closes the pools
// this DB owns (replica first, then primary; WrapPool does not own its
// external pool). Safe to call more than once.
func (d *DB) Close() {
	d.closeOnce.Do(func() {
		d.mu.Lock()
		d.closed = true
		watchdogs := d.watchdogs
		d.watchdogs = nil
		d.mu.Unlock()
		for _, stop := range watchdogs {
			stop()
		}
		d.stopReplicaRetry()
		if rp := d.replica.Swap(nil); rp != nil {
			rp.Close()
		}
		if d.ownsPrimary && d.primary != nil {
			d.primary.Close()
		}
	})
}

func (d *DB) stopReplicaRetry() {
	d.mu.Lock()
	cancel := d.replicaRetryCancel
	d.replicaRetryCancel = nil
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	d.replicaRetryWG.Wait()
}

// Within runs fn inside a transaction (the ambient unit of work).
//
// If ctx already carries an ambient transaction owned by this DB, fn joins it
// through a pgx pseudo-nested transaction (SAVEPOINT): an error from fn rolls
// back only that nested scope, leaving the outer transaction usable, and
// success releases the savepoint — the outer caller still decides Commit or
// Rollback. A context carrying another DB's transaction starts an independent
// transaction on this DB (cross-DB writes are not atomic and commit
// separately).
//
// Within is NOT idempotent: retrying the outer call replays fn's writes, so
// retry safety must be provided by the caller (idempotency keys or a business
// key constraint).
func (d *DB) Within(ctx context.Context, fn func(ctx context.Context) error) error {
	if parent, ok := d.txInContext(ctx); ok {
		return d.withinSavepoint(ctx, parent, fn)
	}
	tx, err := d.primary.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pg: begin: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	if err := fn(withTxScope(ctx, d, tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pg: commit: %w", err)
	}
	committed = true
	return nil
}

func (d *DB) withinSavepoint(ctx context.Context, parent pgx.Tx, fn func(ctx context.Context) error) error {
	tx, err := parent.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pg: begin nested: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	if err := fn(withTxScope(ctx, d, tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pg: commit nested: %w", err)
	}
	committed = true
	return nil
}

// Tx returns the ambient transaction for this DB when ctx carries one
// (Within/WithTenant/WithService), otherwise the primary pool.
func (d *DB) Tx(ctx context.Context) DBTX {
	if tx, ok := d.txInContext(ctx); ok {
		return tx
	}
	return d.primary
}

// Read runs fn against the replica when available, falling back to (and
// circuit-breaking back to) the primary.
//
// If ctx carries an ambient transaction for this DB, Read uses that transaction
// and never touches a replica. When a replica connection fails, the breaker is
// tripped and fn is REPLAYED in full on the primary — fn must therefore be
// read-only / safely re-executable (no side effects such as nextval, temp
// buffers or multiple independent reads that cannot be repeated). Query-level
// errors returned by a healthy replica (including 40001 serialization_failure
// and 40P01 deadlock_detected) are returned to the caller without tripping the
// breaker or replaying; handle those with an explicit transaction-level retry.
func (d *DB) Read(ctx context.Context, fn func(ctx context.Context, q DBTX) error) error {
	if tx, ok := d.txInContext(ctx); ok {
		return fn(ctx, tx)
	}
	rp := d.replica.Load()
	if rp == nil {
		return fn(ctx, d.primary)
	}
	allowed, ticket := d.breaker.Allow()
	if !allowed {
		return fn(ctx, d.primary)
	}
	defer d.breaker.release(ticket)

	err := fn(ctx, rp)
	if err == nil {
		d.breaker.finishProbe(ticket, true)
		return nil
	}
	if ctx.Err() != nil {
		// The caller's context ended: not evidence about the replica, and
		// replaying with the same dead context cannot succeed. The deferred
		// release frees a half-open probe slot for the next caller.
		return err
	}
	if isReplicaConnFailure(err) {
		d.breaker.Trip()
		return fn(ctx, d.primary)
	}
	if isCallerCtxErr(err) {
		// A bare context error (not a connection failure): leave the breaker
		// half-open; the deferred release lets the next caller probe.
		return err
	}
	// The replica answered (query error, constraint, serialization failure):
	// the connection is healthy — close a half-open probe but do not replay.
	d.breaker.finishProbe(ticket, true)
	return err
}

// IsUniqueViolation reports whether err is a unique violation (SQLSTATE 23505)
// detected via errors.As (wrapped errors work). When constraint is non-empty it
// requires an exact constraint/index name match.
func IsUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return false
	}
	return constraint == "" || pgErr.ConstraintName == constraint
}

// AsDuplicate maps a unique violation (23505) to dup (the caller's semantic
// error, e.g. each domain's ErrDuplicate); any other error passes through.
func AsDuplicate(err error, dup error) error {
	if IsUniqueViolation(err, "") {
		return dup
	}
	return err
}
