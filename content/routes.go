package content

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/platform/renderx"
)

// RouteRegistrar is the narrow registration surface shared by the runtime
// global registry and cmd/render's per-build Registry. Keeping both call sites
// on one function is the drift guard: a Loader missing at build time makes
// prerender emit an empty shell.
type RouteRegistrar interface {
	RegisterPaths(pattern string, fn renderx.PathsFn)
	RegisterLoader(pattern string, fn renderx.LoaderFn)
	RegisterDep(pagePattern, dependsOnPattern string)
}

// PoolFunc keeps cmd/render lazy: it opens DATABASE_URL only when a Paths/Loader
// actually runs, so a build without --warm and without a database still works.
type PoolFunc func(context.Context) (*pgxpool.Pool, error)

// RouteOptions declares the public route surface of all configured
// collections.
//
// Route accounting (audit #5 Collection.Tags clarification):
//
//	default language (always registered, 4 per collection):
//	  <base>, <base>/page/:n, <base>/:slug, <base>/tag/:tag
//	MultiLang=true adds the same 4 under <base>/lang/:lang/... (8 per collection)
//
// Tags=false changes only the tag page's render policy: the pattern is still
// registered (so the Go registry and the frontend route table reconcile
// pattern-for-pattern), but its Loader returns renderx.ErrPageNotFound and its
// Paths function returns an empty list. RouteCount counts registered patterns,
// so it never depends on Tags.
//
// The frontend route table is generated with the same formula
// (RouteCount(collections, multiLang)).
type RouteOptions struct {
	DefaultLang string
	// SiteLang is the language of the site chrome (SITE_LANG). Pages restore
	// <html lang> to it when leaving a translated content page, so it travels
	// in props rather than being inferred from the document.
	SiteLang    string
	SiteURL     string
	MultiLang   bool
	Collections []Collection
}

// RouteCount returns the number of public route patterns RegisterRoutes
// registers: 4 per collection for the default language, plus 4 more per
// collection when MultiLang is enabled. Tags=false does not change the count
// (the tag pattern stays registered and 404s at load time).
func RouteCount(collections int, multiLang bool) int {
	if collections <= 0 {
		return 0
	}
	n := collections * 4
	if multiLang {
		n *= 2
	}
	return n
}

// RegisterRoutes wires the public patterns for every configured collection.
// Each collection registers:
//
//	<base>, <base>/page/:n, <base>/:slug, <base>/tag/:tag            (default lang)
//	<base>/lang/:lang, .../page/:n, .../:slug, .../tag/:tag         (MultiLang)
//
// It returns an error for an empty/invalid collection set or a nil registrar
// so configuration mistakes surface at boot instead of as silent 404s.
func RegisterRoutes(reg RouteRegistrar, pool PoolFunc, opts RouteOptions) error {
	if reg == nil {
		return errors.New("content: RegisterRoutes requires a RouteRegistrar")
	}
	if pool == nil {
		return errors.New("content: RegisterRoutes requires a PoolFunc")
	}
	if opts.DefaultLang == "" {
		opts.DefaultLang = DefaultLang
	}
	if opts.SiteLang == "" {
		opts.SiteLang = opts.DefaultLang
	}
	cols, err := NormalizeCollections(opts.Collections)
	if err != nil {
		return err
	}
	if len(cols) == 0 {
		return errors.New("content: RouteOptions.Collections is empty")
	}
	for _, col := range cols {
		registerCollectionRoutes(reg, pool, opts, col)
	}
	return nil
}

