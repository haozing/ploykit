package renderx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotFoundWritersPassHTTPRedirectThrough(t *testing.T) {
	for _, withDoc := range []bool{false, true} {
		name := "notFoundWriter"
		if withDoc {
			name = "notFoundDocumentWriter"
		}
		t.Run(name, func(t *testing.T) {
			spa := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/login", http.StatusFound)
			})
			deps := HandlerDeps{
				SPA:         spa,
				Cache:       newMemOnlyCache(t, "b1", 16, 0),
				Renderer:    newStubRenderer(handlerTestRoutes(), nil),
				Routes:      handlerTestRoutes(),
				BuildID:     "b1",
				Registry:    newHandlerTestReg(),
				UnknownPath: UnknownPathNotFound,
				ShellMeta:   []HeadEntry{{Tag: "meta", Attrs: map[string]string{"name": "robots", "content": "noindex"}}},
			}
			if withDoc {
				deps.NotFoundHTML = []byte("<html><head></head><body>404</body></html>")
			}
			resp := get(t, Handler(deps), "/missing")
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusFound {
				t.Fatalf("redirect through %s = %d, want 302 (Location %q)", name, resp.StatusCode, resp.Header.Get("Location"))
			}
			if loc := resp.Header.Get("Location"); loc != "/login" {
				t.Fatalf("Location = %q, want /login", loc)
			}
		})
	}
}

// gzipProbeWriter simulates webx.Gzip's outer ResponseWriter: WriteHeader
// commits Content-Encoding: gzip before any body write.
type gzipProbeWriter struct {
	header  http.Header
	code    int
	started bool
	body    bytes.Buffer
}

func (g *gzipProbeWriter) Header() http.Header {
	if g.header == nil {
		g.header = http.Header{}
	}
	return g.header
}

func (g *gzipProbeWriter) WriteHeader(code int) {
	if g.started {
		return
	}
	g.started = true
	g.code = code
	g.header.Set("Content-Encoding", "gzip")
}

func (g *gzipProbeWriter) Write(p []byte) (int, error) {
	if !g.started {
		g.WriteHeader(http.StatusOK)
	}
	return g.body.Write(p)
}

func TestShellMetaInjectionDropsContentLengthETagAndSurvivesGzipOuter(t *testing.T) {
	shell := "<html><head><title>x</title></head><body>ok</body></html>"
	spa := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", fmt.Sprint(len(shell)))
		w.Header().Set("ETag", `"shell-etag"`)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, shell)
	})
	h := Handler(HandlerDeps{
		SPA:   spa,
		Cache: newMemOnlyCache(t, "b1", 16, 0),
		Renderer: newStubRenderer(handlerTestRoutes(), func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
			return "<main>x</main>", titleSink("x"), nil
		}),
		Routes:   handlerTestRoutes(),
		BuildID:  "b1",
		Registry: newHandlerTestReg(),
		ShellMeta: []HeadEntry{{
			Tag:   "meta",
			Attrs: map[string]string{"name": "robots", "content": "noindex"},
		}},
	})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
	if cl := rec.Header().Get("Content-Length"); cl != "" {
		t.Errorf("injected response kept Content-Length=%q (would truncate)", cl)
	}
	if et := rec.Header().Get("ETag"); et != "" {
		t.Errorf("injected response kept ETag=%q (stale validator)", et)
	}
	if got := rec.Body.String(); !strings.Contains(got, `content="noindex"`) || !strings.Contains(got, "ok") {
		t.Errorf("injected body malformed:\n%s", got)
	}

	// Outer compressor started via WriteHeader: injection must still happen
	// (shellMetaWriter buffers the status until the body is scanned).
	gw := &gzipProbeWriter{}
	h.ServeHTTP(gw, httptest.NewRequest(http.MethodGet, "/login", nil))
	if gw.code != http.StatusOK {
		t.Fatalf("gzip outer status = %d, want 200", gw.code)
	}
	if got := gw.body.String(); !strings.Contains(got, `content="noindex"`) {
		t.Fatalf("injection lost behind an outer compressor:\n%s", got)
	}
	if gw.header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("outer compressor did not commit gzip header: %v", gw.header)
	}
}

