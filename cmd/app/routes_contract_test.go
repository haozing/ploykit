package main

// Runtime route-set contract test: the routes the production app actually
// mounts (via the framework Mount functions, the same ones main.go calls)
// must equal docs/openapi.yaml — the runtime twin of the static regex scan
// tools/check_api.py, in a form any product can copy (no fake-request
// probing, no repo-specific file list).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	adminhttp "github.com/haozing/ploykit/admin/adapters/http"
	audithttp "github.com/haozing/ploykit/audit/adapters/http"
	billinghttp "github.com/haozing/ploykit/billing/adapters/http"
	identityhttp "github.com/haozing/ploykit/identity/adapters/http"
	identityapp "github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/legal"
	legalhttp "github.com/haozing/ploykit/legal/adapters/http"
	notifyhttp "github.com/haozing/ploykit/notify/adapters/http"
	"github.com/haozing/ploykit/platform/devx"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/webx"
	quotahttp "github.com/haozing/ploykit/quota/adapters/http"
	schedulehttp "github.com/haozing/ploykit/schedule/adapters/http"
	settingshttp "github.com/haozing/ploykit/settings/adapters/http"
	webhookhttp "github.com/haozing/ploykit/webhooks/adapters/http"
	workspacehttp "github.com/haozing/ploykit/workspace/adapters/http"
	"log/slog"

	"myproduct/cmd/internal/worksindex"
	"myproduct/internal/sticker"
	"myproduct/internal/task"
	"myproduct/internal/theme"
	"myproduct/internal/works"
)

// expectedRouteCount pins the total endpoint count to the value
// `python tools/check_api.py` reports at the repo root (spec == code, zero
// drift). The static twin guard and this runtime test must stay in lockstep:
// when a route is added or removed, update this constant in the same change.
const expectedRouteCount = 161

// productOnlyRoutes lists the sticker-domain endpoints mounted by the product
// (docs/09-tool-site-dev-plan.md §6) that are NOT yet in docs/openapi.yaml —
// docs/ belongs to the framework and carries only the framework contract.
// TODO(docs): fold these into docs/openapi.yaml (and expectedRouteCount) once
// the spec gains a product section; until then they are exempted from the
// spec diff below while still being counted/pin-guarded here.
var productOnlyRoutes = map[string]bool{
	"POST /api/v1/generations":                      true,
	"GET /api/v1/generations/{id}":                  true,
	"GET /api/v1/generations/{id}/stickers/{file}":  true,
	"GET /api/v1/generations/{id}/manifest.json":    true, // P1-1 域内鉴权产物路由
	"GET /api/v1/generations/{id}/project_doc.json": true, // P1-1 域内鉴权产物路由
	"GET /api/v1/templates":                         true,
	"GET /editor":                                   true, // P1-10 CSR 壳页深链豁免（挂 renderx 之前）
	// works 用户作品域（docs/12 §5.3，迁移 1014）：
	"GET /api/v1/gallery":                     true, // 公开面（无会话）
	"GET /api/v1/works/{id}":                  true, // 可选会话面（public 游客可读）
	"GET /api/v1/works/{id}/project_doc.json": true, // 可选会话面（编辑器裸 fetch 加载端点）
	"POST /api/v1/works":                      true, // 登录 + workspace 面（public 请求强制 in_review）
	"PATCH /api/v1/works/{id}":                true, // 仅作者工作区
	"POST /api/v1/works/{id}/remix":           true, // 登录 + workspace 面（幂等限频）
	"PUT /api/v1/works/{id}/like":             true, // 幂等收藏
	"DELETE /api/v1/works/{id}/like":          true, // 幂等取消收藏
	"POST /api/v1/works/{id}/reports":         true, // 公开举报面（限频 1/min/IP）
	// 用户自定义主题域（迁移 1016，全端点登录 + workspace 面，docs/template-themes-art-prompt-2026-11-09.md §5.6）。
	"POST /api/v1/themes":        true,
	"GET /api/v1/themes":         true,
	"GET /api/v1/themes/{id}":    true,
	"DELETE /api/v1/themes/{id}": true,
	// 模板真源迁 DB（2026-11-10，契约 internal/theme/model.go）：公开模板面
	// 由 theme.Mount 提供（原 sticker 域的 GET /api/v1/templates 处理器拆除，
	// 端点本身不变，见上）；详情与 project_doc 两条为新面。
	"GET /api/v1/templates/{id}":             true,
	"GET /api/v1/templates/{id}/project_doc": true,
	// 审核面（Phase 2，契约 internal/theme/model.go「Phase 2/3 契约增补」）：
	// 登录 + PlatformAdminGuard 平台管理员身份门的跨工作区管理面（不挂 wsMW），由 theme.Mount
	// 追加登记。
	"GET /api/v1/admin/themes":               true,
	"GET /api/v1/admin/themes/{id}":          true,
	"POST /api/v1/admin/themes/{id}/promote": true,
}

