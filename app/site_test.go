package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/content"
	identityapp "github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/settings"
)

func TestSiteOptionsShape(t *testing.T) {
	typ := reflect.TypeOf(SiteOptions{})
	require.Equal(t, 2, typ.NumField(), "SiteOptions is the explicit minimal surface: Site + Notify only")
	assert.Equal(t, "Site", typ.Field(0).Name)
	assert.Equal(t, "Notify", typ.Field(1).Name)
	assert.Equal(t, "*app.NotifyOptions", typ.Field(1).Type.String())
	assert.False(t, typ.Field(1).Type.Elem().Field(0).Type.Kind() == reflect.Invalid)
}

func TestResolveSiteConfig(t *testing.T) {
	cfg := Config{Lang: "en"}
	base := SiteConfig{
		Name:        " BeadSize ",
		Lang:        "",
		DefaultLang: "",
		Collections: []content.Collection{{Key: "guides", BasePath: "/guides", Tags: true}},
	}

	t.Run("defaults and normalization", func(t *testing.T) {
		got, err := resolveSiteConfig(base, cfg)
		require.NoError(t, err)
		assert.Equal(t, "BeadSize", got.Name)
		assert.Equal(t, "en", got.Lang, "Site.Lang falls back to Config.Lang")
		assert.Equal(t, "en", got.DefaultLang, "DefaultLang falls back to the site language")
		require.Len(t, got.Collections, 1)
		assert.Equal(t, "guides", got.Collections[0].Key)
		assert.Equal(t, "/guides", got.Collections[0].BasePath)
		assert.Equal(t, content.DefaultPageSize, got.Collections[0].PageSize)
	})

	t.Run("default base path and multi-lang passthrough", func(t *testing.T) {
		site := base
		site.Lang = "zh-cn"
		site.DefaultLang = "zh-cn"
		site.MultiLang = true
		site.Collections = []content.Collection{{Key: "guides"}}
		got, err := resolveSiteConfig(site, Config{})
		require.NoError(t, err)
		assert.Equal(t, "zh-CN", got.Lang)
		assert.Equal(t, "zh-CN", got.DefaultLang)
		assert.Equal(t, "/guides", got.Collections[0].BasePath)
		assert.True(t, got.MultiLang)
	})

	t.Run("name required", func(t *testing.T) {
		site := base
		site.Name = "  "
		_, err := resolveSiteConfig(site, cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Site.Name")
	})

	t.Run("lang required when neither site nor config supplies one", func(t *testing.T) {
		site := base
		site.Lang = ""
		_, err := resolveSiteConfig(site, Config{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Site.Lang")
	})

	t.Run("invalid default lang", func(t *testing.T) {
		site := base
		site.DefaultLang = "not a lang!"
		_, err := resolveSiteConfig(site, cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "DefaultLang")
	})

	t.Run("collections required", func(t *testing.T) {
		site := base
		site.Collections = nil
		_, err := resolveSiteConfig(site, cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Site.Collections")
	})

	t.Run("invalid collection rejected", func(t *testing.T) {
		site := base
		site.Collections = []content.Collection{{Key: "Bad Key", BasePath: "/bad"}}
		_, err := resolveSiteConfig(site, cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Site.Collections")
	})

	t.Run("duplicate base paths rejected", func(t *testing.T) {
		site := base
		site.Collections = []content.Collection{
			{Key: "a", BasePath: "/docs"},
			{Key: "b", BasePath: "/docs"},
		}
		_, err := resolveSiteConfig(site, cfg)
		require.Error(t, err)
	})

	t.Run("GA4 integration validated", func(t *testing.T) {
		site := base
		site.Integrations.GA4 = "UA-12345"
		_, err := resolveSiteConfig(site, cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "GA4")

		site.Integrations.GA4 = " G-ABC123DEFG "
		got, err := resolveSiteConfig(site, cfg)
		require.NoError(t, err)
		assert.Equal(t, "G-ABC123DEFG", got.Integrations.GA4)
	})
}

func TestSiteSettingsKeys(t *testing.T) {
	store := settings.NewStore(nil)
	require.NoError(t, store.RegisterKeys(siteSettingsKeys(SiteConfig{
		Integrations: Integrations{GA4: "G-ABC123DEFG"},
	})...))

	assert.Nil(t, store.Validate("ga4_measurement_id", ""), "empty = disabled")
	assert.Nil(t, store.Validate("ga4_measurement_id", "G-ABC123DEFG"))
	assert.Nil(t, store.Validate("ga4_measurement_id", "  G-ABC123DEFG  "), "validate trims whitespace before matching")
	for _, bad := range []string{"UA-1234", "G-123", "G-abc", "G-ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456"} {
		assert.Error(t, store.Validate("ga4_measurement_id", bad), bad)
	}
	assert.False(t, store.IsSensitive("ga4_measurement_id"), "a public measurement ID must ride the public /config")
	assert.Equal(t, "G-ABC123DEFG", store.DefaultsMap()["ga4_measurement_id"])
	assert.Equal(t, "GA4_MEASUREMENT_ID", siteSettingsKeys(SiteConfig{})[0].Env)
	assert.NotEmpty(t, store.Descriptions()["ga4_measurement_id"])
	assert.Contains(t, store.DefaultsMap(), settings.KeySiteVerificationMeta, "site_verification_meta is a builtin")
	assert.Contains(t, store.Descriptions(), settings.KeySiteVerificationMeta)
}

func TestSiteMailer(t *testing.T) {
	log := discardLogger()
	mail, settingsMail, modeFn, err := siteMailer(context.Background(), nil, nil, log)
	require.NoError(t, err)
	_, isNoop := mail.(identityapp.NoopEmailSender)
	assert.True(t, isNoop, "nil Notify = no-op identity sender")
	assert.Nil(t, settingsMail)
	assert.Equal(t, "", modeFn())

	mail, settingsMail, modeFn, err = siteMailer(context.Background(), nil, &NotifyOptions{
		SMTPHost: "smtp.example.test", SMTPPort: 587, SMTPFrom: "no-reply@example.test",
	}, log)
	require.NoError(t, err)
	assert.NotNil(t, mail)
	assert.NotNil(t, settingsMail)
	assert.Equal(t, "smtp", modeFn())

	// Empty host with no settings store degrades to the log-only dev channel
	// instead of refusing to boot (the administrator can configure SMTP from
	// the settings page later).
	mail, settingsMail, modeFn, err = siteMailer(context.Background(), nil, &NotifyOptions{}, log)
	require.NoError(t, err)
	assert.NotNil(t, mail)
	assert.NotNil(t, settingsMail)
	assert.Equal(t, "dev", modeFn())
}

func TestSiteContentHelpers(t *testing.T) {
	collections := []content.Collection{
		{Key: "guides", BasePath: "/guides", PageSize: 12, Tags: true},
		{Key: "docs", BasePath: "/docs/guides", PageSize: 12, Tags: true},
	}

	t.Run("langFor", func(t *testing.T) {
		langFor := contentLangFor("en", "zh-CN", collections)
		assert.Equal(t, "en", langFor("/guides"))
		assert.Equal(t, "en", langFor("/guides/hello"))
		assert.Equal(t, "fr", langFor("/guides/lang/fr/hello"))
		assert.Equal(t, "fr", langFor("/guides/lang/fr"))
		assert.Equal(t, "en", langFor("/guides/lang/BAD/hello"))
		assert.Equal(t, "zh-CN", langFor("/about"))
	})

	t.Run("collectionForLocation picks longest prefix", func(t *testing.T) {
		col, ok := collectionForLocation(collections, "/docs/guides/hello")
		require.True(t, ok)
		assert.Equal(t, "docs", col.Key)
		col, ok = collectionForLocation(collections, "/guides/hello")
		require.True(t, ok)
		assert.Equal(t, "guides", col.Key)
		_, ok = collectionForLocation(collections, "/guidesx/hello")
		assert.False(t, ok)
	})

	t.Run("detail location parsing", func(t *testing.T) {
		col, lang, slug, ok := contentDetailLocation(collections, "en", "/guides/hello")
		require.True(t, ok)
		assert.Equal(t, "guides", col.Key)
		assert.Equal(t, "en", lang)
		assert.Equal(t, "hello", slug)
		_, lang, slug, ok = contentDetailLocation(collections, "en", "/guides/lang/fr/hello")
		require.True(t, ok)
		assert.Equal(t, "fr", lang)
		assert.Equal(t, "hello", slug)
		for _, path := range []string{
			"/guides", "/guides/", "/guides/tag/x", "/guides/page/2", "/guides/lang/en/x",
			"/guides/feed.xml", "/guides/lang/fr/feed.json", "/other/x",
		} {
			_, _, _, ok := contentDetailLocation(collections, "en", path)
			assert.False(t, ok, path)
		}
	})

	t.Run("shard size from Config.Env", func(t *testing.T) {
		env := map[string]string{}
		cfg := Config{Env: func(k string) string { return env[k] }}
		assert.Equal(t, 0, contentSitemapShardSize(cfg))
		assert.Equal(t, 0, contentSitemapShardSize(Config{}))
		env["SITEMAP_SHARD_SIZE"] = "500"
		assert.Equal(t, 500, contentSitemapShardSize(cfg))
		for _, bad := range []string{"0", "-1", "abc"} {
			env["SITEMAP_SHARD_SIZE"] = bad
			assert.Equal(t, 0, contentSitemapShardSize(cfg), bad)
		}
	})

	t.Run("ingest allowlist from Config.Env", func(t *testing.T) {
		env := map[string]string{"CONTENT_INGEST_USER_IDS": " u1, u2 ,, "}
		cfg := Config{Env: func(k string) string { return env[k] }}
		users := contentIngestUsers(cfg)
		assert.Equal(t, map[string]bool{"u1": true, "u2": true}, users)

		env = map[string]string{"BLOG_INGEST_USER_IDS": "legacy"}
		assert.Equal(t, map[string]bool{"legacy": true}, contentIngestUsers(cfg), "legacy env fallback")
		assert.Empty(t, contentIngestUsers(Config{}))
	})

	t.Run("indexnow deps honor Config.IndexNowKey", func(t *testing.T) {
		idx := contentIndexNow(Config{IndexNowKey: "key-123"}, "", discardLogger())
		assert.Equal(t, "key-123", idx.Key)
		assert.Empty(t, idx.Host)
		assert.Nil(t, idx.Client, "no outbound client when PUBLIC_BASE_URL is unset")
	})
}

type siteTestFeature struct {
	installed bool
	sawBasic  bool
}

func (f *siteTestFeature) Name() string { return "site-test" }

func (f *siteTestFeature) Install(_ context.Context, rt Runtime) error {
	f.installed = true
	f.sawBasic = rt != nil && rt.Pool() != nil && rt.Settings() != nil && rt.Mux() != nil && rt.Audit() != nil
	rt.Mux().HandleFunc("GET /api/test/sitefeature", func(http.ResponseWriter, *http.Request) {})
	return nil
}

func TestSiteProfileAssembly(t *testing.T) {
	scratch := adminCLIScratchDSN(t)
	ctx := context.Background()
	env := map[string]string{
		"UPLOADS_DIR":             t.TempDir(),
		"SITEMAP_SHARD_SIZE":      "500",
		"CONTENT_INGEST_USER_IDS": "svc1,svc2",
	}
	cfg := Config{
		DatabaseURL:  scratch,
		Lang:         "en",
		BaseURL:      "https://example.test",
		SiteURL:      "https://example.test",
		Frontend:     FrontendSpec{FS: fstest.MapFS{}},
		CacheDir:     t.TempDir(),
		Metrics:      MetricsConfig{Enabled: false},
		LogLevel:     "error",
		AuthSecret:   "test-secret",
		IPHashSecret: "test-ip-hash",
		SecureCookie: false,
		MCPEnabled:   true,
		Env:          func(k string) string { return env[k] },
	}
	site := SiteConfig{
		Name:        "BeadSize",
		Domain:      "beadsize.example.test",
		Lang:        "en",
		DefaultLang: "en",
		MultiLang:   true,
		Collections: []content.Collection{
			{Key: "guides", BasePath: "/guides", PageSize: 12, Tags: true},
			{Key: "news", BasePath: "/news", PageSize: 6, Tags: false},
		},
		Integrations: Integrations{GA4: "G-ABC123DEFG", IndexNow: true},
	}
	feature := &siteTestFeature{}

	a, err := New(ctx, cfg, Site(SiteOptions{Site: site}, feature))
	require.NoError(t, err)
	t.Cleanup(a.Close)

	require.True(t, feature.installed, "extra Feature must run")
	assert.True(t, feature.sawBasic, "Feature receives the Runtime getters")

	patterns := map[string]bool{}
	var all []string
	for _, r := range a.Mux().Routes() {
		patterns[r.Pattern] = true
		all = append(all, r.Pattern)
	}
	has := func(pattern string) bool { return patterns[pattern] }

	// --- Admin core: exactly the MountCore 20 + settings 3, nothing else ---
	wantAdmin := []string{
		"DELETE /api/admin/users/{id}",
		"GET /api/admin/analytics",
		"GET /api/admin/analytics/recent",
		"GET /api/admin/audit",
		"GET /api/admin/audit/export.csv",
		"GET /api/admin/settings",
		"GET /api/admin/stats",
		"GET /api/admin/users",
		"GET /api/admin/users/{id}",
		"GET /api/admin/users/{id}/export",
		"GET /api/admin/users/{id}/pats",
		"PATCH /api/admin/users/{id}/admin",
		"PATCH /api/admin/users/{id}/status",
		"POST /api/admin/settings/test-email",
		"POST /api/admin/users",
		"POST /api/admin/users/{id}/impersonate",
		"POST /api/admin/users/{id}/kick",
		"POST /api/admin/users/{id}/mark-verified",
		"POST /api/admin/users/{id}/password-reset",
		"POST /api/admin/users/{id}/pats/{patID}/revoke",
		"POST /api/admin/users/{id}/resend-verification",
		"POST /api/admin/users/{id}/sessions/{sid}/revoke",
		"PUT /api/admin/settings/{key}",
	}
	var gotAdmin []string
	for _, p := range all {
		if strings.Contains(p, "/api/admin/") {
			gotAdmin = append(gotAdmin, p)
		}
	}
	assert.ElementsMatch(t, wantAdmin, gotAdmin, "Site admin surface must be MountCore + settings only")

	// --- Identity: PasswordOnly subset, no self-service/third-party routes ---
	for _, p := range []string{
		"POST /auth/login", "POST /auth/logout", "GET /auth/me", "PATCH /auth/me",
		"POST /auth/change-password", "POST /auth/confirm-password",
		"GET /auth/sessions", "POST /api/tokens",
	} {
		assert.True(t, has(p), "missing identity route %s", p)
	}
	for _, p := range []string{
		"POST /auth/register", "POST /auth/send-code", "POST /auth/verify-code",
		"POST /auth/forgot-password", "POST /auth/reset-password",
		"POST /auth/send-verification", "POST /auth/verify-email",
		"GET /auth/oauth/{provider}/start", "GET /auth/oauth/{provider}/callback",
		"GET /auth/fed/start", "GET /auth/fed/callback",
	} {
		assert.False(t, has(p), "PasswordOnly must not mount %s", p)
	}

	// --- Content: ingest/admin + feeds + uploads ---
	for _, p := range []string{
		"POST /api/content/{collection}/ingest",
		"POST /api/content/{collection}/assets",
		"GET /api/content/{collection}/admin/config",
		"GET /api/content/{collection}/admin/entries",
		"POST /api/content/{collection}/admin/entries",
		"GET /api/content/{collection}/admin/entries/{id}",
		"PUT /api/content/{collection}/admin/entries/{id}",
		"DELETE /api/content/{collection}/admin/entries/{id}",
		"POST /api/content/{collection}/admin/entries/{id}/publish",
		"POST /api/content/{collection}/admin/entries/{id}/unpublish",
		"POST /api/content/{collection}/admin/preview",
		"POST /api/content/{collection}/admin/assets",
		"GET /uploads/",
		"GET /guides/feed.xml", "GET /guides/feed.json",
		"GET /guides/lang/{lang}/feed.xml", "GET /guides/lang/{lang}/feed.json",
		"GET /news/feed.xml", "GET /news/feed.json",
		"GET /news/lang/{lang}/feed.xml", "GET /news/lang/{lang}/feed.json",
		"GET /config", "GET /healthz", "GET /readyz", "GET /debug/pool",
		"/mcp", "/", "GET /robots.txt",
	} {
		assert.True(t, has(p), "missing site route %q", p)
	}
	assert.True(t, has("GET /api/test/sitefeature"), "Feature route registered")

	// --- Excluded SaaS surfaces ---
	for _, p := range all {
		for _, forbidden := range []string{
			"/api/workspaces", "/api/billing", "/api/admin/workspaces", "/api/admin/orders",
			"/api/admin/plans", "/api/admin/billing", "/api/admin/sso", "/api/admin/webhook-deliveries",
			"/api/admin/notify", "/api/tasks", "/api/video",
			"/api/schedules", "/api/webhooks", "/api/notifications", "/api/usage",
			"/api/audit", "/api/legal", "/api/notification-types", "/api/uploads/avatar",
			"/auth/register", "/auth/send-code", "/auth/verify-code", "/auth/forgot-password",
			"/auth/reset-password", "/auth/send-verification", "/auth/verify-email",
			"/auth/oauth", "/auth/fed",
		} {
			assert.False(t, strings.HasPrefix(p, forbidden), "Site must not mount %s", p)
		}
	}
	assert.False(t, has("/ws"), "Site has no WebSocket surface")

	// --- PasswordOnly runtime behavior (mux directly, no middleware) ---
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		a.Mux().ServeHTTP(w, r)
		return w
	}
	assert.Equal(t, http.StatusNotFound, do("POST", "/auth/register", "{}").Code)
	assert.Equal(t, http.StatusNotFound, do("POST", "/auth/send-code", "{}").Code)
	w := do("POST", "/auth/login", "{")
	assert.Equal(t, http.StatusBadRequest, w.Code, "login route is mounted (bad JSON reaches the handler)")
	assert.Contains(t, w.Body.String(), "E_BAD_JSON")

	// --- Settings registry ---
	assert.NoError(t, a.Settings().Validate("ga4_measurement_id", "G-XYZ12345"))
	assert.Error(t, a.Settings().Validate("ga4_measurement_id", "bad"))
	assert.False(t, a.Settings().IsSensitive("ga4_measurement_id"))
	assert.Contains(t, a.Settings().DefaultsMap(), settings.KeySiteVerificationMeta)
	ga4, err := a.Settings().EffectiveKey(context.Background(), "ga4_measurement_id")
	require.NoError(t, err)
	assert.Equal(t, "G-ABC123DEFG", ga4, "Integrations.GA4 feeds the key Default")

	// --- Config hooks expose GA4, hide sensitive keys ---
	require.NotNil(t, a.configHooks.Extra)
	extra := a.configHooks.Extra()
	assert.Equal(t, "G-ABC123DEFG", extra["ga4_measurement_id"])
	assert.Equal(t, "", extra["mail_mode"])
	_, hasSensitive := extra["smtp_pass"]
	assert.False(t, hasSensitive, "sensitive settings never ride /config")

	// --- Authz catalog ---
	require.NotNil(t, a.Authz())
	assert.True(t, a.Authz().Catalog().Has(content.ScopeContentRead))
	assert.True(t, a.Authz().Catalog().Has(content.ScopeContentWrite))

	// --- Render hooks wired from SiteConfig/Config ---
	hooks := a.renderHooks
	require.NotNil(t, hooks.Routes)
	require.NotNil(t, hooks.LangFor)
	require.NotNil(t, hooks.SitemapFilter)
	require.NotNil(t, hooks.SitemapLastmod)
	require.NotNil(t, hooks.SitemapAlternates)
	require.NotNil(t, hooks.WrapDocument)
	assert.False(t, hooks.SitemapFilter(renderx.RouteSpec{Path: "/admin/login"}, "/admin/login", nil))
	assert.True(t, hooks.SitemapFilter(renderx.RouteSpec{Path: "/guides"}, "/guides", nil))
	assert.Equal(t, 500, hooks.SitemapShardSize)
	assert.Equal(t, renderx.DefaultSitemapShardPathPrefix, hooks.SitemapShardPrefix)
	assert.Equal(t, "en", hooks.LangFor("/guides/hello"))
	assert.Equal(t, "fr", hooks.LangFor("/guides/lang/fr/hello"))
	assert.Equal(t, "en", hooks.LangFor("/about"))

	// --- SiteConfig validation surfaces through New ---
	_, err = New(ctx, cfg, Site(SiteOptions{Site: SiteConfig{Name: "Broken"}}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Site.Collections")
}

// compile-time assertion that Site returns a Profile usable by New.
var _ Profile = Site(SiteOptions{})

// ensure the test file's webx import stays load-bearing for future route
// introspection helpers.
var _ = webx.NewMux

func TestSiteGSCVerificationDefault(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "token only", in: " abc123 ", want: "google-site-verification|abc123"},
		{name: "name|content pair", in: "bing-site-verification|xyz", want: "bing-site-verification|xyz"},
		{name: "full meta tag", in: `<meta name="google-site-verification" content="tok">`, want: "google-site-verification|tok"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := siteGSCVerificationDefault(SiteConfig{Integrations: Integrations{GSCVerification: tc.in}})
			assert.Equal(t, tc.want, got)
		})
	}
}
