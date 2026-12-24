package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/haozing/ploykit/platform/renderx"
)

// SEOAuditOptions controls the post-prerender SEO audit. A nil pointer means
// the default: every page must carry a <title> (build fails otherwise);
// missing description/canonical and duplicate canonical only warn.
type SEOAuditOptions struct {
	// Disabled skips the audit entirely.
	Disabled bool
	// StrictDescription promotes a missing meta description from warning to
	// build failure.
	StrictDescription bool
}

// PrerenderConfig parameterizes the reusable prerender build step extracted
// from example/cmd/render. Zero values resolve to the reference layout
// (WebDir "web", PackagesDir ../../packages relative to WebDir, OutDir
// <WebDir>/dist/prerender).
type PrerenderConfig struct {
	// WebDir is the web project directory (contains src/entry-server.tsx,
	// dist/.vite/manifest.json, node_modules).
	WebDir string
	// PackagesDir is the workspace packages directory used by the SSR alias
	// table. Empty defaults to <WebDir>/../../packages.
	PackagesDir string
	// BaseURL is the raw PUBLIC_BASE_URL (validated by PrerenderBaseURL;
	// invalid/unset disables og absolutization with a warning).
	BaseURL string
	// Lang is the site language (document lang for pages that do not override).
	Lang string
	// LangFor overrides <html lang> per path (product route semantics).
	LangFor func(path string) string
	// Warm lists route patterns to warm-render (loaders run against the DB).
	Warm []string
	// Log receives build progress (default slog.Default()).
	Log *slog.Logger
	// OutDir is the prerender output directory (default <WebDir>/dist/prerender).
	OutDir string
	// Register adds Paths/Loader/Dep entries to the build-time registry.
	// baseURL is the validated origin ("" when unset/invalid) — the same value
	// used for ViteAssets absolutization.
	Register func(reg *renderx.Registry, baseURL string) error
	// SEOAudit controls the post-build SEO audit (nil = defaults).
	SEOAudit *SEOAuditOptions
	// AuditRoutes runs renderx.AuditRoutes after prerender: an in-memory SEO
	// audit over every static route, including Loader-backed published
	// content enumerated from the registry's Paths functions (pages that are
	// never embedded). It never writes to disk or the prerender output. Callers
	// enable it when the registered loaders can reach their database
	// (example's cmd/render enables it when DATABASE_URL is set).
	AuditRoutes bool
	// StrictSEO promotes route-audit findings to build failures. Without it
	// only missing_title fails (the existing build contract) and all other
	// kinds are logged as warnings; with it every kind except noindex fails.
	// noindex is an intentional marker (e.g. thin tag archives) and never
	// fails the build in either mode.
	StrictSEO bool
	// PageChecks configures per-route dynamic fact checks (visible body
	// length + RequiredTexts derived from loader props). Explicit issue
	// levels win over StrictSEO: warn never fails, fail always fails.
	PageChecks []renderx.PageCheck
}

// PrerenderBaseURL validates PUBLIC_BASE_URL as the og:* absolutization base:
// a non-absolute http(s) origin (or empty) returns "" and disables the
// capability, with a warning so a mistyped value cannot fail silently.
func PrerenderBaseURL(raw string, log *slog.Logger) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		if log != nil {
			log.Warn("PUBLIC_BASE_URL 非绝对 http(s) origin（如 https://example.com）：og:url/og:image 绝对化关闭", "value", raw)
		}
		return ""
	}
	return raw
}