// passthrough mirrors main.go's identity/schedule middleware shape for Mounts
// that fail fast on nil guards.
func passthrough(next http.Handler) http.Handler { return next }

func noopHandler(http.ResponseWriter, *http.Request) {}

// mountProductionRoutes registers every route of the production app onto mux,
// mirroring the mount list of example/cmd/app/main.go one-for-one (framework
// domain Mounts + the inline product routes). Deps are registration-safe zero
// values: Mount functions only build handler closures over them — nothing is
// dereferenced until a request arrives, and this test never sends one. The
// two explicit guards exist because those Mounts panic on nil guards by
// design (fail-fast wiring contract).
func mountProductionRoutes(mux *webx.Mux) {
	// main.go: metrics mount + SPA catch-all — both method-less patterns, so
	// they are recorded as mounts, not endpoints (skipped below, the same
	// convention tools/check_api.py applies). "/metrics" is the default
	// PLOYKIT_METRICS_PATH; the real path is env-configurable but never
	// carries a method prefix.
	mux.Handle("/metrics", http.NotFoundHandler())
	// renderx.go: SEO companions — method-less mounts, not endpoints. /sitemap.xml
	// is registered only when PUBLIC_BASE_URL is set in production; the mirror
	// records the production shape.
	mux.Handle("/robots.txt", http.NotFoundHandler())
	mux.Handle("/sitemap.xml", http.NotFoundHandler())
	mux.Handle("/", http.NotFoundHandler())

	// the MFA routes are mounted only when Deps.MFA is wired (ADR 0013
	// batch 2); production main.go always wires them, so the contract
	// assembly does too — the zero-deps service registers but never serves
	identityhttp.Mount(mux, identityhttp.Deps{
		MFA: identityapp.NewMFAService(nil, nil, nil, "contract", time.Now),
	})
	workspacehttp.Mount(mux, workspacehttp.Deps{})
	identityhttp.MountFedAdmin(mux, identityhttp.Deps{FedAdminGuard: passthrough})
	billinghttp.Mount(mux, billinghttp.Deps{})
	// LC-3: user re-acceptance endpoint — Deps.Svc nil-panics by contract, so
	// the zero-value *legal.Service stands in (the handler only dereferences
	// it per request; this test never sends one).
	legalhttp.Mount(mux, legalhttp.Deps{Svc: &legal.Service{}})
	notifyhttp.Mount(mux, notifyhttp.Deps{})
	mux.HandleFunc("GET /api/notification-types", noopHandler)
	quotahttp.Mount(mux, quotahttp.Deps{})
	mux.HandleFunc("GET /ws", noopHandler)
	task.Mount(mux, task.Deps{}, passthrough)
	schedulehttp.Mount(mux, schedulehttp.Deps{})
	adminhttp.Mount(mux, adminhttp.Deps{})
	adminhttp.MountUserOps(mux, adminhttp.UserOpsDeps{})
	adminhttp.MountWsOps(mux, adminhttp.WsOpsDeps{})
	adminhttp.MountBillingOps(mux, adminhttp.BillingOpsDeps{})
	settingshttp.MountAdmin(mux, settingshttp.AdminDeps{Guard: passthrough})
	// LC-4 operator queue + LC-9 compliance/history: both Mounts panic on a
	// nil Guard by design; their service/module deps are registration-safe
	// zero values (legalhttp.MountAdmin only registers Mod/Svc-gated routes
	// when the pointers are non-nil, hence the empty literals).
	billinghttp.MountAdmin(mux, billinghttp.AdminDeps{Guard: passthrough})
	legalhttp.MountAdmin(mux, legalhttp.AdminDeps{Mod: &legal.Module{}, Svc: &legal.Service{}, Guard: passthrough})
	audithttp.Mount(mux, audithttp.Deps{})
	webhookhttp.Mount(mux, webhookhttp.Deps{})
	// uploads surface (storage-walk #14): serving is a method-less subtree
	// mount in main.go — record the endpoint form the openapi contract uses
	// and the reference upload endpoint.
	mux.Handle("GET /uploads/", http.NotFoundHandler())
	mux.HandleFunc("POST /api/uploads/avatar", noopHandler)
	// P1-10：CSR 壳页深链豁免（main.go 把 /editor 挂在 renderx 根之前）。
	mux.HandleFunc("GET /editor", noopHandler)
	mux.HandleFunc("GET /config", noopHandler)
	mux.HandleFunc("GET /healthz", noopHandler)
	mux.HandleFunc("GET /readyz", noopHandler)
	mux.HandleFunc("GET /debug/pool", noopHandler)

	// sticker domain (docs/09 §6): zero-value Deps is registration-safe
	// (Mount only builds handler closures; Templates nil-degrades to an empty
	// list, the job queue is lazily created).
	sticker.Mount(mux, &sticker.Deps{}, passthrough)

	// theme domain (迁移 1016): zero-value Deps is registration-safe the same
	// way (handlers are closures; validation runs before any Pool dereference).
	theme.Mount(mux, &theme.Deps{}, passthrough)

	// works domain (docs/12 §5.3): zero-value Deps is registration-safe the
	// same way (handlers are closures; the rate limiter is lazily created in
	// Mount and nothing dereferences Pool/Store without a request).
	works.Mount(mux, &works.Deps{}, passthrough)

	// Agent dev surface (ADR 0014): env-gated in main.go but part of the
	// product's route contract — registered here with zero-value deps
	// (handlers are closures; nothing is dereferenced without a request).
	// /mcp is a method-less mount, skipped by the count like /metrics.
	devx.Mount(mux, devx.Deps{})
}

