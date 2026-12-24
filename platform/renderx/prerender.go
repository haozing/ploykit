package renderx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
)

var (
	ErrEmptyRenderOutput = errors.New("renderx: empty render output")

	ErrMissingTitle = errors.New("renderx: head directives emitted but no <title>")

	// ErrServerSuspense marks output that contains React's client-rendering
	// fallback marker. renderToString does NOT wait for Suspense: a page that
	// lazily imports anything on its render path produces
	// `<!--$!--><template ...><!--/$-->` instead of the component's markup, and
	// the document is non-empty — so the empty-output assertion (A2) cannot see
	// it. Without this check the failure ships as "page renders blank in
	// production" (the marker is invisible in a browser, and the template
	// content is the only clue).
	ErrServerSuspense = errors.New("renderx: page suspended during server render (lazy import inside a static route?)")
)

// serverSuspenseMarker is React's SSR placeholder for a boundary that could not
// be resolved synchronously.
var serverSuspenseMarker = []byte("<!--$!-->")

const defaultPrerenderConcurrency = 4

type ViteAssets struct {
	CSS []string
	JS  []string

	// Shell carries the parsed Vite shell (dist/index.html) so every document
	// assembled from these assets inherits the shell's head entries (favicon
	// links, theme-color, rel=modulepreload — F-4/S-1/S-5 family) and its
	// <html>/<body> attributes (background color vs FOUC). Zero value = no
	// inheritance; typical wiring is one ParseShellHead call attached here.
	Shell ShellHead

	// BaseURL is the absolute http(s) origin the build is served under
	// (usually the PUBLIC_BASE_URL env). When set, RenderOnce turns relative
	// og:image / twitter:image / og:url content values and relative
	// link[rel=canonical] href values into absolute URLs; empty or malformed
	// values disable the rewrite (no-op).
	BaseURL string
}

func (v ViteAssets) hydrateScript() string {
	if len(v.JS) == 0 {
		return ""
	}
	tags := make([]string, 0, len(v.JS))
	for _, js := range v.JS {
		tags = append(tags, `<script type="module" src="`+escapeHTML(js)+`"></script>`)
	}
	return strings.Join(tags, "\n  ")
}

// RenderOnce 把单个页面渲染成完整 HTML 文档——不经过缓存与 HTTP 层的
// 一次性渲染入口，预渲染 / handler 未命中 / 缓存回填共用此组装。
// 预览（草稿渲染）、邮件合成、调试等场景直接调用即可，语义与预渲染管线
// 完全一致（props 规范化、空输出校验、head 指令与 <title> 校验）。
// assets.Shell / assets.BaseURL 随 assets 一起生效：壳 head 继承与
// og:image/twitter:image/og:url/canonical 绝对化对直接调用方同样成立（壳只需
// 解析一次挂到 assets 上，无需在每条组装路径单独接线）。
//
// hydrate=none 的页面不注入 props 脚本与水合入口：两者唯一的消费者都是
// 客户端入口，没有它就没有意义——留在 HTML 里只会把 props 白发给所有人，
// 还会让缓存条目随 props 变化而失效。
func RenderOnce(ctx context.Context, r Renderer, pageID, location string, props json.RawMessage, lang string, assets ViteAssets, hydrate Hydrate) (CacheEntry, error) {
	ent, _, err := renderOnceDetailed(ctx, r, pageID, location, props, lang, assets, hydrate)
	return ent, err
}

