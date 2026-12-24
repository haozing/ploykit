package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/settings"
)

// --- test helpers ---------------------------------------------------------

type warnRecorder struct {
	mu   sync.Mutex
	msgs []string
}

func (h *warnRecorder) Enabled(context.Context, slog.Level) bool { return true }

func (h *warnRecorder) Handle(_ context.Context, r slog.Record) error {
	if r.Level >= slog.LevelWarn {
		h.mu.Lock()
		h.msgs = append(h.msgs, r.Message)
		h.mu.Unlock()
	}
	return nil
}

func (h *warnRecorder) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *warnRecorder) WithGroup(string) slog.Handler      { return h }

func (h *warnRecorder) warnings() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.msgs...)
}

type fakeClock struct{ ns atomic.Int64 }

func newFakeClock() *fakeClock {
	c := &fakeClock{}
	c.ns.Store(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano())
	return c
}

func (c *fakeClock) Now() time.Time { return time.Unix(0, c.ns.Load()) }

func (c *fakeClock) Advance(d time.Duration) { c.ns.Add(int64(d)) }

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// --- provider unit tests --------------------------------------------------

func TestVerifyMetaProviderEmptyStates(t *testing.T) {
	ctx := context.Background()
	clock := newFakeClock()

	var nilProvider *verifyMetaProvider
	assert.Nil(t, nilProvider.entries(ctx), "nil provider")

	p := newVerifyMetaProvider(nil, slog.New(&warnRecorder{}), time.Second)
	p.now = clock.Now
	assert.Empty(t, p.entries(ctx), "nil read func")

	// nil store / nil store getter read as "not configured" (no panic).
	read, err := storeVerifyMetaReader(nil)(ctx)
	require.NoError(t, err)
	assert.Equal(t, "", read)
	read, err = storeVerifyMetaReader(func() *settings.Store { return nil })(ctx)
	require.NoError(t, err)
	assert.Equal(t, "", read)

	for _, raw := range []string{"", "   ", "\n\t"} {
		p := newVerifyMetaProvider(func(context.Context) (string, error) { return raw, nil }, slog.New(&warnRecorder{}), time.Second)
		p.now = clock.Now
		assert.Empty(t, p.entries(ctx), "raw %q", raw)
	}
}

func TestVerifyMetaProviderRecomposesEntry(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		wantName    string
		wantContent string
	}{
		{"pair", "google-site-verification|abc123XYZ", "google-site-verification", "abc123XYZ"},
		{"padded pair", " google-site-verification | abc123XYZ ", "google-site-verification", "abc123XYZ"},
		{"paste tag", `<meta name="google-site-verification" content="abc123XYZ" />`, "google-site-verification", "abc123XYZ"},
		{"bing pair", "msvalidate.01|0123456789ABCDEF", "msvalidate.01", "0123456789ABCDEF"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newVerifyMetaProvider(func(context.Context) (string, error) { return tc.raw, nil }, slog.New(&warnRecorder{}), time.Second)
			entries := p.entries(context.Background())
			require.Len(t, entries, 1)
			assert.Equal(t, "meta", entries[0].Tag)
			assert.Equal(t, map[string]string{"name": tc.wantName, "content": tc.wantContent}, entries[0].Attrs)
			assert.Empty(t, entries[0].Children)
		})
	}
}