// runtimeRoutes returns the production endpoint set as "METHOD /path" keys.
// Method-less patterns are mounts/catch-alls, not endpoints — skipped, the
// same convention tools/check_api.py applies. The workspace domain serves its
// sub-routes from an internal sub-mux under "/api/workspaces/{workspaceId}/",
// so its absolute route infos come from SubrouteInfos (the root mux records
// only the subtree mount).
func runtimeRoutes(t *testing.T) []string {
	t.Helper()
	mux := webx.NewMux()
	mountProductionRoutes(mux)

	routes := mux.Routes()
	routes = append(routes, workspacehttp.SubrouteInfos()...)

	keys := make([]string, 0, len(routes))
	for _, ri := range routes {
		if ri.Method == "" {
			continue
		}
		keys = append(keys, ri.Method+" "+ri.Path)
	}
	sort.Strings(keys)
	return keys
}

// openapiRoutes parses docs/openapi.yaml and returns its endpoint set as
// "METHOD /path" keys (every HTTP-method operation under paths:, matching
// tools/check_api.py's method vocabulary).
func openapiRoutes(t *testing.T, data []byte) []string {
	t.Helper()
	var doc struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	require.NoError(t, yaml.Unmarshal(data, &doc))
	require.NotEmpty(t, doc.Paths, "openapi document has no paths object")

	var keys []string
	for path, item := range doc.Paths {
		for method := range item {
			switch strings.ToLower(method) {
			case "get", "post", "put", "patch", "delete", "head", "options", "trace":
				keys = append(keys, strings.ToUpper(method)+" "+path)
			}
		}
	}
	sort.Strings(keys)
	return keys
}

// locateOpenapiSpec finds the contract spec: in the ploykit monorepo it sits
// at <root>/docs/openapi.yaml (three levels up from this test); a product
// cloned from the example template has no ploykit above it, so a spec copied
// into <product>/docs/ (two levels up) is accepted too. Absent both, the
// caller skips — a structurally red test on day one helps nobody.
func locateOpenapiSpec(t *testing.T) []byte {
	t.Helper()
	candidates := []string{
		filepath.Join("..", "..", "..", "docs", "openapi.yaml"),
		filepath.Join("..", "..", "docs", "openapi.yaml"),
	}
	var lastErr error
	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err == nil {
			return data
		}
		lastErr = err
	}
	t.Skipf("docs/openapi.yaml not found (%v). This test pins the example app to the ploykit monorepo's API contract. Copy the spec into <product>/docs/openapi.yaml to re-enable it, or delete this test if you do not keep a spec.", lastErr)
	return nil
}

