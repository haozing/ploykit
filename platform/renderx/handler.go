package renderx

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultCacheControl = "max-age=60, stale-while-revalidate=300"

	DefaultPoisonTTL = 10 * time.Minute

	poisonFileName = "_poison.json"
)

// HeaderTier names the response header carrying which serving layer produced
// the response — one of the Tier* values below. It exists for traffic
// observation (metrics.TrafficConfig consumes it: "did the crawler get cache
// or SSR?") and for debugging ("why was this request rendered?"). Readers must
// keep in mind that a CDN caching the HTML replays the header of the origin
// response that first populated the cache.
const HeaderTier = "X-Renderx-Tier"

// Tier values, most-specific-first in the serving order: embedded prerender
// artifact, layered-cache hit, on-the-spot render (miss path), stale copy on
// render failure, SPA shell fallback (index.html routes incl. the 404 form),
// static asset passthrough, product error page. The SEO companions carry their
// own values so traffic middleware can count crawler fetches of them.
const (
	TierEmbed       = "embed"
	TierCache       = "cache"
	TierRender      = "render"
	TierStale       = "stale"
	TierSPA         = "spa"
	TierAsset       = "asset"
	TierError       = "error"
	TierRobots      = "robots"
	TierSitemap     = "sitemap"
	TierIndexNowKey = "indexnow-key"
)

// UnknownPathPolicy selects what the handler does with a GET/HEAD path that
// matched no static route and hit no embedded prerender snapshot — the SPA
// fallback decision at the bottom of ServeHTTP.
type UnknownPathPolicy string

const (
	// UnknownPathSPAShell serves the SPA shell with status 200 — the v0.15.0
	// behavior and still the zero-value default, so existing deployments keep
	// serving their CSR routes (e.g. /login) without touching wiring.
	//
	// NOTE: this default is kept for compatibility only, and new deployments
	// are recommended to migrate to UnknownPathNotFound. SPA-fallback-200
	// turns every garbage URL (/random-page, /zh/fake, trailing-slash twins)
	// into an indexable soft-404 — the shell has no canonical, no noindex and
	// a generic title, and crawlers collect them (field report:
	// braceletmakeronline.com, GSC exposure on shell URLs). Products that
	// need a real 200 on specific CSR paths (they are app pages, not content)
	// should mount those paths ahead of renderx — registering them as ModeCSR
	// in the route table does NOT create a serving exemption (ModeCSR is
	// projection metadata: sitemap excludes non-static routes either way);
	// every non-static path flows through this policy.
	UnknownPathSPAShell UnknownPathPolicy = "spa-shell"

	// UnknownPathNotFound downgrades the SPA shell DOCUMENT to 404 via
	// notFoundWriter: human visitors still get the shell bytes (their client
	// router boots and renders the route) and crawlers see an honest 404
	// instead of an indexable thin shell. Static files the SPA handler
	// serves for real (assets, favicon) keep their genuine statuses — only
	// the HTML shell document is downgraded (audit P0 2026-10-26: an
	// earlier draft 404'd assets too, killing hydration site-wide).
	UnknownPathNotFound UnknownPathPolicy = "not-found"
)

// MethodPolicy selects what the handler does with a request whose method is
// neither GET nor HEAD. The document surface is read-only, so such a request
// only ever reaches this handler because no registered route claimed it.
type MethodPolicy string

const (
	// MethodsToSPA hands non-GET/HEAD requests to deps.SPA — the behavior
	// since the first release and still the zero-value default, so products
	// whose SPA handler chain answers writes of its own keep working.
	//
	// Mounted as the "/" catch-all (the usual shape), that answers every
	// unmatched write — a typo'd API path, a scanner's PATCH on an auth URL —
	// with the SPA shell and status 200: a client that checks only the status
	// reads a successful write (zhanoo.com walkthrough, 2026-12-13).
	MethodsToSPA MethodPolicy = "spa"

	// MethodsNotAllowed answers them with 405 and `Allow: GET, HEAD` without
	// running deps.SPA — the answer a static host gives (nginx answers 405 to
	// POST on a static file). Flip to it once nothing behind the SPA handler
	// serves writes; registered API routes are unaffected either way, since
	// the mux matched them before this handler.
	MethodsNotAllowed MethodPolicy = "method-not-allowed"
)

