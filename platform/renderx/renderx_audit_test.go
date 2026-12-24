package renderx

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMemoryLimitOverUint32Rejected(t *testing.T) {
	_, err := NewEnginePool([]byte(testBundle), PoolOptions{MemoryLimit: 5 << 30})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "uint32")

	p, err := NewEnginePool([]byte(testBundle), PoolOptions{MemoryLimit: math.MaxUint32, Size: 1})
	require.NoError(t, err, "恰为 4GiB 不应被拒（uint32 可表示）")
	p.Close()
}

func TestGetOrLoadLeaderCancelNoCascade(t *testing.T) {
	c, err := NewLayeredCache(CacheConfig{BuildID: "b1"})
	require.NoError(t, err)

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	inLoad := make(chan struct{})
	release := make(chan struct{})
	load := func(ctx context.Context) (CacheEntry, error) {
		close(inLoad)
		<-release
		return CacheEntry{HTML: []byte("<html>leader</html>"), PropsSHA256: "s1"}, nil
	}

	leaderDone := make(chan struct{})
	go func() {
		defer close(leaderDone)
		_, _ = c.GetOrLoad(leaderCtx, "/a", load)
	}()
	<-inLoad

	var wg sync.WaitGroup
	var followerErr error
	var followerHTML string
	wg.Add(1)
	go func() {
		defer wg.Done()
		ent, err := c.GetOrLoad(context.Background(), "/a", load)
		followerErr = err
		followerHTML = string(ent.HTML)
	}()
	time.Sleep(50 * time.Millisecond)

	cancelLeader()
	close(release)

	wg.Wait()
	<-leaderDone
	require.NoError(t, followerErr, "等待者不得连坐首调用者的取消")
	assert.Equal(t, "<html>leader</html>", followerHTML)

	ent, ok := c.Get(context.Background(), "/a")
	require.True(t, ok, "断连后的取数结果仍应写缓存")
	assert.Equal(t, "<html>leader</html>", string(ent.HTML))
}

// C-044: a singleflight waiter must observe its own context deadline instead
// of blocking on the shared load until the leader's Loader returns.
func TestGetOrLoadHitWaiterHonoursItsContext(t *testing.T) {
	c, err := NewLayeredCache(CacheConfig{BuildID: "b1", MemPages: 8})
	require.NoError(t, err)

	inLoad := make(chan struct{})
	release := make(chan struct{})
	load := func(context.Context) (CacheEntry, error) {
		close(inLoad)
		<-release
		return CacheEntry{HTML: []byte("leader")}, nil
	}

	leaderDone := make(chan struct{})
	go func() {
		defer close(leaderDone)
		_, _, _ = c.GetOrLoadHit(context.Background(), "/a", load)
	}()
	<-inLoad

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	waiter := make(chan error, 1)
	go func() {
		_, _, err := c.GetOrLoadHit(ctx, "/a", load)
		waiter <- err
	}()
	select {
	case err := <-waiter:
		require.ErrorIs(t, err, context.DeadlineExceeded, "waiter must exit on its own deadline")
	case <-time.After(500 * time.Millisecond):
		close(release)
		<-leaderDone
		t.Fatal("singleflight waiter ignored its 30ms context deadline")
	}
	close(release)
	<-leaderDone

	ent, ok := c.Get(context.Background(), "/a")
	require.True(t, ok, "leader load should still fill the cache after the waiter gave up")
	assert.Equal(t, "leader", string(ent.HTML))
}

// C-044: the singleflight leader runs detached from the request cancellation
// so waiters are not aborted, but the detached context must still carry a
// finite budget; otherwise a wedged Loader query runs forever.
func TestGetOrLoadHitAppliesLoadTimeout(t *testing.T) {
	c, err := NewLayeredCache(CacheConfig{BuildID: "b1", MemPages: 8, LoadTimeout: 50 * time.Millisecond})
	require.NoError(t, err)

	_, _, err = c.GetOrLoadHit(context.Background(), "/a", func(lctx context.Context) (CacheEntry, error) {
		dl, ok := lctx.Deadline()
		if !ok {
			return CacheEntry{}, errors.New("load context has no deadline")
		}
		if time.Until(dl) > time.Second {
			return CacheEntry{}, errors.New("load context deadline is too far away")
		}
		<-lctx.Done()
		return CacheEntry{}, lctx.Err()
	})
	require.ErrorIs(t, err, context.DeadlineExceeded, "Loader must receive the LoadTimeout budget")
}

