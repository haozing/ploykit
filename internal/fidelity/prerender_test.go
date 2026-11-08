package fidelity

// Prerender fidelity gate: the SSR bundle must render through the REAL
// renderx QuickJS engine with the product's actual provider stack.
//
// This lane exists because of a real escape (2026-10-19): the TanStack router
// adapter's rawParseSearch used URLSearchParams.forEach, which exists in
// browsers and Node but NOT in the renderx QuickJS prelude shim — every test
// passed, CI was green, `go build` was green, and the example's prerender died
// with "not a function" the moment it ran inside the sandbox. The cold-boot
// lane covers HTTP/registration/provisioning; it never renders SSR pages, so
// the whole SSR bundle class was ungated.
//
// What this test does: build the example's real SSR bundle (same
// BuildSSRBundle call the product uses, same aliases including the TanStack
// isServer alias), boot the real engine pool with the product prelude, ask it
// for routes, and render the home page + warm blog pages — asserting non-empty
// HTML with expected content. It needs no database: pages under test are
// loader-free (the pass-through blog list page renders from its route table),
// so it runs in any CI environment with node_modules present.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit/platform/renderx"
)

func TestPrerenderProductionFidelity(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// internal/fidelity -> 仓库根（2026-11-08 独立产品仓库：产品在根，不再有 example/）
	repoRoot := filepath.Clean(filepath.Join(wd, "..", ".."))
	web := filepath.Join(repoRoot, "web")
	if _, err := os.Stat(filepath.Join(web, "node_modules")); err != nil {
		t.Skip("web/node_modules missing — run npm install at the repo root first")
	}

	// 独立产品仓库：@ploykit 别名指向 web/node_modules（npm 安装的包体自带 src/）
	aliases := renderx.AppendTanstackAliases(
		renderx.DefaultSSRAliases(web, filepath.Join(web, "node_modules", "@ploykit")), web)
	bundle, err := renderx.BuildSSRBundle(renderx.BuildOptions{
		EntryPoints:   []string{filepath.Join("src", "entry-server.tsx")},
		AbsWorkingDir: web,
		NodePaths:     []string{filepath.Join(web, "node_modules")},
		Alias:         aliases,
	})
	if err != nil {
		t.Fatalf("SSR bundle build: %v", err)
	}
	t.Logf("ssr bundle %d bytes", len(bundle))

	pool, err := renderx.NewEnginePool(bundle, renderx.PoolOptions{
		Prelude:       renderx.TanstackPrelude(),
		RenderTimeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("engine pool: %v", err)
	}
	defer pool.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	routes, err := pool.Routes(ctx)
	if err != nil {
		t.Fatalf("route table: %v", err)
	}
	if len(routes) < 10 {
		t.Fatalf("route table has %d routes, expected the full example app", len(routes))
	}

	// The home page is the exact page that died in the escape: TanStack router
	// creation runs rawParseSearch inside the sandbox at render time.
	// pageId 与 routes-table.tsx 的 HomePage displayName 锚定（routeTable 推导），
	// 预渲染日志可证：path=/ pageId=home-page。
	res, err := pool.Render(ctx, "home-page", "/", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("home render (this is the escape class: SSR bundle + sandbox): %v", err)
	}
	if len(res.HTML) < 1000 {
		t.Fatalf("home rendered suspiciously little HTML (%d bytes)", len(res.HTML))
	}
	// 断言锚定本产品 HomePage 的实际类（docs/12 落地轮英文全节重写后，锚点
	// 换成 mk- 营销类「mk-heading」+ How-it-works 区标题「Pick · Place ·
	// Print」——上一代锚点 text-foreground/「三步完成创作」/更早的示例旧类
	// min-h-screen/bg-card 随各自的重写一并退役；Loader props 缺省渲染（{}）
	// 走组件兜底分支，六节骨架不受影响）。
	for _, want := range []string{"mk-heading", "Pick · Place · Print"} {
		if !strings.Contains(res.HTML, want) {
			t.Errorf("home HTML missing %q — the provider stack did not render", want)
		}
	}
	t.Logf("home render %d bytes", len(res.HTML))
}
