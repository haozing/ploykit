package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	adminhttp "github.com/haozing/ploykit/admin/adapters/http"
	"github.com/haozing/ploykit/content"
	contentmcp "github.com/haozing/ploykit/content/adapters/mcp"
	"github.com/haozing/ploykit/platform/egressx"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/storagex"
)

// siteContentRouteOptions is the single content RouteOptions source for the
// Site profile (render hooks, feeds, redirects all derive from it).
func siteContentRouteOptions(site SiteConfig, defaultLang, siteURL string) content.RouteOptions {
	return content.RouteOptions{
		DefaultLang: defaultLang,
		SiteLang:    site.Lang,
		SiteURL:     siteURL,
		MultiLang:   site.MultiLang,
		Collections: site.Collections,
	}
}

// SiteLangFor returns the <html lang> resolver for a Site declaration's
// content collections: language-prefixed content pages use their own language,
// other content pages use the default content language, and every non-content
// page keeps the site language. It is the exported seam for build-time tools
// (cmd/render) that must mirror the runtime render hook without reimplementing
// the path rules.
func SiteLangFor(site SiteConfig) func(string) string {
	defaultLang := site.DefaultLang
	if defaultLang == "" {
		defaultLang = site.Lang
	}
	siteLang := site.Lang
	if siteLang == "" {
		siteLang = defaultLang
	}
	return contentLangFor(defaultLang, siteLang, site.Collections)
}

// SiteContentRouteOptions returns the content RouteOptions the Site profile
// registers at runtime, with siteURL as the absolute origin content links and
// feeds absolutize against. Build-time route registration (cmd/render) passes
// the validated base URL so build and runtime agree on every option.
func SiteContentRouteOptions(site SiteConfig, siteURL string) content.RouteOptions {
	if site.DefaultLang == "" {
		site.DefaultLang = site.Lang
	}
	if site.Lang == "" {
		site.Lang = site.DefaultLang
	}
	return siteContentRouteOptions(site, site.DefaultLang, siteURL)
}

// siteContentURL resolves the origin content links/feeds absolutize against:
// PUBLIC_BASE_URL when valid, else APP_URL (Config.SiteURL). Empty disables
// absolutization (relative links).
func siteContentURL(cfg Config, baseURL string) string {
	if baseURL != "" {
		return baseURL
	}
	if v, _ := ValidatedBaseURL(cfg.SiteURL); v != "" {
		return v
	}
	return ""
}