func registerCollectionRoutes(reg RouteRegistrar, pool PoolFunc, opts RouteOptions, col Collection) {
	base := col.BasePath

	// Default language, unprefixed.
	reg.RegisterLoader(base, listLoader(pool, opts, col, opts.DefaultLang, 1))
	reg.RegisterPaths(base+"/page/:n", pagePathsFn(pool, opts, col, opts.DefaultLang))
	reg.RegisterLoader(base+"/page/:n", pagedLoader(pool, opts, col, opts.DefaultLang))
	reg.RegisterPaths(base+"/:slug", slugPathsFn(pool, col, opts.DefaultLang))
	reg.RegisterLoader(base+"/:slug", detailLoader(pool, opts, col, opts.DefaultLang))
	reg.RegisterPaths(base+"/tag/:tag", tagPathsFn(pool, opts, col, opts.DefaultLang))
	reg.RegisterLoader(base+"/tag/:tag", tagLoader(pool, opts, col, opts.DefaultLang))

	// Other languages, <base>/lang/<lang>/....
	langBase := base + "/lang/:lang"
	if opts.MultiLang {
		reg.RegisterPaths(langBase, languagePathsFn(pool, opts, col))
		reg.RegisterLoader(langBase, languageListLoader(pool, opts, col))
		reg.RegisterPaths(langBase+"/page/:n", languagePagePathsFn(pool, opts, col))
		reg.RegisterLoader(langBase+"/page/:n", languagePagedLoader(pool, opts, col))
		reg.RegisterPaths(langBase+"/:slug", languageSlugPathsFn(pool, opts, col))
		reg.RegisterLoader(langBase+"/:slug", languageDetailLoader(pool, opts, col))
		reg.RegisterPaths(langBase+"/tag/:tag", languageTagPathsFn(pool, opts, col))
		reg.RegisterLoader(langBase+"/tag/:tag", languageTagLoader(pool, opts, col))
	}

	// List/tag pages render from entry data; mutations invalidate them via the
	// dependency graph (never a hand-maintained invalidation list).
	detail := base + "/:slug"
	reg.RegisterDep("/", detail)
	reg.RegisterDep(base, detail)
	reg.RegisterDep(base+"/page/:n", detail)
	reg.RegisterDep(base+"/tag/:tag", detail)
	if opts.MultiLang {
		langDetail := langBase + "/:slug"
		reg.RegisterDep(langBase, langDetail)
		reg.RegisterDep(langBase+"/page/:n", langDetail)
		reg.RegisterDep(langBase+"/tag/:tag", langDetail)
	}
}

// --- Loaders --------------------------------------------------------------

func listLoader(pool PoolFunc, opts RouteOptions, col Collection, lang string, fixedPage int) renderx.LoaderFn {
	return func(ctx context.Context, _ renderx.Params) (any, error) {
		return loadList(ctx, pool, opts, col, lang, fixedPage)
	}
}

func pagedLoader(pool PoolFunc, opts RouteOptions, col Collection, lang string) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		n, err := strconv.Atoi(p["n"])
		if err != nil || n < 2 || n > MaxPage {
			return nil, fmt.Errorf("content: page %q: %w", p["n"], renderx.ErrPageNotFound)
		}
		return loadList(ctx, pool, opts, col, lang, n)
	}
}

func loadList(ctx context.Context, pool PoolFunc, opts RouteOptions, col Collection, lang string, page int) (any, error) {
	db, err := pool(ctx)
	if err != nil {
		return nil, err
	}
	entries, totalPages, err := ListPublishedPage(ctx, db, col.Key, lang, page, col.PageSize)
	if err != nil {
		// Never a fresh empty page with 200: an error lets renderx serve the
		// last good copy (stale tier) or a real 5xx instead.
		return nil, err
	}
	if page > 1 && (totalPages == 0 || page > totalPages) {
		return nil, fmt.Errorf("content: page %d > total %d: %w", page, totalPages, renderx.ErrPageNotFound)
	}
	langs, err := Languages(ctx, db, col.Key, opts.DefaultLang)
	if err != nil {
		langs = []string{opts.DefaultLang}
	}
	return listProps(entries, page, max(totalPages, 1), lang, opts, col, langs), nil
}

