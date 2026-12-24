package schedule

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
)

type KindHandler func(ctx context.Context, plan SchedulePlan, scheduledFor time.Time) error

// KindScope declares who may create or update schedule plans for a kind.
type KindScope int

const (
	// ScopeWorkspace kinds are tenant-schedulable: any workspace that holds
	// schedules:manage may create/update plans for a registered workspace kind.
	ScopeWorkspace KindScope = iota
	// ScopeSystem kinds are platform-internal; tenants cannot create or update
	// plans for them even though they are registered in the same process.
	ScopeSystem
)

// KindInfo describes one registered schedule kind.
type KindInfo struct {
	Kind  string
	Scope KindScope
}

type kindEntry struct {
	handler KindHandler
	scope   KindScope
}

var (
	kindsMu      sync.RWMutex
	kindHandlers = map[string]kindEntry{}
)

func registerKind(kind string, scope KindScope, h KindHandler) {
	if strings.TrimSpace(kind) == "" {
		panic("schedule: RegisterKind with empty kind")
	}
	if h == nil {
		panic("schedule: RegisterKind with nil handler for kind " + kind)
	}
	kindsMu.Lock()
	defer kindsMu.Unlock()
	if _, dup := kindHandlers[kind]; dup {
		panic("schedule: duplicate kind registration: " + kind)
	}
	kindHandlers[kind] = kindEntry{handler: h, scope: scope}
}

// RegisterKind registers a workspace-scoped schedule kind: tenants holding
// schedules:manage may create plans for it. Registration is process-wide and
// must happen during wiring before the first plan is created (duplicate kind
// registrations panic).
func RegisterKind(kind string, h KindHandler) {
	registerKind(kind, ScopeWorkspace, h)
}

// RegisterSystemKind registers a platform-internal schedule kind that tenants
// must not be able to schedule.
func RegisterSystemKind(kind string, h KindHandler) {
	registerKind(kind, ScopeSystem, h)
}

func isWorkspaceKind(kind string) bool {
	kindsMu.RLock()
	defer kindsMu.RUnlock()
	e, ok := kindHandlers[kind]
	return ok && e.scope == ScopeWorkspace
}

// WorkspaceKinds returns the registered workspace-scoped kinds in sorted order
// (for tenant UI kind pickers).
func WorkspaceKinds() []string {
	kindsMu.RLock()
	out := make([]string, 0, len(kindHandlers))
	for kind, e := range kindHandlers {
		if e.scope == ScopeWorkspace {
			out = append(out, kind)
		}
	}
	kindsMu.RUnlock()
	sort.Strings(out)
	return out
}

// Kinds returns metadata for every registered kind, sorted by kind name.
func Kinds() []KindInfo {
	kindsMu.RLock()
	out := make([]KindInfo, 0, len(kindHandlers))
	for kind, e := range kindHandlers {
		out = append(out, KindInfo{Kind: kind, Scope: e.scope})
	}
	kindsMu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	return out
}

func lookupKind(kind string) (KindHandler, bool) {
	kindsMu.RLock()
	defer kindsMu.RUnlock()
	e, ok := kindHandlers[kind]
	if !ok {
		return nil, false
	}
	return e.handler, true
}

type FireWorker struct {
	river.WorkerDefaults[FireArgs]
	pool *pgxpool.Pool
	log  *slog.Logger

	lookup func(ctx context.Context, id string) (SchedulePlan, error)
}

func NewFireWorker(pool *pgxpool.Pool, log *slog.Logger) *FireWorker {
	return &FireWorker{pool: pool, log: log}
}

func (w *FireWorker) Kind() string { return JobKind }

func (w *FireWorker) Work(ctx context.Context, job *river.Job[FireArgs]) error {
	plan, err := w.fetchPlan(ctx, job.Args.PlanID)
	if errors.Is(err, pgx.ErrNoRows) {

		w.log.Info("schedule fire: plan gone", "plan_id", job.Args.PlanID,
			"scheduled_for", job.Args.ScheduledFor)
		return nil
	}
	if err != nil {
		return err
	}
	h, ok := lookupKind(plan.Kind)
	if !ok {
		w.log.Info("schedule fire: no-op kind", "kind", plan.Kind, "plan_id", plan.ID,
			"scheduled_for", job.Args.ScheduledFor)
		return nil
	}
	return h(ctx, plan, job.Args.ScheduledFor)
}

func (w *FireWorker) fetchPlan(ctx context.Context, id string) (SchedulePlan, error) {
	if w.lookup != nil {
		return w.lookup(ctx, id)
	}
	return w.planByID(ctx, id)
}

func (w *FireWorker) planByID(ctx context.Context, id string) (SchedulePlan, error) {
	return scanPlan(w.pool.QueryRow(ctx, `SELECT id, workspace_id, kind, cron_expr, timezone,
	    next_fire_at, misfire, last_fired_at, created_at, enabled
	    FROM schedule_plan WHERE id = $1`, id))
}

const fireStopWait = FireStopWait

type FireRunner struct {
	client *river.Client[pgx.Tx]

	StopWait time.Duration
}

func NewFireRunner(client *river.Client[pgx.Tx]) *FireRunner {
	return &FireRunner{client: client}
}

func (r *FireRunner) Name() string { return "schedule_fire" }

func (r *FireRunner) stopWaitDuration() time.Duration {
	if r.StopWait > 0 {
		return r.StopWait
	}
	return fireStopWait
}

func (r *FireRunner) Run(ctx context.Context) error {
	if err := r.client.Start(ctx); err != nil {
		return err
	}
	<-ctx.Done()
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.stopWaitDuration())
	defer cancel()
	return r.client.Stop(stopCtx)
}