func TestVerifyMetaProviderRejectsInvalidStoredValue(t *testing.T) {
	ctx := context.Background()
	invalid := []string{
		`<meta name=x content=y><script>alert(1)</script>`,
		`<script>alert(1)</script>`,
		`<meta name="a" content="b"></meta><script>x</script>`,
		`google-site-verification|<script>alert(1)</script>`,
		`google-site-verification|abc" onclick="alert(1)`,
		`google-site-verification|abc def`,
		`|abc`,
		`google-site-verification|`,
		strings.Repeat("n", 65) + `|abc`,
		"n|" + strings.Repeat("c", 257),
		`google-site-verification|abc&def`,
	}
	for _, raw := range invalid {
		_, _, err := settings.ParseVerificationMeta(raw)
		assert.Error(t, err, "ParseVerificationMeta must reject %q", raw)
	}

	for i, raw := range invalid {
		t.Run(fmt.Sprintf("case-%d", i), func(t *testing.T) {
			current := raw
			clock := newFakeClock()
			warn := &warnRecorder{}
			p := newVerifyMetaProvider(func(context.Context) (string, error) { return current, nil }, slog.New(warn), time.Second)
			p.now = clock.Now

			assert.Empty(t, p.entries(ctx), "invalid value must emit nothing")
			assert.Len(t, warn.warnings(), 1)

			// Same invalid value across refreshes: still nothing, still one warning.
			clock.Advance(2 * time.Second)
			assert.Empty(t, p.entries(ctx))
			assert.Len(t, warn.warnings(), 1, "same invalid value must warn once")

			// A valid value renders; a later re-occurrence of the invalid value
			// warns again.
			current = "google-site-verification|valid-token"
			clock.Advance(2 * time.Second)
			entries := p.entries(ctx)
			require.Len(t, entries, 1)
			assert.Equal(t, "valid-token", entries[0].Attrs["content"])

			current = raw
			clock.Advance(2 * time.Second)
			assert.Empty(t, p.entries(ctx))
			assert.Len(t, warn.warnings(), 2)
		})
	}
}

func TestVerifyMetaProviderTTLAndRefreshError(t *testing.T) {
	ctx := context.Background()
	clock := newFakeClock()
	warn := &warnRecorder{}
	var raw = "google-site-verification|v1"
	var readErr error
	var calls atomic.Int32
	read := func(context.Context) (string, error) {
		calls.Add(1)
		if readErr != nil {
			return "", readErr
		}
		return raw, nil
	}
	p := newVerifyMetaProvider(read, slog.New(warn), 10*time.Second)
	p.now = clock.Now

	entries := p.entries(ctx)
	require.Len(t, entries, 1)
	assert.Equal(t, "v1", entries[0].Attrs["content"])
	assert.Equal(t, int32(1), calls.Load())

	// Before TTL: cached value, no read.
	raw = "google-site-verification|v2"
	clock.Advance(5 * time.Second)
	entries = p.entries(ctx)
	require.Len(t, entries, 1)
	assert.Equal(t, "v1", entries[0].Attrs["content"], "within TTL returns cached")
	assert.Equal(t, int32(1), calls.Load())

	// After TTL: fresh value.
	clock.Advance(6 * time.Second)
	entries = p.entries(ctx)
	require.Len(t, entries, 1)
	assert.Equal(t, "v2", entries[0].Attrs["content"])
	assert.Equal(t, int32(2), calls.Load())

	// Refresh failure: keep last good value, warn, and do not retry within TTL.
	readErr = errors.New("db down")
	clock.Advance(11 * time.Second)
	entries = p.entries(ctx)
	require.Len(t, entries, 1)
	assert.Equal(t, "v2", entries[0].Attrs["content"])
	assert.Equal(t, int32(3), calls.Load())
	assert.Len(t, warn.warnings(), 1)
	clock.Advance(5 * time.Second)
	entries = p.entries(ctx)
	require.Len(t, entries, 1)
	assert.Equal(t, "v2", entries[0].Attrs["content"])
	assert.Equal(t, int32(3), calls.Load(), "failed refresh is cached for one TTL")

	// Recovery to cleared value.
	readErr = nil
	raw = ""
	clock.Advance(11 * time.Second)
	assert.Empty(t, p.entries(ctx))
	assert.Equal(t, int32(4), calls.Load())

	// Fresh provider: initial read error emits nothing and caches the failure.
	clock2 := newFakeClock()
	warn2 := &warnRecorder{}
	var calls2 atomic.Int32
	p2 := newVerifyMetaProvider(func(context.Context) (string, error) {
		calls2.Add(1)
		return "", errors.New("db down")
	}, slog.New(warn2), 5*time.Second)
	p2.now = clock2.Now
	assert.Empty(t, p2.entries(ctx))
	clock2.Advance(2 * time.Second)
	assert.Empty(t, p2.entries(ctx))
	assert.Equal(t, int32(1), calls2.Load())
	assert.Len(t, warn2.warnings(), 1)
}

