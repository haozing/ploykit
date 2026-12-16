package task

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	analyticsapp "github.com/haozing/ploykit/analytics/app"
	"github.com/haozing/ploykit/app"
	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/events"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/platform/wsx"
	"github.com/haozing/ploykit/quota"
	"github.com/haozing/ploykit/settings"
	webhooksapp "github.com/haozing/ploykit/webhooks/app"
)

// featureRuntime is a minimal SaaSRuntime stub: enough to prove the Feature
// wire-up without a database. Only the mux and authorizer are live; the
// domain handlers are closures that are not dereferenced until a request.
type featureRuntime struct {
	mux   *webx.Mux
	authz *authz.Authorizer
}

func newFeatureRuntime() *featureRuntime {
	catalog := authz.NewCatalog(append(authz.DefaultPerms(), "tasks:read", "tasks:write")...)
	return &featureRuntime{
		mux:   webx.NewMux(),
		authz: authz.New(catalog, authz.DefaultRoles()),
	}
}

func (r *featureRuntime) Config() app.Config                    { return app.Config{} }
func (r *featureRuntime) Pool() *pgxpool.Pool                   { return nil }
func (r *featureRuntime) Logger() *slog.Logger                  { return slog.Default() }
func (r *featureRuntime) Mux() *webx.Mux                        { return r.mux }
func (r *featureRuntime) Settings() *settings.Store             { return nil }
func (r *featureRuntime) Audit() app.AuditRecorder              { return nil }
func (r *featureRuntime) Authz() *authz.Authorizer              { return r.authz }
func (r *featureRuntime) Events() *events.Emitter               { return nil }
func (r *featureRuntime) Workers() app.WorkerRegistrar          { return nil }
func (r *featureRuntime) Shutdown() app.ShutdownRegistrar       { return nil }
func (r *featureRuntime) Render() app.RenderControl             { return nil }
func (r *featureRuntime) MCP() app.MCPRegistrar                 { return nil }
func (r *featureRuntime) Workspace() app.WorkspaceRuntime       { return nil }
func (r *featureRuntime) Quota() *quota.Service                 { return nil }
func (r *featureRuntime) Analytics() *analyticsapp.TrackService { return nil }
func (r *featureRuntime) Webhooks() *webhooksapp.WebhookService { return nil }
func (r *featureRuntime) Storagex() storagex.Store              { return nil }
func (r *featureRuntime) Hub() *wsx.Hub                         { return nil }
func (r *featureRuntime) WsMW() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler { return next }
}

func TestFeatureInstallRegistersSevenRoutes(t *testing.T) {
	rt := newFeatureRuntime()
	f := NewFeature()
	require.NotNil(t, f)
	assert.Equal(t, "task", f.Name())
	require.NoError(t, f.Install(context.Background(), rt))

	var got []string
	for _, ri := range rt.mux.Routes() {
		if ri.Method != "" {
			got = append(got, ri.Method+" "+ri.Path)
		}
	}
	sort.Strings(got)
	want := []string{
		"DELETE /api/tasks/{taskId}",
		"GET /api/task-stats",
		"GET /api/tasks",
		"GET /api/tasks/{taskId}",
		"PATCH /api/tasks/{taskId}",
		"POST /api/tasks",
		"POST /api/tasks/{taskId}/done",
	}
	assert.Equal(t, want, got)

	// The wired handler chain is live: an anonymous request reaches the
	// authz gate and is rejected with 401 (not 404/405).
	rec := httptest.NewRecorder()
	rt.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/tasks", nil))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestFeatureInstallNilRuntime(t *testing.T) {
	err := NewFeature().Install(context.Background(), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nil runtime")
}