// installSiteContent wires the content domain into the Site profile: public
// render hooks, ingest/admin HTTP behind PlatformAdminGuard, feeds, /uploads
// serving and (when MCP is enabled) the content MCP tool family.
func installSiteContent(_ context.Context, a *App, cfg Config, site SiteConfig, log *slog.Logger) error {
	pool := a.pool
	baseURL, baseWarn := ValidatedBaseURL(cfg.BaseURL)
	if baseWarn != "" {
		log.Warn(baseWarn)
	}
	contentURL := siteContentURL(cfg, baseURL)
	collections := site.Collections
	defaultLang := site.DefaultLang
	idx := contentIndexNow(cfg, baseURL, log)
	allowed := contentIngestUsers(cfg)
	hooks := content.Hooks{
		OnChanged: contentOnChangedWith(log, pool, defaultLang, collections, baseURL, idx, a.goBackground),
	}

	uploadsDir := envString(cfg, "UPLOADS_DIR", "uploads")
	uploadsStore, err := storagex.NewLocal(uploadsDir)
	if err != nil {
		return fmt.Errorf("uploads store: %w", err)
	}
	applyContentUploadOverrides(&a.opts, collections)
	a.mux.Handle("GET /uploads/", storagex.ServeUploads(uploadsStore))

	content.MountIngest(a.mux, content.IngestDeps{
		Pool: pool, Uploads: uploadsStore, Auditor: a.auditor, Hooks: hooks,
		Collections: collections, DefaultLang: defaultLang, AllowedUsers: allowed,
	})
	content.MountAdmin(a.mux, content.AdminDeps{
		Pool: pool, Uploads: uploadsStore, Auditor: a.auditor, Hooks: hooks,
		Collections: collections, DefaultLang: defaultLang,
		Guard: adminhttp.PlatformAdminGuard(),
	})
	// Public RSS 2.0 / JSON Feed 1.1 endpoints, one pair per configured
	// collection and language, sharing RouteOptions with the content routes.
	content.MountFeeds(a.mux,
		func(context.Context) (*pgxpool.Pool, error) { return pool, nil },
		siteContentRouteOptions(site, defaultLang, contentURL))

	a.SetRenderHooks(RenderHooks{
		Routes: func(_ context.Context, db *pgxpool.Pool, baseURL string) error {
			return content.RegisterRoutes(packageRenderRegistrar{},
				func(context.Context) (*pgxpool.Pool, error) { return db, nil },
				siteContentRouteOptions(site, defaultLang, baseURL))
		},
		LangFor:                contentLangFor(defaultLang, site.Lang, collections),
		SitemapFilter:          siteSitemapFilter(),
		SitemapLastmod:         ContentSitemapLastmod(pool, defaultLang, collections),
		SitemapLastmodBatch:    ContentSitemapLastmodBatch(pool, defaultLang, collections),
		SitemapShardSize:       contentSitemapShardSize(cfg),
		SitemapShardPrefix:     renderx.DefaultSitemapShardPathPrefix,
		SitemapAlternates:      ContentSitemapAlternates(pool, defaultLang, collections),
		SitemapAlternatesBatch: ContentSitemapAlternatesBatch(pool, defaultLang, collections),
		SitemapCacheTTL:        contentSitemapCacheTTL(cfg),
		WrapDocument: func(next http.Handler) http.Handler {
			return content.RedirectMiddleware(pool, siteContentRouteOptions(site, defaultLang, ""), next)
		},
	})

	if cfg.MCPEnabled {
		mcpContentSvc := content.NewService(pool, hooks)
		a.MCP().OnMCP(func(s *mcp.Server) {
			contentmcp.RegisterTools(s, contentmcp.Deps{
				Service:      mcpContentSvc,
				Collections:  collections,
				DefaultLang:  defaultLang,
				Auditor:      a.auditor,
				AllowedUsers: allowed,
				SiteURL:      contentURL,
				IndexNow:     idx,
				Doctor: func(ctx context.Context) (any, error) {
					if a.doctor == nil {
						return nil, errors.New("site_doctor: doctor not configured")
					}
					return a.doctor.RunDoctor(ctx, 0), nil
				},
			})
		})
	}
	return nil
}

// siteSitemapFilter keeps the admin only static shells out of the public
// sitemap: /admin/login is noindex and disallowed by robots.txt, so listing
// it in /sitemap.xml would contradict both signals.
func siteSitemapFilter() func(renderx.RouteSpec, string, renderx.Params) bool {
	return func(_ renderx.RouteSpec, location string, _ renderx.Params) bool {
		return location != "/admin" && !strings.HasPrefix(location, "/admin/")
	}
}

// ContentLangFor is the exported form of contentLangFor for build-time tools
// and products that wire content routes outside the Site profile.
func ContentLangFor(defaultLang, siteLang string, collections []content.Collection) func(string) string {
	return contentLangFor(defaultLang, siteLang, collections)
}

// ContentCollectionForLocation picks the configured collection whose base
// path is the longest segment-prefix of location.
func ContentCollectionForLocation(collections []content.Collection, location string) (content.Collection, bool) {
	return collectionForLocation(collections, location)
}

// contentLangFor picks <html lang> per path: a language-prefixed content page
// uses its own language, an unprefixed content page uses the default content
// language, and every non-content page keeps SITE_LANG.
func contentLangFor(defaultLang, site string, collections []content.Collection) func(string) string {
	return func(path string) string {
		for _, col := range collections {
			prefix := col.BasePath + "/lang/"
			if strings.HasPrefix(path, prefix) {
				rest := strings.TrimPrefix(path, prefix)
				if i := strings.IndexByte(rest, '/'); i > 0 {
					if lang := rest[:i]; content.ValidLang(lang) {
						return lang
					}
				} else if content.ValidLang(rest) {
					return rest
				}
				return defaultLang
			}
			if path == col.BasePath || strings.HasPrefix(path, col.BasePath+"/") {
				return defaultLang
			}
		}
		return site
	}
}

// collectionForLocation picks the configured collection whose base path is the
// longest segment-prefix of location.
func collectionForLocation(collections []content.Collection, location string) (content.Collection, bool) {
	var best content.Collection
	found := false
	for _, c := range collections {
		if location != c.BasePath && !strings.HasPrefix(location, c.BasePath+"/") {
			continue
		}
		if !found || len(c.BasePath) > len(best.BasePath) {
			best, found = c, true
		}
	}
	return best, found
}