func TestVerifyMetaProviderSingleFlight(t *testing.T) {
	ctx := context.Background()
	clock := newFakeClock()
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	var closeOnce sync.Once
	p := newVerifyMetaProvider(func(context.Context) (string, error) {
		calls.Add(1)
		closeOnce.Do(func() { close(started) })
		<-release
		return "google-site-verification|sf-token", nil
	}, slog.New(&warnRecorder{}), time.Second)
	p.now = clock.Now

	const n = 16
	results := make([][]renderx.HeadEntry, n)
	var ready, done sync.WaitGroup
	ready.Add(n)
	done.Add(n)
	gate := make(chan struct{})
	for i := 0; i < n; i++ {
		go func(i int) {
			defer done.Done()
			ready.Done()
			<-gate
			results[i] = p.entries(ctx)
		}(i)
	}
	ready.Wait()
	close(gate)
	<-started
	// Let the other goroutines pass the atomic fast path and block on the
	// refresh lock; a correct single-flight keeps the read count at 1.
	time.Sleep(20 * time.Millisecond)
	assert.Equal(t, int32(1), calls.Load(), "concurrent refreshes must coalesce")
	close(release)
	done.Wait()
	assert.Equal(t, int32(1), calls.Load())
	for i, entries := range results {
		require.Len(t, entries, 1, "goroutine %d", i)
		assert.Equal(t, "sf-token", entries[0].Attrs["content"])
	}
}

// --- database helpers -----------------------------------------------------

func requireTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; integration test needs a database")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	_, err = pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS site_settings (
		  key        text PRIMARY KEY,
		  value      text NOT NULL,
		  updated_at timestamptz NOT NULL DEFAULT now(),
		  updated_by text
		)`)
	require.NoError(t, err, "site_settings DDL (same as migration 038)")
	return pool
}

// preserveSiteSetting clears one setting row for the test and restores the
// previous value on cleanup.
func preserveSiteSetting(t *testing.T, pool *pgxpool.Pool, key string) {
	t.Helper()
	ctx := context.Background()
	var prev string
	err := pool.QueryRow(ctx, `SELECT value FROM site_settings WHERE key = $1`, key).Scan(&prev)
	had := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		require.NoError(t, err)
	}
	_, err = pool.Exec(ctx, `DELETE FROM site_settings WHERE key = $1`, key)
	require.NoError(t, err)
	t.Cleanup(func() {
		if had {
			_, _ = pool.Exec(ctx, `
				INSERT INTO site_settings (key, value, updated_at, updated_by)
				VALUES ($1, $2, now(), 'test-restore')
				ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, key, prev)
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM site_settings WHERE key = $1`, key)
		}
	})
}

// --- settings.Store integration ------------------------------------------

func TestVerifyMetaProviderSettingsStoreIntegration(t *testing.T) {
	ctx := context.Background()
	pool := requireTestPool(t)
	preserveSiteSetting(t, pool, settings.KeySiteVerificationMeta)

	env := map[string]string{"SITE_VERIFICATION_META": "google-site-verification|env-token"}
	store, err := settings.Bootstrap(pool, func(k string) string { return env[k] })
	require.NoError(t, err)

	clock := newFakeClock()
	warn := &warnRecorder{}
	p := newVerifyMetaProvider(storeVerifyMetaReader(func() *settings.Store { return store }), slog.New(warn), time.Second)
	p.now = clock.Now

	// No DB row yet: env fallback applies.
	entries := p.entries(ctx)
	require.Len(t, entries, 1)
	assert.Equal(t, "google-site-verification", entries[0].Attrs["name"])
	assert.Equal(t, "env-token", entries[0].Attrs["content"])

	// DB row wins over env.
	require.NoError(t, store.Set(ctx, settings.KeySiteVerificationMeta, "bing-site-verification|db-token", "ops@test"))
	clock.Advance(2 * time.Second)
	entries = p.entries(ctx)
	require.Len(t, entries, 1)
	assert.Equal(t, "bing-site-verification", entries[0].Attrs["name"])
	assert.Equal(t, "db-token", entries[0].Attrs["content"])

	// Invalid raw value stored via SQL: emits nothing, warns once.
	_, err = pool.Exec(ctx, `
		INSERT INTO site_settings (key, value, updated_at, updated_by)
		VALUES ($1, $2, now(), 'test')
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		settings.KeySiteVerificationMeta, `<meta name="x" content="y"><script>alert(1)</script>`)
	require.NoError(t, err)
	clock.Advance(2 * time.Second)
	assert.Empty(t, p.entries(ctx))
	clock.Advance(2 * time.Second)
	assert.Empty(t, p.entries(ctx))
	assert.Len(t, warn.warnings(), 1)

	// Clearing the setting removes the entry (empty DB row overrides env).
	require.NoError(t, store.Set(ctx, settings.KeySiteVerificationMeta, "", "ops@test"))
	clock.Advance(2 * time.Second)
	assert.Empty(t, p.entries(ctx))

	// Env paste form (`<meta ... />`) is normalized before parsing.
	_, err = pool.Exec(ctx, `DELETE FROM site_settings WHERE key = $1`, settings.KeySiteVerificationMeta)
	require.NoError(t, err)
	env["SITE_VERIFICATION_META"] = `<meta name="google-site-verification" content="env-paste-token" />`
	clock.Advance(2 * time.Second)
	entries = p.entries(ctx)
	require.Len(t, entries, 1)
	assert.Equal(t, "google-site-verification", entries[0].Attrs["name"])
	assert.Equal(t, "env-paste-token", entries[0].Attrs["content"])
}