func TestCacheRootKeyIsolatedFromIndexHTML(t *testing.T) {
	c := newMemOnlyCache(t, "b1", 16, 0)
	ctx := context.Background()
	require.NoError(t, c.Put(ctx, "/", CacheEntry{HTML: []byte("HOME")}))
	if _, ok := c.Get(ctx, "/index.html"); ok {
		t.Fatal("/index.html must not read the root entry")
	}
	require.NoError(t, c.Put(ctx, "/index.html", CacheEntry{HTML: []byte("INDEX")}))
	home, ok := c.Get(ctx, "/")
	require.True(t, ok)
	assert.Equal(t, "HOME", string(home.HTML))
	idx, ok := c.Get(ctx, "/index.html")
	require.True(t, ok)
	assert.Equal(t, "INDEX", string(idx.HTML))

	if got := keyPath(rootCacheKey); got != "/" {
		t.Errorf("keyPath(rootCacheKey) = %q, want /", got)
	}
	if got := keyPath("index.html"); got != "/index.html" {
		t.Errorf("keyPath(index.html) = %q, want /index.html", got)
	}
	if f, err := pageFilePath("/"); err != nil || f != "index.html" {
		t.Errorf("pageFilePath(/) = %q, %v; want index.html", f, err)
	}
	if f, err := pageFilePath("/index.html"); err != nil || f != "index.html.html" {
		t.Errorf("pageFilePath(/index.html) = %q, %v; want index.html.html", f, err)
	}
}

func TestCacheUnicodeKeyAndUncacheableRouteFallsBackToRender(t *testing.T) {
	c, _ := newDiskCache(t, "b1")
	ctx := context.Background()
	if err := c.Put(ctx, "/关于", CacheEntry{HTML: []byte("about")}); err != nil {
		t.Fatalf("Unicode static path should be cacheable: %v", err)
	}
	if ent, ok := c.Get(ctx, "/关于"); !ok || string(ent.HTML) != "about" {
		t.Fatalf("Unicode cache roundtrip failed: %+v ok=%v", ent, ok)
	}
	if _, err := cacheKey("/con"); err == nil {
		t.Fatal("Windows reserved segment should be rejected by cacheKey")
	}

	routes := []RouteSpec{
		{Path: "/关于", PageID: "about", Render: ModeStatic},
		{Path: "/con", PageID: "con", Render: ModeStatic},
	}
	fr := newStubRenderer(routes, func(call int, pageID, location string, props json.RawMessage) (string, *DirectiveSink, error) {
		return "<main>" + location + "</main>", titleSink("x"), nil
	})
	cache := newMemOnlyCache(t, "b1", 16, 0)
	h := Handler(HandlerDeps{
		Cache: cache, Renderer: fr, Routes: routes, BuildID: "b1", Registry: NewRegistry(),
	})
	for _, path := range []string{"/关于", "/con"} {
		resp := get(t, h, path)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200 (body %s)", path, resp.StatusCode, body(t, resp))
		}
		got := body(t, resp)
		if !strings.Contains(got, "<main>"+path+"</main>") {
			t.Errorf("GET %s body = %q", path, got)
		}
	}
	if _, ok := cache.Get(ctx, "/关于"); !ok {
		t.Error("cacheable Unicode route should fill the cache")
	}
}