func listProps(entries []Card, page, totalPages int, lang string, opts RouteOptions, col Collection, langs []string) map[string]any {
	out := make([]map[string]any, 0, len(entries))
	for _, c := range entries {
		out = append(out, CardJSON(c))
	}
	return map[string]any{
		"collection": col.Key, "basePath": col.BasePath,
		"entries": out, "page": page, "totalPages": totalPages,
		"lang": lang, "defaultLang": opts.DefaultLang, "siteLang": opts.SiteLang,
		"siteURL": opts.SiteURL, "languages": langs, "tagsEnabled": col.Tags,
	}
}

func detailLoader(pool PoolFunc, opts RouteOptions, col Collection, lang string) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		return loadDetail(ctx, pool, opts, col, lang, p["slug"])
	}
}

func languageDetailLoader(pool PoolFunc, opts RouteOptions, col Collection) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		lang := p["lang"]
		if lang == opts.DefaultLang || !ValidLang(lang) {
			return nil, renderx.ErrPageNotFound
		}
		return loadDetail(ctx, pool, opts, col, lang, p["slug"])
	}
}

func loadDetail(ctx context.Context, pool PoolFunc, opts RouteOptions, col Collection, lang, slug string) (any, error) {
	db, err := pool(ctx)
	if err != nil {
		return nil, err
	}
	e, found, err := BySlugPublished(ctx, db, col.Key, lang, slug)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("content: entry %q: %w", slug, renderx.ErrPageNotFound)
	}
	contentHTML, err := RenderHTML(e.Content, e.BodyFormat)
	if err != nil {
		return nil, err
	}
	alternates, err := Alternates(ctx, db, col, e.TranslationKey, opts.DefaultLang)
	if err != nil {
		slog.Warn("content alternates", "collection", col.Key, "slug", slug, "err", err)
		alternates = nil
	}
	related, err := RelatedPublished(ctx, db, col.Key, lang, slug, e.Tags, MaxRelated)
	if err != nil {
		slog.Warn("content related", "collection", col.Key, "slug", slug, "err", err)
		related = nil
	}
	relatedJSON := make([]map[string]any, 0, len(related))
	for _, c := range related {
		relatedJSON = append(relatedJSON, CardJSON(c))
	}
	prev, next, err := AdjacentPublished(ctx, db, col.Key, lang, slug)
	if err != nil {
		slog.Warn("content adjacent", "collection", col.Key, "slug", slug, "err", err)
		prev, next = nil, nil
	}
	var prevJSON, nextJSON any
	if prev != nil {
		prevJSON = CardJSON(*prev)
	}
	if next != nil {
		nextJSON = CardJSON(*next)
	}
	d := DetailFromEntry(e, contentHTML)
	return map[string]any{
		"collection": col.Key, "basePath": col.BasePath, "entry": DetailJSON(d),
		// Template/data travel at the top level too (ContentEntry selects the
		// shell with props.template); list pages never carry them.
		"template": e.Template, "data": d.Data,
		"related": relatedJSON, "prev": prevJSON, "next": nextJSON,
		"breadcrumbs": DetailBreadcrumbs(col.BasePath, lang, col.Key, e.Slug, e.Title, opts.DefaultLang),
		"ogImage":     e.CoverURL,
		"siteURL":     opts.SiteURL, "lang": lang, "defaultLang": opts.DefaultLang,
		"siteLang": opts.SiteLang, "alternates": alternates, "tagsEnabled": col.Tags,
	}, nil
}

func tagLoader(pool PoolFunc, opts RouteOptions, col Collection, lang string) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		if !col.Tags {
			return nil, renderx.ErrPageNotFound
		}
		return loadTag(ctx, pool, opts, col, lang, p["tag"])
	}
}

func languageTagLoader(pool PoolFunc, opts RouteOptions, col Collection) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		if !col.Tags {
			return nil, renderx.ErrPageNotFound
		}
		lang := p["lang"]
		if lang == opts.DefaultLang || !ValidLang(lang) {
			return nil, renderx.ErrPageNotFound
		}
		return loadTag(ctx, pool, opts, col, lang, p["tag"])
	}
}

