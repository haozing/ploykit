package app

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/webx"
)

func TestFrontendHandlerBasics(t *testing.T) {
	dist := fstest.MapFS{
		"index.html":           {Data: []byte(`<!doctype html><html><body><div id="root"></div></body></html>`)},
		"assets/app-abc123.js": {Data: []byte("console.log('ok')")},
		"brand/logo.png":       {Data: []byte("png-bytes")},
		".vite/manifest.json":  {Data: []byte(`{"index.html":{"file":"assets/app-abc123.js"}}`)},
	}
	h := FrontendHandler(dist)

	get := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec
	}

	t.Run("missing asset is 404 without html", func(t *testing.T) {
		rec := get(http.MethodGet, "/assets/missing-xyz.css")
		assert.Equal(t, http.StatusNotFound, rec.Code)
		assert.NotContains(t, rec.Body.String(), "<html")
	})

	t.Run("client route falls back to shell with no-cache", func(t *testing.T) {
		rec := get(http.MethodGet, "/settings/workspace")
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.True(t, strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html"))
		assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
		assert.Contains(t, rec.Body.String(), `<div id="root">`)
	})

	t.Run("unsafe methods are 405", func(t *testing.T) {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			rec := get(method, "/app/overview")
			assert.Equal(t, http.StatusMethodNotAllowed, rec.Code, method)
			assert.Equal(t, "GET, HEAD", rec.Header().Get("Allow"))
		}
	})

	t.Run("machine prefixes stay 404 for every method", func(t *testing.T) {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			rec := get(method, "/api/missing")
			assert.Equal(t, http.StatusNotFound, rec.Code, method)
		}
	})

	t.Run("manifest asset gets immutable cache", func(t *testing.T) {
		rec := get(http.MethodGet, "/assets/app-abc123.js")
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"))
	})

	t.Run("unlisted static asset gets extension fallback cache", func(t *testing.T) {
		rec := get(http.MethodGet, "/brand/logo.png")
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "public, max-age=604800", rec.Header().Get("Cache-Control"))
	})
}

func TestBuildAssetFiles(t *testing.T) {
	assert.Nil(t, BuildAssetFiles(fstest.MapFS{}))
	assert.Nil(t, BuildAssetFiles(fstest.MapFS{".vite/manifest.json": {Data: []byte("not json")}}))
	got := BuildAssetFiles(fstest.MapFS{
		".vite/manifest.json": {Data: []byte(`{"index.html":{"file":"assets/a-1.js","css":["assets/a-1.css"]}}`)},
	})
	assert.ElementsMatch(t, []string{"/assets/a-1.js", "/assets/a-1.css"}, got)
}

func TestRootFrontend(t *testing.T) {
	inner := fstest.MapFS{"index.html": {Data: []byte("hi")}}
	outer := fstest.MapFS{"frontend/index.html": {Data: []byte("hi")}}

	rooted, err := rootFrontend(FrontendSpec{FS: outer, Root: "frontend"})
	require.NoError(t, err)
	data, err := fs.ReadFile(rooted, "index.html")
	require.NoError(t, err)
	assert.Equal(t, "hi", string(data))

	same, err := rootFrontend(FrontendSpec{FS: inner})
	require.NoError(t, err)
	_, err = fs.ReadFile(same, "index.html")
	require.NoError(t, err)

	empty, err := rootFrontend(FrontendSpec{})
	require.NoError(t, err)
	_, err = fs.ReadFile(empty, "index.html")
	require.Error(t, err)
}

func TestValidatedBaseURL(t *testing.T) {
	cases := []struct {
		in       string
		want     string
		wantWarn bool
	}{
		{"https://example.com", "https://example.com", false},
		{"https://example.com/", "https://example.com", false},
		{" http://192.168.1.10:8030 ", "http://192.168.1.10:8030", false},
		{"", "", false},
		{"   ", "", false},
		{"example.com", "", true},
		{"/foo", "", true},
		{"ftp://example.com", "", true},
		{"https://", "", true},
		{"://bad", "", true},
	}
	for _, c := range cases {
		got, warn := ValidatedBaseURL(c.in)
		assert.Equal(t, c.want, got, c.in)
		assert.Equal(t, c.wantWarn, warn != "", c.in)
	}
}