// ContentSitemapLastmod gives each content URL an honest modified timestamp.
// Query failures degrade to a plain <loc> (never a 500 sitemap). Exported so
// build-time wiring and products can reuse the same per-URL fallback seam as
// the Site profile.
func ContentSitemapLastmod(pool *pgxpool.Pool, defaultLang string, collections []content.Collection) func(context.Context, renderx.RouteSpec, string, renderx.Params) (time.Time, bool) {
	return contentSitemapLastmod(pool, defaultLang, collections)
}

func contentSitemapLastmod(pool *pgxpool.Pool, defaultLang string, collections []content.Collection) func(context.Context, renderx.RouteSpec, string, renderx.Params) (time.Time, bool) {
	return func(ctx context.Context, _ renderx.RouteSpec, location string, params renderx.Params) (time.Time, bool) {
		if pool == nil {
			return time.Time{}, false
		}
		col, ok := collectionForLocation(collections, location)
		if !ok {
			return time.Time{}, false
		}
		lang := defaultLang
		if params != nil && params["lang"] != "" {
			lang = params["lang"]
		}
		switch {
		case params != nil && params["slug"] != "":
			t, ok, err := content.EntryUpdated(ctx, pool, col.Key, lang, params["slug"])
			if err != nil {
				slog.Warn("sitemap lastmod entry", "location", location, "err", err)
				return time.Time{}, false
			}
			return t, ok
		case params != nil && params["tag"] != "":
			t, ok, err := content.TagUpdated(ctx, pool, col.Key, lang, params["tag"])
			if err != nil {
				slog.Warn("sitemap lastmod tag", "location", location, "err", err)
				return time.Time{}, false
			}
			return t, ok
		case strings.HasPrefix(location, col.BasePath+"/lang/") && params != nil && params["lang"] != "":
			t, ok, err := content.MaxPublishedUpdated(ctx, pool, col.Key, lang)
			if err != nil {
				slog.Warn("sitemap lastmod language", "location", location, "err", err)
				return time.Time{}, false
			}
			return t, ok
		case location == col.BasePath || strings.HasPrefix(location, col.BasePath+"/page/"):
			t, ok, err := content.MaxPublishedUpdated(ctx, pool, col.Key, defaultLang)
			if err != nil {
				slog.Warn("sitemap lastmod list", "location", location, "err", err)
				return time.Time{}, false
			}
			return t, ok
		}
		return time.Time{}, false
	}
}

