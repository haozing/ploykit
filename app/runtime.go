package app

import (
	"context"
	"net/http"
	"time"

	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	analyticsapp "github.com/haozing/ploykit/analytics/app"
	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/events"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/platform/workers"
	"github.com/haozing/ploykit/platform/wsx"
	"github.com/haozing/ploykit/quota"
	"github.com/haozing/ploykit/settings"
	webhooksapp "github.com/haozing/ploykit/webhooks/app"
	workspaceapp "github.com/haozing/ploykit/workspace/app"
)

// AuditRecorder is the audit sink exposed to Features. It mirrors the shape of
// *audit.Recorder's Record / RecordTx without forcing Features to import the
// audit domain (A3); App adapts its own *audit.Recorder.
type AuditRecorder interface {
	Record(ctx context.Context, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any)
	RecordTx(ctx context.Context, tx pgx.Tx, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any) error
}

// WorkerRegistrar is the worker registration surface exposed to Features and
// the profile. SetDrainBudget is included because long-running workers (video
// renders) must declare a drain window longer than the shared 45s window.
type WorkerRegistrar interface {
	Add(w workers.Worker)
	SetDrainBudget(name string, budget time.Duration)
}

// ShutdownRegistrar collects cleanup callbacks executed after the HTTP server
// stops and the worker drain completes.
type ShutdownRegistrar interface {
	OnShutdown(fn func(ctx context.Context) error)
}

// RenderControl is the renderx surface exposed to Features: route/dependency
// registration (used by content's RouteRegistrar), cache invalidation, and
// IndexNow pushes.
type RenderControl interface {
	RegisterPaths(pattern string, fn renderx.PathsFn)
	RegisterLoader(pattern string, fn renderx.LoaderFn)
	RegisterDep(pagePattern, dependsOnPattern string)
	Invalidate(ctx context.Context, pattern string, params renderx.Params) error
	IndexNow(ctx context.Context, deps renderx.IndexNowDeps, urls []string) error
}

// MCPRegistrar lets Features register tools on the MCP control plane. When
// MCPEnabled is false OnMCP is a no-op (callbacks are never stored or run).
type MCPRegistrar interface {
	OnMCP(fn func(*mcp.Server))
	Enabled() bool
}

// Runtime is the complete dependency surface a Feature receives — not just
// Mux/Pool/Settings. Every object a Feature needs has a typed getter; Features
// never reach into App's internal fields.
type Runtime interface {
	Config() Config
	Pool() *pgxpool.Pool
	Logger() *slog.Logger
	Mux() *webx.Mux
	Settings() *settings.Store
	Audit() AuditRecorder
	Authz() *authz.Authorizer
	Events() *events.Emitter
	Workers() WorkerRegistrar
	Shutdown() ShutdownRegistrar
	Render() RenderControl
	MCP() MCPRegistrar
}

// WorkspaceRuntime exposes the workspace repository used by Full-profile
// Features for membership checks. The workspace header middleware is exposed
// separately through SaaSRuntime.WsMW so a Feature never depends on the
// workspace service.
type WorkspaceRuntime interface {
	Repo() workspaceapp.Repo
}

// SaaSRuntime is the Full-profile dependency surface: Runtime plus the SaaS
// domain services. Site Features declare Runtime; Full Features declare
// SaaSRuntime.
//
// Frozen 2026-12-16 by Task 1.2 (task + video vertical slices): the getter
// set below is exactly what the shell and those two slices consume. Adding a
// getter later requires an ADR note (docs/superpowers/plans/
// 2026-12-16-site-factory-implementation.md §4.1).
type SaaSRuntime interface {
	Runtime
	Workspace() WorkspaceRuntime
	Quota() *quota.Service
	Analytics() *analyticsapp.TrackService
	Webhooks() *webhooksapp.WebhookService
	Storagex() storagex.Store
	Hub() *wsx.Hub
	WsMW() func(http.Handler) http.Handler
}

// Feature is one installable capability. Install runs after core infrastructure
// (DB, migrations, settings) and before the HTTP shell / render pipeline mount.
type Feature interface {
	Name() string
	Install(ctx context.Context, rt Runtime) error
}

// SaaSFeature is a Feature that needs the full SaaS dependency surface.
type SaaSFeature interface {
	Name() string
	Install(ctx context.Context, rt SaaSRuntime) error
}

// Profile owns the domain installation step of App.New. The unexported method
// keeps external packages from implementing arbitrary profiles; use
// ProfileFunc for a function adapter until the built-in Full/Site profiles
// land.
type Profile interface {
	install(a *App, cfg Config) error
}

// ProfileFunc adapts a function to Profile.
type ProfileFunc func(a *App, cfg Config) error

func (f ProfileFunc) install(a *App, cfg Config) error {
	if f == nil {
		return nil
	}
	return f(a, cfg)
}