type HandlerDeps struct {
	PrerenderFS fs.FS

	SPA http.Handler

	// Cache is the shared layered cache keyed by request path. Static routes
	// served through it must produce identity-independent props: requests
	// carrying Cookie or Authorization bypass the cache (rendered on the spot
	// with Cache-Control: private, no-store), but anonymous shared entries
	// still assume the Loader derives props only from the route path/params,
	// never from webx.PrincipalFrom(ctx) or request cookies.
	Cache *LayeredCache

	Renderer Renderer

	Routes []RouteSpec

	BuildID string

	CacheControl string

	ErrorPage func(http.ResponseWriter, *http.Request, error)

	Warn func(format string, args ...any)

	Assets ViteAssets

	Lang string

	// LangFor optionally overrides the document <html lang> per request path
	// (multilingual sites: /blog/lang/en/...). Return "" to fall back to Lang.
	// nil keeps the pre-LangFor behavior byte-identical.
	LangFor func(path string) string

	Registry *Registry

	PoisonTTL time.Duration

	// UnknownPath selects the unmatched-path policy (see UnknownPathPolicy).
	// Zero value keeps the v0.15.0 behavior: SPA shell with 200.
	UnknownPath UnknownPathPolicy

	// Methods selects the non-GET/HEAD policy (see MethodPolicy). Zero value
	// hands those requests to SPA, as every release has.
	Methods MethodPolicy

	// ShellMeta is injected into the <head> of every SPA shell response —
	// both the plain fallback (spa) and its notFoundWriter-wrapped 404 form.
	// The typical use is declaring the shell pages "not indexable" once for
	// the whole site:
	//
	//	ShellMeta: []renderx.HeadEntry{{
	//	    Tag:   "meta",
	//	    Attrs: map[string]string{"name": "robots", "content": "noindex, follow"},
	//	}},
	//
	// Entries go through the same whitelist as renderer head directives
	// (renderHeadEntry: tag/attr name rules, deny script/iframe/base,
	// deny http-equiv) and a malformed entry panics at Handler construction.
	// Full-document responses (embed/cache/render tiers) never get ShellMeta —
	// they carry their own head.
	ShellMeta []HeadEntry

	// ExtraHead optionally returns per-response head entries injected into the
	// <head> of every HTML document this handler serves: the embed/cache/
	// render/stale full-document tiers, the SPA shell fallback and the 404
	// shell from serveNotFound. It is evaluated at response time per request
	// path — nothing here is baked into cached HTML or cache keys.
	//
	// Semantics:
	//   - entries pass the same fence as page head directives (renderHeadEntry:
	//     tag/attr allowlist, executable scripts/iframes/base and http-equiv
	//     denied; JSON-LD only via the narrow existing exception). A malformed
	//     dynamic entry never panics a request — it is skipped and reported
	//     through Warn.
	//   - a page's own head entry with the same identity key (headKey's merge
	//     rule, including singleton canonical/icon families) wins over
	//     ExtraHead. For SPA shells ShellMeta is emitted first and wins
	//     collisions too.
	//   - full-document ETags are scoped hashes of the final rendered HTML
	//     (after ExtraHead injection), so changing the footer/setting produces
	//     a new ETag while unchanged HTML keeps its 304 behavior. For SPA
	//     shells with a non-empty ShellMeta+ExtraHead
	//     injection, conditional request headers are stripped before delegating
	//     to the SPA handler so an HTML shell cannot answer 304 with a stale
	//     head (asset-shaped paths keep their normal conditional behavior).
	//   - nil disables the feature with zero behavior change (byte-identical
	//     responses and ETags).
	ExtraHead func(ctx context.Context, path string) []HeadEntry

	// NotFoundHTML, when non-nil, is the pre-rendered 404 document used in
	// place of an SPA-shell response by serveNotFound. The SPA handler is still
	// consulted first so real static files (assets, robots.txt, favicon,
	// icons, redirects) pass through unchanged; only an HTML shell response is
	// replaced. The document is written with status 404, Content-Type
	// text/html; charset=utf-8, Cache-Control no-cache, X-Robots-Tag noindex
	// and X-Renderx-Tier: spa; ExtraHead entries are injected per request. Nil
	// keeps the SPA-shell fallback.
	NotFoundHTML []byte
}

func Handler(deps HandlerDeps) http.Handler {
	if deps.Cache == nil {
		panic("renderx: HandlerDeps.Cache 不能为空")
	}
	if deps.Renderer == nil {
		panic("renderx: HandlerDeps.Renderer 不能为空")
	}
	if deps.BuildID == "" {
		panic("renderx: HandlerDeps.BuildID 不能为空")
	}
	switch deps.UnknownPath {
	case "", UnknownPathSPAShell, UnknownPathNotFound:
	default:
		panic(fmt.Sprintf("renderx: HandlerDeps.UnknownPath 未知取值 %q（可用：%s / %s，空串=v0.15.0 默认 SPA 壳）",
			deps.UnknownPath, UnknownPathSPAShell, UnknownPathNotFound))
	}
	switch deps.Methods {
	case "", MethodsToSPA, MethodsNotAllowed:
	default:
		panic(fmt.Sprintf("renderx: HandlerDeps.Methods 未知取值 %q（可用：%s / %s，空串=交给 SPA 处理器）",
			deps.Methods, MethodsToSPA, MethodsNotAllowed))
	}
	if deps.CacheControl == "" {
		deps.CacheControl = DefaultCacheControl
	}
	if deps.ErrorPage == nil {
		deps.ErrorPage = defaultErrorPage
	}
	if deps.Warn == nil {
		deps.Warn = log.Printf
	}
	// The cache's asynchronous failures — a disk write that only cost the disk
	// copy, a background rebuild that left the stale copy serving — reach the
	// same sink as the handler's own warnings instead of being dropped.
	deps.Cache.SetWarn(func(err error) { deps.Warn("%v", err) })
	if deps.Registry == nil {
		deps.Registry = defaultRegistry.Load()
	}
	shellMeta := renderShellMeta(deps.ShellMeta)
	// embedDead is shared with the registered Service so Invalidate can punch
	// through to the embedded prerender layer (go:embed FS is read-only; the
	// tombstone set is the only way to "delete" from it until the next build).
	embedDead := newEmbedTombstone()
	poison := newPoisonList(deps.Cache.diskRoot(), deps.PoisonTTL, deps.Warn)
	deps.Cache.addPurgeHook(poison.clear)
	h := &handler{
		deps:          deps,
		statics:       staticRoutes(deps.Routes),
		manifestETags: readManifestETags(deps.PrerenderFS),
		poison:        poison,
		embedDead:     embedDead,
		shellMeta:     shellMeta,
		shellMetaKeys: headEntryKeys(deps.ShellMeta),
	}
	RegisterService(&Service{
		Cache:     deps.Cache,
		Renderer:  deps.Renderer,
		Routes:    deps.Routes,
		BuildID:   deps.BuildID,
		Assets:    deps.Assets,
		Lang:      deps.Lang,
		LangFor:   deps.LangFor,
		Registry:  deps.Registry,
		Warn:      deps.Warn,
		embedDead: embedDead,
	})
	return h
}