// Prerender builds the SSR bundle, asks the engine for the route table,
// reconciles it against the registered routes, pre-renders every static route
// into OutDir, writes dist/ssr-bundle.js and runs the SEO audit.
func Prerender(ctx context.Context, cfg PrerenderConfig) error {
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}

	web := cfg.WebDir
	if web == "" {
		web = "web"
	}
	webAbs, err := filepath.Abs(web)
	if err != nil {
		log.Error("getwd", "err", err)
		return fmt.Errorf("resolve web dir: %w", err)
	}
	packages := cfg.PackagesDir
	if packages == "" {
		packages = filepath.Join(webAbs, "..", "..", "packages")
	}

	nodeModules := filepath.Join(webAbs, "node_modules")
	aliases := renderx.AppendTanstackAliases(
		renderx.DefaultSSRAliases(webAbs, packages), webAbs)
	bundle, err := renderx.BuildSSRBundle(renderx.BuildOptions{
		EntryPoints:   []string{filepath.Join("src", "entry-server.tsx")},
		AbsWorkingDir: webAbs,
		NodePaths:     []string{nodeModules},
		Alias:         aliases,
	})
	if err != nil {
		log.Error("SSR bundle 构建", "err", err)
		return fmt.Errorf("SSR bundle 构建: %w", err)
	}
	log.Info("ssr bundle", "bytes", len(bundle))

	manifestPath := filepath.Join(webAbs, "dist", ".vite", "manifest.json")
	manifestData, err := os.ReadFile(manifestPath)
	if err != nil {
		log.Error("读 vite manifest（先 cd web && npx vite build）", "path", manifestPath, "err", err)
		return fmt.Errorf("read vite manifest: %w", err)
	}
	assets, err := renderx.ParseViteManifest(manifestData, "")
	if err != nil {
		log.Error("vite manifest", "err", err)
		return fmt.Errorf("parse vite manifest: %w", err)
	}
	buildID := renderx.ViteBuildID(manifestData)

	// Shell head inheritance + og absolutization base (same capability as the
	// runtime render shell, active via ViteAssets).
	if shellData, err := os.ReadFile(filepath.Join(webAbs, "dist", "index.html")); err != nil {
		log.Warn("Vite 壳 index.html 读取失败：壳 head（favicon/theme-color/modulepreload）不继承", "err", err)
	} else {
		assets.Shell = renderx.ParseShellHead(string(shellData))
	}
	assets.BaseURL = PrerenderBaseURL(cfg.BaseURL, log)

	pool, err := renderx.NewEnginePool(bundle, renderx.PoolOptions{
		RenderTimeout: 10 * time.Second,
		Prelude:       renderx.TanstackPrelude(),
	})
	if err != nil {
		log.Error("引擎池", "err", err)
		return fmt.Errorf("engine pool: %w", err)
	}
	defer pool.Close()
	routes, err := pool.Routes(ctx)
	if err != nil {
		log.Error("路由表询问", "err", err)
		return fmt.Errorf("route table: %w", err)
	}

	reg := renderx.NewRegistry()
	if cfg.Register != nil {
		if err := cfg.Register(reg, assets.BaseURL); err != nil {
			log.Error("路由注册", "err", err)
			return err
		}
	}
	if err := reg.Reconcile(routes); err != nil {
		log.Error("注册表对账（routes.tsx ↔ Go 注册键漂移）", "err", err)
		return fmt.Errorf("registry reconcile: %w", err)
	}

	outDir := cfg.OutDir
	if outDir == "" {
		outDir = filepath.Join(webAbs, "dist", "prerender")
	}
	manifest, err := renderx.Prerender(ctx, renderx.PrerenderDeps{
		Renderer:   pool,
		OutDir:     outDir,
		Routes:     routes,
		Warm:       cfg.Warm,
		BuildID:    buildID,
		ViteAssets: assets,
		Lang:       cfg.Lang,
		LangFor:    cfg.LangFor,
		Registry:   reg,
	})
	if err != nil {
		log.Error("预渲染失败（G5：构建失败即发布失败）", "err", err)
		return fmt.Errorf("prerender: %w", err)
	}

	if err := os.WriteFile(filepath.Join(webAbs, "dist", "ssr-bundle.js"), bundle, 0o644); err != nil {
		log.Error("写 ssr-bundle.js", "err", err)
		return fmt.Errorf("write ssr-bundle.js: %w", err)
	}

	log.Info("prerender done", "pages", len(manifest.Pages), "buildId", buildID[:12]+"…")
	for _, p := range manifest.Pages {
		log.Info("  page", "path", p.Path, "pageId", p.PageID, "file", p.File)
	}

	auditOpts := cfg.SEOAudit
	if auditOpts == nil {
		auditOpts = &SEOAuditOptions{}
	}
	if !auditOpts.Disabled {
		rep, err := auditSEOFiles(outDir, manifest)
		if err != nil {
			log.Error("SEO 体检读产物", "err", err)
			return fmt.Errorf("SEO audit: %w", err)
		}
		for _, p := range rep.missingDesc {
			log.Warn("SEO 体检：缺 meta description", "path", p)
		}
		for _, p := range rep.missingCanonical {
			log.Warn("SEO 体检：缺 canonical", "path", p)
		}
		for _, p := range rep.duplicateCanonical {
			log.Warn("SEO 体检：重复 canonical（一页只应有一个；SSR head 不会去重）", "path", p)
		}
		if len(rep.missingTitle) > 0 {
			log.Error("SEO 体检：预渲染产物缺 <title>（useSEO 未调用？）", "pages", rep.missingTitle)
			return fmt.Errorf("SEO 体检：%d 页缺少 <title>", len(rep.missingTitle))
		}
		if auditOpts.StrictDescription && len(rep.missingDesc) > 0 {
			return fmt.Errorf("SEO 体检：%d 页缺少 meta description", len(rep.missingDesc))
		}
		log.Info("SEO 体检通过", "pages", len(manifest.Pages),
			"missing_description", len(rep.missingDesc),
			"missing_canonical", len(rep.missingCanonical),
			"duplicate_canonical", len(rep.duplicateCanonical))
	}
	if cfg.AuditRoutes {
		if err := runRouteAudit(ctx, cfg, pool, routes, reg, buildID, assets, log); err != nil {
			log.Error("运行期 SEO 审计失败", "err", err)
			return err
		}
	}
	return nil
}

