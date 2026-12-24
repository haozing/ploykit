package events

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

const jobKind = "ploykit.event"

type Event struct {
	Kind string

	WorkspaceID uuid.UUID

	Payload []byte

	IDempotencyKey string
}

type eventArgs struct {
	EventKind      string          `json:"kind" river:"unique"`
	WorkspaceID    uuid.UUID       `json:"workspace_id" river:"unique"`
	Payload        json.RawMessage `json:"payload,omitempty"`
	IDempotencyKey string          `json:"idempotency_key,omitempty" river:"unique"`
}

func (eventArgs) Kind() string { return jobKind }

type Emitter struct {
	client *river.Client[pgx.Tx]

	reg     *Registry
	workers *river.Workers

	stopWait time.Duration
}

// Subscribe registers a handler on this emitter's instance registry. Call it
// during wiring before workers.Start; multiple handlers per kind are allowed
// and run in registration order.
func (e *Emitter) Subscribe(kind string, h Handler) {
	if e == nil {
		panic("events: Subscribe on nil Emitter")
	}
	if e.reg == nil {
		defaultRegistry.Subscribe(kind, h)
		return
	}
	e.reg.Subscribe(kind, h)
}

// Freeze closes this emitter's registry to further subscriptions. It is
// called synchronously before the events worker starts; tests and custom hosts
// may call it explicitly instead.
func (e *Emitter) Freeze() {
	if e == nil {
		return
	}
	e.freeze()
}

func (e *Emitter) freeze() {
	if e.reg != nil {
		e.reg.Freeze()
	}
	if e.reg != defaultRegistry {
		// Dispatchers also merge handlers from the process-level default
		// registry; freeze it together so a late package-level Subscribe cannot
		// race with dispatch.
		defaultRegistry.Freeze()
	}
}

// Client exposes the underlying river client for inspection and operation
// surfaces (job listing, retry, cancel, queue pause — see platform/devx).
// Emission must keep going through Emit; a nil client (Emitter built without
// New) also returns nil here.
func (e *Emitter) Client() *river.Client[pgx.Tx] {
	if e == nil {
		return nil
	}
	return e.client
}

func (e *Emitter) Emit(ctx context.Context, tx pgx.Tx, ev Event, opts ...river.InsertOpts) error {
	if ev.Kind == "" {
		return fmt.Errorf("events: emit: empty kind")
	}
	if e == nil || e.client == nil {
		return fmt.Errorf("events: emitter not constructed via New")
	}

	args := eventArgs{
		EventKind:      ev.Kind,
		WorkspaceID:    ev.WorkspaceID,
		Payload:        json.RawMessage(ev.Payload),
		IDempotencyKey: ev.IDempotencyKey,
	}

	insertOpts := resolveInsertOpts(ev, opts)

	if _, err := e.client.InsertTx(ctx, tx, args, insertOpts); err != nil {
		return fmt.Errorf("events: emit %s: %w", ev.Kind, err)
	}
	return nil
}

// EmitAt schedules a one-shot event for a specific time (typed sugar over
// river's ScheduledAt). Use for "do X once at time T"; recurring plans still
// belong to the schedule domain. Must be called inside a transaction, like
// Emit.
func (e *Emitter) EmitAt(ctx context.Context, tx pgx.Tx, ev Event, at time.Time) error {
	if at.IsZero() {
		return fmt.Errorf("events: emit_at: zero time")
	}
	return e.Emit(ctx, tx, ev, river.InsertOpts{ScheduledAt: at})
}

func resolveInsertOpts(ev Event, opts []river.InsertOpts) *river.InsertOpts {
	var insertOpts *river.InsertOpts
	if len(opts) > 0 {
		insertOpts = &opts[0]
	}
	if ev.IDempotencyKey != "" {
		if insertOpts != nil {
			cp := *insertOpts
			insertOpts = &cp
		} else {
			insertOpts = &river.InsertOpts{}
		}
		insertOpts.UniqueOpts = river.UniqueOpts{ByArgs: true}
	}
	if insertOpts == nil {
		insertOpts = &river.InsertOpts{Queue: QueueEvents}
	} else if insertOpts.Queue == "" {
		cp := *insertOpts
		insertOpts = &cp
		insertOpts.Queue = QueueEvents
	}
	return insertOpts
}
