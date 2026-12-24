package renderx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

func extraHeadDoc(body string) string {
	return `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>page</title></head><body>` + body + `</body></html>`
}

func verificationEntry(content string) HeadEntry {
	return HeadEntry{
		Tag:   "meta",
		Attrs: map[string]string{"name": "google-site-verification", "content": content},
	}
}

func getWithHeaders(t *testing.T, h http.Handler, path string, headers map[string]string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Result()
}

func assertExtraHeadInjected(t *testing.T, got, want string) {
	t.Helper()
	i := strings.Index(got, want)
	if i < 0 {
		t.Fatalf("响应缺少 ExtraHead 注入 %q:\n%s", want, got)
	}
	closeIdx := strings.Index(strings.ToLower(got), "</head>")
	if closeIdx < 0 {
		t.Fatalf("响应缺少 </head>:\n%s", got)
	}
	if i > closeIdx {
		t.Fatalf("ExtraHead 注入应在 </head> 之前（%q at %d, </head> at %d）:\n%s", want, i, closeIdx, got)
	}
}

// conditionalShellSPA models a product SPA handler that serves the shell with
// its own ETag/If-None-Match conditional handling (like a file server would),
// plus an asset path with independent conditional behavior.
type conditionalShellSPA struct {
	shell string
	etag  string
}