func TestRuntimeRoutesMatchOpenAPI(t *testing.T) {
	// Resolve the spec BEFORE any assertion: in a template-cloned product the
	// file does not exist and the whole test must skip, not fail.
	data := locateOpenapiSpec(t)

	runtime := runtimeRoutes(t)
	assert.Len(t, runtime, expectedRouteCount+len(productOnlyRoutes),
		"runtime endpoint count drifted from the pinned check_api.py total; if routes were added/removed on purpose, update expectedRouteCount (and productOnlyRoutes for product-domain routes) together with docs/openapi.yaml")

	// catch silent double-mounting: Routes() records every registration, so a
	// duplicate key means two domains (or a domain + inline wiring) claim the
	// same endpoint
	seen := make(map[string]bool, len(runtime))
	for _, k := range runtime {
		assert.False(t, seen[k], "runtime route registered twice: %s", k)
		seen[k] = true
	}

	spec := openapiRoutes(t, data)
	assert.Len(t, spec, expectedRouteCount, "docs/openapi.yaml drifted from the pinned check_api.py total")

	var specOnly, runtimeOnly []string
	specSet := make(map[string]bool, len(spec))
	for _, k := range spec {
		specSet[k] = true
		if !seen[k] {
			specOnly = append(specOnly, k)
		}
	}
	for _, k := range runtime {
		if !specSet[k] && !productOnlyRoutes[k] {
			runtimeOnly = append(runtimeOnly, k)
		}
	}
	if len(specOnly) == 0 && len(runtimeOnly) == 0 {
		return
	}
	var b strings.Builder
	b.WriteString("runtime mounted routes vs docs/openapi.yaml drift:")
	for _, k := range specOnly {
		fmt.Fprintf(&b, "\n  spec-only  (registered in openapi.yaml but not mounted): %s", k)
	}
	for _, k := range runtimeOnly {
		fmt.Fprintf(&b, "\n  code-only  (mounted but missing from openapi.yaml): %s", k)
	}
	t.Fatal(b.String())
}

// ---- Marketing page contracts (docs/12 落地轮) ----
// The renderx page routes ('/gallery', '/gallery/:id', '/online', '/privacy',
// '/terms' …) are NOT HTTP endpoints — they are served through the renderx "/"
// mount, so TestRuntimeRoutesMatchOpenAPI cannot see them. These two tests pin
// their contracts at the two seams that actually exist: the robots allowlist
// shape and the static-data loader registration.

// TestRobotsDisallowContract pins the robots.txt shape: /editor must stay
// Disallowed (pure CSR shell — docs/09 §7.4), and the marketing pages from
// docs/12 §1 must NEVER appear in the list (they are the indexable SEO surface;
// a Disallow here would silently deindex the site's money pages).
func TestRobotsDisallowContract(t *testing.T) {
	assert.Contains(t, renderxDisallowPaths, "/editor",
		"CSR 编辑器壳页必须保持 Disallow（无 SEO 价值，docs/09 §7.4）")
	for _, p := range []string{"/gallery", "/gallery/", "/online", "/blog", "/blog/", "/privacy", "/terms", "/pricing", "/templates"} {
		assert.NotContains(t, renderxDisallowPaths, p,
			"营销页必须保持可收录（docs/12 §1 路由表）：%s 出现在 robots Disallow 里 = SEO 事故", p)
	}
}