// ContentSitemapAlternates returns hreflang alternates for content detail
// pages in /sitemap.xml. For a detail location (/<base>/<slug> or
// /<base>/lang/<lang>/<slug>) it resolves the published entry's
// translation_key and emits one alternate per published language version
// (including the page itself — hreflang sets are self-referential), plus
// x-default pointing at the default-language URL when that version exists.
// Content without a translation group, non-detail locations and lookup
// failures return nil. Exported so build-time wiring and products can reuse
// the same per-URL fallback seam as the Site profile.
func ContentSitemapAlternates(pool *pgxpool.Pool, defaultLang string, collections []content.Collection) func(location string) []renderx.SitemapAlternate {
	return func(location string) []renderx.SitemapAlternate {
		if pool == nil {
			return nil
		}
		col, lang, slug, ok := contentDetailLocation(collections, defaultLang, location)
		if !ok {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		entry, found, err := content.BySlugPublished(ctx, pool, col.Key, lang, slug)
		if err != nil {
			slog.Warn("content sitemap alternates entry", "location", location, "err", err)
			return nil
		}
		if !found || entry.TranslationKey == "" {
			return nil
		}
		trs, err := content.Translations(ctx, pool, col.Key, entry.TranslationKey, true)
		if err != nil {
			slog.Warn("content sitemap alternates translations", "location", location, "err", err)
			return nil
		}
		if len(trs) == 0 {
			return nil
		}
		out := make([]renderx.SitemapAlternate, 0, len(trs)+1)
		defaultHref := ""
		for _, t := range trs {
			href := content.DetailPath(col.BasePath, t.Lang, t.Slug, defaultLang)
			out = append(out, renderx.SitemapAlternate{Hreflang: t.Lang, Href: href})
			if t.Lang == defaultLang {
				defaultHref = href
			}
		}
		if defaultHref != "" {
			out = append(out, renderx.SitemapAlternate{Hreflang: "x-default", Href: defaultHref})
		}
		return out
	}
}

// ContentSitemapLastmodBatch is the batched form of ContentSitemapLastmod. It
// groups the requested locations by collection and language and runs one bulk
// query per group per kind (detail slugs, tags, list max), merging results
// into a map keyed by root-relative location. Every content location present
// in the result map is "handled" (zero time means no <lastmod>) so renderx
// does not fall back to per-URL queries for it; non-content locations are
// omitted so the single callback seam can handle them. Bulk query failures log
// a warning and degrade the affected locations to loc-only (never a 500
// sitemap), matching the single callback's contract. Returns nil error (the
// degradation is handled in place); the error return exists to satisfy the
// renderx batch callback contract.
func ContentSitemapLastmodBatch(pool *pgxpool.Pool, defaultLang string, collections []content.Collection) func(context.Context, []renderx.SitemapQuery) (map[string]time.Time, error) {
	return func(ctx context.Context, queries []renderx.SitemapQuery) (map[string]time.Time, error) {
		result := map[string]time.Time{}
		if pool == nil || len(queries) == 0 {
			return result, nil
		}
		type group struct {
			col     content.Collection
			lang    string
			details map[string]string // location -> slug
			tags    map[string]string // location -> tag
			lists   []string          // locations whose lastmod is the published max
		}
		groups := map[string]*group{}
		var order []string
		for _, q := range queries {
			col, lang, kind, value, ok := classifySitemapLastmod(collections, defaultLang, q.Location, q.Params)
			if !ok {
				continue
			}
			key := col.Key + "\x00" + lang
			g := groups[key]
			if g == nil {
				g = &group{col: col, lang: lang, details: map[string]string{}, tags: map[string]string{}}
				groups[key] = g
				order = append(order, key)
			}
			// Presence in the map means handled: zero time omits <lastmod>
			// without triggering a per-URL fallback query.
			result[q.Location] = time.Time{}
			switch kind {
			case "entry":
				g.details[q.Location] = value
			case "tag":
				g.tags[q.Location] = value
			case "list":
				g.lists = append(g.lists, q.Location)
			}
		}
		for _, key := range order {
			g := groups[key]
			if len(g.details) > 0 {
				slugs := make([]string, 0, len(g.details))
				for _, slug := range g.details {
					slugs = append(slugs, slug)
				}
				updated, err := content.EntriesUpdatedBulk(ctx, pool, g.col.Key, g.lang, slugs)
				if err != nil {
					slog.Warn("content sitemap lastmod batch entries", "collection", g.col.Key, "lang", g.lang, "err", err)
				} else {
					for loc, slug := range g.details {
						if t, ok := updated[slug]; ok {
							result[loc] = t
						}
					}
				}
			}
			if len(g.tags) > 0 {
				tags := make([]string, 0, len(g.tags))
				for _, tag := range g.tags {
					tags = append(tags, tag)
				}
				updated, err := content.TagsUpdatedBulk(ctx, pool, g.col.Key, g.lang, tags)
				if err != nil {
					slog.Warn("content sitemap lastmod batch tags", "collection", g.col.Key, "lang", g.lang, "err", err)
				} else {
					for loc, tag := range g.tags {
						if t, ok := updated[tag]; ok {
							result[loc] = t
						}
					}
				}
			}
			if len(g.lists) > 0 {
				t, ok, err := content.MaxPublishedUpdated(ctx, pool, g.col.Key, g.lang)
				if err != nil {
					slog.Warn("content sitemap lastmod batch list", "collection", g.col.Key, "lang", g.lang, "err", err)
				} else if ok {
					for _, loc := range g.lists {
						result[loc] = t
					}
				}
			}
		}
		return result, nil
	}
}

// classifySitemapLastmod mirrors ContentSitemapLastmod's location switch so
// the batched and single paths cannot drift on which URL gets which lookup.
func classifySitemapLastmod(collections []content.Collection, defaultLang, location string, params renderx.Params) (col content.Collection, lang, kind, value string, ok bool) {
	col, found := collectionForLocation(collections, location)
	if !found {
		return content.Collection{}, "", "", "", false
	}
	lang = defaultLang
	if params != nil && params["lang"] != "" {
		lang = params["lang"]
	}
	switch {
	case params != nil && params["slug"] != "":
		return col, lang, "entry", params["slug"], true
	case params != nil && params["tag"] != "":
		return col, lang, "tag", params["tag"], true
	case strings.HasPrefix(location, col.BasePath+"/lang/") && params != nil && params["lang"] != "":
		return col, lang, "list", "", true
	case location == col.BasePath || strings.HasPrefix(location, col.BasePath+"/page/"):
		return col, defaultLang, "list", "", true
	}
	return content.Collection{}, "", "", "", false
}

// ContentSitemapAlternatesBatch is the batched form of
// ContentSitemapAlternates. Detail queries are grouped by collection/language
// for one translation-key lookup per group, then one translations lookup per
// collection; non-detail content locations are recorded as handled (nil) so
// renderx does not fall back per URL. Every content location is present in the
// result map; non-content locations are omitted. Query failures log a warning
// and degrade the affected locations to no alternates (never a 500 sitemap).
func ContentSitemapAlternatesBatch(pool *pgxpool.Pool, defaultLang string, collections []content.Collection) func(context.Context, []renderx.SitemapQuery) (map[string][]renderx.SitemapAlternate, error) {
	return func(ctx context.Context, queries []renderx.SitemapQuery) (map[string][]renderx.SitemapAlternate, error) {
		result := map[string][]renderx.SitemapAlternate{}
		if pool == nil || len(queries) == 0 {
			return result, nil
		}
		type detailInfo struct {
			col  content.Collection
			lang string
			slug string
		}
		type detailGroup struct {
			col    content.Collection
			lang   string
			bySlug map[string][]string // slug -> locations in this group
		}
		details := map[string]detailInfo{}
		groups := map[string]*detailGroup{}
		var groupOrder []string
		for _, q := range queries {
			if _, found := collectionForLocation(collections, q.Location); !found {
				continue
			}
			// Every content location is handled by the batch (nil = no
			// alternates) so renderx never falls back to the single callback.
			result[q.Location] = nil
			col, lang, slug, ok := contentDetailLocation(collections, defaultLang, q.Location)
			if !ok {
				continue
			}
			details[q.Location] = detailInfo{col: col, lang: lang, slug: slug}
			key := col.Key + "\x00" + lang
			g := groups[key]
			if g == nil {
				g = &detailGroup{col: col, lang: lang, bySlug: map[string][]string{}}
				groups[key] = g
				groupOrder = append(groupOrder, key)
			}
			g.bySlug[slug] = append(g.bySlug[slug], q.Location)
		}
		// Translation keys grouped by collection for one TranslationsBulk per
		// collection.
		keysByCollection := map[string]map[string]struct{}{}
		locKey := map[string]string{} // location -> non-empty translation_key
		for _, gkey := range groupOrder {
			g := groups[gkey]
			slugs := make([]string, 0, len(g.bySlug))
			for slug := range g.bySlug {
				slugs = append(slugs, slug)
			}
			keyMap, err := content.EntriesTranslationKeysBulk(ctx, pool, g.col.Key, g.lang, slugs)
			if err != nil {
				slog.Warn("content sitemap alternates batch entries", "collection", g.col.Key, "lang", g.lang, "err", err)
				continue
			}
			for slug, locs := range g.bySlug {
				trKey := keyMap[slug]
				if trKey == "" {
					continue
				}
				for _, loc := range locs {
					locKey[loc] = trKey
				}
				set := keysByCollection[g.col.Key]
				if set == nil {
					set = map[string]struct{}{}
					keysByCollection[g.col.Key] = set
				}
				set[trKey] = struct{}{}
			}
		}
		translationsByCollection := map[string]map[string][]content.Translation{}
		for colKey, keySet := range keysByCollection {
			keys := make([]string, 0, len(keySet))
			for k := range keySet {
				keys = append(keys, k)
			}
			trs, err := content.TranslationsBulk(ctx, pool, colKey, keys)
			if err != nil {
				slog.Warn("content sitemap alternates batch translations", "collection", colKey, "err", err)
				continue
			}
			translationsByCollection[colKey] = trs
		}
		for loc, trKey := range locKey {
			info, ok := details[loc]
			if !ok {
				continue
			}
			trs := translationsByCollection[info.col.Key][trKey]
			if len(trs) == 0 {
				continue
			}
			out := make([]renderx.SitemapAlternate, 0, len(trs)+1)
			defaultHref := ""
			for _, t := range trs {
				href := content.DetailPath(info.col.BasePath, t.Lang, t.Slug, defaultLang)
				out = append(out, renderx.SitemapAlternate{Hreflang: t.Lang, Href: href})
				if t.Lang == defaultLang {
					defaultHref = href
				}
			}
			if defaultHref != "" {
				out = append(out, renderx.SitemapAlternate{Hreflang: "x-default", Href: defaultHref})
			}
			result[loc] = out
		}
		return result, nil
	}
}

// ContentDetailLocation parses a sitemap location into collection/lang/slug
// for content detail routes only: /<base>/<slug> (default language) or
// /<base>/lang/<lang>/<slug>. List, paged, tag and feed paths return false.
func ContentDetailLocation(collections []content.Collection, defaultLang, location string) (content.Collection, string, string, bool) {
	return contentDetailLocation(collections, defaultLang, location)
}

// contentDetailLocation parses a sitemap location into collection/lang/slug
// for content detail routes only: /<base>/<slug> (default language) or
// /<base>/lang/<lang>/<slug>. List, paged, tag and feed paths return false.
func contentDetailLocation(collections []content.Collection, defaultLang, location string) (content.Collection, string, string, bool) {
	col, ok := collectionForLocation(collections, location)
	if !ok {
		return content.Collection{}, "", "", false
	}
	rel := strings.TrimPrefix(location, col.BasePath)
	if !strings.HasPrefix(rel, "/") {
		return content.Collection{}, "", "", false
	}
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		return content.Collection{}, "", "", false
	}
	if strings.HasPrefix(rel, "lang/") {
		parts := strings.Split(strings.TrimPrefix(rel, "lang/"), "/")
		if len(parts) != 2 {
			return content.Collection{}, "", "", false
		}
		lang, slug := parts[0], parts[1]
		if !content.ValidLang(lang) || lang == defaultLang || !contentDetailSlugOK(slug) {
			return content.Collection{}, "", "", false
		}
		return col, lang, slug, true
	}
	if strings.Contains(rel, "/") || !contentDetailSlugOK(rel) {
		return content.Collection{}, "", "", false
	}
	return col, defaultLang, rel, true
}