func TestMatchStaticSpecificity(t *testing.T) {
	statics := []RouteSpec{
		{Path: "/:a/:b", PageID: "catch2", Render: ModeStatic},
		{Path: "/blog/:slug", PageID: "blog", Render: ModeStatic},
		{Path: "/:a/:b/:c", PageID: "catch3", Render: ModeStatic},
	}
	rt, params, ok := matchStatic(statics, "/blog/hello")
	require.True(t, ok)
	assert.Equal(t, "blog", rt.PageID, "更特异的 /blog/:slug 必须胜过声明在前的 /:a/:b")
	assert.Equal(t, Params{"slug": "hello"}, params)

	rt, _, ok = matchStatic(statics, "/x/y")
	require.True(t, ok)
	assert.Equal(t, "catch2", rt.PageID)

	rt, _, ok = matchStatic(statics, "/x/y/z")
	require.True(t, ok)
	assert.Equal(t, "catch3", rt.PageID)

	rt, _, ok = matchStatic([]RouteSpec{
		{Path: "/blog/:slug", PageID: "blog", Render: ModeStatic},
		{Path: "/blog/hello", PageID: "literal", Render: ModeStatic},
	}, "/blog/hello")
	require.True(t, ok)
	assert.Equal(t, "literal", rt.PageID)
}

func TestDirectiveSinkCaps(t *testing.T) {
	s := NewSink()
	for i := 0; i < maxDirectives; i++ {
		d := s.Append("head", json.RawMessage("[]"))
		require.Equal(t, i+1, d.Seq)
	}
	assert.False(t, s.Truncated(), "恰好到界未越限")

	d := s.Append("head", json.RawMessage("[]"))
	assert.Equal(t, -1, d.Seq, "越限 Append 拒绝落账")
	assert.True(t, s.Truncated(), "越限即置截断标记")
	d = s.Append("head", json.RawMessage("[]"))
	assert.Equal(t, -1, d.Seq, "截断后持久拒绝（不可恢复）")
	assert.Len(t, s.Directives(), maxDirectives, "已落账指令不受影响")

	s2 := NewSink()
	big := json.RawMessage(`"` + strings.Repeat("x", maxDirectiveBytes) + `"`)
	d = s2.Append("head", big)
	assert.Equal(t, -1, d.Seq, "累计体积越限同样拒绝")
	assert.True(t, s2.Truncated())
}

func TestDirectiveFloodKillsRender(t *testing.T) {
	p := newTestPool(t, PoolOptions{RenderTimeout: 20 * time.Second})
	_, err := p.Render(context.Background(), "eval", "/eval", json.RawMessage(`{"src":"for(var i=0;i<100000;i++){__ploykit_host__.directive('head', [{tag:'title'}]);} return 'done'"}`))
	require.Error(t, err, "指令洪流必须让渲染失败")
	assert.Contains(t, err.Error(), "指令数")
}

func TestHeadEntryDenyList(t *testing.T) {
	for _, tag := range []string{"script", "base", "iframe", "object", "embed", "frame", "applet"} {
		_, err := renderHeadEntry(HeadEntry{Tag: tag, Children: "x"})
		require.Error(t, err, "<%s> 必须被拒绝", tag)
		assert.ErrorIs(t, err, ErrInvalidHeadTag)
	}
	_, err := renderHeadEntry(HeadEntry{
		Tag:   "meta",
		Attrs: map[string]string{"http-equiv": "refresh", "content": "0;url=https://evil.example"},
	})
	require.Error(t, err, "meta http-equiv（refresh 重定向载体）必须被拒绝")
	assert.ErrorIs(t, err, ErrInvalidHeadTag)

	_, err = renderHeadEntry(HeadEntry{Tag: "meta", Attrs: map[string]string{"name": "description", "content": "ok"}})
	assert.NoError(t, err)
	_, err = renderHeadEntry(HeadEntry{Tag: "title", Children: "t"})
	assert.NoError(t, err)
	_, err = renderHeadEntry(HeadEntry{Tag: "link", Attrs: map[string]string{"rel": "stylesheet", "href": "/a.css"}})
	assert.NoError(t, err)
}

