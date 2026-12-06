package blog

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/platform/renderx"
)

// RouteRegistrar is the narrow registration surface shared by the runtime
// global registry and cmd/render's per-build Registry. Keeping both call sites
// on one function is the drift guard shuijing learned the hard way: a Loader
// missing at build time makes prerender emit an empty shell.
type RouteRegistrar interface {
	RegisterPaths(pattern string, fn renderx.PathsFn)
	RegisterLoader(pattern string, fn renderx.LoaderFn)
	RegisterDep(pagePattern, dependsOnPattern string)
}

// PoolFunc keeps cmd/render lazy: it opens DATABASE_URL only when a Paths/Loader
// actually runs, so a build without --warm and without a database still works.
type PoolFunc func(context.Context) (*pgxpool.Pool, error)

type RouteOptions struct {
	DefaultLang string
	// SiteLang is the language of the site chrome (SITE_LANG). Pages restore
	// <html lang> to it when leaving a translated blog page, so it must travel
	// in props rather than be inferred from the document.
	SiteLang string
	SiteURL  string
	PageSize int
}

const defaultPageSize = 12

// RegisterRoutes wires the eight public patterns:
//
//	/blog, /blog/page/:n, /blog/:slug, /blog/tag/:tag            (default lang)
//	/blog/lang/:lang, .../page/:n, .../:slug, .../tag/:tag       (other langs)
func RegisterRoutes(reg RouteRegistrar, pool PoolFunc, opts RouteOptions) {
	if opts.DefaultLang == "" {
		opts.DefaultLang = DefaultLang
	}
	if opts.SiteLang == "" {
		opts.SiteLang = opts.DefaultLang
	}
	if opts.PageSize < 1 {
		opts.PageSize = defaultPageSize
	}

	// Default language, unprefixed.
	reg.RegisterLoader("/blog", listLoader(pool, opts, opts.DefaultLang, 1))
	reg.RegisterPaths("/blog/page/:n", pagePathsFn(pool, opts, opts.DefaultLang))
	reg.RegisterLoader("/blog/page/:n", pagedLoader(pool, opts, opts.DefaultLang))
	reg.RegisterPaths("/blog/:slug", slugPathsFn(pool, opts.DefaultLang))
	reg.RegisterLoader("/blog/:slug", detailLoader(pool, opts, opts.DefaultLang))
	reg.RegisterPaths("/blog/tag/:tag", tagPathsFn(pool, opts, opts.DefaultLang))
	reg.RegisterLoader("/blog/tag/:tag", tagLoader(pool, opts, opts.DefaultLang))

	// Other languages, /blog/lang/<lang>/....
	reg.RegisterPaths("/blog/lang/:lang", languagePathsFn(pool, opts))
	reg.RegisterLoader("/blog/lang/:lang", languageListLoader(pool, opts))
	reg.RegisterPaths("/blog/lang/:lang/page/:n", languagePagePathsFn(pool, opts))
	reg.RegisterLoader("/blog/lang/:lang/page/:n", languagePagedLoader(pool, opts))
	reg.RegisterPaths("/blog/lang/:lang/:slug", languageSlugPathsFn(pool, opts))
	reg.RegisterLoader("/blog/lang/:lang/:slug", languageDetailLoader(pool, opts))
	reg.RegisterPaths("/blog/lang/:lang/tag/:tag", languageTagPathsFn(pool, opts))
	reg.RegisterLoader("/blog/lang/:lang/tag/:tag", languageTagLoader(pool, opts))

	// List/tag pages render from article data; publishing invalidates them via
	// the dependency graph (never a hand-maintained invalidation list).
	reg.RegisterDep("/", "/blog/:slug")
	reg.RegisterDep("/blog", "/blog/:slug")
	reg.RegisterDep("/blog/page/:n", "/blog/:slug")
	reg.RegisterDep("/blog/tag/:tag", "/blog/:slug")
	reg.RegisterDep("/blog/lang/:lang", "/blog/lang/:lang/:slug")
	reg.RegisterDep("/blog/lang/:lang/page/:n", "/blog/lang/:lang/:slug")
	reg.RegisterDep("/blog/lang/:lang/tag/:tag", "/blog/lang/:lang/:slug")
}

// --- Loaders --------------------------------------------------------------

func listLoader(pool PoolFunc, opts RouteOptions, lang string, fixedPage int) renderx.LoaderFn {
	return func(ctx context.Context, _ renderx.Params) (any, error) {
		return loadList(ctx, pool, opts, lang, fixedPage)
	}
}

