package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/renderx"
	"myproduct/cmd/internal/worksindex"
	"myproduct/internal/blog"
	"myproduct/internal/sticker"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(os.Args) < 2 || os.Args[1] != "prerender" {
		fmt.Fprintf(os.Stderr, "用法: %s prerender [--warm=/blog/:slug,...] [--allow-relative-og]\n", os.Args[0])
		os.Exit(2)
	}
	var warm []string
	allowRelativeOG := false
	for _, arg := range os.Args[2:] {
		if arg == "--allow-relative-og" {
			// 逃生阀（P1-8）：本地调试时放行相对 og:*；发布构建严禁携带。
			allowRelativeOG = true
			continue
		}
		const flag = "--warm="
		if !strings.HasPrefix(arg, flag) {
			fmt.Fprintf(os.Stderr, "未知参数 %q\n", arg)
			os.Exit(2)
		}
		for _, p := range strings.Split(strings.TrimPrefix(arg, flag), ",") {
			if p = strings.TrimSpace(p); p != "" {
				warm = append(warm, p)
			}
		}
	}

	wd, err := os.Getwd()
	if err != nil {
		log.Error("getwd", "err", err)
		os.Exit(1)
	}
	web := filepath.Join(wd, "web")

	nodeModules := filepath.Join(web, "node_modules")
	// TanStack SSR（router-tanstack 迁移）：isServer 别名 + 沙箱 prelude 补编。
	// 两者由 renderx 提供（TS 常量 PRELUDE_SHIMS / ESBUILD_ALIASES 的 Go 副本，
	// 漂移由 framework/renderx 的测试守门）。
	// 【2026-11-08 独立产品仓库迁移】：@ploykit/* 从 npm 安装（包内自带 src/），
	// alias 指向本地 node_modules 而非上游 monorepo 的 ../packages 源码目录
	// （shuijing 同款接线）。
	aliases := renderx.AppendTanstackAliases(
		renderx.DefaultSSRAliases(web, filepath.Join(nodeModules, "@ploykit")), web)
	bundle, err := renderx.BuildSSRBundle(renderx.BuildOptions{
		EntryPoints:   []string{filepath.Join("src", "entry-server.tsx")},
		AbsWorkingDir: web,
		NodePaths:     []string{nodeModules},
		Alias:         aliases,
	})
	if err != nil {
		log.Error("SSR bundle 构建", "err", err)
		os.Exit(1)
	}
	log.Info("ssr bundle", "bytes", len(bundle))

	manifestPath := filepath.Join(web, "dist", ".vite", "manifest.json")
	manifestData, err := os.ReadFile(manifestPath)
	if err != nil {
		log.Error("读 vite manifest（先 cd web && npx vite build）", "path", manifestPath, "err", err)
		os.Exit(1)
	}
	assets, err := renderx.ParseViteManifest(manifestData, "")
	if err != nil {
		log.Error("vite manifest", "err", err)
		os.Exit(1)
	}
	buildID := renderx.ViteBuildID(manifestData)

	// 壳 head 继承 + og 绝对化基址（F-2/F-4/S-1/S-5 一族，框架能力随
	// ViteAssets 生效）：预渲染产物继承壳的 favicon/theme-color/
	// modulepreload 与 html/body 属性；PUBLIC_BASE_URL 提供相对
	// og:image/twitter:image/og:url 的绝对化基址（未设置 = 硬失败，
	// --allow-relative-og 逃生阀除外，见 prerenderBaseURL）。
	if shellData, err := os.ReadFile(filepath.Join(web, "dist", "index.html")); err != nil {
		log.Warn("Vite 壳 index.html 读取失败：壳 head（favicon/theme-color/modulepreload）不继承", "err", err)
	} else {
		assets.Shell = renderx.ParseShellHead(string(shellData))
	}
	// og 绝对化基址（P1-8）：缺失/非法默认 exit 1 大声失败（分享卡全废不是
	// 能静默降级的事）；--allow-relative-og 是本地调试逃生阀，放行并降级告警。
	base, err := prerenderBaseURL(os.Getenv("PUBLIC_BASE_URL"))
	if err != nil {
		if allowRelativeOG {
			log.Warn(err.Error() + "（--allow-relative-og 放行，仅限本地调试）")
		} else {
			log.Error(err.Error())
			os.Exit(1)
		}
	}
	assets.BaseURL = base

	pool, err := renderx.NewEnginePool(bundle, renderx.PoolOptions{
		RenderTimeout: 10 * time.Second,
		Prelude:       renderx.TanstackPrelude(),
	})
	if err != nil {
		log.Error("引擎池", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	routes, err := pool.Routes(ctx)
	if err != nil {
		log.Error("路由表询问", "err", err)
		os.Exit(1)
	}

	reg := renderx.NewRegistry()
	reg.RegisterPaths("/blog/:slug", func(ctx context.Context) ([]renderx.PagePath, error) {
		db, err := db(ctx)
		if err != nil {
			return nil, err
		}
		posts, err := blog.List(ctx, db)
		if err != nil {
			return nil, err
		}
		out := make([]renderx.PagePath, 0, len(posts))
		for _, p := range posts {
			out = append(out, renderx.PagePath{Params: renderx.Params{"slug": p.Slug}})
		}
		return out, nil
	})
	reg.RegisterLoader("/blog/:slug", func(ctx context.Context, p renderx.Params) (any, error) {
		db, err := db(ctx)
		if err != nil {
			return nil, err
		}
		post, found, err := blog.BySlug(ctx, db, p["slug"])
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, fmt.Errorf("blog: post %q not found", p["slug"])
		}
		return map[string]any{"post": post}, nil
	})
	// 索引页 Loader（SEO 工单 1）：与 cmd/app/renderx.go 的 registerBlogLoaders
	// 同款契约（{ posts } = ListSummaries 四列投影；漂移由上方 Reconcile 把关）。
	reg.RegisterLoader("/blog", func(ctx context.Context, _ renderx.Params) (any, error) {
		db, err := db(ctx)
		if err != nil {
			return nil, err
		}
		sums, err := blog.ListSummaries(ctx, db)
		if err != nil {
			return nil, err
		}
		if sums == nil {
			sums = []blog.Summary{}
		}
		return map[string]any{"posts": sums}, nil
	})

	// 贴纸模板页（docs/09 §4.1）：prerender CLI 维护独立注册表，Paths/Loader
	// 必须与 cmd/app/renderx.go 同步注册（漂移由下方 Reconcile 把关）。
	// 构建期多根查找（Phase 3 导出链，docs/adr-themes-db-2026-11-10.md）：
	// data/theme-export 快照优先（make build 在本步骤前经 cmd/themeexport 从
	// themes 表导出，与运行期 DB 数据同源），assets/templates 种子回退（快照
	// 缺该主题时兜底）；快照目录不存在 = 合法（该根静默跳过）。
	assetsDir := os.Getenv("STICKER_TEMPLATES_DIR")
	if assetsDir == "" {
		assetsDir = "assets/templates"
	}
	snapshotDir := os.Getenv("THEME_EXPORT_DIR")
	if snapshotDir == "" {
		snapshotDir = filepath.Join("data", "theme-export")
	}
	tplReg := newDirTemplateSource([]string{snapshotDir, assetsDir}, log)
	templateDTO := func(t sticker.Template) map[string]any {
		return map[string]any{"id": t.ID, "name": t.Name, "previewUrl": t.PreviewURL, "faces": t.Faces}
	}
	reg.RegisterPaths("/templates/:id", func(ctx context.Context) ([]renderx.PagePath, error) {
		tpls := tplReg.List()
		out := make([]renderx.PagePath, 0, len(tpls))
		for _, t := range tpls {
			out = append(out, renderx.PagePath{Params: renderx.Params{"id": t.ID}})
		}
		return out, nil
	})
	reg.RegisterLoader("/templates/:id", func(ctx context.Context, p renderx.Params) (any, error) {
		t, ok := tplReg.Get(p["id"])
		if !ok {
			return nil, fmt.Errorf("sticker: template %q not found", p["id"])
		}
		props := map[string]any{"template": templateDTO(t)}
		// What's inside 贴纸网格静态渲染（2026-11-13）：与运行期 cmd/app 的
		// templateDetailLoader 同款——prerender 也必须把 project_doc.assets[]
		// 塞进 props，否则构建期产物里这一节仍然缺席。dirTemplateSource 实现
		// 了 ProjectDocAssets（读同一份 projectDocBase 原文，多根查找）。
		if assets, ok := tplReg.ProjectDocAssets(p["id"]); ok {
			props["assets"] = assets
		}
		return props, nil
	})
	reg.RegisterLoader("/templates", func(ctx context.Context, _ renderx.Params) (any, error) {
		tpls := tplReg.List()
		out := make([]map[string]any, 0, len(tpls))
		for _, t := range tpls {
			out = append(out, templateDTO(t))
		}
		return map[string]any{"templates": out}, nil
	})

	// 作品 gallery 两页 + 首页 Loader（docs/12 §5.6）：与 cmd/app/renderx.go
	// 同步注册（漂移由上方 Reconcile 把关；JSON 契约由 cmd/internal/worksindex
	// 唯一持有，两端零漂移面）。prerender 从源码树读（web/public/assets/works，
	// env STICKER_WORKS_DIR 可覆盖）——运行期 cmd/app 从 embed 读同一目录。
	worksDir := os.Getenv("STICKER_WORKS_DIR")
	if worksDir == "" {
		worksDir = filepath.Join("web", "public", "assets", "works")
	}
	worksReg := worksindex.NewDir(worksDir, log)
	reg.RegisterLoader("/gallery", func(ctx context.Context, _ renderx.Params) (any, error) {
		items := worksReg.List()
		out := make([]map[string]any, 0, len(items))
		for _, w := range items {
			out = append(out, worksindex.DTO(w))
		}
		return map[string]any{"works": out}, nil
	})
	reg.RegisterPaths("/gallery/:id", func(ctx context.Context) ([]renderx.PagePath, error) {
		items := worksReg.List()
		out := make([]renderx.PagePath, 0, len(items))
		for _, w := range items {
			out = append(out, renderx.PagePath{Params: renderx.Params{"id": w.Slug}})
		}
		return out, nil
	})
	reg.RegisterLoader("/gallery/:id", func(ctx context.Context, p renderx.Params) (any, error) {
		w, ok := worksReg.Get(p["id"])
		if !ok {
			return nil, fmt.Errorf("works: scene %q not found", p["id"])
		}
		return map[string]any{"work": worksindex.DTO(w)}, nil
	})
	reg.RegisterLoader("/", func(ctx context.Context, _ renderx.Params) (any, error) {
		tpls := tplReg.List()
		templatesOut := make([]map[string]any, 0, len(tpls))
		for _, t := range tpls {
			templatesOut = append(templatesOut, templateDTO(t))
		}
		works := worksReg.List()
		worksOut := make([]map[string]any, 0, len(works))
		for _, w := range works {
			worksOut = append(worksOut, worksindex.DTO(w))
		}
		return map[string]any{"templates": templatesOut, "works": worksOut}, nil
	})
	reg.RegisterDep("/", "/templates/:id")
	reg.RegisterDep("/", "/gallery/:id")
	reg.RegisterDep("/gallery", "/gallery/:id")
	if err := reg.Reconcile(routes); err != nil {
		log.Error("注册表对账（routes.tsx ↔ Go 注册键漂移）", "err", err)
		os.Exit(1)
	}

	outDir := filepath.Join(web, "dist", "prerender")

	// 构建期 DB 对齐（2026-11-18 僵尸页修复）：prerender 从构建机 DB 枚举动态页
	// （/blog/:slug ← blog.List）。此前 DB 里有什么完全取决于「这台机器上次哪个
	// 进程跑过迁移/种子」——迁移只在 cmd/app 启动时应用，构建流程不跑也不校验，
	// 已下架 slug 会被照常枚举并烘焙进 go:embed 产物；生产端启动期迁移删行也
	// 救不回静态产物（命中优先于 SSR）→ 僵尸 200。故在 prerender 前与 cmd/app
	// 启动期同序对齐：框架迁移 + 产品迁移 + blog.Seed，构建产物由此只反映迁移
	// 目录与 .md 的当前真相。产品迁移走 os.DirFS 读 cmd/app/migrations（本 CLI
	// 只在构建机仓库根运行；embed 无法跨包引 ../app，同盘同文件即零漂移）。
	// 任一步失败 = 构建失败（G5 同款：静默产出错数据比失败更贵）。
	dbpool, err := db(ctx)
	if err != nil {
		log.Error("构建 DB 连接失败（prerender 动态页需要；DATABASE_URL 或本地回落 5439）", "err", err)
		os.Exit(1)
	}
	if err := pgmigrate.Up(ctx, dbpool, migrations.FS, "."); err != nil {
		log.Error("framework migrate（构建期对齐）", "err", err)
		os.Exit(1)
	}
	productMigrations := os.DirFS(filepath.Join(wd, "cmd", "app", "migrations"))
	if err := pgmigrate.Up(ctx, dbpool, productMigrations, "."); err != nil {
		log.Error("product migrate（构建期对齐）", "err", err)
		os.Exit(1)
	}
	if changed, err := blog.Seed(ctx, dbpool); err != nil {
		log.Error("blog seed（构建期对齐）", "err", err)
		os.Exit(1)
	} else if len(changed) > 0 {
		// 构建期 Seed 变更不推 IndexNow——那是运行期启动（cmd/app）的职责。
		log.Info("blog seed（构建期对齐）检出变更", "slugs", changed)
	}
	log.Info("build db aligned")

	manifest, err := renderx.Prerender(ctx, renderx.PrerenderDeps{
		Renderer:   pool,
		OutDir:     outDir,
		Routes:     routes,
		Warm:       warm,
		BuildID:    buildID,
		ViteAssets: assets,
		// 2026-11-08 SEO 审计：英文营销面是 SEO 主战场（首页 100% 英文、
		// og:locale=en_US、JSON-LD inLanguage=en），html lang 声明必须一致。
		// 中文模板落地页（TemplateLandingPage）是次面；per-route lang 需框架
		// 能力（renderx Lang 是全局参数），勿在产品里绕过。
		Lang:     "en",
		Registry: reg,
	})
	if err != nil {
		log.Error("预渲染失败（G5：构建失败即发布失败）", "err", err)
		os.Exit(1)
	}

	if err := os.WriteFile(filepath.Join(web, "dist", "ssr-bundle.js"), bundle, 0o644); err != nil {
		log.Error("写 ssr-bundle.js", "err", err)
		os.Exit(1)
	}

	log.Info("prerender done", "pages", len(manifest.Pages), "buildId", buildID[:12]+"…")
	for _, p := range manifest.Pages {
		log.Info("  page", "path", p.Path, "pageId", p.PageID, "file", p.File)
	}

	// SEO 体检（visitor-walk A 批）：对本次预渲染产物逐页审计 title/description/
	// canonical（含重复 canonical 查重——SSR 路径不去重，一页一个 canonical 是
	// 产品侧规则，构建期点名）。title 缺失 = 构建失败（SEO 第一屏的核心信号）；
	// description/重复 canonical 缺失仅告警——它们是否必须取决于产品（G2 只钉 title）。
	// 运行期渲染页（--warm 未列入的 Loader 页）不在此列：它们没有构建期产物，
	// 上线前请用 --warm 预热一次做体检，或在产品侧加监控。
	auditSEO(log, outDir, manifest)
}