// The script tag stays denied except for the one deliberate allowlist
// exception: a well-formed JSON-LD data block (type only, valid JSON body).
func TestHeadEntryJSONLdAllowlist(t *testing.T) {
	jsonLdAttrs := map[string]string{"type": "application/ld+json"}

	got, err := renderHeadEntry(HeadEntry{
		Tag:      "script",
		Attrs:    jsonLdAttrs,
		Children: `{"@context":"https://schema.org","@type":"WebSite","name":"A </script><b>B</b>"}`,
	})
	require.NoError(t, err)
	want := `<script type="application/ld+json">{"@context":"https://schema.org","@type":"WebSite","name":"A \u003c/script>\u003cb>B\u003c/b>"}</script>`
	assert.Equal(t, want, got)
	assert.NotContains(t, got, "</script><", "JSON-LD 正文不得提前闭合 script")
	assert.Contains(t, got, `\u003c/script>`, "`<` 必须按 JSON 转义")

	// Type matching is trimmed and case-insensitive; the emitted tag is canonical.
	got, err = renderHeadEntry(HeadEntry{
		Tag:      "SCRIPT",
		Attrs:    map[string]string{"Type": " Application/LD+JSON "},
		Children: `{"@type":"Thing"}`,
	})
	require.NoError(t, err)
	assert.Equal(t, `<script type="application/ld+json">{"@type":"Thing"}</script>`, got)

	badEntries := map[string]HeadEntry{
		"no type":           {Tag: "script", Children: `{"@type":"Thing"}`},
		"executable type":   {Tag: "script", Attrs: map[string]string{"type": "text/javascript"}, Children: `alert(1)`},
		"src attribute":     {Tag: "script", Attrs: map[string]string{"type": "application/ld+json", "src": "/a.js"}, Children: `{"@type":"Thing"}`},
		"extra attribute":   {Tag: "script", Attrs: map[string]string{"type": "application/ld+json", "id": "x"}, Children: `{"@type":"Thing"}`},
		"invalid JSON body": {Tag: "script", Attrs: map[string]string{"type": "application/ld+json"}, Children: `{"@type":}`},
		"empty JSON body":   {Tag: "script", Attrs: map[string]string{"type": "application/ld+json"}, Children: ``},
	}
	for name, e := range badEntries {
		_, err := renderHeadEntry(e)
		require.Error(t, err, name)
		assert.ErrorIs(t, err, ErrInvalidHeadTag, name)
	}
}