func loadTag(ctx context.Context, pool PoolFunc, opts RouteOptions, col Collection, lang, tag string) (any, error) {
	if !col.Tags {
		return nil, renderx.ErrPageNotFound
	}
	if _, ok := TagFromPath(tag); !ok {
		return nil, renderx.ErrPageNotFound
	}
	db, err := pool(ctx)
	if err != nil {
		return nil, err
	}
	entries, total, err := ListPublishedByTag(ctx, db, col.Key, lang, tag, 200)
	if err != nil {
		return nil, err
	}
	if total == 0 {
		return nil, renderx.ErrPageNotFound
	}
	out := make([]map[string]any, 0, len(entries))
	for _, c := range entries {
		out = append(out, CardJSON(c))
	}
	langs, err := TagLanguages(ctx, db, col.Key, tag, opts.DefaultLang)
	if err != nil {
		langs = []string{opts.DefaultLang}
	}
	return map[string]any{
		"collection": col.Key, "basePath": col.BasePath,
		"tag": tag, "entries": out, "count": total,
		"lang": lang, "defaultLang": opts.DefaultLang, "siteLang": opts.SiteLang,
		"siteURL": opts.SiteURL, "languages": langs, "tagsEnabled": true,
	}, nil
}

func languageListLoader(pool PoolFunc, opts RouteOptions, col Collection) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		lang := p["lang"]
		if lang == opts.DefaultLang || !ValidLang(lang) {
			return nil, renderx.ErrPageNotFound
		}
		return loadLanguageIndex(ctx, pool, opts, col, lang, 1)
	}
}

func languagePagedLoader(pool PoolFunc, opts RouteOptions, col Collection) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		lang := p["lang"]
		if lang == opts.DefaultLang || !ValidLang(lang) {
			return nil, renderx.ErrPageNotFound
		}
		n, err := strconv.Atoi(p["n"])
		if err != nil || n < 2 || n > MaxPage {
			return nil, fmt.Errorf("content: page %q: %w", p["n"], renderx.ErrPageNotFound)
		}
		return loadLanguageIndex(ctx, pool, opts, col, lang, n)
	}
}

func loadLanguageIndex(ctx context.Context, pool PoolFunc, opts RouteOptions, col Collection, lang string, page int) (any, error) {
	db, err := pool(ctx)
	if err != nil {
		return nil, err
	}
	entries, totalPages, err := ListPublishedPage(ctx, db, col.Key, lang, page, col.PageSize)
	if err != nil {
		return nil, err
	}
	if totalPages == 0 || page > totalPages {
		return nil, renderx.ErrPageNotFound
	}
	langs, err := Languages(ctx, db, col.Key, opts.DefaultLang)
	if err != nil {
		langs = []string{opts.DefaultLang}
	}
	return listProps(entries, page, totalPages, lang, opts, col, langs), nil
}

// --- Paths ----------------------------------------------------------------

func slugPathsFn(pool PoolFunc, col Collection, lang string) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		db, err := pool(ctx)
		if err != nil {
			return nil, err
		}
		slugs, err := PublishedSlugs(ctx, db, col.Key, lang)
		if err != nil {
			return nil, err
		}
		out := make([]renderx.PagePath, 0, len(slugs))
		for _, s := range slugs {
			out = append(out, renderx.PagePath{Params: renderx.Params{"slug": s}})
		}
		return out, nil
	}
}

func pagePathsFn(pool PoolFunc, opts RouteOptions, col Collection, lang string) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		db, err := pool(ctx)
		if err != nil {
			return nil, err
		}
		_, totalPages, err := ListPublishedPage(ctx, db, col.Key, lang, 1, col.PageSize)
		if err != nil {
			return nil, err
		}
		return pageParams(totalPages, nil), nil
	}
}

