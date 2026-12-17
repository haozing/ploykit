package http

import (
	"context"
	"io"
	"net/http"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/admin/app"
	"github.com/haozing/ploykit/audit"
	"github.com/haozing/ploykit/platform/webx"
)

// coreGuardRepo implements the parts of app.Repo the admin core handlers touch
// so the guard matrix can drive every core route past PlatformAdminGuard
// without a database. fakeRepo supplies the shared subset.
type coreGuardRepo struct{ *fakeRepo }

func (r *coreGuardRepo) GetStats(context.Context) (*app.PlatformStats, error) {
	return &app.PlatformStats{}, nil
}
func (r *coreGuardRepo) GetUserByID(context.Context, string) (app.AdminUser, bool, error) {
	return app.AdminUser{}, false, nil
}
func (r *coreGuardRepo) ListWorkspaceMembers(context.Context, string) ([]app.WsMember, error) {
	return nil, nil
}
func (r *coreGuardRepo) GetWorkspaceByID(context.Context, string) (app.AdminWorkspace, bool, error) {
	return app.AdminWorkspace{}, false, nil
}
func (r *coreGuardRepo) ListAudit(context.Context, string, int) ([]app.AuditEntry, error) {
	return nil, nil
}
func (r *coreGuardRepo) UserIDsByEmailPrefix(context.Context, string, int) ([]string, error) {
	return []string{}, nil
}
func (r *coreGuardRepo) QueryAuditExt(context.Context, audit.ListQuery, []string) ([]app.AuditEntry, int, error) {
	return nil, 0, nil
}
func (r *coreGuardRepo) ExportAuditCSV(context.Context, audit.ListQuery, []string, int, io.Writer) (bool, error) {
	return false, nil
}
func (r *coreGuardRepo) ExportUserdata(context.Context, string) (map[string]any, error) {
	return map[string]any{}, nil
}
func (r *coreGuardRepo) ListSSOProviders(context.Context) ([]app.SSOProviderRow, error) {
	return nil, nil
}

// coreRouteSet is the exact pattern set of adminhttp.MountCore: the 9 core
// routes (analytics + recent events; no workspaces) plus the 11 user-ops routes
// (including Task 2.1's POST /api/admin/users). Workspaces / plans / orders /
// billing / SSO / webhooks belong to Mount / MountWsOps / MountBillingOps and
// must stay out.
var coreRouteSet = []string{
	"DELETE /api/admin/users/{id}",
	"GET /api/admin/analytics",
	"GET /api/admin/analytics/recent",
	"GET /api/admin/audit",
	"GET /api/admin/audit/export.csv",
	"GET /api/admin/stats",
	"GET /api/admin/users",
	"GET /api/admin/users/{id}",
	"GET /api/admin/users/{id}/export",
	"GET /api/admin/users/{id}/pats",
	"PATCH /api/admin/users/{id}/admin",
	"PATCH /api/admin/users/{id}/status",
	"POST /api/admin/users",
	"POST /api/admin/users/{id}/impersonate",
	"POST /api/admin/users/{id}/kick",
	"POST /api/admin/users/{id}/mark-verified",
	"POST /api/admin/users/{id}/password-reset",
	"POST /api/admin/users/{id}/pats/{patID}/revoke",
	"POST /api/admin/users/{id}/resend-verification",
	"POST /api/admin/users/{id}/sessions/{sid}/revoke",
}

func TestMountCoreRouteSet(t *testing.T) {
	mux := webx.NewMux()
	MountCore(mux, CoreDeps{Deps: Deps{Svc: app.NewAdminService(&fakeRepo{}, func() time.Time { return time.Now() })}})

	var got []string
	for _, r := range mux.Routes() {
		require.NotEmpty(t, r.Method, "MountCore must not register method-less mounts")
		got = append(got, r.Pattern)
	}
	sort.Strings(got)
	want := append([]string(nil), coreRouteSet...)
	sort.Strings(want)
	assert.Equal(t, want, got)

	for _, r := range mux.Routes() {
		for _, forbidden := range []string{
			"/api/admin/workspaces", "/api/admin/orders", "/api/admin/plans",
			"/api/admin/billing", "/api/admin/sso", "/api/admin/webhook-deliveries",
			"/api/admin/notify",
		} {
			assert.NotContains(t, r.Path, forbidden, "MountCore must not register %s", r.Path)
		}
	}
}

func TestMountFullStillIncludesWorkspaces(t *testing.T) {
	mux := webx.NewMux()
	Mount(mux, Deps{Svc: app.NewAdminService(&fakeRepo{}, func() time.Time { return time.Now() })})
	patterns := map[string]bool{}
	for _, r := range mux.Routes() {
		patterns[r.Pattern] = true
	}
	assert.True(t, patterns["GET /api/admin/workspaces"], "Mount keeps the full admin surface")
	assert.True(t, patterns["PATCH /api/admin/workspaces/{id}/plan"])
	assert.True(t, patterns["GET /api/admin/analytics/recent"], "recent events is core, shared with MountCore")
	assert.Len(t, mux.Routes(), 11, "Mount registers the full core + workspaces route count")
}

func TestMountCoreGuards(t *testing.T) {
	mux := http.NewServeMux()
	svc := app.NewAdminService(&coreGuardRepo{&fakeRepo{}}, func() time.Time { return time.Now() })
	MountCore(mux, CoreDeps{Deps: Deps{Svc: svc}})

	var cases []struct{ method, path string }
	for _, pattern := range coreRouteSet {
		method, path := splitPattern(t, pattern)
		cases = append(cases, struct{ method, path string }{method, concreteAdminPath(path)})
	}
	guardMatrix(t, mux, cases)
}

func splitPattern(t *testing.T, pattern string) (method, path string) {
	t.Helper()
	i := 0
	for i < len(pattern) && pattern[i] != ' ' {
		i++
	}
	require.Less(t, i, len(pattern))
	return pattern[:i], pattern[i+1:]
}

// concreteAdminPath substitutes harmless values for path wildcards so the
// request reaches the guard exactly like a production request would.
func concreteAdminPath(path string) string {
	out := ""
	for i := 0; i < len(path); i++ {
		switch {
		case path[i] == '{':
			end := i
			for end < len(path) && path[end] != '}' {
				end++
			}
			out += "x1"
			i = end
		default:
			out += string(path[i])
		}
	}
	return out
}