type handler struct {
	deps          HandlerDeps
	statics       []RouteSpec
	manifestETags map[string]string
	poison        *poisonList
	embedDead     *embedTombstone
	shellMeta     string
	shellMetaKeys map[string]bool
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if h.deps.Methods == MethodsNotAllowed {
			// The read-only answer: the SPA handler never runs, so an
			// unmatched write cannot be mistaken for a 200 with a shell body.
			w.Header().Set(HeaderTier, TierError)
			w.Header().Set("Allow", strings.Join([]string{http.MethodGet, http.MethodHead}, ", "))
			http.Error(w, "405 method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h.spa(w, r)
		return
	}
	path := r.URL.Path

	// Trailing-slash normalization for page paths: /calculator/ would miss
	// every layer (embed's cacheKey, matchStatic patterns — both forbid
	// trailing slashes) and fall through to the SPA shell as a thin 200 twin
	// of the real page. Redirect to the canonical slash-less form first
	// (GET/HEAD only — the method gate above already routed the rest).
	if target, ok := h.trailingSlashRedirect(path, r.URL.RawQuery); ok {
		http.Redirect(w, r, target, http.StatusMovedPermanently)
		return
	}

	if html, etag, ok := h.embedPage(path); ok {
		h.serveHTML(w, r, path, html, h.deps.CacheControl, etag, TierEmbed)
		return
	}

	if rt, params, ok := matchStatic(h.statics, path); ok {
		h.serveStatic(w, r, path, rt, params)
		return
	}

	if h.deps.UnknownPath == UnknownPathNotFound {
		h.serveNotFound(w, r)
		return
	}
	h.spa(w, r)
}

func (h *handler) serveStatic(w http.ResponseWriter, r *http.Request, path string, rt RouteSpec, params Params) {

	if h.poison.has(path) {
		h.deps.Warn("renderx: 毒页黑名单命中 %s（TTL 内不再触发渲染，R12）", path)
		h.serveStaleOrError(w, r, path, fmt.Errorf("renderx: 页面 %s 在毒页黑名单中", path))
		return
	}
	load := func(ctx context.Context) (CacheEntry, error) {
		props, perr := propsForRoute(ctx, h.deps.Registry, rt.Path, params)
		if perr != nil {
			return CacheEntry{}, fmt.Errorf("页面 %s（pageId=%s）取数失败: %w", path, rt.PageID, perr)
		}
		ent, rerr := RenderOnce(ctx, h.deps.Renderer, rt.PageID, path, props,
			chooseLang(h.deps.Lang, h.deps.LangFor, path), h.deps.Assets, rt.Hydrate)
		if rerr != nil && errors.Is(rerr, ErrRenderTimeout) {
			// Poisoning belongs to the render itself, not to the foreground
			// path: a stale-while-revalidate background rebuild that times out
			// must land in the blacklist too, or a wedged page keeps burning a
			// render timeout every retry window.
			h.poison.add(path)
		}
		return ent, rerr
	}
	personalized := r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != ""
	_, cacheKeyErr := cacheKey(path)
	var (
		ent          CacheEntry
		hit          bool
		err          error
		cacheControl = h.deps.CacheControl
		tier         = TierRender
	)
	if personalized {
		// The shared cache is keyed by path only and assumes page props are
		// identity-independent. A request carrying session cookies or a
		// credential must not read another visitor's cached HTML nor write its
		// own personalized render into the shared layers.
		ent, err = load(r.Context())
		cacheControl = "private, no-store"
	} else if cacheKeyErr != nil {
		// A declared static route whose path cannot form a safe cache key
		// (Windows-reserved segment, whitespace, overlong path) still renders:
		// skip the cache layers rather than turning the route into a 500.
		ent, err = load(r.Context())
	} else {
		ent, hit, err = h.deps.Cache.GetOrLoadHit(r.Context(), path, load)
		if err == nil && hit {
			// An expired copy handed out while a background rebuild runs is a
			// cache hit past its TTL: report it as the stale tier.
			tier = TierCache
			if !h.deps.Cache.Fresh(ent) {
				tier = TierStale
			}
		}
	}
	if err == nil {
		h.serveHTML(w, r, path, ent.HTML, cacheControl, ent.PropsSHA256, tier)
		return
	}

	if errors.Is(err, ErrPageNotFound) {
		h.serveNotFound(w, r)
		return
	}

	if errors.Is(err, ErrRenderTimeout) {
		h.deps.Warn("renderx: 页面 %s 渲染超时，已入毒页黑名单（R12）: %v", path, err)
	}
	h.serveStaleOrError(w, r, path, err)
}

func (h *handler) serveNotFound(w http.ResponseWriter, r *http.Request) {
	if len(h.deps.NotFoundHTML) > 0 {
		doc := h.notFoundDocument(r)
		if h.deps.SPA == nil {
			writeNotFoundDocument(w, r, doc)
			return
		}
		// The SPA handler still serves the product's real static files
		// (public assets, robots.txt, favicon, icons) with their genuine
		// statuses; only an HTML shell response is replaced by the
		// pre-rendered 404 document. Never short-circuit the SPA handler
		// here: doing so 404s every asset on the public site.
		h.deps.SPA.ServeHTTP(&notFoundDocumentWriter{
			ResponseWriter: w,
			doc:            doc,
			head:           r.Method == http.MethodHead,
		}, r)
		return
	}
	w.Header().Set(HeaderTier, TierSPA)
	w.Header().Set("X-Robots-Tag", "noindex")
	if h.deps.SPA == nil {
		http.NotFound(w, r)
		return
	}
	// 404 semantics for the shell DOCUMENT only: notFoundWriter sits between
	// the shell-meta injector and the real writer, so injected meta still
	// flows through its Write. Only the HTML shell is downgraded to 404 —
	// the SPA handler also serves real static files (assets, favicon), and
	// those keep their genuine 200 (audit P0 2026-10-26: forcing 404 on
	// /assets/*.js broke hydration and styling for every page).
	h.serveSPA(&notFoundWriter{ResponseWriter: w}, r)
}

// notFoundDocument returns the pre-rendered 404 document with ExtraHead
// entries applied for this request (the same dynamic head contract as every
// other HTML response).
func (h *handler) notFoundDocument(r *http.Request) []byte {
	doc := h.deps.NotFoundHTML
	if len(doc) == 0 {
		return doc
	}
	if extra := h.prepareExtraHead(r.Context(), r.URL.Path); len(extra) > 0 {
		inject := joinHeadInjection("", extra, headKeysFromHTML(doc))
		if inject != "" {
			if injected, ok := injectHeadHTML(doc, inject); ok {
				doc = injected
			}
		}
	}
	return doc
}

func setNotFoundDocumentHeaders(w http.ResponseWriter, doc []byte) {
	w.Header().Set(HeaderTier, TierSPA)
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Length", strconv.Itoa(len(doc)))
}

func writeNotFoundDocument(w http.ResponseWriter, r *http.Request, doc []byte) {
	setNotFoundDocumentHeaders(w, doc)
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = w.Write(doc)
	}
}

