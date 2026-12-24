package video

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	analyticsapp "github.com/haozing/ploykit/analytics/app"
	"github.com/haozing/ploykit/app"
	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/events"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/platform/workers"
	"github.com/haozing/ploykit/platform/wswire"
	"github.com/haozing/ploykit/platform/wsx"
	"github.com/haozing/ploykit/quota"
	"github.com/haozing/ploykit/settings"
	webhooksapp "github.com/haozing/ploykit/webhooks/app"
	workspaceapp "github.com/haozing/ploykit/workspace/app"
)

type featureAudit struct{}

func (featureAudit) Record(context.Context, *string, *webx.Principal, string, string, string, map[string]any) {
}

func (featureAudit) RecordTx(context.Context, pgx.Tx, *string, *webx.Principal, string, string, string, map[string]any) error {
	return nil
}

type featureWorkspaceRepo struct{ workspaceapp.Repo }

func (featureWorkspaceRepo) GetMember(context.Context, string, string) (workspaceapp.Member, bool, error) {
	return workspaceapp.Member{}, false, nil
}

type featureWorkspace struct{ repo workspaceapp.Repo }

func (w featureWorkspace) Service() *workspaceapp.WorkspaceService { return nil }
func (w featureWorkspace) Repo() workspaceapp.Repo                 { return w.repo }
func (w featureWorkspace) WsMW() func(http.Handler) http.Handler   { return featurePassthrough }
func featurePassthrough(next http.Handler) http.Handler            { return next }

type featureWorkers struct {
	names   []string
	budgets map[string]time.Duration
}

func (w *featureWorkers) Add(worker workers.Worker) { w.names = append(w.names, worker.Name()) }
func (w *featureWorkers) SetDrainBudget(name string, budget time.Duration) {
	if w.budgets == nil {
		w.budgets = map[string]time.Duration{}
	}
	w.budgets[name] = budget
}

type featureShutdown struct {
	hooks []func(context.Context) error
}

func (s *featureShutdown) OnShutdown(fn func(context.Context) error) {
	s.hooks = append(s.hooks, fn)
}

type featureMCP struct {
	callbacks []func(*mcp.Server)
}

func (m *featureMCP) OnMCP(fn func(*mcp.Server)) { m.callbacks = append(m.callbacks, fn) }
func (m *featureMCP) Enabled() bool              { return true }

type featureRuntime struct {
	cfg       app.Config
	log       *slog.Logger
	mux       *webx.Mux
	pool      *pgxpool.Pool
	store     storagex.Store
	authz     *authz.Authorizer
	audit     app.AuditRecorder
	workers   *featureWorkers
	shutdown  *featureShutdown
	mcp       *featureMCP
	workspace featureWorkspace
	quota     *quota.Service
	hub       *wsx.Hub
}

func (r *featureRuntime) Config() app.Config                    { return r.cfg }
func (r *featureRuntime) Pool() *pgxpool.Pool                   { return r.pool }
func (r *featureRuntime) Logger() *slog.Logger                  { return r.log }
func (r *featureRuntime) Mux() *webx.Mux                        { return r.mux }
func (r *featureRuntime) Settings() *settings.Store             { return nil }
func (r *featureRuntime) Audit() app.AuditRecorder              { return r.audit }
func (r *featureRuntime) Authz() *authz.Authorizer              { return r.authz }
func (r *featureRuntime) Events() *events.Emitter               { return nil }
func (r *featureRuntime) Workers() app.WorkerRegistrar          { return r.workers }
func (r *featureRuntime) Shutdown() app.ShutdownRegistrar       { return r.shutdown }
func (r *featureRuntime) Render() app.RenderControl             { return nil }
func (r *featureRuntime) MCP() app.MCPRegistrar                 { return r.mcp }
func (r *featureRuntime) Workspace() app.WorkspaceRuntime       { return r.workspace }
func (r *featureRuntime) Quota() *quota.Service                 { return r.quota }
func (r *featureRuntime) Analytics() *analyticsapp.TrackService { return nil }
func (r *featureRuntime) Webhooks() *webhooksapp.WebhookService { return nil }
func (r *featureRuntime) Storagex() storagex.Store              { return r.store }
func (r *featureRuntime) Hub() *wsx.Hub                         { return r.hub }
func (r *featureRuntime) WsMW() func(http.Handler) http.Handler {
	return featurePassthrough
}