// contentSlugRE mirrors content.validate slug shape: lowercase ASCII
// letters/digits separated by single hyphens, no dots. Feed files
// (<base>/feed.xml, feed.json) therefore never look like detail slugs.
var contentSlugRE = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

func contentDetailSlugOK(slug string) bool {
	return slug != "" && len(slug) <= 120 && contentSlugRE.MatchString(slug)
}

// applyContentUploadOverrides pairs the content asset upload routes with the
// timeout and body-limit tiers content.MountIngest/MountAdmin require (the
// routes stream a 3MiB multipart image; the 5s baseline bisects slow uploads,
// and the global body cap leaves too much headroom). Product-provided
// per-prefix values win; only missing prefixes are added.
func applyContentUploadOverrides(opts *options, collections []content.Collection) {
	if opts == nil {
		return
	}
	for _, prefix := range content.AssetUploadPrefixes(collections) {
		if opts.timeoutOverrides == nil {
			opts.timeoutOverrides = map[string]time.Duration{}
		}
		if _, ok := opts.timeoutOverrides[prefix]; !ok {
			opts.timeoutOverrides[prefix] = 30 * time.Second
		}
		if _, ok := bodyLimitOverrides(opts.bodyLimitExempt)[prefix]; !ok {
			opts.bodyLimitExempt = append(opts.bodyLimitExempt,
				prefix+bodyLimitOverrideSep+strconv.FormatInt(4<<20, 10))
		}
	}
}