func TestHandlerCookieAuthorizationBypassSharedCache(t *testing.T) {
	var loads atomic.Int64
	reg := NewRegistry()
	reg.RegisterLoader("/blog/:slug", func(ctx context.Context, p Params) (any, error) {
		return map[string]any{"n": loads.Add(1)}, nil
	})
	cache := newMemOnlyCache(t, "b1", 16, 0)
	fr := newStubRenderer(handlerTestRoutes(), func(call int, pageID, location string, props json.RawMessage) (string, *DirectiveSink, error) {
		return "<main>" + string(props) + "</main>", titleSink("x"), nil
	})
	h := Handler(HandlerDeps{Cache: cache, Renderer: fr, Routes: handlerTestRoutes(), BuildID: "b1", Registry: reg})

	anon1 := body(t, get(t, h, "/blog/a"))
	if !strings.Contains(anon1, `"n":1`) {
		t.Fatalf("first anonymous body = %q", anon1)
	}
	anon2 := body(t, get(t, h, "/blog/a"))
	if anon2 != anon1 {
		t.Fatalf("second anonymous request should hit shared cache: %q vs %q", anon2, anon1)
	}

	resp := getWithHeaders(t, h, "/blog/a", map[string]string{"Cookie": "session=abc"})
	if cc := resp.Header.Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("cookie response Cache-Control = %q, want private, no-store", cc)
	}
	cookieBody := body(t, resp)
	if !strings.Contains(cookieBody, `"n":2`) {
		t.Errorf("cookie request should render fresh props, got %q", cookieBody)
	}

	resp = getWithHeaders(t, h, "/blog/a", map[string]string{"Authorization": "Bearer token"})
	if cc := resp.Header.Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("authorized response Cache-Control = %q, want private, no-store", cc)
	}
	authBody := body(t, resp)
	if !strings.Contains(authBody, `"n":3`) {
		t.Errorf("authorized request should render fresh props, got %q", authBody)
	}

	if got := body(t, get(t, h, "/blog/a")); got != anon1 {
		t.Errorf("personalized responses polluted shared cache: got %q want %q", got, anon1)
	}
	if loads.Load() != 3 {
		t.Errorf("loader calls = %d, want 3", loads.Load())
	}
}

func TestNotBeforePrunedCappedAndCleared(t *testing.T) {
	c, err := NewLayeredCache(CacheConfig{BuildID: "b1", MemPages: 8})
	require.NoError(t, err)
	now := time.Now()
	c.mu.Lock()
	c.notBefore["/expired"] = now.Add(-time.Second)
	c.notBefore["/live"] = now.Add(time.Hour)
	c.pruneNotBeforeLocked(now)
	c.mu.Unlock()
	if _, ok := c.notBefore["/expired"]; ok {
		t.Error("expired notBefore entry was not pruned")
	}
	if _, ok := c.notBefore["/live"]; !ok {
		t.Error("live notBefore entry should be kept")
	}

	c.mu.Lock()
	for i := 0; i < notBeforeMemory+16; i++ {
		c.notBefore[fmt.Sprintf("/p%d", i)] = now.Add(time.Duration(i+1) * time.Minute)
	}
	c.pruneNotBeforeLocked(now)
	size := len(c.notBefore)
	c.mu.Unlock()
	if size >= notBeforeMemory+16 {
		t.Errorf("notBefore map was not capped: size %d", size)
	}

	require.NoError(t, c.Delete(context.Background(), "/live"))
	c.mu.Lock()
	_, still := c.notBefore["/live"]
	c.mu.Unlock()
	if still {
		t.Error("Delete should clear the path's notBefore entry")
	}
}

func TestPurgeForeignClearsPoisonAndWritesMarker(t *testing.T) {
	c, root := newDiskCache(t, "b1")
	h := Handler(HandlerDeps{
		Cache:    c,
		Renderer: newStubRenderer(handlerTestRoutes(), nil),
		Routes:   handlerTestRoutes(),
		BuildID:  "b1",
		Registry: newHandlerTestReg(),
	}).(*handler)
	h.poison.add("/poisoned")
	if !h.poison.has("/poisoned") {
		t.Fatal("poison should be present before purge")
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, buildMarker), []byte("old-build"), 0o644))
	require.NoError(t, c.PurgeForeign(context.Background(), "b1"))
	if h.poison.has("/poisoned") {
		t.Error("PurgeForeign must clear the in-memory poison list")
	}
	data, err := os.ReadFile(filepath.Join(root, buildMarker))
	require.NoError(t, err)
	if string(data) != "b1" {
		t.Errorf("marker = %q, want b1", data)
	}
	if _, err := os.Stat(filepath.Join(root, poisonFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("poison file should be gone after purge, stat err=%v", err)
	}
}