func pagedLoader(pool PoolFunc, opts RouteOptions, lang string) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		n, err := strconv.Atoi(p["n"])
		if err != nil || n < 2 {
			return nil, fmt.Errorf("blog: page %q: %w", p["n"], renderx.ErrPageNotFound)
		}
		return loadList(ctx, pool, opts, lang, n)
	}
}

func loadList(ctx context.Context, pool PoolFunc, opts RouteOptions, lang string, page int) (any, error) {
	db, err := pool(ctx)
	if err != nil {
		return nil, err
	}
	posts, totalPages, err := ListPublishedPage(ctx, db, lang, page, opts.PageSize)
	if err != nil {
		// Never a fresh empty page with 200: an error lets renderx serve the
		// last good copy (stale tier) or a real 5xx instead.
		return nil, err
	}
	if page > 1 && (totalPages == 0 || page > totalPages) {
		return nil, fmt.Errorf("blog: page %d > total %d: %w", page, totalPages, renderx.ErrPageNotFound)
	}
	langs, err := Languages(ctx, db, opts.DefaultLang)
	if err != nil {
		langs = []string{opts.DefaultLang}
	}
	return listProps(posts, page, max(totalPages, 1), lang, opts, langs), nil
}

func listProps(posts []Summary, page, totalPages int, lang string, opts RouteOptions, langs []string) map[string]any {
	out := make([]map[string]any, 0, len(posts))
	for _, s := range posts {
		out = append(out, SummaryJSON(s))
	}
	return map[string]any{
		"posts": out, "page": page, "totalPages": totalPages,
		"lang": lang, "defaultLang": opts.DefaultLang, "siteLang": opts.SiteLang,
		"siteURL": opts.SiteURL, "languages": langs,
	}
}

func detailLoader(pool PoolFunc, opts RouteOptions, lang string) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		return loadDetail(ctx, pool, opts, lang, p["slug"])
	}
}

func languageDetailLoader(pool PoolFunc, opts RouteOptions) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		lang := p["lang"]
		if lang == opts.DefaultLang || !ValidLang(lang) {
			return nil, renderx.ErrPageNotFound
		}
		return loadDetail(ctx, pool, opts, lang, p["slug"])
	}
}

func loadDetail(ctx context.Context, pool PoolFunc, opts RouteOptions, lang, slug string) (any, error) {
	db, err := pool(ctx)
	if err != nil {
		return nil, err
	}
	p, found, err := BySlugPublished(ctx, db, lang, slug)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("blog: post %q: %w", slug, renderx.ErrPageNotFound)
	}
	contentHTML, err := RenderHTML(p.Content, p.BodyFormat)
	if err != nil {
		return nil, err
	}
	alternates, err := Alternates(ctx, db, p.TranslationKey, opts.DefaultLang)
	if err != nil {
		slog.Warn("blog alternates", "slug", slug, "err", err)
		alternates = nil
	}
	return map[string]any{
		"post": PostJSON(p, contentHTML), "ogImage": p.CoverURL,
		"siteURL": opts.SiteURL, "lang": lang, "defaultLang": opts.DefaultLang,
		"siteLang": opts.SiteLang, "alternates": alternates,
	}, nil
}

func tagLoader(pool PoolFunc, opts RouteOptions, lang string) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		return loadTag(ctx, pool, opts, lang, p["tag"])
	}
}

func languageTagLoader(pool PoolFunc, opts RouteOptions) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		lang := p["lang"]
		if lang == opts.DefaultLang || !ValidLang(lang) {
			return nil, renderx.ErrPageNotFound
		}
		return loadTag(ctx, pool, opts, lang, p["tag"])
	}
}

func loadTag(ctx context.Context, pool PoolFunc, opts RouteOptions, lang, tag string) (any, error) {
	if _, ok := TagFromPath(tag); !ok {
		return nil, renderx.ErrPageNotFound
	}
	db, err := pool(ctx)
	if err != nil {
		return nil, err
	}
	posts, total, err := ListPublishedByTag(ctx, db, lang, tag, 200)
	if err != nil {
		return nil, err
	}
	if total == 0 {
		return nil, renderx.ErrPageNotFound
	}
	out := make([]map[string]any, 0, len(posts))
	for _, s := range posts {
		out = append(out, SummaryJSON(s))
	}
	langs, err := Languages(ctx, db, opts.DefaultLang)
	if err != nil {
		langs = []string{opts.DefaultLang}
	}
	return map[string]any{
		"tag": tag, "posts": out, "count": total,
		"lang": lang, "defaultLang": opts.DefaultLang, "siteLang": opts.SiteLang,
		"siteURL": opts.SiteURL, "languages": langs,
	}, nil
}