// ContentSitemapCacheTTL is the exported form of contentSitemapCacheTTL for
// products wiring content render hooks outside the Site profile.
func ContentSitemapCacheTTL(cfg Config) time.Duration {
	return contentSitemapCacheTTL(cfg)
}

// contentSitemapCacheTTL reads SITEMAP_CACHE_TTL via Config.Env: empty/0 keeps
// per-request generation (zero-value behavior); a positive Go duration (30s,
// 5m) caches the shared sitemap base snapshot and materialized shard slices.
// Malformed or negative values degrade to 0 with a warning.
func contentSitemapCacheTTL(cfg Config) time.Duration {
	raw := ""
	if cfg.Env != nil {
		raw = strings.TrimSpace(cfg.Env("SITEMAP_CACHE_TTL"))
	}
	if raw == "" {
		return 0
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		slog.Warn("SITEMAP_CACHE_TTL 非法（须为非负 Go duration，如 30s/5m），按 0 处理", "value", raw)
		return 0
	}
	return d
}

// ContentSitemapShardSize is the exported form of contentSitemapShardSize for
// products wiring content render hooks outside the Site profile.
func ContentSitemapShardSize(cfg Config) int {
	return contentSitemapShardSize(cfg)
}

// contentSitemapShardSize reads SITEMAP_SHARD_SIZE via Config.Env: 0/empty
// keeps the single-file sitemap; a positive size turns /sitemap.xml into a
// sitemap index once the URL count exceeds it. Malformed/negative degrades to
// 0 with a warning.
func contentSitemapShardSize(cfg Config) int {
	raw := ""
	if cfg.Env != nil {
		raw = strings.TrimSpace(cfg.Env("SITEMAP_SHARD_SIZE"))
	}
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		slog.Warn("SITEMAP_SHARD_SIZE 非法（须为非负整数），按 0 处理", "value", raw)
		return 0
	}
	return n
}

