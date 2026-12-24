package main

import (
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	adminhttp "github.com/haozing/ploykit/admin/adapters/http"
	"github.com/haozing/ploykit/platform/webx"

	"myproduct/internal/acquisition"
)

// mountAcquisitionAdmin mounts the read-only acquisition funnel admin endpoint
// (Task 4.3, ADR 0021 §5):
//
//	GET /api/admin/acquisition?days=30
//
// The route is protected by the framework platform-admin guard
// (adminhttp.PlatformAdminGuard: platform admin only, browser session only,
// no impersonated session, no PAT). Query semantic rules (rolling UTC window,
// cohort, revenue policy) are documented in the response's policy object and
// in example/internal/acquisition.
//
// Integration: call this from installExampleProducts in
// example/cmd/app/main.go, immediately after the pricing SSR loader is
// registered (around line 233), where mux, pool and log are already in scope:
//
//	mountAcquisitionAdmin(mux, pool, log)
//
// (main.go is outside this slice's file ownership: the coordinator adds the
// call together with docs/openapi.yaml, tools/check_api.py and the runtime
// route-contract test count.)
func mountAcquisitionAdmin(mux webx.Router, pool *pgxpool.Pool, log *slog.Logger) {
	h := &acquisition.Handler{
		Querier: acquisition.NewPostgresStore(pool),
		Now:     time.Now,
		Log:     log,
	}
	mux.Handle("GET /api/admin/acquisition", adminhttp.PlatformAdminGuard()(h))
}