func languageListLoader(pool PoolFunc, opts RouteOptions) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		lang := p["lang"]
		if lang == opts.DefaultLang || !ValidLang(lang) {
			return nil, renderx.ErrPageNotFound
		}
		return loadLanguageIndex(ctx, pool, opts, lang, 1)
	}
}

func languagePagedLoader(pool PoolFunc, opts RouteOptions) renderx.LoaderFn {
	return func(ctx context.Context, p renderx.Params) (any, error) {
		lang := p["lang"]
		if lang == opts.DefaultLang || !ValidLang(lang) {
			return nil, renderx.ErrPageNotFound
		}
		n, err := strconv.Atoi(p["n"])
		if err != nil || n < 2 {
			return nil, fmt.Errorf("blog: page %q: %w", p["n"], renderx.ErrPageNotFound)
		}
		return loadLanguageIndex(ctx, pool, opts, lang, n)
	}
}

func loadLanguageIndex(ctx context.Context, pool PoolFunc, opts RouteOptions, lang string, page int) (any, error) {
	db, err := pool(ctx)
	if err != nil {
		return nil, err
	}
	posts, totalPages, err := ListPublishedPage(ctx, db, lang, page, opts.PageSize)
	if err != nil {
		return nil, err
	}
	if totalPages == 0 || page > totalPages {
		return nil, renderx.ErrPageNotFound
	}
	langs, err := Languages(ctx, db, opts.DefaultLang)
	if err != nil {
		langs = []string{opts.DefaultLang}
	}
	return listProps(posts, page, totalPages, lang, opts, langs), nil
}

// --- Paths ----------------------------------------------------------------

func slugPathsFn(pool PoolFunc, lang string) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		db, err := pool(ctx)
		if err != nil {
			return nil, err
		}
		slugs, err := PublishedSlugs(ctx, db, lang)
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

func pagePathsFn(pool PoolFunc, opts RouteOptions, lang string) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		db, err := pool(ctx)
		if err != nil {
			return nil, err
		}
		_, totalPages, err := ListPublishedPage(ctx, db, lang, 1, opts.PageSize)
		if err != nil {
			return nil, err
		}
		return pageParams(totalPages, nil), nil
	}
}

func tagPathsFn(pool PoolFunc, opts RouteOptions, lang string) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		db, err := pool(ctx)
		if err != nil {
			return nil, err
		}
		tags, err := PublishedTagSlugs(ctx, db, lang, 2)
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

func languagePathsFn(pool PoolFunc, opts RouteOptions) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		db, err := pool(ctx)
		if err != nil {
			return nil, err
		}
		langs, err := nonDefaultPublishedLanguages(ctx, db, opts.DefaultLang)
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

func languagePagePathsFn(pool PoolFunc, opts RouteOptions) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		db, err := pool(ctx)
		if err != nil {
			return nil, err
		}
		langs, err := nonDefaultPublishedLanguages(ctx, db, opts.DefaultLang)
		if err != nil {
			return nil, err
		}
		out := []renderx.PagePath{}
		for _, lang := range langs {
			_, totalPages, err := ListPublishedPage(ctx, db, lang, 1, opts.PageSize)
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

func languageSlugPathsFn(pool PoolFunc, opts RouteOptions) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		db, err := pool(ctx)
		if err != nil {
			return nil, err
		}
		langs, err := nonDefaultPublishedLanguages(ctx, db, opts.DefaultLang)
		if err != nil {
			return nil, err
		}
		out := []renderx.PagePath{}
		for _, lang := range langs {
			slugs, err := PublishedSlugs(ctx, db, lang)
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

func languageTagPathsFn(pool PoolFunc, opts RouteOptions) renderx.PathsFn {
	return func(ctx context.Context) ([]renderx.PagePath, error) {
		db, err := pool(ctx)
		if err != nil {
			return nil, err
		}
		langs, err := nonDefaultPublishedLanguages(ctx, db, opts.DefaultLang)
		if err != nil {
			return nil, err
		}
		out := []renderx.PagePath{}
		for _, lang := range langs {
			tags, err := PublishedTagSlugs(ctx, db, lang, 2)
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

func nonDefaultPublishedLanguages(ctx context.Context, pool *pgxpool.Pool, defaultLang string) ([]string, error) {
	langs, err := PublishedLanguages(ctx, pool)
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
