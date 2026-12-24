package events

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/haozing/ploykit/platform/workers"
)

const workerName = "river_events"

const QueueEvents = "events"

const (
	defaultQueueWorkers = 10

	defaultSoftStop = 30 * time.Second

	stopWaitMargin = 15 * time.Second
)

type Option func(*river.Config)

// Migrate brings the river job tables (river_job etc.) up to date (idempotent).
// Deliberately NOT part of ploykit migrations (001-999): the river schema
// follows the river library's own version sequence, managed adaptively by its
// official migrator - embedding it would pin us to one river version. Call it
// once in the product boot sequence BEFORE events.New and before
// workers.Start; deployments with their own migration pipeline may call it
// from there instead. It is the ONLY sanctioned way the river schema comes
// into existence — products must not copy the river SQL into their own
// migrations (a duplicate creation collides with the bookkeeping the
// migrator maintains).
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		return fmt.Errorf("events: river migrator: %w", err)
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return fmt.Errorf("events: river schema migrate: %w", err)
	}
	return nil
}

func New(pool *pgxpool.Pool, wks *workers.Workers, opts ...Option) (*Emitter, error) {
	return NewWithRegistry(pool, wks, defaultRegistry, opts...)
}

// NewWithRegistry builds an Emitter whose dispatcher reads handlers from reg
// (plus the process-level default registry for backward compatibility). Pass
// the same Registry you wired with Subscribe to keep multiple App instances in
// one process isolated.
func NewWithRegistry(pool *pgxpool.Pool, wks *workers.Workers, reg *Registry, opts ...Option) (*Emitter, error) {
	if reg == nil {
		reg = defaultRegistry
	}
	cfg := buildConfig(reg, opts...)

	client, err := river.NewClient(riverpgxv5.New(pool), cfg)
	if err != nil {
		return nil, err
	}

	e := &Emitter{
		client:   client,
		reg:      reg,
		workers:  cfg.Workers,
		stopWait: cfg.SoftStopTimeout + stopWaitMargin,
	}
	if wks != nil {
		wks.Add(&eventRunner{e: e})
		wks.SetDrainBudget(workerName, e.stopWait)
	}
	return e, nil
}

// AddWorker registers an additional river worker kind on the events client.
// The events client is the designated leader for the river schema, so its
// rescuer can see and retry stuck jobs of framework kinds owned by other
// partial-registry clients (e.g. schedule fire) instead of discarding them.
// The events client only fetches from the events queue; registering a kind
// here does not cause it to execute jobs of that kind unless they are
// explicitly inserted into the events queue. Call before workers.Start.
func AddWorker[T river.JobArgs](e *Emitter, w river.Worker[T]) {
	if e == nil || e.workers == nil {
		panic("events: AddWorker on an Emitter not constructed via New")
	}
	river.AddWorker(e.workers, w)
}

func buildConfig(reg *Registry, opts ...Option) *river.Config {
	if reg == nil {
		reg = defaultRegistry
	}
	logger := slog.Default()

	rw := river.NewWorkers()
	disp := &dispatcher{reg: reg, log: logger}
	if reg != defaultRegistry {
		disp.fallback = defaultRegistry
	}
	river.AddWorker(rw, disp)

	cfg := &river.Config{
		Queues: map[string]river.QueueConfig{
			QueueEvents: {MaxWorkers: defaultQueueWorkers},
		},
		Workers:             rw,
		Logger:              logger,
		SoftStopTimeout:     defaultSoftStop,
		FetchOnlyKnownKinds: true,
	}
	for _, o := range opts {
		if o != nil {
			o(cfg)
		}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return cfg
}

type eventRunner struct {
	e *Emitter
}

func (r *eventRunner) Name() string { return workerName }

// BeforeStart freezes the registry synchronously before workers.Start spawns
// any goroutine, closing the race window for late Subscribe calls.
func (r *eventRunner) BeforeStart() {
	r.e.freeze()
}

func (r *eventRunner) Run(ctx context.Context) error {
	return r.e.run(ctx)
}

func (e *Emitter) run(ctx context.Context) error {
	if err := e.client.Start(ctx); err != nil {
		return err
	}
	<-ctx.Done()

	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), e.stopWait)
	defer cancel()
	return e.client.Stop(stopCtx)
}