// --- renderx pipeline end-to-end -----------------------------------------

const siteTestSSRBundle = `
globalThis.__ploykit_routes__ = function () {
  return JSON.stringify([
    { path: '/', pageId: 'home', render: 'static' },
    { path: '/blog/:slug', pageId: 'post', render: 'static' },
    { path: '/app', pageId: 'app', render: 'csr' },
    { path: '/owned', pageId: 'owned', render: 'static' }
  ]);
};
globalThis.__ploykit_render__ = function (pageId, location, propsJson) {
  globalThis.__ploykit_host__.directive('head', [{ tag: 'title', children: 'Test ' + pageId }]);
  var html = '<main data-page="' + pageId + '" data-location="' + location + '"></main>';
  return JSON.stringify({ html: html, directives: [] });
};
`

func testSiteFrontendFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":           {Data: []byte(`<!doctype html><html lang="en"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width, initial-scale=1"></head><body><div id="root"></div></body></html>`)},
		".vite/manifest.json":  {Data: []byte(`{"index.html":{"file":"assets/app-abc123.js"}}`)},
		"assets/app-abc123.js": {Data: []byte("console.log('ok')")},
		"ssr-bundle.js":        {Data: []byte(siteTestSSRBundle)},
		"prerender/index.html": {Data: []byte(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Home</title></head><body><main>embedded home</main></body></html>`)},
		"prerender/owned.html": {Data: []byte(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Owned</title><meta name="google-site-verification" content="page-owned-token"></head><body><main>owned</main></body></html>`)},
	}
}

func registerSiteTestRoutes() {
	renderx.RegisterPaths("/blog/:slug", func(context.Context) ([]renderx.PagePath, error) {
		return []renderx.PagePath{{Params: renderx.Params{"slug": "hello"}}}, nil
	})
}

func assertMetaTag(t *testing.T, html, name, content string) {
	t.Helper()
	want := `<meta content="` + content + `" name="` + name + `">`
	i := strings.Index(html, want)
	if i < 0 {
		t.Fatalf("response missing injected meta %q:\n%s", want, html)
	}
	closeIdx := strings.Index(strings.ToLower(html), "</head>")
	if closeIdx < 0 || i > closeIdx {
		t.Fatalf("meta %q must be injected before </head>:\n%s", want, html)
	}
}

func TestMountRenderxExtraHeadInjection(t *testing.T) {
	renderx.ResetForTest()
	t.Cleanup(renderx.ResetForTest)

	var mu sync.Mutex
	raw := "google-site-verification|initial-token"
	read := func(context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		return raw, nil
	}
	setRaw := func(v string) {
		mu.Lock()
		raw = v
		mu.Unlock()
	}
	clock := newFakeClock()
	p := newVerifyMetaProvider(read, slog.New(&warnRecorder{}), time.Second)
	p.now = clock.Now

	mux := webx.NewMux()
	h, eng, ok, err := mountRenderx(context.Background(), renderDeps{
		mux:      mux,
		frontend: testSiteFrontendFS(),
		cacheDir: t.TempDir(),
		baseURL:  "https://example.test",
		lang:     "en",
		hooks: RenderHooks{Routes: func(ctx context.Context, _ *pgxpool.Pool, _ string) error {
			registerSiteTestRoutes()
			return nil
		}},
		extraHead: func(ctx context.Context, _ string) []renderx.HeadEntry { return p.entries(ctx) },
		log:       discardLogger(),
	})
	require.NoError(t, err)
	require.True(t, ok)
	require.NotNil(t, eng)
	t.Cleanup(eng.Close)
	mux.Handle("/", h)

	get := func(path string, headers map[string]string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Embed tier.
	home := get("/", nil)
	require.Equal(t, http.StatusOK, home.Code)
	assert.Equal(t, renderx.TierEmbed, home.Header().Get(renderx.HeaderTier))
	assertMetaTag(t, home.Body.String(), "google-site-verification", "initial-token")

	// Runtime SSR tier.
	post := get("/blog/hello", nil)
	require.Equal(t, http.StatusOK, post.Code)
	assert.Equal(t, renderx.TierRender, post.Header().Get(renderx.HeaderTier))
	assertMetaTag(t, post.Body.String(), "google-site-verification", "initial-token")
	oldPostETag := post.Header().Get("ETag")
	require.NotEmpty(t, oldPostETag)

	// SPA / 404 shell tier.
	shell := get("/app", nil)
	require.Equal(t, http.StatusNotFound, shell.Code)
	assertMetaTag(t, shell.Body.String(), "google-site-verification", "initial-token")

	// A page's own same-name head entry wins over ExtraHead.
	owned := get("/owned", nil)
	require.Equal(t, http.StatusOK, owned.Code)
	assert.Contains(t, owned.Body.String(), `<meta name="google-site-verification" content="page-owned-token">`)
	assert.Equal(t, 1, strings.Count(owned.Body.String(), "google-site-verification"))
	assert.NotContains(t, owned.Body.String(), `content="initial-token"`)

	// Setting change: old If-None-Match gets 200 with the new head.
	setRaw("google-site-verification|updated-token")
	clock.Advance(2 * time.Second)
	reval := get("/blog/hello", map[string]string{"If-None-Match": oldPostETag})
	require.Equal(t, http.StatusOK, reval.Code)
	assert.NotEqual(t, oldPostETag, reval.Header().Get("ETag"))
	assertMetaTag(t, reval.Body.String(), "google-site-verification", "updated-token")
	assert.NotContains(t, reval.Body.String(), `content="initial-token"`)

	// Cached HTML is injected at response time: second read is a cache hit
	// carrying the updated head.
	again := get("/blog/hello", nil)
	require.Equal(t, http.StatusOK, again.Code)
	assert.Equal(t, renderx.TierCache, again.Header().Get(renderx.HeaderTier))
	assertMetaTag(t, again.Body.String(), "google-site-verification", "updated-token")

	// Embed + shell also see the new value; the shell conditional request is
	// not answered 304 with a stale head.
	home2 := get("/", nil)
	require.Equal(t, http.StatusOK, home2.Code)
	assertMetaTag(t, home2.Body.String(), "google-site-verification", "updated-token")
	shell2 := get("/app", map[string]string{
		"If-None-Match":     `"stale-shell-etag"`,
		"If-Modified-Since": time.Now().UTC().Format(http.TimeFormat),
	})
	require.Equal(t, http.StatusNotFound, shell2.Code)
	assertMetaTag(t, shell2.Body.String(), "google-site-verification", "updated-token")

	// Clearing removes the meta from every path.
	setRaw("")
	clock.Advance(2 * time.Second)
	clearedHome := get("/", map[string]string{"If-None-Match": home2.Header().Get("ETag")})
	require.Equal(t, http.StatusOK, clearedHome.Code)
	assert.NotContains(t, clearedHome.Body.String(), "google-site-verification")
	clearedPost := get("/blog/hello", nil)
	require.Equal(t, http.StatusOK, clearedPost.Code)
	assert.NotContains(t, clearedPost.Body.String(), "google-site-verification")
	clearedShell := get("/app", nil)
	assert.NotContains(t, clearedShell.Body.String(), "google-site-verification")
}

// testRenderProfile mounts a minimal profile supplying the render route
// registration (the site_verification_meta provider itself is wired by New).
type testRenderProfile struct {
	routes func(ctx context.Context, pool *pgxpool.Pool, baseURL string) error
}

func (p testRenderProfile) install(a *App, _ Config) error {
	if p.routes != nil {
		a.SetRenderHooks(RenderHooks{Routes: p.routes})
	}
	return nil
}

func TestAppSiteVerificationMetaEndToEnd(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; app end-to-end needs a database")
	}
	renderx.ResetForTest()
	t.Cleanup(renderx.ResetForTest)
	ctx := context.Background()

	// Start from "not configured" in the DB (preserving any previous row).
	pool := requireTestPool(t)
	preserveSiteSetting(t, pool, settings.KeySiteVerificationMeta)

	a, err := New(ctx, Config{
		DatabaseURL: dsn,
		Lang:        "en",
		BaseURL:     "https://example.test",
		Frontend:    FrontendSpec{FS: testSiteFrontendFS()},
		CacheDir:    t.TempDir(),
		Metrics:     MetricsConfig{Enabled: false},
		LogLevel:    "error",
		Env:         func(string) string { return "" },
	}, testRenderProfile{routes: func(context.Context, *pgxpool.Pool, string) error {
		registerSiteTestRoutes()
		return nil
	}})
	require.NoError(t, err)
	t.Cleanup(a.Close)

	require.NotNil(t, a.verifyMeta, "New must initialize the verification meta provider")
	clock := newFakeClock()
	a.verifyMeta.now = clock.Now
	a.verifyMeta.ttl = time.Second

	save := func(raw string) {
		t.Helper()
		require.NoError(t, a.Settings().Validate(settings.KeySiteVerificationMeta, raw))
		norm := a.Settings().Normalize(settings.KeySiteVerificationMeta, raw)
		require.NoError(t, a.Settings().Set(ctx, settings.KeySiteVerificationMeta, norm, "admin@test"))
	}
	get := func(path string, headers map[string]string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		a.Handler().ServeHTTP(rec, req)
		return rec
	}

	// Nothing configured: no meta anywhere.
	before := get("/", nil)
	require.Equal(t, http.StatusOK, before.Code)
	assert.Equal(t, renderx.TierEmbed, before.Header().Get(renderx.HeaderTier))
	assert.NotContains(t, before.Body.String(), "google-site-verification")

	// Admin save path (Validate + Normalize + Set) becomes visible within one
	// TTL without restart, on embed/render/SPA-shell tiers.
	save(`<meta name="google-site-verification" content="app-token-1" />`)
	clock.Advance(2 * time.Second)

	home := get("/", nil)
	require.Equal(t, http.StatusOK, home.Code)
	assert.Equal(t, renderx.TierEmbed, home.Header().Get(renderx.HeaderTier))
	assertMetaTag(t, home.Body.String(), "google-site-verification", "app-token-1")

	post := get("/blog/hello", nil)
	require.Equal(t, http.StatusOK, post.Code)
	assert.Equal(t, renderx.TierRender, post.Header().Get(renderx.HeaderTier))
	assertMetaTag(t, post.Body.String(), "google-site-verification", "app-token-1")
	oldPostETag := post.Header().Get("ETag")
	require.NotEmpty(t, oldPostETag)

	shell := get("/app", nil)
	require.Equal(t, http.StatusNotFound, shell.Code)
	assertMetaTag(t, shell.Body.String(), "google-site-verification", "app-token-1")

	owned := get("/owned", nil)
	require.Equal(t, http.StatusOK, owned.Code)
	assert.Contains(t, owned.Body.String(), `<meta name="google-site-verification" content="page-owned-token">`)
	assert.Equal(t, 1, strings.Count(owned.Body.String(), "google-site-verification"))
	assert.NotContains(t, owned.Body.String(), `content="app-token-1"`)

	// Change setting: old If-None-Match gets 200 with the new head.
	save("google-site-verification|app-token-2")
	clock.Advance(2 * time.Second)
	reval := get("/blog/hello", map[string]string{"If-None-Match": oldPostETag})
	require.Equal(t, http.StatusOK, reval.Code)
	assertMetaTag(t, reval.Body.String(), "google-site-verification", "app-token-2")
	assert.NotContains(t, reval.Body.String(), `content="app-token-1"`)
	assert.NotEqual(t, oldPostETag, reval.Header().Get("ETag"))

	// Clear setting: meta disappears from all tiers.
	save("")
	clock.Advance(2 * time.Second)
	for _, path := range []string{"/", "/blog/hello", "/app"} {
		rec := get(path, nil)
		assert.NotContains(t, rec.Body.String(), "google-site-verification", path)
	}
}