// prerenderBaseURL 解析 PUBLIC_BASE_URL 作为 og:* 绝对化基址（P1-8 审计修复，
// 2026-11-07）。未设置或非绝对 http(s) origin 时返回错误——og:image/og:url/
// twitter:image 将保持相对路径，分享卡（微信/Twitter/Slack 抓取）全废，这必须
// 是构建期硬错误而不是静默降级：调用方（main）默认 exit 1 大声失败；
// --allow-relative-og 是本地调试逃生阀（放行并告警），发布构建严禁携带。
// renderx 对空 BaseURL 本就静默 no-op，本函数是配置缺失时唯一的拦网点。
func prerenderBaseURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", fmt.Errorf("PUBLIC_BASE_URL 未设置：prerender 产出的 og:image/og:url 将是相对路径，分享卡失效。" +
			"请设置 PUBLIC_BASE_URL（如 https://example.com）后重试；本地调试可加 --allow-relative-og")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("PUBLIC_BASE_URL 非绝对 http(s) origin（如 https://example.com）：og:url/og:image 绝对化会关闭。"+
			"请修正后重试；本地调试可加 --allow-relative-og（value=%q）", raw)
	}
	return raw, nil
}

func auditSEO(log *slog.Logger, outDir string, manifest renderx.PrerenderManifest) {
	rep, err := auditSEOFiles(outDir, manifest)
	if err != nil {
		log.Error("SEO 体检读产物", "err", err)
		os.Exit(1)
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
		os.Exit(1)
	}
	log.Info("SEO 体检通过", "pages", len(manifest.Pages),
		"missing_description", len(rep.missingDesc),
		"missing_canonical", len(rep.missingCanonical),
		"duplicate_canonical", len(rep.duplicateCanonical))
}