// routeAuditError classifies a RouteAuditReport under the build's SEO policy:
// missing_title always fails the build (the existing contract); strict
// additionally fails on every issue kind except noindex, which is an
// intentional marker (thin archive pages) rather than a defect. Returns nil
// when no failing issue remains, otherwise a concise summary naming the
// failing kinds and the first few locations.
func routeAuditError(rep renderx.RouteAuditReport, strict bool) error {
	counts := map[string]int{}
	var failing []renderx.RouteAuditIssue
	for _, issue := range rep.Issues {
		switch issue.Level {
		case renderx.AuditLevelWarn:
			continue
		case renderx.AuditLevelFail:
			failing = append(failing, issue)
			counts[issue.Kind]++
			continue
		}
		if issue.Kind == renderx.AuditKindNoindex {
			continue
		}
		if !strict && issue.Kind != renderx.AuditKindMissingTitle {
			continue
		}
		failing = append(failing, issue)
		counts[issue.Kind]++
	}
	if len(failing) == 0 {
		return nil
	}
	kinds := make([]string, 0, len(counts))
	for kind := range counts {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	parts := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		parts = append(parts, fmt.Sprintf("%s=%d", kind, counts[kind]))
	}
	examples := make([]string, 0, 3)
	for _, issue := range failing {
		if len(examples) == 3 {
			break
		}
		examples = append(examples, issue.Path+"["+issue.Kind+"]")
	}
	return fmt.Errorf("route audit: %d failing issue(s) (%s): %s",
		len(failing), strings.Join(parts, ", "), strings.Join(examples, ", "))
}

// runRouteAudit runs renderx.AuditRoutes with the same pipeline values used
// by Prerender (renderer, routes, registry, assets, language overrides) and
// applies the strict/non-strict failure policy. Findings are logged
// individually; noindex markers are reported at info level, everything else
// at warn level, so a non-strict build still surfaces them without failing.
func runRouteAudit(ctx context.Context, cfg PrerenderConfig, renderer renderx.Renderer, routes []renderx.RouteSpec, reg *renderx.Registry, buildID string, assets renderx.ViteAssets, log *slog.Logger) error {
	if log == nil {
		log = slog.Default()
	}
	rep, err := renderx.AuditRoutes(ctx, renderx.AuditRoutesDeps{
		Renderer:   renderer,
		Routes:     routes,
		Registry:   reg,
		BuildID:    buildID,
		Assets:     assets,
		Lang:       cfg.Lang,
		LangFor:    cfg.LangFor,
		PageChecks: cfg.PageChecks,
		Warn:       func(format string, args ...any) { log.Warn(fmt.Sprintf(format, args...)) },
	})
	if err != nil {
		return fmt.Errorf("route audit: %w", err)
	}
	for _, issue := range rep.Issues {
		if issue.Kind == renderx.AuditKindNoindex {
			log.Info("运行期 SEO 审计：noindex 标记（有意为之，不算缺陷）", "path", issue.Path, "detail", issue.Detail)
			continue
		}
		log.Warn("运行期 SEO 审计", "path", issue.Path, "kind", issue.Kind, "detail", issue.Detail)
	}
	log.Info("运行期 SEO 审计完成", "pages", rep.Pages, "issues", len(rep.Issues))
	return routeAuditError(rep, cfg.StrictSEO)
}

// seoReport is the audit's pure result (Prerender owns logging / failure).
type seoReport struct {
	missingTitle       []string
	missingDesc        []string
	missingCanonical   []string
	duplicateCanonical []string
}

// auditSEOFiles reads every manifest page from disk and aggregates the four
// findings.
func auditSEOFiles(outDir string, manifest renderx.PrerenderManifest) (seoReport, error) {
	var rep seoReport
	for _, p := range manifest.Pages {
		data, err := os.ReadFile(filepath.Join(outDir, filepath.FromSlash(p.File)))
		if err != nil {
			return seoReport{}, fmt.Errorf("页面 %s（%s）: %w", p.Path, p.File, err)
		}
		sig := renderx.AuditSEO(data)
		if sig.Title == "" {
			rep.missingTitle = append(rep.missingTitle, p.Path)
		}
		if sig.Description == "" {
			rep.missingDesc = append(rep.missingDesc, p.Path)
		}
		if sig.Canonical == "" {
			rep.missingCanonical = append(rep.missingCanonical, p.Path)
		}
		if sig.CanonicalCount > 1 {
			rep.duplicateCanonical = append(rep.duplicateCanonical, p.Path)
		}
	}
	return rep, nil
}
