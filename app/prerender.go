package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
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
	if auditOpts.Disabled {
		return nil
	}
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
	return nil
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