func TestShellHeadFromFS(t *testing.T) {
	withShell := fstest.MapFS{"index.html": {Data: []byte(`<!doctype html>
<html lang="zh" style="background:#faf8f3">
<head>
  <link rel="icon" type="image/png" href="/favicon.png" />
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <meta name="theme-color" content="#faf8f3" />
  <link rel="stylesheet" href="/assets/index-x.css">
</head>
<body style="background:#faf8f3"><div id="root"></div></body>
</html>`)}}
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	shell := shellHeadFromFS(withShell, discard)
	assert.Len(t, shell.HeadTags, 2)
	assert.Equal(t, map[string]string{"style": "background:#faf8f3"}, shell.HTMLAttrs)
	assert.Equal(t, map[string]string{"style": "background:#faf8f3"}, shell.BodyAttrs)

	empty := shellHeadFromFS(fstest.MapFS{}, discard)
	assert.Equal(t, renderx.ShellHead{}, empty)
}

func TestMountRenderxDegradedMode(t *testing.T) {
	mux := webx.NewMux()
	wrapped := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Traffic", "1")
			next.ServeHTTP(w, r)
		})
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, eng, ok, err := mountRenderx(context.Background(), renderDeps{
		mux:         mux,
		frontend:    fstest.MapFS{},
		cacheDir:    t.TempDir(),
		wrap:        wrapped,
		baseURL:     "https://example.com",
		indexNowKey: "test-key-12345",
		lang:        "en",
		log:         log,
	})
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Nil(t, h)
	assert.Nil(t, eng)

	var patterns []string
	for _, r := range mux.Routes() {
		patterns = append(patterns, r.Pattern)
	}
	assert.Contains(t, patterns, "GET /robots.txt")
	assert.Contains(t, patterns, "GET /test-key-12345.txt")
	assert.NotContains(t, patterns, "/sitemap.xml")
	assert.NotContains(t, patterns, "GET /__renderx/props")
	assert.NotContains(t, patterns, "/")

	// robots.txt serves without a Sitemap pointer in degraded mode and goes
	// through the traffic wrap.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "1", rec.Header().Get("X-Traffic"))
	assert.NotContains(t, rec.Body.String(), "Sitemap:")

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test-key-12345.txt", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "test-key-12345", rec.Body.String())
	assert.Equal(t, "1", rec.Header().Get("X-Traffic"))
}