// seoReport 是体检的纯结果（auditSEO 负责日志与退出码）。
type seoReport struct {
	missingTitle       []string
	missingDesc        []string
	missingCanonical   []string
	duplicateCanonical []string
}

// auditSEOFiles 按 manifest 逐页读盘审计，汇总四类问题。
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

var (
	dbOnce sync.Once
	dbPool *pgxpool.Pool
	dbErr  error
)

func db(ctx context.Context) (*pgxpool.Pool, error) {
	dbOnce.Do(func() {
		url := os.Getenv("DATABASE_URL")
		if url == "" {
			// 回落必须与 cmd/app / make backend / themeexport 同源（5439）。
			// 这里曾写成 5437——被另一个项目（pk-video-l3b-db）的容器占着：
			// 2026-11-17 构建从那台外库枚举出两篇已下架 demo 博文烘焙进产物，
			// 生产端删行也救不回 embed 静态命中 → 线上僵尸 200。本机默认值
			// 只服务 make build 本地链路；其他环境一律显式传 DATABASE_URL。
			url = "postgres://pk:pk@localhost:5439/pk?sslmode=disable"
		}
		pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		p, err := pgxpool.New(pingCtx, url)
		if err == nil {
			err = p.Ping(pingCtx)
		}
		if err != nil {
			dbErr = fmt.Errorf("数据库连接（prerender 动态页枚举/Loader 需要 DATABASE_URL）: %w", err)
			return
		}
		dbPool = p
	})
	return dbPool, dbErr
}
