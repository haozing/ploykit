package events

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/riverqueue/river"
)

type Handler func(ctx context.Context, ev Event) error

// Registry holds the event-kind to handler subscriptions for one emitter
// instance. Multiple handlers may subscribe to the same kind; they run in
// registration order for each event. Registration is closed (frozen) once the
// worker starts so late Subscribe calls fail fast instead of racing with
// dispatch.
type Registry struct {
	mu       sync.RWMutex
	handlers map[string][]Handler
	frozen   bool
}

func NewRegistry() *Registry {
	return &Registry{handlers: map[string][]Handler{}}
}

func (r *Registry) Subscribe(kind string, h Handler) {
	if kind == "" {
		panic("events: Subscribe with empty kind")
	}
	if h == nil {
		panic("events: Subscribe with nil handler for kind " + kind)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.frozen {
		panic("events: Subscribe after the events worker started (register handlers during wiring, before workers.Start)")
	}
	r.handlers[kind] = append(r.handlers[kind], h)
}

func (r *Registry) Has(kind string) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.handlers[kind]) > 0
}

func (r *Registry) handlersFor(kind string) []Handler {
	r.mu.RLock()
	defer r.mu.RUnlock()
	hs := r.handlers[kind]
	if len(hs) == 0 {
		return nil
	}
	out := make([]Handler, len(hs))
	copy(out, hs)
	return out
}

func (r *Registry) Freeze() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.frozen = true
}

func (r *Registry) String() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return fmt.Sprintf("registry(%d kinds)", len(r.handlers))
}

var defaultRegistry = NewRegistry()

// Subscribe registers a handler on the process-level default registry.
// It is intended for one-time wiring during process startup; products and
// features should prefer Emitter.Subscribe (per-App registry) so multiple App
// instances in one process stay isolated.
func Subscribe(kind string, h Handler) {
	defaultRegistry.Subscribe(kind, h)
}

// Has reports whether the process-level default registry has a handler for
// kind.
func Has(kind string) bool {
	return defaultRegistry.Has(kind)
}

type dispatcher struct {
	river.WorkerDefaults[eventArgs]
	reg      *Registry
	fallback *Registry
	log      *slog.Logger
}

func (d *dispatcher) handlers(kind string) []Handler {
	var out []Handler
	if d.reg != nil {
		out = append(out, d.reg.handlersFor(kind)...)
	}
	if d.fallback != nil && d.fallback != d.reg {
		out = append(out, d.fallback.handlersFor(kind)...)
	}
	return out
}

func (d *dispatcher) Work(ctx context.Context, job *river.Job[eventArgs]) error {
	a := job.Args
	handlers := d.handlers(a.EventKind)
	if len(handlers) == 0 {
		// Keep the job retryable instead of completing it: during a rolling
		// deploy an old instance may fetch a kind only the new instance
		// subscribes to, and river's backoff lets the new instance consume it.
		// A permanently unsubscribed kind exhausts retries into river's
		// discarded set (7-day retention, inspectable/replayable) rather than
		// silently vanishing as completed.
		d.log.Warn("events: no subscriber for kind, retry scheduled",
			"kind", a.EventKind, "workspace_id", a.WorkspaceID)
		return fmt.Errorf("events: no subscriber for event kind %q", a.EventKind)
	}
	ev := Event{
		Kind:           a.EventKind,
		WorkspaceID:    a.WorkspaceID,
		Payload:        []byte(a.Payload),
		IDempotencyKey: a.IDempotencyKey,
	}
	var firstErr error
	for _, h := range handlers {
		if err := h(ctx, ev); err != nil {
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	if firstErr != nil {
		if job.JobRow != nil && job.Attempt >= job.MaxAttempts {
			d.log.Error("events: handler exhausted retries, job discarded",
				"kind", a.EventKind, "workspace_id", a.WorkspaceID,
				"idempotency_key", a.IDempotencyKey,
				"attempts", job.Attempt, "err", firstErr)
		}
		return firstErr
	}
	return nil
}

var _ river.Worker[eventArgs] = (*dispatcher)(nil)