// TestStaticDataRoutesContract runs the SAME loader registration the
// production renderxHandler uses (registerStaticDataLoaders — extracted so
// production wiring and this assertion share one code path) against the route
// shapes the SSR bundle is expected to declare, via renderx.Reconcile, then
// exercises the loader behaviors through the same named constructors the
// registration wires (homeLoader / galleryDetailLoader). A route added to
// routes-table.tsx without a Go registration (or vice versa) fails here
// instead of failing prerender boot in production.
//
// Registration is process-global (renderx default registry) and panics on
// duplicates, so this test resets it around itself and does not run in
// parallel with anything else in this package.
func TestStaticDataRoutesContract(t *testing.T) {
	renderx.ResetForTest()
	t.Cleanup(renderx.ResetForTest)

	tplReg := emptyTemplateSource{}
	worksReg := worksindex.NewFS(fstest.MapFS{
		"index.json": {Data: []byte(`{"works":[{"slug":"demo","title":"Demo","author":"a","tags":[],"remixCount":0,"cover":"/c.webp"}]}`)},
		// 详情条目：Get 要求 projectDocUrl 非空（remix CTA 契约）。
		"demo/index.json": {Data: []byte(`{"slug":"demo","title":"Demo","author":"a","tags":[],"remixCount":0,"projectDocUrl":"/assets/works/demo/project_doc.json","fullImage":"/assets/works/demo/full.png","stickers":[]}`)},
	}, slog.Default())
	registerStaticDataLoaders(tplReg, worksReg)
	// blog 两页（/blog 索引 + /blog/:slug 详情）与生产走同一个
	// registerBlogLoaders；pool 传 nil 安全——闭包只在请求期解引用，本测试
	// 不发请求（无 DB 可言），只钉注册键与路由表的对账。
	registerBlogLoaders(nil)

	// The static route shapes from web/src/routes-table.tsx that carry Go
	// loaders. render 'static' + params ⇒ Paths required; every registered
	// key must appear here verbatim (Reconcile checks both directions).
	staticRoutes := []renderx.RouteSpec{
		{Path: "/", PageID: "home-page", Render: renderx.ModeStatic},
		{Path: "/templates", PageID: "template-pick-page", Render: renderx.ModeStatic},
		{Path: "/templates/:id", PageID: "template-landing-page", Render: renderx.ModeStatic},
		{Path: "/gallery", PageID: "gallery-page", Render: renderx.ModeStatic},
		{Path: "/gallery/:id", PageID: "gallery-detail-page", Render: renderx.ModeStatic},
		// SEO 工单 1（2026-11-14）：/blog 索引（Loader = ListSummaries 投影）
		// 与详情页一并纳入对账——routes-table.tsx 加路由而 Go 侧漏注册（或
		// 反向）在此失败，而不是生产 prerender 启动时才炸。
		{Path: "/blog", PageID: "blog-index", Render: renderx.ModeStatic},
		{Path: "/blog/:slug", PageID: "blog-post", Render: renderx.ModeStatic},
	}
	require.NoError(t, renderx.Reconcile(staticRoutes),
		"静态数据路由对账失败：routes-table.tsx 与 registerStaticDataLoaders 漂移")

	// Home loader returns BOTH data sources even with an empty template dir
	// (templates: [] is a valid state; works must never be nil-shadowed into
	// an error — the page degrades to its Coming soon block).
	homeProps, err := homeLoader(tplReg, worksReg)(t.Context(), nil)
	require.NoError(t, err)
	m, ok := homeProps.(map[string]any)
	require.True(t, ok, "home loader must return map[string]any")
	assert.Contains(t, m, "templates")
	assert.Contains(t, m, "works")

	// Gallery detail loader: known slug → {work}; unknown slug → honest
	// ErrPageNotFound (handler maps it to 404, never a soft-404).
	detail := galleryDetailLoader(worksReg)
	props, err := detail(t.Context(), renderx.Params{"id": "demo"})
	require.NoError(t, err)
	assert.Contains(t, props, "work")
	_, err = detail(t.Context(), renderx.Params{"id": "missing"})
	require.ErrorIs(t, err, renderx.ErrPageNotFound,
		"未知 slug 必须走 renderx.ErrPageNotFound（诚实 404）")
}

// emptyTemplateSource 是路由契约测试用的空模板源：模板真源迁 DB 后
// （sticker.NewTemplateRegistry 已删），生产面是 main.go 装配的 theme.Registry
// 适配器；本契约只钉 loader 注册形状与返回键（templates 为空数组是合法态），
// 内容语义归 internal/theme 自己的测试。
type emptyTemplateSource struct{}

func (emptyTemplateSource) Get(string) (sticker.Template, bool) {
	return sticker.Template{}, false
}

func (emptyTemplateSource) List() []sticker.Template { return nil }

func (emptyTemplateSource) ProjectDocRaw(string) (json.RawMessage, bool) { return nil, false }
