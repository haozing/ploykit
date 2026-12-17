package main

// Runtime route-set contract test: the routes the production app actually
// mounts (via the framework Mount functions, the same ones main.go calls)
// must equal docs/openapi.yaml — the runtime twin of the static regex scan
// tools/check_api.py, in a form any product can copy (no fake-request
// probing, no repo-specific file list).

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	adminhttp "github.com/haozing/ploykit/admin/adapters/http"
	audithttp "github.com/haozing/ploykit/audit/adapters/http"
	"github.com/haozing/ploykit/authz"
	billinghttp "github.com/haozing/ploykit/billing/adapters/http"
	"github.com/haozing/ploykit/content"
	identityhttp "github.com/haozing/ploykit/identity/adapters/http"
	identityapp "github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/legal"
	legalhttp "github.com/haozing/ploykit/legal/adapters/http"
	notifyhttp "github.com/haozing/ploykit/notify/adapters/http"
	"github.com/haozing/ploykit/platform/devx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	quotahttp "github.com/haozing/ploykit/quota/adapters/http"
	schedulehttp "github.com/haozing/ploykit/schedule/adapters/http"
	settingshttp "github.com/haozing/ploykit/settings/adapters/http"
	webhookhttp "github.com/haozing/ploykit/webhooks/adapters/http"
	workspacehttp "github.com/haozing/ploykit/workspace/adapters/http"

	"myproduct/internal/contentcfg"
	"myproduct/internal/task"
	videohttp "myproduct/internal/video/adapters/http"
)

// expectedRouteCount pins the total endpoint count to the value
// `python tools/check_api.py` reports at the repo root (spec == code, zero
// drift). The static twin guard and this runtime test must stay in lockstep:
// when a route is added or removed, update this constant in the same change.
// 175 = 174 + 1（IndexNow 示范 2026-11：POST /dev/indexnow——dev 面推送
// 端点，egressx 客户端注入 renderx.IndexNow，见 docs/rendering.md §5.8）。
// 176 = 175 + 1（stage 3.7：POST /api/video/nodes——节点包入库的受控 HTTP
// 入口，与 MCP 共用 IngestNodePackage）。
// 177 = 176 + 1（效果注册表 2026-12：GET /api/video/effects——动效选单，
// 注册表的投影；compose 的 motion.enter/exit 取值域）。
// 190 stays 190 after Task 3.2: the 12 old /api/blog + /api/admin/blog
// endpoints were replaced one-for-one by the 12 /api/content/{collection}/...
// endpoints (2 ingest + 10 admin/config).
// 191 = 190 + 1（Task 2.1：POST /api/admin/users——管理员无邮件创建用户，
// admin/adapters/http/routes_userops.go；经 UserCreator 端口，不直接 import identity）。
// 192 = 191 + 1（Task 4.3：GET /api/admin/acquisition——只读来源漏斗管理查询，
// example/cmd/app/acquisition_wiring.go；platform admin guard）。
const expectedRouteCount = 192

// passthrough mirrors main.go's identity/schedule middleware shape for Mounts
// that fail fast on nil guards.
func passthrough(next http.Handler) http.Handler { return next }

// authorizerForContract builds a DB-free authorizer carrying the video keys
// (Mount only closes over it; no request is ever sent in this test).
func authorizerForContract() *authz.Authorizer {
	catalog := authz.NewCatalog(append(authz.DefaultPerms(), "video:read", "video:write", "video:render")...)
	roles := authz.DefaultRoles()
	return authz.New(catalog, roles)
}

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
	// Content domain (example's blog collection): the zero-value deps are
	// registration-safe (Mount only closes over them; this test never sends a
	// request).
	content.MountIngest(mux, content.IngestDeps{
		Pool: &pgxpool.Pool{}, Uploads: &storagex.LocalBackend{},
		Collections: contentcfg.Collections(), DefaultLang: "zh-CN",
	})
	content.MountAdmin(mux, content.AdminDeps{
		Pool: &pgxpool.Pool{}, Uploads: &storagex.LocalBackend{},
		Guard: passthrough, Collections: contentcfg.Collections(), DefaultLang: "zh-CN",
	})
	mux.HandleFunc("GET /config", noopHandler)
	mux.HandleFunc("GET /healthz", noopHandler)
	mux.HandleFunc("GET /readyz", noopHandler)
	mux.HandleFunc("GET /debug/pool", noopHandler)

	// Agent dev surface (ADR 0014): env-gated in main.go but part of the
	// product's route contract — registered here with zero-value deps
	// (handlers are closures; nothing is dereferenced without a request).
	// /mcp is a method-less mount, skipped by the count like /metrics.
	devx.Mount(mux, devx.Deps{})
	// main.go dev 面：IndexNow 推送示范（renderx.IndexNow 的产品侧落点，
	// egressx 客户端注入；与 devx 路由同一 env 门控 PLOYKIT_DEV_ENABLED，
	// 正常入契约——镜像注册走 inline 路由的 noop 惯例）。
	mux.HandleFunc("POST /dev/indexnow", noopHandler)

	// Video studio (plan-agent-video-studio-architecture §4.7): 11 contract
	// routes; registration-safe with a nil service (handlers dereference per
	// request; this test never sends one).
	videohttp.Mount(mux, videohttp.Deps{Authz: authorizerForContract()}, passthrough)
	// Acquisition funnel admin query (Task 4.3).
	mountAcquisitionAdmin(mux, nil, nil)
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
	assert.Len(t, runtime, expectedRouteCount,
		"runtime endpoint count drifted from the pinned check_api.py total; if routes were added/removed on purpose, update expectedRouteCount together with docs/openapi.yaml")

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
		if !specSet[k] {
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
