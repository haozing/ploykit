package app

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/haozing/ploykit/platform/webx"
)

// newHealth builds the readiness probe registry: a live DB ping and the
// worker health check. Split out from App so both probes can be exercised
// without a real database or worker pool.
func newHealth(ping func(context.Context) error, workersHealthy func() bool) *webx.Health {
	health := webx.NewHealth()
	health.AddCheck("db", func(ctx context.Context) error {
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return ping(pingCtx)
	})
	health.AddCheck("workers", func(_ context.Context) error {
		if workersHealthy() {
			return nil
		}
		return errors.New("worker crashed or not started")
	})
	return health
}

func mountHealthRoutes(mux webx.Router, health *webx.Health) {
	mux.HandleFunc("GET /healthz", health.Liveness())
	mux.HandleFunc("GET /readyz", health.Readiness())
}

func (a *App) mountHealth(mux webx.Router) {
	ping := func(ctx context.Context) error {
		if a.db != nil {
			return a.db.Ping(ctx)
		}
		if a.pool != nil {
			return a.pool.Ping(ctx)
		}
		return errors.New("database not connected")
	}
	healthy := func() bool { return a.workers != nil && a.workers.AllHealthy() }
	mountHealthRoutes(mux, newHealth(ping, healthy))
}

// stdlibDB exposes the pool over database/sql for checks that want plain SQL
// (the doctor's river schema probe) without dragging pgx into devx.
func stdlibDB(pool *pgxpool.Pool) *sql.DB {
	return stdlib.OpenDB(*pool.Config().ConnConfig)
}
