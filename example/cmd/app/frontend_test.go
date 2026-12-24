package main

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/haozing/ploykit/app"
)

// frontendFixtureFS is a deterministic in-memory dist tree. The positive
// frontend handler tests use it instead of the go:embed directory (which is
// untracked build output), so PASS/SKIP sets never depend on whether this
// checkout happens to contain a stale `web/dist`.
func frontendFixtureFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":           {Data: []byte(`<!doctype html><html><body><div id="root"></div></body></html>`)},
		".vite/manifest.json":  {Data: []byte(`{"index.html":{"file":"assets/app-abc123.js"}}`)},
		"assets/app-abc123.js": {Data: []byte(`console.log("fixture");`)},
		"brand/logo-dark.png":  {Data: []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")},
		"brand/mark.png":       {Data: []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")},
		"favicon.png":          {Data: []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")},
	}
}

func exampleFrontendHandler(t *testing.T) http.Handler {
	t.Helper()
	return app.FrontendHandler(frontendFixtureFS())
}

func getFrontend(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	exampleFrontendHandler(t).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestEmbeddedFrontendFSIsReadable(t *testing.T) {
	if _, err := fs.Sub(frontendFS, "frontend"); err != nil {
		t.Fatalf("go:embed frontend directory must be a valid fs subtree: %v", err)
	}
}

func TestFrontendAssetMissIs404(t *testing.T) {
	resp := getFrontend(t, "/assets/index-gone.css")
	if resp.Code != http.StatusNotFound {
		t.Errorf("缺失资产应 404, got %d", resp.Code)
	}
	if strings.Contains(resp.Body.String(), "<html") {
		t.Error("资产 404 不应回 HTML 壳页（200 假成功）")
	}

	resp = getFrontend(t, "/assets/whatever-placeholder.css")
	if resp.Code == http.StatusOK {
		t.Error("占位资产不应命中")
	}
}

func TestFrontendClientRouteFallsBackToShell(t *testing.T) {
	resp := getFrontend(t, "/settings/workspace/schedules")
	if resp.Code != http.StatusOK {
		t.Errorf("客户端路由应 200 回壳页, got %d", resp.Code)
	}
	if ct := resp.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("壳页 Content-Type = %q", ct)
	}
	if !strings.Contains(resp.Body.String(), "<div id=\"root\">") {
		t.Error("壳页应有 #root 挂载点")
	}
	// 壳页必须可重验证（webx.HTMLNoCache）：发版轮换 hashed chunk 后，被启发
	// 式缓存的旧壳引用已删除的资产，首次动态 import 直接死掉。没有这条，
	// HTMLNoCache 接线丢失时头会整体消失（回落到无缓存头）。
	if got := resp.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("壳页应带 Cache-Control: no-cache, got %q", got)
	}
}

// 文档面只读：app.FrontendHandler 作为 "/" 兜底会接到所有没有路由认领的请求，
// 未匹配的写请求（打错的 API 路径、扫描器的 PATCH）过去回壳页 + 200——只看
// 状态码的客户端会读成"写入成功"（zhanoo.com 走查 2026-12-13）。与 renderx 的
// MethodsNotAllowed 策略同语义（接线见 app/renderx.go 的 HandlerDeps.Methods）。
func TestFrontendRejectsUnsafeMethods(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		rec := httptest.NewRecorder()
		exampleFrontendHandler(t).ServeHTTP(rec, httptest.NewRequest(method, "/app/overview", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s 未匹配路径应 405, got %d", method, rec.Code)
		}
		if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
			t.Errorf("%s Allow = %q, want %q", method, allow, "GET, HEAD")
		}
		if strings.Contains(rec.Body.String(), "<div id=\"root\">") {
			t.Errorf("%s 不应回壳页", method)
		}
	}

	// 机器前缀下的未知路径维持 404（对任何方法）：未知资源是"没有"，不是
	// "方法不对"。
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rec := httptest.NewRecorder()
		exampleFrontendHandler(t).ServeHTTP(rec, httptest.NewRequest(method, "/api/definitely-missing", nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s /api/<missing> 应 404, got %d", method, rec.Code)
		}
	}
}

// 资产清单接线（webx.AssetCacheManifest）：清单内的构建产物强缓存，清单外的
// 一律不碰。这条守的是"接线错到没用上清单"——接错时 Cache-Control 会整体消失
// （回落到裸 FileServer），而不是缓存错文件。
func TestFrontendUsesManifestForAssetCache(t *testing.T) {
	fixture := frontendFixtureFS()
	files := app.BuildAssetFiles(fixture)
	if len(files) == 0 {
		t.Fatal("fixture manifest must list at least one asset")
	}

	var js string
	for _, f := range files {
		if strings.HasSuffix(f, ".js") {
			js = f
			break
		}
	}
	if js == "" {
		t.Fatal("manifest 应至少列出一个 js 产物")
	}

	resp := getFrontend(t, js)
	if resp.Code != http.StatusOK {
		t.Fatalf("%s 应 200, got %d", js, resp.Code)
	}
	if got := resp.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("清单内资源应强缓存, got %q", got)
	}
	if resp.Header().Get("ETag") == "" {
		t.Error("清单内资源应带 ETag")
	}

	// 不在清单里的路径（壳页 HTML 之外的真实文件，如 favicon）不加强缓存。
	unlisted := getFrontend(t, "/favicon.png")
	if cc := unlisted.Header().Get("Cache-Control"); strings.Contains(cc, "immutable") {
		t.Errorf("清单外文件不该被钉成 immutable, got %q", cc)
	}
}

// 清单读取失败时返回 nil（由 app.FrontendHandler 回落到启发式），绝不 panic 或
// 让进程起不来：失去清单只损失缓存寿命，不影响正确性。
func TestBuildAssetFilesMissingManifestReturnsNil(t *testing.T) {
	empty := fstest.MapFS{}
	if got := app.BuildAssetFiles(empty); got != nil {
		t.Errorf("无 manifest 应返回 nil, got %v", got)
	}
	bad := fstest.MapFS{".vite/manifest.json": {Data: []byte("not json")}}
	if got := app.BuildAssetFiles(bad); got != nil {
		t.Errorf("非法 manifest 应返回 nil, got %v", got)
	}
}

// 扩展名兜底接线（webx.CachePrefixDefault）：不在清单里的静止资产（/brand/*.png、
// /favicon.png）也必须有保底 Cache-Control——漏了它就是"整个品牌目录零缓存"
// （field report: 358KiB logo 每次导航重下）。清单内资源仍必须是清单的
// immutable 政策，不能被兜底层抢走。
func TestFrontendExtensionFallbackCache(t *testing.T) {
	for _, p := range []string{"/brand/logo-dark.png", "/brand/mark.png", "/favicon.png"} {
		resp := getFrontend(t, p)
		if resp.Code != http.StatusOK {
			t.Fatalf("%s 应 200, got %d", p, resp.Code)
		}
		want := "public, max-age=604800"
		if got := resp.Header().Get("Cache-Control"); got != want {
			t.Errorf("%s 应带扩展名兜底 Cache-Control %q, got %q", p, want, got)
		}
	}

	// 清单内资源仍走 immutable（兜底层在外，内层已写的头不被覆盖）
	files := app.BuildAssetFiles(frontendFixtureFS())
	var js string
	for _, f := range files {
		if strings.HasSuffix(f, ".js") {
			js = f
			break
		}
	}
	if js == "" {
		t.Fatal("fixture manifest must list a js asset")
	}
	resp := getFrontend(t, js)
	if got := resp.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("清单内资源应保持 immutable, got %q", got)
	}
}
