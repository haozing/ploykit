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
	assert.Contains(t, patterns, "/robots.txt")
	assert.Contains(t, patterns, "/test-key-12345.txt")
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