func newFeatureRuntime(t *testing.T) *featureRuntime {
	t.Helper()
	// A closed pool is non-nil (river's driver requires PoolIsSet) while the
	// install-time orphan sweep fails fast with "closed pool" instead of
	// touching a real database.
	pool, err := pgxpool.New(context.Background(), "postgres://test:test@127.0.0.1:1/test?sslmode=disable")
	require.NoError(t, err)
	pool.Close()

	store, err := storagex.NewLocal(t.TempDir())
	require.NoError(t, err)

	catalog := authz.NewCatalog(append(authz.DefaultPerms(), "video:read", "video:write", "video:render")...)
	roles := authz.DefaultRoles().Clone()
	roles.Grant(authz.RoleOwner, "video:read", "video:write", "video:render")
	roles.Grant(authz.RoleAdmin, "video:read", "video:write", "video:render")
	roles.Grant(authz.RoleMember, "video:read", "video:write")

	return &featureRuntime{
		log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		mux:      webx.NewMux(),
		pool:     pool,
		store:    store,
		authz:    authz.New(catalog, roles),
		audit:    featureAudit{},
		workers:  &featureWorkers{},
		shutdown: &featureShutdown{},
		mcp:      &featureMCP{},
		workspace: featureWorkspace{
			repo: featureWorkspaceRepo{},
		},
		quota: quota.NewService(pool),
		hub:   wsx.NewHub(slog.New(slog.NewTextHandler(io.Discard, nil))),
	}
}

func TestFeatureInstall(t *testing.T) {
	rt := newFeatureRuntime(t)
	// StopWait is derived from the resolved JobTimeout + margin (96m).
	stopWait := 96 * time.Minute
	f := &Feature{
		TmpDir:     t.TempDir(),
		MaxWorkers: 1,
		JobTimeout: 95 * time.Minute,
	}
	assert.Equal(t, "video", f.Name())
	require.NoError(t, f.Install(context.Background(), rt))

	t.Run("routes", func(t *testing.T) {
		var got []string
		for _, ri := range rt.mux.Routes() {
			if ri.Method != "" {
				got = append(got, ri.Method+" "+ri.Path)
			}
		}
		sort.Strings(got)
		want := []string{
			"DELETE /api/video/projects/{id}",
			"GET /api/video/component-variants/{variantID}",
			"GET /api/video/component-variants/{variantID}/review/evidence",
			"GET /api/video/components",
			"GET /api/video/components/{variantID}/export",
			"GET /api/video/effects",
			"GET /api/video/files/{key...}",
			"GET /api/video/projects",
			"GET /api/video/projects/{id}",
			"GET /api/video/projects/{id}/preview.html",
			"GET /api/video/projects/{id}/renders",
			"GET /api/video/projects/{id}/scene/review",
			"GET /api/video/renders/{id}",
			"GET /api/video/renders/{id}/review",
			"GET /api/video/templates",
			"POST /api/video/assets",
			"POST /api/video/component-variants/{variantID}/review",
			"POST /api/video/component-variants/{variantID}/review/evidence",
			"POST /api/video/components/compile",
			"POST /api/video/components/import",
			"POST /api/video/nodes",
			"POST /api/video/projects",
			"POST /api/video/projects/{id}/compose",
			"POST /api/video/projects/{id}/renders",
			"POST /api/video/projects/{id}/scene",
			"POST /api/video/projects/{id}/scene/adopt",
			"POST /api/video/projects/{id}/scene/review",
			"POST /api/video/renders/{id}/cancel",
			"POST /api/video/renders/{id}/review",
			"POST /api/video/tempo/analyze",
			"PUT /api/video/projects/{id}/components/{elementID}/variant",
			"PUT /api/video/projects/{id}/ir",
		}
		sort.Strings(want)
		assert.Equal(t, want, got)
	})

	t.Run("mcp tools", func(t *testing.T) {
		require.Len(t, rt.mcp.callbacks, 1)
		s := mcp.NewServer(&mcp.Implementation{Name: "video-feature-test"}, nil)
		rt.mcp.callbacks[0](s)
		names := listToolNames(t, s)
		assert.Len(t, names, 43)
		for _, n := range names {
			assert.Contains(t, n, "video_")
		}
		assert.Contains(t, names, "video_compose")
		assert.Contains(t, names, "video_embed_node")
		assert.Contains(t, names, "video_snapshot_frame")
		assert.Contains(t, names, "video_render_frames")
	})

	t.Run("workers and drain budget", func(t *testing.T) {
		assert.ElementsMatch(t, []string{"video_render_queue", "video_render_reconciler"}, rt.workers.names)
		assert.Equal(t, stopWait, rt.workers.budgets["video_render_queue"])
	})

	t.Run("shutdown hook closes render pool", func(t *testing.T) {
		require.Len(t, rt.shutdown.hooks, 1)
		require.NoError(t, rt.shutdown.hooks[0](context.Background()))
	})

	t.Run("ws scope and authorize gate", func(t *testing.T) {
		assert.True(t, wswire.IsRegisteredScope("video"))
		// The video feature registers a per-scope authorizer rather than
		// overwriting the hub-wide fallback (other features may register their
		// own scopes). Duplicate registration must therefore be rejected.
		assert.Nil(t, rt.hub.Authorize)
		assert.Error(t, rt.hub.RegisterScopeAuthorizer("video", func(context.Context, *webx.Principal, string, string, string) bool {
			return true
		}))
	})
}