// ContentIngestUsers is the exported form of contentIngestUsers for products
// wiring content ingest outside the Site profile.
func ContentIngestUsers(cfg Config) map[string]bool {
	return contentIngestUsers(cfg)
}

// contentIngestUsers parses the optional non-admin ingest allowlist from
// Config.Env. CONTENT_INGEST_USER_IDS is the framework-era name;
// BLOG_INGEST_USER_IDS is kept as a fallback for existing deployments.
func contentIngestUsers(cfg Config) map[string]bool {
	if cfg.Env == nil {
		return map[string]bool{}
	}
	raw := cfg.Env("CONTENT_INGEST_USER_IDS")
	if raw == "" {
		raw = cfg.Env("BLOG_INGEST_USER_IDS")
	}
	users := map[string]bool{}
	for _, id := range strings.Split(raw, ",") {
		if id = strings.TrimSpace(id); id != "" {
			users[id] = true
		}
	}
	return users
}

// ContentIndexNow is the exported form of contentIndexNow for products wiring
// content outside the Site profile.
func ContentIndexNow(cfg Config, baseURL string, log *slog.Logger) renderx.IndexNowDeps {
	return contentIndexNow(cfg, baseURL, log)
}

// contentIndexNow builds the IndexNow push dependency from Config.IndexNowKey
// (ownership file and push share one key) and the validated PUBLIC_BASE_URL
// host, with an egressx-injected outbound client (ADR 0007).
func contentIndexNow(cfg Config, baseURL string, log *slog.Logger) renderx.IndexNowDeps {
	key := strings.TrimSpace(cfg.IndexNowKey)
	var client *http.Client
	if baseURL != "" && key != "" {
		c, err := egressx.NewHTTPClient(egressx.Opts{Timeout: 30 * time.Second})
		if err != nil {
			log.Warn("content indexnow client", "err", err)
		} else {
			client = c
		}
	}
	host := ""
	if u, err := url.Parse(baseURL); err == nil {
		host = u.Host
	}
	return renderx.IndexNowDeps{Key: key, Host: host, Client: client}
}

// ContentOnChanged returns the content change hook for products wiring content
// outside the Site profile. Background IndexNow pushes use a detached
// goroutine; Site-profile wiring uses the trackable variant so shutdown can
// wait for in-flight pushes.
func ContentOnChanged(log *slog.Logger, pool *pgxpool.Pool, defaultLang string, collections []content.Collection, baseURL string, idx renderx.IndexNowDeps) func(context.Context, content.Change) {
	return contentOnChangedWith(log, pool, defaultLang, collections, baseURL, idx, func(fn func()) { go fn() })
}

func contentOnChanged(log *slog.Logger, pool *pgxpool.Pool, defaultLang string, collections []content.Collection, baseURL string, idx renderx.IndexNowDeps) func(context.Context, content.Change) {
	return ContentOnChanged(log, pool, defaultLang, collections, baseURL, idx)
}