// renderOnceDetailed is RenderOnce plus the raw head-directive entries, so
// build-time audits can still inspect product directives (e.g. duplicate
// JSON-LD blocks) even though RenderDocument collapses them to one singleton.
func renderOnceDetailed(ctx context.Context, r Renderer, pageID, location string, props json.RawMessage, lang string, assets ViteAssets, hydrate Hydrate) (CacheEntry, []HeadEntry, error) {
	propsJSON, err := normalizeProps(props)
	if err != nil {
		return CacheEntry{}, nil, fmt.Errorf("页面 %s（pageId=%s）props 非法: %w", location, pageID, err)
	}
	res, err := r.Render(ctx, pageID, location, json.RawMessage(propsJSON))
	if err != nil {
		return CacheEntry{}, nil, fmt.Errorf("页面 %s（pageId=%s）渲染失败: %w", location, pageID, err)
	}
	if strings.TrimSpace(res.HTML) == "" {
		return CacheEntry{}, nil, fmt.Errorf("%w: 页面 %s（pageId=%s）", ErrEmptyRenderOutput, location, pageID)
	}
	// A non-empty body can still be nothing but React's client-rendering
	// placeholder (see ErrServerSuspense): renderToString never waits for a
	// dynamic import, so a suspended boundary degrades to a marker plus the
	// fallback. Catch it here rather than shipping a blank page.
	if strings.Contains(res.HTML, string(serverSuspenseMarker)) {
		return CacheEntry{}, nil, fmt.Errorf("%w: 页面 %s（pageId=%s）", ErrServerSuspense, location, pageID)
	}
	var head []HeadEntry
	hasHeadDirective := false
	if res.Sink != nil {
		dirs := res.Sink.Directives()
		for _, d := range dirs {
			if d.Kind == "head" {
				hasHeadDirective = true
				break
			}
		}
		if head, err = HeadEntries(dirs); err != nil {
			return CacheEntry{}, nil, fmt.Errorf("页面 %s（pageId=%s）指令解析失败: %w", location, pageID, err)
		}
	}
	docIn := Document{
		Lang:          lang,
		Head:          head,
		CSS:           assets.CSS,
		BodyHTML:      res.HTML,
		PropsJSON:     []byte(propsJSON),
		PageID:        pageID,
		HydrateScript: assets.hydrateScript(),
		NoHydration:   hydrate == HydrateNone,
		InheritHead:   assets.Shell.HeadTags,
		HTMLAttrs:     assets.Shell.HTMLAttrs,
		BodyAttrs:     assets.Shell.BodyAttrs,
		BaseURL:       assets.BaseURL,
	}
	doc, err := RenderDocument(docIn)
	if err != nil {
		return CacheEntry{}, nil, fmt.Errorf("页面 %s（pageId=%s）文档合成失败: %w", location, pageID, err)
	}

	if hasHeadDirective && !titleInHead(doc) {
		return CacheEntry{}, nil, fmt.Errorf("%w: 页面 %s（pageId=%s）", ErrMissingTitle, location, pageID)
	}
	return CacheEntry{
		HTML:        doc,
		PropsSHA256: PropsSHA256([]byte(propsJSON)),
	}, head, nil
}

func titleInHead(doc []byte) bool {
	head := doc
	if i := bytes.Index(doc, []byte("</head>")); i >= 0 {
		head = doc[:i]
	}
	return headTitleOpenRE.Match(head)
}

func propsForRoute(ctx context.Context, reg *Registry, pattern string, params Params) (json.RawMessage, error) {
	fn, err := reg.LookupLoader(pattern)
	if err != nil {
		if errors.Is(err, ErrPatternNotFound) {
			return json.RawMessage("{}"), nil
		}
		return nil, err
	}
	v, err := fn(ctx, params)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("renderx: Loader %q 返回值序列化失败: %w", pattern, err)
	}
	return b, nil
}

func pageFilePath(path string) (string, error) {
	if path == "/" {
		return "index.html", nil
	}
	key, err := cacheKey(path)
	if err != nil {
		return "", err
	}
	return key + ".html", nil
}

const manifestFileName = "render-manifest.json"

type PrerenderManifestEntry struct {
	Path        string    `json:"path"`
	PageID      string    `json:"pageId"`
	PropsSHA256 string    `json:"propsSha256"`
	BuildID     string    `json:"buildId"`
	BuiltAt     time.Time `json:"builtAt"`
	File        string    `json:"file"`
}

type PrerenderManifest struct {
	BuildID     string                   `json:"buildId"`
	GeneratedAt time.Time                `json:"generatedAt"`
	Pages       []PrerenderManifestEntry `json:"pages"`
}