// notFoundDocumentWriter replaces an HTML shell response with the
// pre-rendered 404 document while passing every non-HTML response through
// unchanged: static files (JS/CSS/images/robots.txt), redirects, and real
// non-HTML errors keep their own status, headers and body.
type notFoundDocumentWriter struct {
	http.ResponseWriter
	doc       []byte
	head      bool
	wrote     bool
	servedDoc bool
	pended    int
}

func (w *notFoundDocumentWriter) writeDocument() {
	setNotFoundDocumentHeaders(w.ResponseWriter, w.doc)
	w.wrote = true
	w.servedDoc = true
	w.ResponseWriter.WriteHeader(http.StatusNotFound)
	if !w.head {
		_, _ = w.ResponseWriter.Write(w.doc)
	}
}

func (w *notFoundDocumentWriter) WriteHeader(code int) {
	if w.wrote {
		return
	}
	if ct := w.Header().Get("Content-Type"); ct != "" || code != http.StatusOK {
		// Only a 200 HTML shell is replaced by the 404 document. Redirects
		// (3xx, including http.Redirect's HTML body) and real HTML error pages
		// keep their own status: chrome does not follow a 404's Location.
		if code == http.StatusOK && ct != "" && htmlShellCandidate(w.Header()) {
			w.writeDocument()
			return
		}
		w.wrote = true
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.pended = code
}

func (w *notFoundDocumentWriter) Write(b []byte) (int, error) {
	if w.servedDoc {
		return len(b), nil
	}
	if !w.wrote {
		if w.Header().Get("Content-Type") == "" {
			if strings.Contains(http.DetectContentType(b[:min(len(b), 512)]), "text/html") {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
			}
		}
		if htmlShellCandidate(w.Header()) {
			w.writeDocument()
			return len(b), nil
		}
		code := w.pended
		if code == 0 {
			code = http.StatusOK
		}
		w.wrote = true
		w.ResponseWriter.WriteHeader(code)
	}
	return w.ResponseWriter.Write(b)
}

// notFoundWriter downgrades an HTML shell response to 404 while passing
// every other response (static files: 200 js/css/images, redirects, real
// errors) through with its original status. The decision gates on
// Content-Type at the first status/body write — mirroring shellMetaWriter's
// htmlShellCandidate — because handlers set the header before writing; when
// no type is declared yet, the first body bytes are sniffed.
type notFoundWriter struct {
	http.ResponseWriter
	wrote  bool
	pended int // status recorded by WriteHeader, emitted at first Write
}

func (w *notFoundWriter) WriteHeader(code int) {
	if w.wrote {
		return
	}
	// Body-less statuses (redirects, 304) never reach Write: only an
	// untyped 200 — the shell case, decided by sniffing the first body
	// bytes — can afford to defer; everything else emits now.
	if ct := w.Header().Get("Content-Type"); ct != "" || code != http.StatusOK {
		w.wrote = true
		if code == http.StatusOK && ct != "" && htmlShellCandidate(w.Header()) {
			w.ResponseWriter.WriteHeader(http.StatusNotFound)
		} else {
			w.ResponseWriter.WriteHeader(code)
		}
		return
	}
	w.pended = code
}

func (w *notFoundWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		if w.Header().Get("Content-Type") == "" {
			// No declared type: sniff the first bytes the way net/http would,
			// so an untyped HTML shell still downgrades.
			if strings.Contains(http.DetectContentType(b[:min(len(b), 512)]), "text/html") {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
			}
		}
		code := w.pended
		if code == 0 {
			code = http.StatusOK
		}
		w.wrote = true
		if htmlShellCandidate(w.Header()) {
			w.ResponseWriter.WriteHeader(http.StatusNotFound)
		} else {
			w.ResponseWriter.WriteHeader(code)
		}
	}
	return w.ResponseWriter.Write(b)
}