// contentOnChangedWith invalidates renderx caches (detail, list/tag dependency
// graph, translations, old slug/tag/translation group) and pushes IndexNow on
// published changes. Draft creates/updates have no public surface and skip.
// launch runs the detached IndexNow push (the Site profile passes its tracked
// background runner).
func contentOnChangedWith(log *slog.Logger, pool *pgxpool.Pool, defaultLang string, collections []content.Collection, baseURL string, idx renderx.IndexNowDeps, launch func(func())) func(context.Context, content.Change) {
	if launch == nil {
		launch = func(fn func()) { go fn() }
	}
	return func(_ context.Context, c content.Change) {
		if c.Status != content.StatusPublished && c.Kind != content.ChangeUnpublished && c.Kind != content.ChangeDeleted {
			return
		}
		col, err := content.ResolveCollection(collections, c.Collection)
		if err != nil {
			log.Warn("content change collection", "collection", c.Collection, "err", err)
			return
		}
		bctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		invalidate := func(pattern string, params renderx.Params) {
			if err := renderx.Invalidate(bctx, pattern, params); err != nil {
				log.Warn("content invalidate", "collection", col.Key, "pattern", pattern, "err", err)
			}
		}
		invalidateEntry := func(lang, slug string) {
			if lang == defaultLang {
				invalidate(col.BasePath+"/:slug", renderx.Params{"slug": slug})
				return
			}
			invalidate(col.BasePath+"/lang/:lang/:slug", renderx.Params{"lang": lang, "slug": slug})
		}
		invalidateTag := func(lang, tag string) {
			if tag == "" {
				return
			}
			if lang == defaultLang {
				invalidate(col.BasePath+"/tag/:tag", renderx.Params{"tag": tag})
				return
			}
			invalidate(col.BasePath+"/lang/:lang/tag/:tag", renderx.Params{"lang": lang, "tag": tag})
		}

		invalidateEntry(c.Lang, c.Slug)
		if c.OldSlug != "" && c.OldSlug != c.Slug {
			invalidateEntry(c.Lang, c.OldSlug)
		}
		seenTags := map[string]bool{}
		for _, tag := range append(append([]string{}, c.Tags...), c.OldTags...) {
			if tag == "" || seenTags[tag] {
				continue
			}
			seenTags[tag] = true
			invalidateTag(c.Lang, tag)
		}
		if c.TranslationKey != "" {
			tr, err := content.Translations(bctx, pool, col.Key, c.TranslationKey, false)
			if err != nil {
				log.Warn("content translations", "key", c.TranslationKey, "err", err)
			}
			for _, t := range tr {
				if t.Lang != c.Lang || t.Slug != c.Slug {
					invalidateEntry(t.Lang, t.Slug)
				}
			}
		}
		// A rename or a regrouping changes the old hreflang set as well.
		if c.OldTranslationKey != "" && c.OldTranslationKey != c.TranslationKey {
			tr, err := content.Translations(bctx, pool, col.Key, c.OldTranslationKey, false)
			if err != nil {
				log.Warn("content old translations", "key", c.OldTranslationKey, "err", err)
			}
			for _, t := range tr {
				invalidateEntry(t.Lang, t.Slug)
			}
		}

		if c.Status == content.StatusPublished && idx.Client != nil && baseURL != "" {
			u, err := url.Parse(baseURL)
			if err != nil {
				return
			}
			seen := map[string]bool{}
			urls := make([]string, 0, 4+len(c.Tags))
			add := func(path string) {
				if path == "" || seen[path] {
					return
				}
				seen[path] = true
				urls = append(urls, baseURL+path)
			}
			add(content.DetailPath(col.BasePath, c.Lang, c.Slug, defaultLang))
			if c.OldSlug != "" {
				add(content.DetailPath(col.BasePath, c.Lang, c.OldSlug, defaultLang))
			}
			add(content.IndexPath(col.BasePath, c.Lang, defaultLang))
			for _, tag := range c.Tags {
				add(content.TagPath(col.BasePath, c.Lang, tag, defaultLang))
			}
			if c.TranslationKey != "" {
				tr, err := content.Translations(bctx, pool, col.Key, c.TranslationKey, true)
				if err != nil {
					log.Warn("content indexnow translations", "key", c.TranslationKey, "err", err)
				}
				for _, t := range tr {
					add(content.DetailPath(col.BasePath, t.Lang, t.Slug, defaultLang))
				}
			}
			launch(func() {
				ictx, icancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer icancel()
				if err := renderx.IndexNow(ictx, renderx.IndexNowDeps{Key: idx.Key, Host: u.Host, Client: idx.Client}, urls); err != nil {
					log.Warn("content indexnow", "err", err)
				}
			})
		}
	}
}