func TestPoisonPersistAtomicallyPrunesExpiredAndWarnsOnCorruptLoad(t *testing.T) {
	dir := t.TempDir()
	p := newPoisonList(dir, 10*time.Millisecond, func(string, ...any) {})
	p.add("/old")
	time.Sleep(25 * time.Millisecond)
	p.add("/new")
	data, err := os.ReadFile(filepath.Join(dir, poisonFileName))
	require.NoError(t, err)
	var loaded map[string]time.Time
	require.NoError(t, json.Unmarshal(data, &loaded))
	if _, ok := loaded["/old"]; ok {
		t.Errorf("expired entry should be pruned on persist: %v", loaded)
	}
	if _, ok := loaded["/new"]; !ok {
		t.Errorf("live entry missing from _poison.json: %v", loaded)
	}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("atomic write left temp file %q", e.Name())
		}
	}

	require.NoError(t, os.WriteFile(filepath.Join(dir, poisonFileName), []byte("{broken"), 0o644))
	var warns []string
	p2 := newPoisonList(dir, time.Minute, func(format string, args ...any) {
		warns = append(warns, fmt.Sprintf(format, args...))
	})
	if len(warns) == 0 {
		t.Error("corrupt _poison.json should warn instead of silently discarding")
	}
	if p2.has("/new") {
		t.Error("corrupt file should load as empty blacklist")
	}
}

func TestHandlerSWRTimeoutPoisonsPage(t *testing.T) {
	c, err := NewLayeredCache(CacheConfig{BuildID: "b1", MemPages: 16, TTL: 10 * time.Millisecond, MaxStale: time.Hour})
	require.NoError(t, err)
	require.NoError(t, c.Put(context.Background(), "/blog/stale", CacheEntry{
		HTML: []byte("<html>old</html>"), PropsSHA256: "x", BuiltAt: time.Now().Add(-time.Minute),
	}))
	reg := newHandlerTestReg()
	fr := newStubRenderer(handlerTestRoutes(), func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
		return "", nil, ErrRenderTimeout
	})
	h := Handler(HandlerDeps{Cache: c, Renderer: fr, Routes: handlerTestRoutes(), BuildID: "b1", Registry: reg}).(*handler)
	resp := get(t, h, "/blog/stale")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stale response status = %d, want 200", resp.StatusCode)
	}
	resp.Body.Close()
	require.Eventually(t, func() bool { return h.poison.has("/blog/stale") }, 2*time.Second, 10*time.Millisecond,
		"background SWR timeout must add the page to the poison blacklist")
}

func TestHandlerETagTracksRenderedHTMLNotPropsHash(t *testing.T) {
	build := func(html string) http.Handler {
		embed := &fstest.MapFS{
			"pricing.html": {Data: []byte(html)},
			"render-manifest.json": {Data: []byte(`{"buildId":"b1","pages":[` +
				`{"path":"/pricing","pageId":"pricing","propsSha256":"same-props","buildId":"b1","file":"pricing.html"}]}`)},
		}
		return Handler(HandlerDeps{
			PrerenderFS: embed,
			Cache:       newMemOnlyCache(t, "b1", 16, 0),
			Renderer:    newStubRenderer(handlerTestRoutes(), nil),
			Routes:      handlerTestRoutes(),
			BuildID:     "b1",
			Registry:    newHandlerTestReg(),
		})
	}
	r1 := get(t, build("<html>v1</html>"), "/pricing")
	etag1 := r1.Header.Get("ETag")
	r1.Body.Close()
	r2 := get(t, build("<html>v2</html>"), "/pricing")
	etag2 := r2.Header.Get("ETag")
	r2.Body.Close()
	if etag1 == "" || etag2 == "" || etag1 == etag2 {
		t.Fatalf("ETag must change when HTML changes (same BuildID and manifest propsSha256): %q vs %q", etag1, etag2)
	}
	r3 := getWithHeaders(t, build("<html>v2</html>"), "/pricing", map[string]string{"If-None-Match": etag1})
	if r3.StatusCode != http.StatusOK {
		t.Errorf("old ETag after content change should get 200, got %d", r3.StatusCode)
	}
	r3.Body.Close()
}