func (h *handler) serveStaleOrError(w http.ResponseWriter, r *http.Request, path string, cause error) {
	if ent, ok := h.deps.Cache.GetStale(r.Context(), path); ok {
		h.deps.Warn("renderx: 页面 %s 渲染失败，发过期副本兜底（A6）: %v", path, cause)
		h.serveHTML(w, r, path, ent.HTML, "no-cache", ent.PropsSHA256, TierStale)
		return
	}
	h.deps.Warn("renderx: 页面 %s 渲染失败且无过期副本: %v", path, cause)
	w.Header().Set(HeaderTier, TierError)
	if errors.Is(cause, ErrPoolBusy) {
		// Nothing is wrong with the page: every engine instance stayed busy
		// past AcquireTimeout. Answer with the status that says "retry" rather
		// than a product error page.
		w.Header().Set("Retry-After", "5")
		http.Error(w, "服务繁忙，请稍后重试", http.StatusServiceUnavailable)
		return
	}
	h.deps.ErrorPage(w, r, fmt.Errorf("页面 %s 渲染失败且无过期副本: %w", path, cause))
}

func (h *handler) embedPage(path string) (html []byte, etag string, ok bool) {
	if h.deps.PrerenderFS == nil {
		return nil, "", false
	}
	// Runtime invalidation punched through to the embed layer: a tombstoned
	// path serves as a miss and falls through to cache/render, whose Delete
	// Invalidate already performed. Without this check a deleted resource kept
	// serving its embedded snapshot until the next build (zombie page,
	// X-Renderx-Tier: embed).
	if h.embedDead.has(path) {
		return nil, "", false
	}
	name, err := pageFilePath(path)
	if err != nil {
		return nil, "", false
	}
	data, err := fs.ReadFile(h.deps.PrerenderFS, name)
	if err != nil {
		return nil, "", false
	}
	etag = h.manifestETags[path]
	if etag == "" {
		sum := sha256.Sum256(data)
		etag = hex.EncodeToString(sum[:])
	}
	return data, etag, true
}

func (h *handler) buildScopedETag(fingerprint string) string {
	sum := sha256.Sum256([]byte(h.deps.BuildID + "\x00" + fingerprint))
	return hex.EncodeToString(sum[:])
}