func TestRenderDocumentOmitsJsonLdClearMarker(t *testing.T) {
	got, err := RenderDocument(Document{
		Lang: "en",
		InheritHead: []HeadEntry{
			{Tag: "script", Attrs: map[string]string{"type": "application/ld+json"}, Children: `{"@type":"Shell"}`},
		},
		Head: []HeadEntry{
			{Tag: "title", Children: "404"},
			{Tag: "script", Attrs: map[string]string{"type": "application/ld+json"}, Children: ""},
		},
		BodyHTML: "<p>not found</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), `<script type="application/ld+json">{"@type":"Shell"}</script>`) {
		t.Fatalf("clear marker must also drop inherited shell JSON-LD:\n%s", got)
	}
	if strings.Contains(string(got), `<script type="application/ld+json"></script>`) {
		t.Fatalf("clear marker leaked as an empty script:\n%s", got)
	}
	if strings.Count(string(got), `application/ld+json`) != 0 {
		t.Fatalf("no JSON-LD should be rendered on a clearing page:\n%s", got)
	}
}

func TestRenderDocumentEmitsJsonLdInHead(t *testing.T) {
	got, err := RenderDocument(Document{
		Lang: "zh-CN",
		Head: []HeadEntry{
			{Tag: "title", Children: "价格"},
			{Tag: "script", Attrs: map[string]string{"type": "application/ld+json"}, Children: `{"@type":"FAQPage"}`},
		},
		BodyHTML: "<main>pricing</main>",
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	if !strings.Contains(s, "  <script type=\"application/ld+json\">{\"@type\":\"FAQPage\"}</script>\n") {
		t.Fatalf("JSON-LD entry missing from head:\n%s", s)
	}
	if strings.Index(s, `application/ld+json`) > strings.Index(s, `<div id="root">`) {
		t.Fatalf("JSON-LD must render inside <head>:\n%s", s)
	}
}

type bodyTitleRenderer struct{}

func (bodyTitleRenderer) Routes(context.Context) ([]RouteSpec, error) { return nil, nil }
func (bodyTitleRenderer) Render(_ context.Context, _, _ string, _ json.RawMessage) (RenderResult, error) {
	sink := NewSink()
	sink.Append("head", json.RawMessage(`[{"tag":"meta","attrs":{"name":"description","content":"d"}}]`))
	return RenderResult{HTML: "<div>body <title>fake</title></div>", Sink: sink}, nil
}

func TestMissingTitleNotSatisfiedByBodyTitle(t *testing.T) {
	_, err := RenderOnce(context.Background(), bodyTitleRenderer{}, "p1", "/x", nil, "", ViteAssets{}, HydrateLoad)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrMissingTitle)
}

type titledRenderer struct{}

func (titledRenderer) Routes(context.Context) ([]RouteSpec, error) { return nil, nil }
func (titledRenderer) Render(_ context.Context, _, _ string, _ json.RawMessage) (RenderResult, error) {
	sink := NewSink()
	sink.Append("head", json.RawMessage(`[{"tag":"title","children":"T"}]`))
	return RenderResult{HTML: "<main>body</main>", Sink: sink}, nil
}

func TestRenderOnceHydrateLoadInjectsPropsAndEntry(t *testing.T) {
	ent, err := RenderOnce(context.Background(), titledRenderer{}, "p1", "/x",
		json.RawMessage(`{"a":1}`), "zh-CN",
		ViteAssets{JS: []string{"/assets/app.js"}, CSS: []string{"/assets/app.css"}}, HydrateLoad)
	require.NoError(t, err)
	html := string(ent.HTML)
	assert.Contains(t, html, `id="__PLOYKIT_PROPS__"`)
	assert.Contains(t, html, `data-page-id="p1"`)
	assert.Contains(t, html, `src="/assets/app.js"`)
	// props 参与指纹：水合页的缓存条目要随数据变化失效。
	assert.NotEmpty(t, ent.PropsSHA256)
}

func TestRenderOnceHydrateNoneOmitsPropsAndEntry(t *testing.T) {
	ent, err := RenderOnce(context.Background(), titledRenderer{}, "p1", "/x",
		json.RawMessage(`{"a":1}`), "zh-CN",
		ViteAssets{JS: []string{"/assets/app.js"}, CSS: []string{"/assets/app.css"}}, HydrateNone)
	require.NoError(t, err)
	html := string(ent.HTML)
	assert.NotContains(t, html, "__PLOYKIT_PROPS__", "零 JS 页不该把 props 发给浏览器")
	assert.NotContains(t, html, "/assets/app.js", "零 JS 页不该注入水合入口")
	assert.NotContains(t, html, "data-page-id", "没有水合就没有 pageId 的消费者")
	// CSS 仍要发：样式是终态 HTML 的一部分，与水合无关。
	assert.Contains(t, html, "/assets/app.css")
	// 没有 props 参与渲染指纹，但条目仍要有稳定指纹供 ETag 使用。
	assert.NotEmpty(t, ent.PropsSHA256)
}

func TestReplaceInstanceRetriesAfterFailure(t *testing.T) {
	oldNew := newInstanceImpl
	defer func() { newInstanceImpl = oldNew }()

	var calls atomic.Int64
	newInstanceImpl = func(bundle []byte, opts PoolOptions) (*engineInstance, error) {
		n := calls.Add(1)
		if n == 1 || n >= 3 {
			return newInstance(bundle, opts)
		}
		return nil, errors.New("boom: cannot rebuild")
	}

	p, err := NewEnginePool([]byte(testBundle), PoolOptions{Size: 1, RenderTimeout: 20 * time.Second})
	require.NoError(t, err)
	defer p.Close()
	require.Len(t, p.instances, 1)

	inst := p.instances[0]
	p.killInstance(inst)

	require.Eventually(t, func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.instances) == 1 && p.instances[0] != inst && atomic.LoadInt32(&p.instances[0].dead) == 0
	}, 5*time.Second, 10*time.Millisecond, "补员失败应重试直到池恢复到目标容量")

	if got := evalInPool(t, p, `return 'recovered';`); got != "recovered" {
		t.Fatalf("replacement instance did not serve: %q", got)
	}
	assert.NotPanics(t, func() { p.Close() })
}

func TestEvictMatchingDiskDeleteFailure(t *testing.T) {
	c, root := newDiskCache(t, "b1")
	ctx := context.Background()
	require.NoError(t, c.Put(ctx, "/a", CacheEntry{HTML: []byte("a")}))
	require.NoError(t, c.Put(ctx, "/b", CacheEntry{HTML: []byte("b")}))

	blob := filepath.Join(root, "a"+diskEntrySuffix)
	require.NoError(t, os.Remove(blob))
	require.NoError(t, os.MkdirAll(filepath.Join(blob, "child"), 0o755))

	n, err := c.EvictMatching(ctx, func(k string) bool { return true })
	require.Error(t, err, "磁盘删除失败必须上抛")
	assert.Contains(t, err.Error(), "a")
	assert.Equal(t, 1, n, "失败的键不计入逐出数（b 成功）")

	_, ok := c.Get(ctx, "/b")
	assert.False(t, ok)
	_, ok = c.Get(ctx, "/a")
	assert.False(t, ok, "内存侧照常逐出")
}