func TestFeatureResolveConfig_JobTimeoutAndStopWait(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		t.Setenv("CAPX_RENDER_JOB_TIMEOUT", "")
		cfg, err := (&Feature{}).resolveConfig()
		require.NoError(t, err)
		assert.Equal(t, 95*time.Minute, cfg.jobTimeout)
		assert.Equal(t, 96*time.Minute, cfg.stopWait, "stopWait derives from jobTimeout + margin")
	})
	t.Run("struct JobTimeout drives stopWait", func(t *testing.T) {
		t.Setenv("CAPX_RENDER_JOB_TIMEOUT", "")
		cfg, err := (&Feature{JobTimeout: 30 * time.Minute}).resolveConfig()
		require.NoError(t, err)
		assert.Equal(t, 30*time.Minute, cfg.jobTimeout)
		assert.Equal(t, 31*time.Minute, cfg.stopWait)
	})
	for _, raw := range []string{"0s", "-5m", "garbage"} {
		t.Run("env "+raw+" falls back to default", func(t *testing.T) {
			t.Setenv("CAPX_RENDER_JOB_TIMEOUT", raw)
			cfg, err := (&Feature{}).resolveConfig()
			require.NoError(t, err)
			assert.Equal(t, 95*time.Minute, cfg.jobTimeout)
			assert.Equal(t, 96*time.Minute, cfg.stopWait)
		})
	}
	t.Run("explicit StopWait must exceed JobTimeout", func(t *testing.T) {
		t.Setenv("CAPX_RENDER_JOB_TIMEOUT", "")
		_, err := (&Feature{JobTimeout: 95 * time.Minute, StopWait: 16 * time.Minute}).resolveConfig()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "StopWait")
		_, err = (&Feature{JobTimeout: 30 * time.Minute, StopWait: 31 * time.Minute}).resolveConfig()
		require.NoError(t, err)
	})
	t.Run("negative StopWait rejected", func(t *testing.T) {
		_, err := (&Feature{JobTimeout: 30 * time.Minute, StopWait: -time.Minute}).resolveConfig()
		require.Error(t, err)
	})
}

func listToolNames(t *testing.T, s *mcp.Server) []string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ct, st := mcp.NewInMemoryTransports()
	go func() { _ = s.Run(ctx, st) }() //nolint:errcheck — transport errors only on teardown
	c := mcp.NewClient(&mcp.Implementation{Name: "test-client"}, nil)
	cs, err := c.Connect(ctx, ct, nil)
	require.NoError(t, err)
	defer func() { _ = cs.Close() }()
	res, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	names := make([]string, 0, len(res.Tools))
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	return names
}