func (s *conditionalShellSPA) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/assets/") {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("ETag", `"asset-etag"`)
		if r.Header.Get("If-None-Match") == `"asset-etag"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("console.log(1)"))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if s.etag != "" {
		w.Header().Set("ETag", `"`+s.etag+`"`)
	}
	if s.etag != "" && r.Header.Get("If-None-Match") == `"`+s.etag+`"` {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if r.Header.Get("If-Modified-Since") != "" {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(s.shell))
}

func TestHandlerExtraHeadSixPaths(t *testing.T) {
	doc := extraHeadDoc("<main>body</main>")
	extra := func(ctx context.Context, path string) []HeadEntry {
		return []HeadEntry{verificationEntry("tok:" + path)}
	}
	stub := func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
		return "<main>fresh</main>", titleSink("fresh"), nil
	}

	t.Run("embed", func(t *testing.T) {
		cache := newMemOnlyCache(t, "b1", 16, 0)
		h := Handler(HandlerDeps{
			PrerenderFS: &fstest.MapFS{"pricing.html": {Data: []byte(doc)}},
			SPA:         &spaStub{},
			Cache:       cache,
			Renderer:    newStubRenderer(handlerTestRoutes(), stub),
			Routes:      handlerTestRoutes(),
			BuildID:     "b1",
			Registry:    newHandlerTestReg(),
			ExtraHead:   extra,
		})
		resp := get(t, h, "/pricing")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		if tier := resp.Header.Get(HeaderTier); tier != TierEmbed {
			t.Errorf("tier = %q, want %q", tier, TierEmbed)
		}
		assertExtraHeadInjected(t, body(t, resp), `content="tok:/pricing"`)
	})

	t.Run("cache", func(t *testing.T) {
		ctx := context.Background()
		cache := newMemOnlyCache(t, "b1", 16, 0)
		if err := cache.Put(ctx, "/blog/cached", CacheEntry{HTML: []byte(doc), PropsSHA256: "cached-fp"}); err != nil {
			t.Fatal(err)
		}
		fr := newStubRenderer(handlerTestRoutes(), stub)
		h := Handler(HandlerDeps{
			SPA:       &spaStub{},
			Cache:     cache,
			Renderer:  fr,
			Routes:    handlerTestRoutes(),
			BuildID:   "b1",
			Registry:  newHandlerTestReg(),
			ExtraHead: extra,
		})
		resp := get(t, h, "/blog/cached")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		if tier := resp.Header.Get(HeaderTier); tier != TierCache {
			t.Errorf("tier = %q, want %q", tier, TierCache)
		}
		assertExtraHeadInjected(t, body(t, resp), `content="tok:/blog/cached"`)
		if n := fr.count(); n != 0 {
			t.Errorf("缓存命中不应触发渲染, got %d 次", n)
		}
		// 注入只发生在响应期：缓存里的 HTML 字节保持不变
		ent, ok := cache.Get(ctx, "/blog/cached")
		if !ok || string(ent.HTML) != doc {
			t.Errorf("缓存 HTML 被改写:\n got %q\nwant %q", ent.HTML, doc)
		}
	})

	t.Run("render", func(t *testing.T) {
		fr := newStubRenderer(handlerTestRoutes(), stub)
		h := Handler(HandlerDeps{
			SPA:       &spaStub{},
			Cache:     newMemOnlyCache(t, "b1", 16, 0),
			Renderer:  fr,
			Routes:    handlerTestRoutes(),
			BuildID:   "b1",
			Registry:  newHandlerTestReg(),
			ExtraHead: extra,
		})
		resp := get(t, h, "/blog/fresh")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		if tier := resp.Header.Get(HeaderTier); tier != TierRender {
			t.Errorf("tier = %q, want %q", tier, TierRender)
		}
		got := body(t, resp)
		if !strings.Contains(got, "<main>fresh</main>") {
			t.Errorf("现场渲染 body 缺失: %s", got)
		}
		assertExtraHeadInjected(t, got, `content="tok:/blog/fresh"`)
	})

	t.Run("stale", func(t *testing.T) {
		ctx := context.Background()
		cache := newMemOnlyCache(t, "b1", 16, 40*time.Millisecond)
		if err := cache.Put(ctx, "/blog/stale", CacheEntry{HTML: []byte(doc), PropsSHA256: "stale-fp"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(60 * time.Millisecond)
		fr := newStubRenderer(handlerTestRoutes(), func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
			return "", nil, errors.New("boom")
		})
		h := Handler(HandlerDeps{
			SPA:       &spaStub{},
			Cache:     cache,
			Renderer:  fr,
			Routes:    handlerTestRoutes(),
			BuildID:   "b1",
			Registry:  newHandlerTestReg(),
			ExtraHead: extra,
		})
		resp := get(t, h, "/blog/stale")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("stale 兜底应 200, got %d", resp.StatusCode)
		}
		if tier := resp.Header.Get(HeaderTier); tier != TierStale {
			t.Errorf("tier = %q, want %q", tier, TierStale)
		}
		got := body(t, resp)
		if !strings.Contains(got, "<main>body</main>") {
			t.Errorf("stale body 缺失: %s", got)
		}
		assertExtraHeadInjected(t, got, `content="tok:/blog/stale"`)
	})

	t.Run("spa", func(t *testing.T) {
		h := Handler(HandlerDeps{
			SPA:       &htmlShellStub{chunks: []string{doc}, ctype: "text/html; charset=utf-8"},
			Cache:     newMemOnlyCache(t, "b1", 16, 0),
			Renderer:  newStubRenderer(handlerTestRoutes(), stub),
			Routes:    handlerTestRoutes(),
			BuildID:   "b1",
			Registry:  newHandlerTestReg(),
			ExtraHead: extra,
		})
		resp := get(t, h, "/login")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		if tier := resp.Header.Get(HeaderTier); tier != TierSPA {
			t.Errorf("tier = %q, want %q", tier, TierSPA)
		}
		assertExtraHeadInjected(t, body(t, resp), `content="tok:/login"`)
	})

	t.Run("404 shell", func(t *testing.T) {
		spa := &htmlShellStub{chunks: []string{doc}, ctype: "text/html; charset=utf-8"}
		h := Handler(HandlerDeps{
			SPA:         spa,
			Cache:       newMemOnlyCache(t, "b1", 16, 0),
			Renderer:    newStubRenderer(handlerTestRoutes(), stub),
			Routes:      handlerTestRoutes(),
			BuildID:     "b1",
			Registry:    newHandlerTestReg(),
			UnknownPath: UnknownPathNotFound,
			ExtraHead:   extra,
		})
		resp := get(t, h, "/missing")
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("未匹配路径应 404 壳, got %d", resp.StatusCode)
		}
		if tier := resp.Header.Get(HeaderTier); tier != TierSPA {
			t.Errorf("tier = %q, want %q", tier, TierSPA)
		}
		assertExtraHeadInjected(t, body(t, resp), `content="tok:/missing"`)

		// loader 返回 ErrPageNotFound 也走 serveNotFound
		h2 := Handler(HandlerDeps{
			SPA:       spa,
			Cache:     newMemOnlyCache(t, "b1", 16, 0),
			Renderer:  newStubRenderer(handlerTestRoutes(), stub),
			Routes:    handlerTestRoutes(),
			BuildID:   "b1",
			Registry:  notFoundLoaderReg(),
			ExtraHead: extra,
		})
		resp = get(t, h2, "/blog/gone")
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("ErrPageNotFound 应 404 壳, got %d", resp.StatusCode)
		}
		assertExtraHeadInjected(t, body(t, resp), `content="tok:/blog/gone"`)
	})
}

func TestHandlerExtraHeadETagTracksSetting(t *testing.T) {
	doc := extraHeadDoc("<main>x</main>")
	stub := func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
		return "<main>x</main>", titleSink("x"), nil
	}
	failStub := func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
		return "", nil, errors.New("boom")
	}
	newExtra := func(cur *atomic.Value) func(context.Context, string) []HeadEntry {
		return func(context.Context, string) []HeadEntry {
			return []HeadEntry{verificationEntry(cur.Load().(string))}
		}
	}
	check := func(t *testing.T, h http.Handler, path string, cur *atomic.Value) {
		t.Helper()
		cur.Store("v1")
		resp := get(t, h, path)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("first status = %d, want 200", resp.StatusCode)
		}
		etag1 := resp.Header.Get("ETag")
		if etag1 == "" {
			t.Fatal("首个响应应带 ETag")
		}
		b1 := body(t, resp)
		if !strings.Contains(b1, `content="v1"`) {
			t.Fatalf("首个响应缺少 v1 注入:\n%s", b1)
		}

		resp = getWithHeaders(t, h, path, map[string]string{"If-None-Match": etag1})
		if resp.StatusCode != http.StatusNotModified {
			t.Fatalf("同设置 If-None-Match 应 304, got %d", resp.StatusCode)
		}
		resp.Body.Close()

		cur.Store("v2")
		resp = getWithHeaders(t, h, path, map[string]string{"If-None-Match": etag1})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("设置变化后旧 If-None-Match 必须 200, got %d", resp.StatusCode)
		}
		etag2 := resp.Header.Get("ETag")
		if etag2 == "" || etag2 == etag1 {
			t.Fatalf("设置变化后 ETag 应变化: old=%q new=%q", etag1, etag2)
		}
		b2 := body(t, resp)
		if !strings.Contains(b2, `content="v2"`) || strings.Contains(b2, `content="v1"`) {
			t.Fatalf("设置变化后响应应只含新 head:\n%s", b2)
		}

		resp = getWithHeaders(t, h, path, map[string]string{"If-None-Match": etag2})
		if resp.StatusCode != http.StatusNotModified {
			t.Fatalf("新 ETag 条件请求应 304, got %d", resp.StatusCode)
		}
		resp.Body.Close()
	}

	t.Run("embed", func(t *testing.T) {
		var cur atomic.Value
		h := Handler(HandlerDeps{
			PrerenderFS: &fstest.MapFS{"pricing.html": {Data: []byte(doc)}},
			SPA:         &spaStub{},
			Cache:       newMemOnlyCache(t, "b1", 16, 0),
			Renderer:    newStubRenderer(handlerTestRoutes(), stub),
			Routes:      handlerTestRoutes(),
			BuildID:     "b1",
			Registry:    newHandlerTestReg(),
			ExtraHead:   newExtra(&cur),
		})
		check(t, h, "/pricing", &cur)
	})

	t.Run("cache", func(t *testing.T) {
		ctx := context.Background()
		cache := newMemOnlyCache(t, "b1", 16, 0)
		if err := cache.Put(ctx, "/blog/cached", CacheEntry{HTML: []byte(doc), PropsSHA256: "cached-fp"}); err != nil {
			t.Fatal(err)
		}
		var cur atomic.Value
		h := Handler(HandlerDeps{
			SPA:       &spaStub{},
			Cache:     cache,
			Renderer:  newStubRenderer(handlerTestRoutes(), stub),
			Routes:    handlerTestRoutes(),
			BuildID:   "b1",
			Registry:  newHandlerTestReg(),
			ExtraHead: newExtra(&cur),
		})
		check(t, h, "/blog/cached", &cur)
		ent, ok := cache.Get(ctx, "/blog/cached")
		if !ok || string(ent.HTML) != doc {
			t.Errorf("多次响应注入不应改写缓存 HTML:\n got %q\nwant %q", ent.HTML, doc)
		}
	})

	t.Run("render", func(t *testing.T) {
		var cur atomic.Value
		h := Handler(HandlerDeps{
			SPA:       &spaStub{},
			Cache:     newMemOnlyCache(t, "b1", 16, 0),
			Renderer:  newStubRenderer(handlerTestRoutes(), stub),
			Routes:    handlerTestRoutes(),
			BuildID:   "b1",
			Registry:  newHandlerTestReg(),
			ExtraHead: newExtra(&cur),
		})
		check(t, h, "/blog/fresh", &cur)
	})

	t.Run("stale", func(t *testing.T) {
		ctx := context.Background()
		cache := newMemOnlyCache(t, "b1", 16, 40*time.Millisecond)
		if err := cache.Put(ctx, "/blog/stale", CacheEntry{HTML: []byte(doc), PropsSHA256: "stale-fp"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(60 * time.Millisecond)
		var cur atomic.Value
		h := Handler(HandlerDeps{
			SPA:       &spaStub{},
			Cache:     cache,
			Renderer:  newStubRenderer(handlerTestRoutes(), failStub),
			Routes:    handlerTestRoutes(),
			BuildID:   "b1",
			Registry:  newHandlerTestReg(),
			ExtraHead: newExtra(&cur),
		})
		check(t, h, "/blog/stale", &cur)
	})
}

func TestHandlerExtraHeadSPAConditional(t *testing.T) {
	shell := extraHeadDoc(`<div id="root"></div>`)
	spa := &conditionalShellSPA{shell: shell, etag: "shell-etag"}
	var cur atomic.Value
	cur.Store("v1")
	extra := func(context.Context, string) []HeadEntry {
		return []HeadEntry{verificationEntry(cur.Load().(string))}
	}
	stub := func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
		return "<main>x</main>", titleSink("x"), nil
	}
	newHandler := func(extraHead func(context.Context, string) []HeadEntry, shellMeta []HeadEntry, unknown UnknownPathPolicy) http.Handler {
		return Handler(HandlerDeps{
			SPA:         spa,
			Cache:       newMemOnlyCache(t, "b1", 16, 0),
			Renderer:    newStubRenderer(handlerTestRoutes(), stub),
			Routes:      handlerTestRoutes(),
			BuildID:     "b1",
			Registry:    newHandlerTestReg(),
			ShellMeta:   shellMeta,
			UnknownPath: unknown,
			ExtraHead:   extraHead,
		})
	}

	h := newHandler(extra, nil, "")
	resp := get(t, h, "/login")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("shell status = %d, want 200", resp.StatusCode)
	}
	// Injection changes the body: the SPA handler's pre-injection ETag must not
	// leak onto the injected shell (a client would cache the injected bytes
	// under the pre-injection validator).
	if got := resp.Header.Get("ETag"); got != "" {
		t.Fatalf("injected shell ETag = %q, want empty (pre-injection validator dropped)", got)
	}
	staleETag := `"shell-etag"`
	if got := body(t, resp); !strings.Contains(got, `content="v1"`) {
		t.Fatalf("shell 缺少 v1 注入:\n%s", got)
	}

	// 注入非空时，哪怕 SPA 处理器自己的 ETag 匹配也必须 200（不能 304 绕过注入）
	resp = getWithHeaders(t, h, "/login", map[string]string{"If-None-Match": staleETag})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("同值条件请求必须 200（不能 304 绕过注入）, got %d", resp.StatusCode)
	}
	got := body(t, resp)
	if strings.Count(got, `content="v1"`) != 1 {
		t.Errorf("注入应只出现一次:\n%s", got)
	}

	// 设置变化 + 旧 ETag → 200 + 新 head
	cur.Store("v2")
	resp = getWithHeaders(t, h, "/login", map[string]string{"If-None-Match": staleETag})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("设置变化后旧 ETag 应 200, got %d", resp.StatusCode)
	}
	got = body(t, resp)
	if !strings.Contains(got, `content="v2"`) || strings.Contains(got, `content="v1"`) {
		t.Errorf("设置变化后 shell 应含新 head 且不含旧 head:\n%s", got)
	}
	resp.Body.Close()

	// If-Modified-Since 同样不能造成 304 绕过注入
	resp = getWithHeaders(t, h, "/login", map[string]string{"If-Modified-Since": "Wed, 21 Oct 2015 07:28:00 GMT"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("If-Modified-Since 应被剥掉（200）, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// 静态资产保持正常条件行为（不剥条件头）
	resp = getWithHeaders(t, h, "/assets/app.js", map[string]string{"If-None-Match": `"asset-etag"`})
	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("静态资产条件请求应保持 304, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// 404 壳路径同样修正：old ETag 得到 404 完整壳 + 新 head，而非 304
	cur.Store("v3")
	h404 := newHandler(extra, nil, UnknownPathNotFound)
	resp = getWithHeaders(t, h404, "/missing", map[string]string{"If-None-Match": staleETag})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("404 壳条件请求应 404（非 304）, got %d", resp.StatusCode)
	}
	got = body(t, resp)
	if !strings.Contains(got, `content="v3"`) {
		t.Errorf("404 壳应含新 head:\n%s", got)
	}

	// ExtraHead=nil：SPA 处理器原有条件语义逐字节不变（304 透传）
	hNil := newHandler(nil, nil, "")
	resp = getWithHeaders(t, hNil, "/login", map[string]string{"If-None-Match": staleETag})
	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("ExtraHead=nil 时壳条件请求应保持 304, got %d", resp.StatusCode)
	}
	if b := body(t, resp); b != "" {
		t.Errorf("304 应无 body, got %q", b)
	}

	// 仅 ShellMeta 非空（注入串非空）时同样剥条件头，不能 304
	hShellMeta := newHandler(extra, []HeadEntry{{
		Tag:   "meta",
		Attrs: map[string]string{"name": "robots", "content": "noindex, follow"},
	}}, "")
	resp = getWithHeaders(t, hShellMeta, "/login", map[string]string{"If-None-Match": staleETag})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ShellMeta 注入时条件请求应 200, got %d", resp.StatusCode)
	}
	got = body(t, resp)
	if !strings.Contains(got, `content="noindex, follow"`) {
		t.Errorf("ShellMeta 应注入:\n%s", got)
	}
	if !strings.Contains(got, `content="v3"`) {
		t.Errorf("ShellMeta+ExtraHead 应同时注入 ExtraHead:\n%s", got)
	}
	if strings.Index(got, `content="noindex, follow"`) > strings.Index(got, `content="v3"`) {
		t.Errorf("ShellMeta 应在 ExtraHead 之前:\n%s", got)
	}

	// ShellMeta 与 ExtraHead 同 key：ShellMeta 先发并胜出
	hCombo := newHandler(extra, []HeadEntry{verificationEntry("from-shellmeta")}, "")
	resp = get(t, hCombo, "/login")
	got = body(t, resp)
	if !strings.Contains(got, `content="from-shellmeta"`) || strings.Contains(got, `content="v3"`) {
		t.Errorf("ShellMeta 同 key 应优先于 ExtraHead:\n%s", got)
	}
	resp.Body.Close()
}

func TestHandlerExtraHeadPagePrecedence(t *testing.T) {
	pageDoc, err := RenderDocument(Document{
		Lang: "en",
		Head: []HeadEntry{
			{Tag: "meta", Attrs: map[string]string{"name": "description", "content": "page-desc"}},
			{Tag: "meta", Attrs: map[string]string{"property": "og:title", "content": "page-og"}},
			{Tag: "link", Attrs: map[string]string{"rel": "icon", "href": "/page.ico"}},
			{Tag: "meta", Attrs: map[string]string{"charset": "iso-8859-1"}},
			{Tag: "title", Children: "page-title"},
		},
		BodyHTML: "<main>page</main>",
	})
	if err != nil {
		t.Fatal(err)
	}
	extra := func(context.Context, string) []HeadEntry {
		return []HeadEntry{
			{Tag: "meta", Attrs: map[string]string{"name": "description", "content": "extra-desc"}},
			{Tag: "meta", Attrs: map[string]string{"property": "og:title", "content": "extra-og"}},
			{Tag: "link", Attrs: map[string]string{"rel": "icon", "href": "/extra.ico"}},
			{Tag: "meta", Attrs: map[string]string{"charset": "windows-1252"}},
			{Tag: "title", Children: "extra-title"},
			{Tag: "meta", Attrs: map[string]string{"property": "og:description", "content": "extra-og-desc"}},
			{Tag: "meta", Attrs: map[string]string{"name": "robots", "content": "index, follow"}},
		}
	}
	h := Handler(HandlerDeps{
		PrerenderFS: &fstest.MapFS{"pricing.html": {Data: pageDoc}},
		SPA:         &spaStub{},
		Cache:       newMemOnlyCache(t, "b1", 16, 0),
		Renderer: newStubRenderer(handlerTestRoutes(), func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
			return "<main>x</main>", titleSink("x"), nil
		}),
		Routes:    handlerTestRoutes(),
		BuildID:   "b1",
		Registry:  newHandlerTestReg(),
		ExtraHead: extra,
	})
	resp := get(t, h, "/pricing")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	got := body(t, resp)
	for _, want := range []string{`content="page-desc"`, `content="page-og"`, `/page.ico`, "page-title"} {
		if !strings.Contains(got, want) {
			t.Errorf("页面自身 head 条目应保留 %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{`content="extra-desc"`, `content="extra-og"`, `/extra.ico`, "windows-1252", "extra-title"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("同 key 的 ExtraHead 条目 %q 应被页面条目压制:\n%s", unwanted, got)
		}
	}
	assertExtraHeadInjected(t, got, `content="extra-og-desc"`)
	assertExtraHeadInjected(t, got, `content="index, follow"`)

	// SPA 壳：壳文档自身的 head 条目同样优先于 ExtraHead
	shell := `<!doctype html><html><head><meta charset="utf-8"><title>shell-title</title>` +
		`<meta name="description" content="shell-desc"></head><body><div id="root"></div></body></html>`
	hShell := Handler(HandlerDeps{
		SPA:   &htmlShellStub{chunks: []string{shell}, ctype: "text/html; charset=utf-8"},
		Cache: newMemOnlyCache(t, "b1", 16, 0),
		Renderer: newStubRenderer(handlerTestRoutes(), func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
			return "<main>x</main>", titleSink("x"), nil
		}),
		Routes:   handlerTestRoutes(),
		BuildID:  "b1",
		Registry: newHandlerTestReg(),
		ExtraHead: func(context.Context, string) []HeadEntry {
			return []HeadEntry{
				{Tag: "meta", Attrs: map[string]string{"name": "description", "content": "extra-desc"}},
				{Tag: "meta", Attrs: map[string]string{"name": "robots", "content": "index"}},
			}
		},
	})
	resp = get(t, hShell, "/login")
	got = body(t, resp)
	if !strings.Contains(got, `content="shell-desc"`) || strings.Contains(got, `content="extra-desc"`) {
		t.Errorf("SPA 壳自身 description 应优先:\n%s", got)
	}
	assertExtraHeadInjected(t, got, `content="index"`)

	// ShellMeta 只作用于 SPA 壳，不得在完整文档路径上压制 ExtraHead
	hDoc := Handler(HandlerDeps{
		PrerenderFS: &fstest.MapFS{"pricing.html": {Data: []byte(extraHeadDoc("<main>x</main>"))}},
		SPA:         &spaStub{},
		Cache:       newMemOnlyCache(t, "b1", 16, 0),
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
		ExtraHead: func(context.Context, string) []HeadEntry {
			return []HeadEntry{{Tag: "meta", Attrs: map[string]string{"name": "robots", "content": "index"}}}
		},
	})
	resp = get(t, hDoc, "/pricing")
	got = body(t, resp)
	if !strings.Contains(got, `content="index"`) || strings.Contains(got, `content="noindex"`) {
		t.Errorf("完整文档应只受页面 head 压制，不受 ShellMeta 影响:\n%s", got)
	}
}

func TestHandlerExtraHeadRejectsInvalidEntries(t *testing.T) {
	doc := extraHeadDoc("<main>x</main>")
	var mu sync.Mutex
	var warns []string
	warn := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		warns = append(warns, fmt.Sprintf(format, args...))
	}
	extra := func(context.Context, string) []HeadEntry {
		return []HeadEntry{
			{Tag: "meta", Attrs: map[string]string{"name": "robots", "content": "noindex"}},
			{Tag: "script", Children: "alert(1)"},
			{Tag: "iframe", Attrs: map[string]string{"src": "https://evil.test/x"}},
			{Tag: "object", Attrs: map[string]string{"data": "x"}},
			{Tag: "embed", Attrs: map[string]string{"src": "x"}},
			{Tag: "frame", Attrs: map[string]string{"src": "x"}},
			{Tag: "applet", Children: "x"},
			{Tag: "IFRAME", Attrs: map[string]string{"src": "https://evil.test/x"}},
			{Tag: "base", Attrs: map[string]string{"href": "https://evil.test/"}},
			{Tag: "meta", Attrs: map[string]string{"name": "x", "onerror": "alert(1)", "content": "y"}},
			{Tag: "meta", Attrs: map[string]string{"http-equiv": "refresh", "content": "0;url=https://evil.test"}},
			{Tag: "meta", Attrs: map[string]string{"name": "note", "content": `<script>alert(1)</script>`}},
		}
	}
	h := Handler(HandlerDeps{
		PrerenderFS: &fstest.MapFS{"pricing.html": {Data: []byte(doc)}},
		SPA:         &spaStub{},
		Cache:       newMemOnlyCache(t, "b1", 16, 0),
		Renderer: newStubRenderer(handlerTestRoutes(), func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
			return "<main>x</main>", titleSink("x"), nil
		}),
		Routes:    handlerTestRoutes(),
		BuildID:   "b1",
		Registry:  newHandlerTestReg(),
		Warn:      warn,
		ExtraHead: extra,
	})
	resp := get(t, h, "/pricing")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("非法 ExtraHead 不应 panic 或改状态码, got %d", resp.StatusCode)
	}
	got := body(t, resp)
	if !strings.Contains(got, `content="noindex"`) {
		t.Errorf("合法条目应注入:\n%s", got)
	}
	// 合法值里的 <script> 必须被 HTML 转义（不反射未校验原文）
	if !strings.Contains(got, `&lt;script&gt;alert(1)&lt;/script&gt;`) {
		t.Errorf("合法 meta content 应被转义:\n%s", got)
	}
	for _, forbidden := range []string{
		"<script>alert(1)", "<iframe", "<object", "<embed", "<frame", "<applet", "<base",
		"http-equiv", "onerror", "evil.test",
	} {
		if strings.Contains(strings.ToLower(got), strings.ToLower(forbidden)) {
			t.Errorf("非法 ExtraHead 内容不应出现在响应中 %q:\n%s", forbidden, got)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(warns) < 9 {
		t.Errorf("非法条目应逐个 Warn，got %d 条: %v", len(warns), warns)
	}
	for _, w := range warns {
		if !strings.Contains(w, "ExtraHead") || !strings.Contains(w, "/pricing") {
			t.Errorf("Warn 应带 ExtraHead 与 path: %q", w)
		}
	}
}

func TestHandlerExtraHeadJSONLdFence(t *testing.T) {
	doc := extraHeadDoc("<main>x</main>")
	var mu sync.Mutex
	var warns []string
	extra := func(context.Context, string) []HeadEntry {
		return []HeadEntry{
			{
				Tag:      "script",
				Attrs:    map[string]string{"type": "application/ld+json"},
				Children: `{"@context":"https://schema.org","@type":"WebSite","name":"</script><script>alert(1)</script>"}`,
			},
			{
				Tag:      "script",
				Attrs:    map[string]string{"type": "application/ld+json"},
				Children: "not-json",
			},
			{
				Tag:   "script",
				Attrs: map[string]string{"src": "https://evil.test/x.js"},
			},
		}
	}
	h := Handler(HandlerDeps{
		PrerenderFS: &fstest.MapFS{"pricing.html": {Data: []byte(doc)}},
		SPA:         &spaStub{},
		Cache:       newMemOnlyCache(t, "b1", 16, 0),
		Renderer: newStubRenderer(handlerTestRoutes(), func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
			return "<main>x</main>", titleSink("x"), nil
		}),
		Routes:    handlerTestRoutes(),
		BuildID:   "b1",
		Registry:  newHandlerTestReg(),
		ExtraHead: extra,
		Warn: func(format string, args ...any) {
			mu.Lock()
			defer mu.Unlock()
			warns = append(warns, fmt.Sprintf(format, args...))
		},
	})
	resp := get(t, h, "/pricing")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	got := body(t, resp)
	if strings.Count(got, `type="application/ld+json"`) != 1 {
		t.Errorf("应只保留 1 个合法 JSON-LD:\n%s", got)
	}
	if !strings.Contains(got, `\u003c/script>`) {
		t.Errorf("JSON-LD 中的 < 应转义为 \\u003c:\n%s", got)
	}
	for _, forbidden := range []string{"</script><script>", "not-json", "evil.test"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("非法脚本条目不应出现 %q:\n%s", forbidden, got)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(warns) < 2 {
		t.Errorf("非法 JSON-LD / 可执行 script 应 Warn，got %d 条: %v", len(warns), warns)
	}
}

func TestHandlerExtraHeadNilAndEmptyRegression(t *testing.T) {
	doc := extraHeadDoc("<main>body</main>")
	shell := extraHeadDoc(`<div id="root"></div>`)
	embed := &fstest.MapFS{
		"pricing.html": {Data: []byte(doc)},
		"render-manifest.json": {Data: []byte(`{"buildId":"b1","pages":[` +
			`{"path":"/pricing","pageId":"pricing","propsSha256":"embed-fp","buildId":"b1","file":"pricing.html"}]}`)},
	}
	build := func(extraHead func(context.Context, string) []HeadEntry) http.Handler {
		cache := newMemOnlyCache(t, "b1", 16, 0)
		_ = cache.Put(context.Background(), "/blog/cached", CacheEntry{HTML: []byte(doc), PropsSHA256: "cached-fp"})
		return Handler(HandlerDeps{
			PrerenderFS: embed,
			SPA:         &htmlShellStub{chunks: []string{shell}, ctype: "text/html; charset=utf-8"},
			Cache:       cache,
			Renderer: newStubRenderer(handlerTestRoutes(), func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
				return "<main>x</main>", titleSink("x"), nil
			}),
			Routes:    handlerTestRoutes(),
			BuildID:   "b1",
			Registry:  newHandlerTestReg(),
			ExtraHead: extraHead,
		})
	}
	variants := []http.Handler{
		build(nil),
		build(func(context.Context, string) []HeadEntry { return nil }),
		build(func(context.Context, string) []HeadEntry { return []HeadEntry{} }),
	}
	paths := []string{"/pricing", "/blog/cached", "/blog/fresh", "/login"}
	for _, path := range paths {
		type snap struct {
			code, body, etag, ctype, cc, tier string
		}
		snapOf := func(resp *http.Response) snap {
			return snap{
				code:  fmt.Sprint(resp.StatusCode),
				body:  body(t, resp),
				etag:  resp.Header.Get("ETag"),
				ctype: resp.Header.Get("Content-Type"),
				cc:    resp.Header.Get("Cache-Control"),
				tier:  resp.Header.Get(HeaderTier),
			}
		}
		base := snapOf(get(t, variants[0], path))
		for i, h := range variants[1:] {
			got := snapOf(get(t, h, path))
			if got != base {
				t.Errorf("%s 变体 %d 与 nil ExtraHead 输出不一致:\n got %+v\nwant %+v", path, i+1, got, base)
			}
		}
		switch path {
		case "/pricing":
			want := `"` + htmlScopedETag("b1", []byte(base.body)) + `"`
			if base.etag != want {
				t.Errorf("/pricing ETag = %q, want %q（渲染 HTML 内容哈希）", base.etag, want)
			}
		case "/blog/cached":
			want := `"` + htmlScopedETag("b1", []byte(base.body)) + `"`
			if base.etag != want {
				t.Errorf("/blog/cached ETag = %q, want %q（渲染 HTML 内容哈希）", base.etag, want)
			}
		case "/blog/fresh":
			want := `"` + htmlScopedETag("b1", []byte(base.body)) + `"`
			if base.etag != want {
				t.Errorf("/blog/fresh ETag = %q, want %q（渲染 HTML 内容哈希）", base.etag, want)
			}
		case "/login":
			if base.body != shell {
				t.Errorf("/login shell 未配置注入时应逐字节不变:\n got %q\nwant %q", base.body, shell)
			}
		}
	}
}