func TestMountRenderxBundleWithoutManifest(t *testing.T) {
	mux := webx.NewMux()
	fe := fstest.MapFS{"ssr-bundle.js": {Data: []byte("fetch('data:text/javascript,export default {}')")}}
	_, _, ok, err := mountRenderx(context.Background(), renderDeps{
		mux:      mux,
		frontend: fe,
		cacheDir: t.TempDir(),
		log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	require.Error(t, err)
	assert.False(t, ok)
	assert.Contains(t, err.Error(), "manifest.json")
}

func TestSitemapOptionsFromHooks(t *testing.T) {
	zero := sitemapOptionsFromHooks(RenderHooks{})
	assert.Nil(t, zero.Filter)
	assert.Nil(t, zero.Lastmod)
	assert.Zero(t, zero.ShardSize)
	assert.Equal(t, renderx.DefaultSitemapShardPathPrefix, zero.ShardPathPrefix)
	assert.Nil(t, zero.Alternates)
	assert.Zero(t, zero.CacheTTL)

	var lastmodCalled, alternatesCalled, filterCalled bool
	hooks := RenderHooks{
		SitemapShardSize:   500,
		SitemapShardPrefix: "/maps",
		SitemapCacheTTL:    5 * time.Minute,
		SitemapFilter: func(_ renderx.RouteSpec, location string, _ renderx.Params) bool {
			filterCalled = true
			return location != "/admin/login"
		},
		SitemapLastmod: func(context.Context, renderx.RouteSpec, string, renderx.Params) (time.Time, bool) {
			lastmodCalled = true
			return time.Time{}, false
		},
		SitemapAlternates: func(location string) []renderx.SitemapAlternate {
			alternatesCalled = true
			return []renderx.SitemapAlternate{{Hreflang: "en", Href: location}}
		},
	}
	got := sitemapOptionsFromHooks(hooks)
	require.NotNil(t, got.Filter)
	require.NotNil(t, got.Lastmod)
	require.NotNil(t, got.Alternates)
	assert.False(t, got.Filter(renderx.RouteSpec{}, "/admin/login", nil))
	assert.True(t, filterCalled, "SitemapFilter must map onto SitemapOptions.Filter")
	assert.Equal(t, 500, got.ShardSize)
	assert.Equal(t, "/maps", got.ShardPathPrefix)
	assert.Equal(t, 5*time.Minute, got.CacheTTL)
	_, _ = got.Lastmod(context.Background(), renderx.RouteSpec{}, "/blog/x", nil)
	assert.True(t, lastmodCalled, "SitemapLastmod must map onto SitemapOptions.Lastmod")
	assert.Equal(t, []renderx.SitemapAlternate{{Hreflang: "en", Href: "/blog/x"}}, got.Alternates("/blog/x"))
	assert.True(t, alternatesCalled, "SitemapAlternates must map onto SitemapOptions.Alternates")
}

func TestMountRenderxSitemapShardingAndAlternates(t *testing.T) {
	renderx.ResetForTest()
	t.Cleanup(renderx.ResetForTest)
	registerSiteTestRoutes()

	mux := webx.NewMux()
	wrapped := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Traffic", "1")
			next.ServeHTTP(w, r)
		})
	}
	_, eng, ok, err := mountRenderx(context.Background(), renderDeps{
		mux:      mux,
		frontend: testSiteFrontendFS(),
		cacheDir: t.TempDir(),
		wrap:     wrapped,
		baseURL:  "https://example.com",
		lang:     "en",
		log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		hooks: RenderHooks{
			SitemapShardSize: 1,
			SitemapAlternates: func(location string) []renderx.SitemapAlternate {
				if location == "/blog/hello" {
					return []renderx.SitemapAlternate{
						{Hreflang: "en", Href: "/blog/hello"},
						{Hreflang: "x-default", Href: "/blog/hello"},
					}
				}
				return nil
			},
		},
	})
	require.NoError(t, err)
	require.True(t, ok)
	t.Cleanup(eng.Close)

	var patterns []string
	for _, r := range mux.Routes() {
		patterns = append(patterns, r.Pattern)
	}
	assert.Contains(t, patterns, "GET /sitemap.xml")
	assert.Contains(t, patterns, "GET /sitemaps/")

	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	assert.Equal(t, http.StatusMethodNotAllowed, func() int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sitemap.xml", nil))
		return rec.Code
	}())

	// 3 static URLs (/, /blog/hello, /owned) with ShardSize 1 → index + 3 shards.
	index := get("/sitemap.xml")
	require.Equal(t, http.StatusOK, index.Code)
	assert.Equal(t, "1", index.Header().Get("X-Traffic"))
	assert.Contains(t, index.Body.String(), "<sitemapindex")
	assert.Contains(t, index.Body.String(), "<loc>https://example.com/sitemaps/sitemap-1.xml</loc>")
	assert.Contains(t, index.Body.String(), "<loc>https://example.com/sitemaps/sitemap-3.xml</loc>")

	// Sorted entries: / (shard 1), /blog/hello (shard 2), /owned (shard 3).
	shard2 := get("/sitemaps/sitemap-2.xml")
	require.Equal(t, http.StatusOK, shard2.Code)
	assert.Equal(t, "1", shard2.Header().Get("X-Traffic"))
	assert.Contains(t, shard2.Body.String(), "<urlset")
	assert.Contains(t, shard2.Body.String(), `xmlns:xhtml="http://www.w3.org/1999/xhtml"`)
	assert.Contains(t, shard2.Body.String(), `<xhtml:link rel="alternate" hreflang="x-default" href="https://example.com/blog/hello"/>`)

	// Non-shard names and out-of-range shards answer 404 through the same mount.
	assert.Equal(t, http.StatusNotFound, get("/sitemaps/sitemap-x.xml").Code)
	assert.Equal(t, http.StatusNotFound, get("/sitemaps/sitemap-99.xml").Code)
}

func TestMountRenderxSingleFileSitemapMountsNoShardRoute(t *testing.T) {
	renderx.ResetForTest()
	t.Cleanup(renderx.ResetForTest)
	registerSiteTestRoutes()

	mux := webx.NewMux()
	_, eng, ok, err := mountRenderx(context.Background(), renderDeps{
		mux:      mux,
		frontend: testSiteFrontendFS(),
		cacheDir: t.TempDir(),
		baseURL:  "https://example.com",
		lang:     "en",
		log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	require.NoError(t, err)
	require.True(t, ok)
	t.Cleanup(eng.Close)

	var patterns []string
	for _, r := range mux.Routes() {
		patterns = append(patterns, r.Pattern)
	}
	assert.Contains(t, patterns, "GET /sitemap.xml")
	assert.NotContains(t, patterns, "GET /sitemaps/")

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "<urlset")
	assert.NotContains(t, rec.Body.String(), "<sitemapindex")
}