func (h *handler) serveHTML(w http.ResponseWriter, r *http.Request, path string, html []byte, cacheControl, etag, tier string) {
	w.Header().Set(HeaderTier, tier)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", cacheControl)
	if extra := h.prepareExtraHead(r.Context(), path); len(extra) > 0 {
		inject := joinHeadInjection("", extra, headKeysFromHTML(html))
		if inject != "" {
			if injected, ok := injectHeadHTML(html, inject); ok {
				html = injected
			}
		}
	}
	if etag != "" {
		// Fingerprint the exact rendered bytes (after ExtraHead injection), not
		// the props hash: the same props can produce different HTML when the
		// component templates or injected head change, and a props-only ETag
		// would answer 304 with stale markup.
		sum := sha256.Sum256(html)
		etag = h.buildScopedETag(hex.EncodeToString(sum[:]))
		quoted := `"` + etag + `"`
		w.Header().Set("ETag", quoted)
		if notModified(r, quoted) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(html)
}

func (h *handler) spa(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(HeaderTier, spaTier(r.URL.Path))
	if h.deps.SPA == nil {
		http.NotFound(w, r)
		return
	}
	h.serveSPA(w, r)
}

// serveSPA runs the product's SPA handler on w (either the plain shell writer
// or its notFoundWriter-wrapped variant) and drains the shell-meta injector
// afterwards — a shell that never emitted </head> gets its fallback-ladder
// insertion here. ExtraHead entries for this path join the injection string.
func (h *handler) serveSPA(w http.ResponseWriter, r *http.Request) {
	extra := h.prepareExtraHead(r.Context(), r.URL.Path)
	// When a shell response will carry injected head entries (ShellMeta and/or
	// ExtraHead), an SPA handler's own conditional handling must not answer an
	// older If-None-Match / If-Modified-Since with 304 and bypass injection.
	// Non-HTML asset-shaped paths (js/css/images) keep their conditional
	// behavior untouched; explicit .html/.htm documents are page-like and need
	// the same stripping as extensionless shell routes.
	if h.hasShellInjection(extra) && (!assetLikePath(r.URL.Path) || htmlDocumentPath(r.URL.Path)) {
		r = stripConditionalHeaders(r)
	}
	sw := h.shellWriter(w, extra)
	h.deps.SPA.ServeHTTP(sw, r)
	if inj, ok := sw.(*shellMetaWriter); ok {
		inj.finish()
	}
}

// hasShellInjection reports whether the SPA shell response carries at least
// one response-time injected head entry (ShellMeta or ExtraHead).
func (h *handler) hasShellInjection(extra []headInjectionEntry) bool {
	return h.shellMeta != "" || len(extra) > 0
}

// shellWriter wraps the response writer with ShellMeta/ExtraHead injection
// when the handler has shell injection entries; otherwise it returns w
// untouched so the shell bytes (and the 404-wrapped variant) are exactly what
// deps.SPA produced.
func (h *handler) shellWriter(w http.ResponseWriter, extra []headInjectionEntry) http.ResponseWriter {
	if !h.hasShellInjection(extra) {
		return w
	}
	return newShellMetaWriter(w, h.shellMeta, h.shellMetaKeys, extra)
}

// renderShellMeta validates and serializes the ShellMeta entries once at
// construction, applying the same whitelist the head-directive channel uses
// (renderHeadEntry). A malformed entry is a wiring error and panics here —
// same "malformed options explode at construction" contract as
// RobotsHandler/SitemapHandler.
func renderShellMeta(entries []HeadEntry) string {
	if len(entries) == 0 {
		return ""
	}
	parts := make([]string, 0, len(entries))
	for _, e := range entries {
		if isCanonicalClear(e) || isJsonLdClear(e) {
			continue
		}
		s, err := renderHeadEntry(e)
		if err != nil {
			panic(fmt.Sprintf("renderx: HandlerDeps.ShellMeta 非法条目 tag=%q: %v", e.Tag, err))
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		return ""
	}
	return "\n  " + strings.Join(parts, "\n  ")
}

// shellMetaScanLimit caps how much of a shell response shellMetaWriter buffers
// while looking for the insertion point. Real SPA shells are kilobytes; a
// "shell" response still streaming after this much HTML with no </head> is
// passed through unmodified rather than buffered indefinitely.
const shellMetaScanLimit = 256 << 10

var headCloseTag = []byte("</head>")

// shellMetaWriter injects prepared meta tags into an HTML response produced by
// the product's SPA handler, whose bytes the framework does not control. It is
// deliberately narrow:
//
//   - Only responses that declare a text/html Content-Type and no
//     Content-Encoding are touched; everything else (JS/CSS/assets, a
//     self-compressed handler's byte stream) passes through byte-identical.
//   - Injection happens right before </head> (case-insensitive). Until that
//     point bytes are buffered (bounded by shellMetaScanLimit); once inserted
//     the writer streams through with zero copies.
//   - A shell with no </head> gets the fallback ladder in finish: after the
//     <head>/<html>/<!doctype> opener, in that order; a response matching none
//     of those shapes is flushed unmodified (never corrupt a body we do not
//     understand).
type shellMetaWriter struct {
	http.ResponseWriter
	base        []byte
	shellKeys   map[string]bool
	extra       []headInjectionEntry
	buf         []byte
	scanning    bool
	started     bool
	skip        bool
	scanned     int // bytes of buf already searched for </head>
	pended      int // status recorded by WriteHeader, emitted with the first body flush
	wroteHeader bool
}

func newShellMetaWriter(w http.ResponseWriter, base string, shellKeys map[string]bool, extra []headInjectionEntry) *shellMetaWriter {
	return &shellMetaWriter{
		ResponseWriter: w,
		base:           []byte(base),
		shellKeys:      shellKeys,
		extra:          extra,
		scanning:       true,
	}
}

// injectionFor composes the base ShellMeta string with ExtraHead entries that
// do not collide with head entries already present in headFragment (or with
// ShellMeta entries, which are emitted first and win collisions).
func (m *shellMetaWriter) injectionFor(headFragment []byte) []byte {
	if len(m.base) == 0 && len(m.extra) == 0 {
		return nil
	}
	var keys map[string]bool
	if len(m.extra) > 0 {
		keys = headKeysFromFragment(string(headFragment))
		if len(m.shellKeys) > 0 {
			if keys == nil {
				keys = make(map[string]bool, len(m.shellKeys))
			}
			for k := range m.shellKeys {
				keys[k] = true
			}
		}
	}
	s := joinHeadInjection(string(m.base), m.extra, keys)
	if s == "" {
		return nil
	}
	return []byte(s)
}

// WriteHeader records the status instead of forwarding it immediately: the
// injection scan must finish before the underlying writer commits headers, or
// an outer compressor (webx.Gzip) starts the response and sets
// Content-Encoding: gzip — which htmlShellCandidate would then read as "not a
// plain HTML shell" and silently skip injection. Pending status is emitted at
// the first body flush (or finish() for body-less responses).
func (m *shellMetaWriter) WriteHeader(code int) {
	if m.wroteHeader || m.pended != 0 {
		return
	}
	m.pended = code
}

func (m *shellMetaWriter) flushHeader() {
	if m.wroteHeader {
		return
	}
	m.wroteHeader = true
	if m.pended != 0 {
		m.ResponseWriter.WriteHeader(m.pended)
	}
}

// prepareInjectionHeaders drops validators/length headers that described the
// pre-injection body: keeping either would truncate the response (the injected
// bytes exceed the old Content-Length) or serve the injected HTML under the
// old ETag.
func (m *shellMetaWriter) prepareInjectionHeaders() {
	h := m.Header()
	h.Del("Content-Length")
	h.Del("ETag")
}

func (m *shellMetaWriter) Write(p []byte) (int, error) {
	if !m.started {
		m.started = true
		m.skip = !htmlShellCandidate(m.Header())
	}
	if m.skip || !m.scanning {
		m.flushHeader()
		return m.ResponseWriter.Write(p)
	}
	m.buf = append(m.buf, p...)
	// Incremental scan: only the tail that can contain a match crossing the
	// previous chunk boundary is re-examined, so many small writes do not
	// re-copy/re-scan the whole buffer (O(n²) with a chunked SPA shell).
	start := m.scanned - len(headCloseTag) + 1
	if start < 0 {
		start = 0
	}
	if i := indexFold(m.buf[start:], headCloseTag); i >= 0 {
		m.scanned = len(m.buf)
		if err := m.emit(start + i); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	m.scanned = len(m.buf)
	if len(m.buf) > shellMetaScanLimit {
		// No </head> in a quarter megabyte of HTML: give up on injection,
		// stream the buffered bytes and everything after unchanged.
		if err := m.emitPassthrough(); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	return len(p), nil
}

// emit writes the buffered bytes with the meta injected before offset split
// (the </head> match) and switches the writer to passthrough. The buffer is
// released so finish() knows insertion already happened.
func (m *shellMetaWriter) emit(split int) error {
	buf := m.buf
	m.buf = nil
	m.scanning = false
	inject := m.injectionFor(buf[:split])
	if len(inject) > 0 {
		m.prepareInjectionHeaders()
	}
	m.flushHeader()
	if err := flush(m.ResponseWriter, buf[:split]); err != nil {
		return err
	}
	if err := flush(m.ResponseWriter, inject); err != nil {
		return err
	}
	return flush(m.ResponseWriter, buf[split:])
}

func (m *shellMetaWriter) emitPassthrough() error {
	buf := m.buf
	m.buf = nil
	m.scanning = false
	m.flushHeader()
	return flush(m.ResponseWriter, buf)
}

// finish flushes whatever is still buffered when the SPA handler returns —
// either the tail of a scan that never saw </head> (fallback ladder) or
// nothing (passthrough/skip modes).
func (m *shellMetaWriter) finish() {
	if !m.scanning || m.skip || len(m.buf) == 0 {
		m.flushHeader()
		return
	}
	for _, opener := range [...][]byte{[]byte("<head"), []byte("<html"), []byte("<!doctype")} {
		i := indexFold(m.buf, opener)
		if i < 0 {
			continue
		}
		if end := bytes.IndexByte(m.buf[i:], '>'); end >= 0 {
			at := i + end + 1
			buf := m.buf
			m.buf = nil
			m.scanning = false
			inject := m.injectionFor(buf)
			if len(inject) > 0 {
				m.prepareInjectionHeaders()
			}
			m.flushHeader()
			_ = flush(m.ResponseWriter, buf[:at])
			_ = flush(m.ResponseWriter, inject)
			_ = flush(m.ResponseWriter, buf[at:])
			return
		}
	}
	// No recognizable document shape: flush verbatim rather than risk
	// corrupting a body the shell contract did not promise.
	_ = m.emitPassthrough()
}

func flush(w io.Writer, b []byte) error {
	if len(b) == 0 {
		return nil
	}
	_, err := w.Write(b)
	return err
}

// htmlShellCandidate reports whether the response headers describe an identity
// (uncompressed) HTML body — the only kind shellMetaWriter will touch.
func htmlShellCandidate(h http.Header) bool {
	if h.Get("Content-Encoding") != "" {
		return false
	}
	return strings.Contains(h.Get("Content-Type"), "text/html")
}

// indexFold is a case-insensitive bytes.Index for ASCII needles (allocation
// free: scanning the tail window on every chunk keeps chunked shells linear).
func indexFold(b, needle []byte) int {
	n := len(needle)
	if n == 0 {
		return 0
	}
	if len(b) < n {
		return -1
	}
	for i := 0; i <= len(b)-n; i++ {
		j := 0
		for ; j < n; j++ {
			c := b[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			d := needle[j]
			if d >= 'A' && d <= 'Z' {
				d += 'a' - 'A'
			}
			if c != d {
				break
			}
		}
		if j == n {
			return i
		}
	}
	return -1
}

// trimTrailingSlash strips all trailing slashes in one hop (/foo// → /foo).
// It reports false when path has no trailing slash or is the root "/" (the
// canonical slash form that must never redirect to itself).
func trimTrailingSlash(path string) (string, bool) {
	if len(path) < 2 || !strings.HasSuffix(path, "/") {
		return "", false
	}
	cleaned := strings.TrimRight(path, "/")
	if cleaned == "" {
		return "", false
	}
	return cleaned, true
}

// trailingSlashRedirect reports whether a GET/HEAD request path is a
// trailing-slash twin of a canonical page path and returns the redirect
// target (query preserved). Rules, aligned with the rest of the package
// (cacheKey rejects trailing slashes, validPattern forbids them in route
// patterns, so no layer can ever serve the slashed form):
//
//   - "/" and paths whose last segment carries a file extension are exempt —
//     the former is the canonical root, the latter are asset-shaped URLs that
//     never matched a page route anyway;
//   - dotted last segments that DO match a static route or embed snapshot are
//     real page routes (e.g. /sites/example.com) and still normalize;
//   - all trailing slashes collapse in one hop (/foo// → /foo), so the target
//     itself never triggers another redirect.
func (h *handler) trailingSlashRedirect(path, rawQuery string) (string, bool) {
	cleaned, ok := trimTrailingSlash(path)
	if !ok {
		return "", false
	}
	if assetLikePath(cleaned) && !h.hasRouteOrEmbed(cleaned) {
		return "", false
	}
	if rawQuery != "" {
		cleaned += "?" + rawQuery
	}
	return cleaned, true
}

// hasRouteOrEmbed reports whether path is served by a static route or an
// embedded prerender snapshot.
func (h *handler) hasRouteOrEmbed(path string) bool {
	if _, _, ok := matchStatic(h.statics, path); ok {
		return true
	}
	_, _, ok := h.embedPage(path)
	return ok
}

// spaTier splits SPA-fallback requests into page shells and static assets
// (last segment carries a file extension) so traffic counts can separate them.
// Heuristic boundary (same shape as frontendHandler's 404 rule): a page route
// whose last segment contains a dot (/blog/v1.2) lands in the asset bucket —
// acceptable for observation buckets; tighten here if a product grows such routes.
func spaTier(p string) string {
	if assetLikePath(p) {
		return TierAsset
	}
	return TierSPA
}

// htmlDocumentPath reports an explicit .html/.htm path (a page document that
// may carry injected head entries even though assetLikePath classifies dotted
// last segments as assets).
func htmlDocumentPath(p string) bool {
	i := strings.LastIndexByte(p, '/')
	name := strings.ToLower(p[i+1:])
	return strings.HasSuffix(name, ".html") || strings.HasSuffix(name, ".htm")
}

func staticRoutes(routes []RouteSpec) []RouteSpec {
	var out []RouteSpec
	for _, rt := range routes {
		if rt.Render == ModeStatic {
			out = append(out, rt)
		}
	}
	return out
}

func matchStatic(statics []RouteSpec, path string) (RouteSpec, Params, bool) {
	var fb RouteSpec
	var fbParams Params
	var fbScore int
	found := false
	for _, rt := range statics {
		if rt.Path == path {
			return rt, nil, true
		}
		params, ok := Match(rt.Path, path)
		if !ok || ValidateParams(params) != nil {
			continue
		}
		if score := patternScore(rt.Path); !found || score > fbScore {
			fb, fbParams, fbScore, found = rt, params, score, true
		}
	}
	return fb, fbParams, found
}

func patternScore(pattern string) int {
	score := 0
	for _, seg := range strings.Split(pattern, "/") {
		switch {
		case len(seg) > 1 && seg[0] == ':':
			score++
		case seg != "":
			score += 3
		}
	}
	return score
}

func notModified(r *http.Request, quotedETag string) bool {
	inm := r.Header.Get("If-None-Match")
	if inm == "" {
		return false
	}
	for _, cand := range strings.Split(inm, ",") {
		cand = strings.TrimPrefix(strings.TrimSpace(cand), "W/")
		if cand == quotedETag || cand == "*" {
			return true
		}
	}
	return false
}

func readManifestETags(fsys fs.FS) map[string]string {
	if fsys == nil {
		return nil
	}
	data, err := fs.ReadFile(fsys, manifestFileName)
	if err != nil {
		return nil
	}
	var m PrerenderManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil
	}
	out := make(map[string]string, len(m.Pages))
	for _, p := range m.Pages {
		out[p.Path] = p.PropsSHA256
	}
	return out
}

func defaultErrorPage(w http.ResponseWriter, r *http.Request, err error) {
	http.Error(w, "页面渲染失败", http.StatusInternalServerError)
}

const poisonMemory = 4096

type poisonList struct {
	mu   sync.Mutex
	ttl  time.Duration
	file string
	exp  map[string]time.Time
	warn func(format string, args ...any)
}

func newPoisonList(diskRoot string, ttl time.Duration, warn func(format string, args ...any)) *poisonList {
	if ttl <= 0 {
		ttl = DefaultPoisonTTL
	}
	if warn == nil {
		warn = func(string, ...any) {}
	}
	p := &poisonList{ttl: ttl, exp: map[string]time.Time{}, warn: warn}
	if diskRoot != "" {
		p.file = filepath.Join(diskRoot, poisonFileName)
		p.load()
	}
	return p
}

func (p *poisonList) has(path string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	exp, ok := p.exp[path]
	if !ok {
		return false
	}
	if !time.Now().Before(exp) {
		delete(p.exp, path)
		return false
	}
	return true
}

func (p *poisonList) add(path string) {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pruneLocked(now)
	p.exp[path] = now.Add(p.ttl)
	p.persistLocked()
}

// pruneLocked drops expired entries and caps the map, so a stream of one-off
// timeouts cannot grow both memory and the _poison.json rewrite cost forever.
func (p *poisonList) pruneLocked(now time.Time) {
	for path, deadline := range p.exp {
		if !now.Before(deadline) {
			delete(p.exp, path)
		}
	}
	if len(p.exp) < poisonMemory {
		return
	}
	type entry struct {
		path     string
		deadline time.Time
	}
	entries := make([]entry, 0, len(p.exp))
	for path, deadline := range p.exp {
		entries = append(entries, entry{path, deadline})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].deadline.Before(entries[j].deadline) })
	for _, e := range entries[:len(entries)/2] {
		delete(p.exp, e.path)
	}
}

// clear drops the in-memory blacklist (PurgeForeign regenerates the disk
// directory, so the next persist starts from a clean list instead of
// resurrecting the old entries).
func (p *poisonList) clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.exp = map[string]time.Time{}
}

func (p *poisonList) load() {
	data, err := os.ReadFile(p.file)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			p.warn("renderx: 读取毒页文件 %s 失败: %v", p.file, err)
		}
		return
	}
	var loaded map[string]time.Time
	if err := json.Unmarshal(data, &loaded); err != nil {
		p.warn("renderx: 毒页文件 %s 解析失败（忽略该文件，保留空名单）: %v", p.file, err)
		return
	}
	now := time.Now()
	for path, deadline := range loaded {
		if now.Before(deadline) {
			p.exp[path] = deadline
		}
	}
}