type PrerenderDeps struct {
	Renderer Renderer

	// OutDir is a dedicated prerender output directory owned by this call: its
	// entire contents are replaced on success (stale files from the previous
	// build disappear). Never point it at the Vite client build root (dist/):
	// pass <web>/dist/prerender, not <web>/dist — Prerender rejects roots and
	// directories carrying client-build markers.
	OutDir string

	Routes []RouteSpec

	Warm []string

	BuildID string

	ViteAssets ViteAssets

	Lang string

	// LangFor optionally overrides the document <html lang> per page path.
	// Return "" falls back to Lang; nil keeps the old behavior.
	LangFor func(path string) string

	Concurrency int

	Registry *Registry
}

type prerenderTask struct {
	route  RouteSpec
	params Params
}

func Prerender(ctx context.Context, deps PrerenderDeps) (PrerenderManifest, error) {
	if deps.Renderer == nil {
		return PrerenderManifest{}, errors.New("renderx: Prerender 需要 Renderer")
	}
	if deps.OutDir == "" {
		return PrerenderManifest{}, errors.New("renderx: Prerender 需要 OutDir")
	}
	if deps.BuildID == "" {
		return PrerenderManifest{}, errors.New("renderx: Prerender 需要 BuildID（manifest 逐页记录，A4）")
	}
	reg := deps.Registry
	if reg == nil {
		reg = defaultRegistry.Load()
	}

	if err := validatePrerenderOutDir(deps.OutDir); err != nil {
		return PrerenderManifest{}, err
	}
	tasks, err := collectPrerenderTasks(ctx, deps, reg)
	if err != nil {
		return PrerenderManifest{}, err
	}

	// Build into a sibling temp directory and swap it in only after every page
	// and the manifest were written: a failed build leaves the previous
	// OutDir intact instead of a half-written mix.
	outDir := filepath.Clean(deps.OutDir)
	parent := filepath.Dir(outDir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return PrerenderManifest{}, fmt.Errorf("renderx: 创建预渲染父目录 %s 失败: %w", parent, err)
	}
	tmpDir, err := os.MkdirTemp(parent, "."+filepath.Base(outDir)+".tmp-")
	if err != nil {
		return PrerenderManifest{}, fmt.Errorf("renderx: 创建预渲染临时目录失败: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	if err := os.Chmod(tmpDir, 0o755); err != nil {
		return PrerenderManifest{}, fmt.Errorf("renderx: 设置预渲染目录权限失败: %w", err)
	}
	renderDeps := deps
	renderDeps.OutDir = tmpDir

	limit := deps.Concurrency
	if limit <= 0 {
		limit = defaultPrerenderConcurrency
	}
	g, gctx := errgroup.WithContext(ctx)
	sem := make(chan struct{}, limit)
	var timeoutErr atomic.Value
	var mu sync.Mutex
	entries := make([]PrerenderManifestEntry, 0, len(tasks))

dispatch:
	for _, t := range tasks {
		select {
		case sem <- struct{}{}:
		case <-gctx.Done():
			break dispatch
		}
		t := t
		g.Go(func() error {
			defer func() { <-sem }()
			if gctx.Err() != nil {
				return nil
			}
			entry, err := renderPrerenderTask(gctx, renderDeps, reg, t)
			if err != nil {
				if errors.Is(err, ErrRenderTimeout) {
					timeoutErr.Store(err)
					return err
				}
				return err
			}
			mu.Lock()
			entries = append(entries, entry)
			mu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		if te, ok := timeoutErr.Load().(error); ok && te != nil && !errors.Is(err, te) {

			return PrerenderManifest{}, errors.Join(te, err)
		}
		return PrerenderManifest{}, err
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	manifest := PrerenderManifest{BuildID: deps.BuildID, GeneratedAt: time.Now().UTC(), Pages: entries}
	mb, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return PrerenderManifest{}, err
	}
	if err := os.WriteFile(filepath.Join(tmpDir, manifestFileName), append(mb, '\n'), 0o644); err != nil {
		return PrerenderManifest{}, fmt.Errorf("renderx: 写 %s 失败: %w", manifestFileName, err)
	}
	if err := swapPrerenderDir(tmpDir, outDir); err != nil {
		return PrerenderManifest{}, err
	}
	return manifest, nil
}

// validatePrerenderOutDir rejects destinations where the destructive replace
// would wipe something it does not own: a filesystem root, the current
// directory or one of its ancestors, or an existing Vite client build root
// (dist/, identifiable by its .vite/ or assets/ output).
func validatePrerenderOutDir(outDir string) error {
	cleaned := filepath.Clean(outDir)
	if cleaned == "." || cleaned == ".." {
		return fmt.Errorf("renderx: PrerenderDeps.OutDir %q 不能是当前目录或其上级（会整体替换该目录内容）", outDir)
	}
	abs, err := filepath.Abs(cleaned)
	if err != nil {
		return fmt.Errorf("renderx: 解析 OutDir %q 失败: %w", outDir, err)
	}
	root := filepath.VolumeName(abs) + string(filepath.Separator)
	if abs == root {
		return fmt.Errorf("renderx: PrerenderDeps.OutDir %q 是文件系统根目录，拒绝清空", outDir)
	}
	if cwd, werr := os.Getwd(); werr == nil {
		if rel, rerr := filepath.Rel(abs, cwd); rerr == nil &&
			(rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))) {
			return fmt.Errorf("renderx: PrerenderDeps.OutDir %q 包含当前工作目录，拒绝清空", outDir)
		}
	}
	if _, err := os.Stat(filepath.Join(cleaned, ".vite")); err == nil {
		return fmt.Errorf("renderx: PrerenderDeps.OutDir %q 看起来是 Vite 客户端构建目录（含 .vite/），请指向 dist/prerender 之类的专属子目录", outDir)
	}
	if fi, err := os.Stat(filepath.Join(cleaned, "assets")); err == nil && fi.IsDir() {
		return fmt.Errorf("renderx: PrerenderDeps.OutDir %q 看起来是客户端构建目录（含 assets/），请指向专属预渲染子目录", outDir)
	}
	return nil
}

// swapPrerenderDir replaces outDir with tmpDir, keeping the previous outDir
// intact if the swap fails.
func swapPrerenderDir(tmpDir, outDir string) error {
	backup := ""
	if _, err := os.Stat(outDir); err == nil {
		backup = outDir + ".old-" + fmt.Sprintf("%d", time.Now().UnixNano())
		if err := os.Rename(outDir, backup); err != nil {
			return fmt.Errorf("renderx: 备份旧预渲染目录 %s 失败: %w", outDir, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("renderx: 检查预渲染目录 %s 失败: %w", outDir, err)
	}
	if err := os.Rename(tmpDir, outDir); err != nil {
		if backup != "" {
			_ = os.Rename(backup, outDir)
		}
		return fmt.Errorf("renderx: 替换预渲染目录 %s 失败: %w", outDir, err)
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return nil
}

func collectPrerenderTasks(ctx context.Context, deps PrerenderDeps, reg *Registry) ([]prerenderTask, error) {
	warm := make(map[string]bool, len(deps.Warm))
	for _, p := range deps.Warm {
		warm[p] = true
	}
	var tasks []prerenderTask
	seen := map[string]string{}
	seenFiles := map[string]string{}
	seenDirs := map[string]string{}
	addTask := func(rt RouteSpec, params Params) error {
		location, ok := ExpandPath(rt.Path, params)
		if !ok {
			return fmt.Errorf("renderx: 路由 %q 参数实例化失败: %v", rt.Path, params)
		}
		if prev, dup := seen[location]; dup {
			return fmt.Errorf("renderx: 预渲染出现重复页面 %q（路由 %q 与 %q 冲突）", location, rt.Path, prev)
		}
		file, ferr := pageFilePath(location)
		if ferr != nil {
			return fmt.Errorf("renderx: 预渲染页面 %q 无法映射输出文件: %w", location, ferr)
		}
		if prev, dup := seenFiles[file]; dup {
			return fmt.Errorf("renderx: 预渲染输出文件冲突 %q（页面 %q 与 %q）", file, location, prev)
		}
		if prev, clash := seenDirs[file]; clash {
			return fmt.Errorf("renderx: 预渲染输出路径冲突 %q（页面 %q 的文件与页面 %q 的目录同名）", file, location, prev)
		}
		for dir := path.Dir(file); dir != "." && dir != "/"; dir = path.Dir(dir) {
			if prev, clash := seenFiles[dir]; clash {
				return fmt.Errorf("renderx: 预渲染输出路径冲突 %q（页面 %q 需要目录，页面 %q 的输出是文件）", dir, location, prev)
			}
			if _, has := seenDirs[dir]; !has {
				seenDirs[dir] = location
			}
		}
		seen[location] = rt.Path
		seenFiles[file] = location
		tasks = append(tasks, prerenderTask{route: rt, params: params})
		return nil
	}
	for _, rt := range deps.Routes {
		if rt.Render != ModeStatic {
			continue
		}
		_, lerr := reg.LookupLoader(rt.Path)
		hasLoader := lerr == nil
		if hasLoader && !warm[rt.Path] {
			// Intentional skip (large catalogs are not fully warmed), but never
			// silent: an SEO-sensitive product that assumed the page was
			// prerendered spent half an hour discovering it was runtime-only.
			slog.Info("renderx: prerender skipped: route has a Loader but is not in the --warm list (runtime-rendered on first visit)",
				"route", rt.Path, "page_id", rt.PageID)
			continue
		}
		if !hasParams(rt.Path) {
			if err := addTask(rt, nil); err != nil {
				return nil, err
			}
			continue
		}
		pathsFn, err := reg.LookupPaths(rt.Path)
		if err != nil {
			return nil, fmt.Errorf("%w: 路由 %q（pageId=%s）预渲染需要 Paths 枚举器", ErrMissingPaths, rt.Path, rt.PageID)
		}
		instances, err := pathsFn(ctx)
		if err != nil {
			return nil, fmt.Errorf("renderx: 路由 %q Paths 枚举失败: %w", rt.Path, err)
		}
		for _, pp := range instances {
			if err := ValidateParams(pp.Params); err != nil {
				return nil, fmt.Errorf("路由 %q 枚举出非法参数实例: %w", rt.Path, err)
			}
			if err := addTask(rt, pp.Params); err != nil {
				return nil, err
			}
		}
	}
	return tasks, nil
}

func renderPrerenderTask(ctx context.Context, deps PrerenderDeps, reg *Registry, t prerenderTask) (PrerenderManifestEntry, error) {
	location, ok := ExpandPath(t.route.Path, t.params)
	if !ok {
		return PrerenderManifestEntry{}, fmt.Errorf("renderx: 路由 %q 参数实例化失败: %v", t.route.Path, t.params)
	}
	props, err := propsForRoute(ctx, reg, t.route.Path, t.params)
	if err != nil {
		return PrerenderManifestEntry{}, fmt.Errorf("页面 %s（pageId=%s）取数失败: %w", location, t.route.PageID, err)
	}
	ent, err := RenderOnce(ctx, deps.Renderer, t.route.PageID, location, props,
		chooseLang(deps.Lang, deps.LangFor, location), deps.ViteAssets, t.route.Hydrate)
	if err != nil {
		return PrerenderManifestEntry{}, err
	}
	file, err := pageFilePath(location)
	if err != nil {
		return PrerenderManifestEntry{}, fmt.Errorf("页面 %s: %w", location, err)
	}
	if err := writePrerenderFile(deps.OutDir, file, ent.HTML); err != nil {
		return PrerenderManifestEntry{}, fmt.Errorf("页面 %s 写盘失败: %w", location, err)
	}
	return PrerenderManifestEntry{
		Path:        location,
		PageID:      t.route.PageID,
		PropsSHA256: ent.PropsSHA256,
		BuildID:     deps.BuildID,
		BuiltAt:     time.Now().UTC(),
		File:        file,
	}, nil
}

func writePrerenderFile(outDir, name string, html []byte) error {
	p := filepath.Join(outDir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, html, 0o644)
}