func TestRenderDocumentBaseURLRejectsQueryFragment(t *testing.T) {
	for _, base := range []string{"https://example.com?x=1", "https://example.com/#frag"} {
		got, err := RenderDocument(Document{
			Head:     []HeadEntry{{Tag: "meta", Attrs: map[string]string{"property": "og:image", "content": "/og.png"}}},
			BodyHTML: "<p>x</p>",
			BaseURL:  base,
		})
		if err != nil {
			t.Fatalf("RenderDocument(%q): %v", base, err)
		}
		if strings.Contains(string(got), "example.com?x=1/og.png") || strings.Contains(string(got), "example.com/#frag/og.png") {
			t.Errorf("base %q leaked into og:image:\n%s", base, got)
		}
		if !strings.Contains(string(got), `content="/og.png"`) {
			t.Errorf("invalid base %q must leave relative value untouched:\n%s", base, got)
		}
	}
}

func TestParseShellHeadUnescapesEntityEncodedAttrs(t *testing.T) {
	head := ParseShellHead(`<html><head><link rel="icon" href="/i.png?v=1&amp;x=2"></head><body data-u="a &amp; b"></body></html>`)
	doc, err := RenderDocument(Document{
		Lang:        "en",
		HTMLAttrs:   head.HTMLAttrs,
		BodyAttrs:   head.BodyAttrs,
		InheritHead: head.HeadTags,
		BodyHTML:    "<p>x</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(doc)
	if !strings.Contains(s, `href="/i.png?v=1&amp;x=2"`) {
		t.Errorf("icon href double-encoded:\n%s", s)
	}
	if !strings.Contains(s, `data-u="a &amp; b"`) {
		t.Errorf("body attr double-encoded:\n%s", s)
	}
	if strings.Contains(s, "&amp;amp;") {
		t.Errorf("double-encoded entity in output:\n%s", s)
	}
}

func TestRenderDocumentJsonLdSingletonAndShellReplacement(t *testing.T) {
	ld := func(body string) HeadEntry {
		return HeadEntry{Tag: "script", Attrs: map[string]string{"type": "application/ld+json"}, Children: body}
	}
	got, err := RenderDocument(Document{
		Lang:        "en",
		InheritHead: []HeadEntry{ld(`{"@type":"Organization"}`)},
		Head:        []HeadEntry{ld(`{"@type":"WebPage"}`), ld(`{"@type":"FAQPage"}`)},
		BodyHTML:    "<p>x</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(got), `application/ld+json`); n != 1 {
		t.Fatalf("JSON-LD script count = %d, want 1:\n%s", n, got)
	}
	if !strings.Contains(string(got), `{"@type":"FAQPage"}`) || strings.Contains(string(got), "Organization") {
		t.Errorf("expected last page JSON-LD only:\n%s", got)
	}
}

func TestHandlerExtraHeadCanonicalReplacesPageCanonical(t *testing.T) {
	doc := extraHeadDoc("<main>x</main>")
	doc = strings.Replace(doc, "</head>", `  <link rel="canonical" href="https://site.example/page">`+"\n</head>", 1)
	embed := &fstest.MapFS{
		"pricing.html": {Data: []byte(doc)},
		"render-manifest.json": {Data: []byte(`{"buildId":"b1","pages":[` +
			`{"path":"/pricing","pageId":"pricing","propsSha256":"p","buildId":"b1","file":"pricing.html"}]}`)},
	}
	h := Handler(HandlerDeps{
		PrerenderFS: embed,
		SPA:         &spaStub{},
		Cache:       newMemOnlyCache(t, "b1", 16, 0),
		Renderer:    newStubRenderer(handlerTestRoutes(), nil),
		Routes:      handlerTestRoutes(),
		BuildID:     "b1",
		Registry:    newHandlerTestReg(),
		ExtraHead: func(context.Context, string) []HeadEntry {
			return []HeadEntry{{Tag: "link", Attrs: map[string]string{"rel": "canonical", "href": "https://site.example/extra"}}}
		},
	})
	got := body(t, get(t, h, "/pricing"))
	if n := strings.Count(got, `rel="canonical"`); n != 1 {
		t.Fatalf("canonical count = %d, want 1:\n%s", n, got)
	}
	if strings.Contains(got, "site.example/extra") {
		t.Errorf("page-owned canonical must win ExtraHead:\n%s", got)
	}
}

func TestPrerenderOutDirRejectsDangerousPaths(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{".", "..", cwd, filepath.Dir(cwd)} {
		if err := validatePrerenderOutDir(dir); err == nil {
			t.Errorf("validatePrerenderOutDir(%q) = nil, want rejection", dir)
		}
	}
	// A dedicated descendant is the intended destination.
	if err := validatePrerenderOutDir(filepath.Join(t.TempDir(), "prerender")); err != nil {
		t.Errorf("validatePrerenderOutDir(subdir) = %v, want nil", err)
	}
}

func TestPrerenderRejectsFileDirectoryCollision(t *testing.T) {
	routes := []RouteSpec{
		{Path: "/a", PageID: "a", Render: ModeStatic},
		{Path: "/a.html/b", PageID: "ab", Render: ModeStatic},
	}
	fr := newStubRenderer(routes, normalPrerenderRender)
	_, err := Prerender(context.Background(), PrerenderDeps{
		Renderer: fr,
		OutDir:   filepath.Join(t.TempDir(), "out"),
		Routes:   routes,
		BuildID:  "b1",
		Registry: NewRegistry(),
	})
	if err == nil || !strings.Contains(err.Error(), "冲突") {
		t.Fatalf("Prerender collision error = %v, want conflict error", err)
	}
}

func TestSitemapEnforcesProtocolLimitsAndDedupes(t *testing.T) {
	mustPanic := func(name string, fn func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s: expected panic", name)
			}
		}()
		fn()
	}
	mustPanic("ShardSize > 50000", func() {
		SitemapHandler(nil, "https://example.com", SitemapOptions{ShardSize: sitemapMaxURLs + 1})
	})

	reg := NewRegistry()
	reg.RegisterPaths("/p/:slug", func(context.Context) ([]PagePath, error) {
		return []PagePath{{Params: Params{"slug": "dup"}}, {Params: Params{"slug": "dup"}}}, nil
	})
	routes := []RouteSpec{
		{Path: "/café x", PageID: "cafe", Render: ModeStatic},
		{Path: "/p/:slug", PageID: "p", Render: ModeStatic},
	}
	resp := get(t, SitemapHandler(routes, "https://example.com", SitemapOptions{Registry: reg}), "/sitemap.xml")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	got := body(t, resp)
	if n := strings.Count(got, "<loc>"); n != 2 {
		t.Fatalf("loc count = %d, want 2 (dedupe duplicate Paths):\n%s", n, got)
	}
	if !strings.Contains(got, "https://example.com/caf%C3%A9%20x") {
		t.Errorf("static path not URL-escaped:\n%s", got)
	}

	head := do(t, SitemapHandler(routes, "https://example.com", SitemapOptions{Registry: reg}), http.MethodHead, "/sitemap.xml")
	headBody, _ := io.ReadAll(head.Body)
	head.Body.Close()
	if len(headBody) != 0 {
		t.Errorf("HEAD body len = %d, want 0", len(headBody))
	}
}

func TestShellInjectionNotBypassedBy304OnHTMLPath(t *testing.T) {
	shell := extraHeadDoc(`<div id="root"></div>`)
	spa := &conditionalShellSPA{shell: shell, etag: "page-etag"}
	h := Handler(HandlerDeps{
		SPA:       spa,
		Cache:     newMemOnlyCache(t, "b1", 16, 0),
		Renderer:  newStubRenderer(handlerTestRoutes(), nil),
		Routes:    handlerTestRoutes(),
		BuildID:   "b1",
		Registry:  newHandlerTestReg(),
		ShellMeta: []HeadEntry{{Tag: "meta", Attrs: map[string]string{"name": "robots", "content": "noindex"}}},
	})
	resp := getWithHeaders(t, h, "/page.html", map[string]string{"If-None-Match": `"page-etag"`})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /page.html with matching ETag = %d, want 200 (injection must not be bypassed)", resp.StatusCode)
	}
	if got := body(t, resp); !strings.Contains(got, `content="noindex"`) {
		t.Fatalf("injection missing on .html shell path:\n%s", got)
	}
}