func (p *poisonList) persistLocked() {
	if p.file == "" {
		return
	}
	// Merge any live entries another Handler/process wrote since this list
	// last persisted: two Handlers sharing one cache root each hold their own
	// in-memory map, and a blind full overwrite would erase the other's entries.
	now := time.Now()
	if raw, err := os.ReadFile(p.file); err == nil {
		var disk map[string]time.Time
		if json.Unmarshal(raw, &disk) == nil {
			for path, deadline := range disk {
				if now.Before(deadline) {
					if _, ok := p.exp[path]; !ok {
						p.exp[path] = deadline
					}
				}
			}
			p.pruneLocked(now)
		}
	}
	data, err := json.Marshal(p.exp)
	if err != nil {
		p.warn("renderx: 序列化毒页名单失败: %v", err)
		return
	}
	if err := writeFileAtomic(p.file, data, 0o644); err != nil {
		p.warn("renderx: 写入毒页文件 %s 失败: %v", p.file, err)
	}
}

// chooseLang resolves the document language for one path. LangFor is opt-in:
// returning "" falls back to the handler-wide Lang, so existing wiring keeps
// the same bytes.
func chooseLang(base string, fn func(string) string, path string) string {
	if fn != nil {
		if v := fn(path); v != "" {
			return v
		}
	}
	return base
}