func tagPathsFn(pool PoolFunc, opts RouteOptions, col Collection, lang string) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		if !col.Tags {
			return []renderx.PagePath{}, nil
		}
		db, err := pool(ctx)
		if err != nil {
			return nil, err
		}
		tags, err := PublishedTagSlugs(ctx, db, col.Key, lang, 2)
		if err != nil {
			return nil, err
		}
		out := make([]renderx.PagePath, 0, len(tags))
		for _, tag := range tags {
			out = append(out, renderx.PagePath{Params: renderx.Params{"tag": tag}})
		}
		return out, nil
	}
}

func languagePathsFn(pool PoolFunc, opts RouteOptions, col Collection) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		db, err := pool(ctx)
		if err != nil {
			return nil, err
		}
		langs, err := nonDefaultPublishedLanguages(ctx, db, col.Key, opts.DefaultLang)
		if err != nil {
			return nil, err
		}
		out := make([]renderx.PagePath, 0, len(langs))
		for _, lang := range langs {
			out = append(out, renderx.PagePath{Params: renderx.Params{"lang": lang}})
		}
		return out, nil
	}
}

func languagePagePathsFn(pool PoolFunc, opts RouteOptions, col Collection) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		db, err := pool(ctx)
		if err != nil {
			return nil, err
		}
		langs, err := nonDefaultPublishedLanguages(ctx, db, col.Key, opts.DefaultLang)
		if err != nil {
			return nil, err
		}
		out := []renderx.PagePath{}
		for _, lang := range langs {
			_, totalPages, err := ListPublishedPage(ctx, db, col.Key, lang, 1, col.PageSize)
			if err != nil {
				return nil, err
			}
			for _, pp := range pageParams(totalPages, renderx.Params{"lang": lang}) {
				out = append(out, pp)
			}
		}
		return out, nil
	}
}

func languageSlugPathsFn(pool PoolFunc, opts RouteOptions, col Collection) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		db, err := pool(ctx)
		if err != nil {
			return nil, err
		}
		langs, err := nonDefaultPublishedLanguages(ctx, db, col.Key, opts.DefaultLang)
		if err != nil {
			return nil, err
		}
		out := []renderx.PagePath{}
		for _, lang := range langs {
			slugs, err := PublishedSlugs(ctx, db, col.Key, lang)
			if err != nil {
				return nil, err
			}
			for _, slug := range slugs {
				out = append(out, renderx.PagePath{Params: renderx.Params{"lang": lang, "slug": slug}})
			}
		}
		return out, nil
	}
}

func languageTagPathsFn(pool PoolFunc, opts RouteOptions, col Collection) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		if !col.Tags {
			return []renderx.PagePath{}, nil
		}
		db, err := pool(ctx)
		if err != nil {
			return nil, err
		}
		langs, err := nonDefaultPublishedLanguages(ctx, db, col.Key, opts.DefaultLang)
		if err != nil {
			return nil, err
		}
		out := []renderx.PagePath{}
		for _, lang := range langs {
			tags, err := PublishedTagSlugs(ctx, db, col.Key, lang, 2)
			if err != nil {
				return nil, err
			}
			for _, tag := range tags {
				out = append(out, renderx.PagePath{Params: renderx.Params{"lang": lang, "tag": tag}})
			}
		}
		return out, nil
	}
}

func nonDefaultPublishedLanguages(ctx context.Context, pool *pgxpool.Pool, collection, defaultLang string) ([]string, error) {
	langs, err := PublishedLanguages(ctx, pool, collection)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(langs))
	for _, lang := range langs {
		if lang != defaultLang {
			out = append(out, lang)
		}
	}
	return out, nil
}

func pageParams(totalPages int, extra renderx.Params) []renderx.PagePath {
	if totalPages < 2 {
		return nil
	}
	out := make([]renderx.PagePath, 0, totalPages-1)
	for n := 2; n <= totalPages; n++ {
		params := renderx.Params{"n": strconv.Itoa(n)}
		for k, v := range extra {
			params[k] = v
		}
		out = append(out, renderx.PagePath{Params: params})
	}
	return out
}
