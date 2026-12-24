package app

import (
	"context"
	"time"

	"github.com/haozing/ploykit/platform/workers"
)

// workerRegistrar adapts *workers.Workers to the narrow WorkerRegistrar
// interface (the concrete Add/SetDrainBudget methods return *Workers, which
// does not match the void-returning interface signatures).
type workerRegistrar struct {
	w *workers.Workers
}

func (r workerRegistrar) Add(w workers.Worker) {
	if r.w != nil {
		r.w.Add(w)
	}
}

func (r workerRegistrar) SetDrainBudget(name string, budget time.Duration) {
	if r.w != nil {
		r.w.SetDrainBudget(name, budget)
	}
}

// OnShutdown registers a cleanup callback executed after the HTTP server stops
// and workers drain. Callbacks run sequentially with a bounded context.
func (a *App) OnShutdown(fn func(ctx context.Context) error) {
	if fn == nil {
		return
	}
	a.mu.Lock()
	a.shutdownHooks = append(a.shutdownHooks, fn)
	a.mu.Unlock()
}

func (a *App) runShutdownHooks() {
	a.mu.Lock()
	hooks := append([]func(context.Context) error(nil), a.shutdownHooks...)
	a.mu.Unlock()
	for _, fn := range hooks {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := fn(ctx); err != nil && a.log != nil {
			a.log.Warn("shutdown hook failed", "err", err)
		}
		cancel()
	}
}