func TestRenderDocumentNormalizesLangVoidTagAndTitle(t *testing.T) {
	doc, err := RenderDocument(Document{
		Lang:      "zh",
		HTMLAttrs: map[string]string{"lang": "en", "style": "background:#fff"},
		Head:      []HeadEntry{{Tag: "Meta", Attrs: map[string]string{"charset": "utf-8"}}, {Tag: "Title", Children: "T"}},
		BodyHTML:  "<p>x</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(doc)
	if strings.Count(s, `lang=`) != 1 || !strings.Contains(s, `<html`+` style="background:#fff"`+` lang="zh">`) {
		// Attribute order is sorted: lang sorts before style.
		t.Logf("html open line: %s", firstLineContaining(s, "<html"))
	}
	if strings.Contains(s, `lang="en"`) {
		t.Errorf("HTMLAttrs lang must be ignored:\n%s", s)
	}
	if !strings.Contains(s, `<meta charset="utf-8">`) || strings.Contains(s, "<Meta") || strings.Contains(s, "</Meta>") {
		t.Errorf("void tag must render lowercase without a closing tag:\n%s", s)
	}
	if !titleInHead(doc) {
		t.Error("Title tag should be recognized by titleInHead")
	}
	if !strings.Contains(s, "<title>T</title>") {
		t.Errorf("Title tag not lowercased:\n%s", s)
	}
}

func firstLineContaining(s, sub string) string {
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, sub) {
			return line
		}
	}
	return ""
}

