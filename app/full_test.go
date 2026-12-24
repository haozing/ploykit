package app

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/legal"
	"github.com/haozing/ploykit/platform/pg"
	"github.com/haozing/ploykit/platform/webx"
	workspacehttp "github.com/haozing/ploykit/workspace/adapters/http"
)

func TestResolveFullOptionsDefaultsAndOverrides(t *testing.T) {
	cfg := Config{SiteURL: "https://site.example"}

	got := resolveFullOptions(FullOptions{}, cfg)
	assert.Equal(t, "ploykit-example", got.MFAIssuer)
	assert.Equal(t, "CNY", got.Billing.Currency)
	assert.Equal(t, "http://localhost:5173/billing/success", got.Billing.SuccessURL)
	assert.Equal(t, "https://site.example", got.OAuthCallbackBaseURL)
	assert.Empty(t, got.LegalDocs, "nil LegalDocs = legal retention disabled (no ghost terms)")

	explicitDocs := []legal.Doc{{
		Key: "terms", Version: "2.0",
		EffectiveFrom: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		BillingModel:  legal.BillingV1Subscription,
	}}
	custom := resolveFullOptions(FullOptions{
		MFAIssuer:            "custom-issuer",
		Billing:              BillingOptions{Currency: "USD", SuccessURL: "https://pay.example/done"},
		OAuthCallbackBaseURL: "https://api.example",
		LegalDocs:            explicitDocs,
	}, cfg)
	assert.Equal(t, "custom-issuer", custom.MFAIssuer)
	assert.Equal(t, "USD", custom.Billing.Currency)
	assert.Equal(t, "https://pay.example/done", custom.Billing.SuccessURL)
	assert.Equal(t, "https://api.example", custom.OAuthCallbackBaseURL)
	assert.Equal(t, explicitDocs, custom.LegalDocs)
}

type trivialFullFeature struct {
	installed      bool
	sawQuota       bool
	sawAnalytics   bool
	sawWebhooks    bool
	sawHub         bool
	sawWorkspace   bool
	sawWsMW        bool
	orderIncrement func()
}

func (f *trivialFullFeature) Name() string { return "trivial" }

func (f *trivialFullFeature) Install(_ context.Context, rt SaaSRuntime) error {
	f.installed = true
	f.sawQuota = rt.Quota() != nil
	f.sawAnalytics = rt.Analytics() != nil
	f.sawWebhooks = rt.Webhooks() != nil
	f.sawHub = rt.Hub() != nil
	f.sawWorkspace = rt.Workspace() != nil && rt.Workspace().Repo() != nil
	f.sawWsMW = rt.WsMW() != nil
	if f.orderIncrement != nil {
		f.orderIncrement()
	}
	rt.Mux().HandleFunc("GET /api/test/trivial", func(http.ResponseWriter, *http.Request) {})
	return nil
}

func TestFullProfileAssembly(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; Full profile assembly needs a database")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var strongCalled bool
	var order []string
	feature := &trivialFullFeature{orderIncrement: func() { order = append(order, "feature") }}
	var afterSawFeature bool
	cfg := Config{
		DatabaseURL: dsn,
		Lang:        "zh-CN",
		SiteURL:     "http://localhost:5173",
		Metrics:     MetricsConfig{Enabled: false},
		DevEnabled:  true,
		Env:         func(string) string { return "" },
	}
	opts := FullOptions{
		ConfigureAuthz: func(catalog *authz.Catalog, roles *authz.RoleSet) {
			catalog.Register("test:perm")
			roles.Grant(authz.RoleMember, "test:perm")
		},
		StrongAuthorization: func(db *pg.DB, authCfg webx.AuthConfig, log *slog.Logger) (func(http.Handler) http.Handler, error) {
			strongCalled = db != nil && authCfg.CookieName != "" && log != nil
			return func(next http.Handler) http.Handler { return next }, nil
		},
		NotificationTypes: []NotificationType{{Type: "test.event", Label: "Test", Description: "test type"}},
		AfterInstall: func(_ context.Context, a *App) error {
			afterSawFeature = feature.installed
			order = append(order, "after")
			return nil
		},
	}

	a, err := New(ctx, cfg, Full(opts, feature), WithCSRFExemptPrefixes("/webhooks/billing/"))
	require.NoError(t, err)
	t.Cleanup(func() {
		cancel()
		a.Close()
	})

	require.True(t, feature.installed)
	assert.True(t, feature.sawQuota, "Full must supply quota before extra features")
	assert.True(t, feature.sawAnalytics, "Full must supply analytics before extra features")
	assert.True(t, feature.sawWebhooks, "Full must supply webhooks before extra features")
	assert.True(t, feature.sawHub, "Full must supply hub before extra features")
	assert.True(t, feature.sawWorkspace, "Full must supply workspace repo before extra features")
	assert.True(t, feature.sawWsMW, "Full must supply ws middleware before extra features")
	assert.True(t, afterSawFeature, "AfterInstall must run after extra features")
	assert.Equal(t, []string{"feature", "after"}, order)
	assert.True(t, strongCalled, "StrongAuthorization hook must be invoked")
	assert.True(t, a.Authz().Catalog().Has("test:perm"), "ConfigureAuthz catalog registration must apply")
	assert.NotNil(t, a.Settings())
	assert.NotNil(t, a.Quota())
	assert.NotNil(t, a.Analytics())
	assert.NotNil(t, a.Webhooks())
	assert.NotNil(t, a.Hub())
	assert.NotNil(t, a.Workspace().Repo())

	// Runtime endpoint set (same convention as example's routes contract test:
	// method routes from the root mux + workspace subroutes).
	seen := map[string]bool{}
	count := 0
	add := func(method, path string) {
		if method == "" {
			return
		}
		key := method + " " + path
		if !seen[key] {
			seen[key] = true
			count++
		}
	}
	for _, ri := range a.Mux().Routes() {
		add(ri.Method, ri.Path)
	}
	for _, ri := range workspacehttp.SubrouteInfos() {
		add(ri.Method, ri.Path)
	}

	// Representative route per framework domain (analytics has no HTTP routes
	// — its service is asserted above; provisioning has none — covered by the
	// cold-boot fidelity lane).
	for _, pattern := range []string{
		"GET /api/admin/settings",
		"POST /auth/login",
		"GET /api/workspaces",
		"GET /api/workspaces/{id}/members",
		"GET /api/usage",
		"GET /api/billing/plans",
		"GET /api/admin/stats",
		"POST /api/admin/users",
		"GET /api/notifications",
		"GET /api/audit",
		"GET /api/workspaces/{workspaceId}/webhooks/subscriptions",
		"GET /api/schedules",
		"POST /api/legal/acceptances",
		"GET /api/notification-types",
		"GET /ws",
		"GET /api/test/trivial",
	} {
		assert.True(t, seen[pattern], "missing framework/product route %s", pattern)
	}
	// 156 = example contract total 191 - product routes absent from this test
	// (task 7 + video 16 + blog 12 + uploads 2 = 37) + trivial feature 1 +
	// method-scoped GET /robots.txt (SEO companions are GET-only now).
	assert.Equal(t, 156, count, "Full framework routes + shell + trivial feature drifted; got %v", sortedKeys(seen))
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