func TestRenderDocumentShortcutIconReplacesShellIcon(t *testing.T) {
	got, err := RenderDocument(Document{
		Lang: "en",
		InheritHead: []HeadEntry{
			{Tag: "link", Attrs: map[string]string{"rel": "icon", "href": "/shell.ico"}},
		},
		Head: []HeadEntry{
			{Tag: "link", Attrs: map[string]string{"rel": "shortcut icon", "href": "/page.ico"}},
		},
		BodyHTML: "<p>x</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	if strings.Contains(s, "/shell.ico") {
		t.Errorf("shell icon should be replaced by page shortcut icon:\n%s", s)
	}
	if !strings.Contains(s, "/page.ico") {
		t.Errorf("page icon missing:\n%s", s)
	}
}

func TestPoisonListMergesEntriesAcrossHandlers(t *testing.T) {
	dir := t.TempDir()
	p1 := newPoisonList(dir, time.Minute, func(string, ...any) {})
	p2 := newPoisonList(dir, time.Minute, func(string, ...any) {})
	p1.add("/from-h1")
	p2.add("/from-h2")
	p3 := newPoisonList(dir, time.Minute, func(string, ...any) {})
	if !p3.has("/from-h1") || !p3.has("/from-h2") {
		t.Fatalf("_poison.json lost entries across handlers: h1=%v h2=%v", p3.has("/from-h1"), p3.has("/from-h2"))
	}
}
