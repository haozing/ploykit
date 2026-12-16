package content

import (
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// RedirectMiddleware resolves old content slugs to their current URL before
// the renderx handler runs. It only matches exact detail-shaped paths per
// configured collection:
//
//	<base>/<slug>
//	<base>/lang/<lang>/<slug>     (only when RouteOptions.MultiLang is true)
//
// List/tag/page paths return one or more extra segments and fall through
// untouched. The map is rebuilt on publish/unpublish/delete, so a 301 never
// points at a draft. Page 1 of a collection is canonicalized to the index
// (<base>/page/1 -> <base>, <base>/lang/<lang>/page/1 -> <base>/lang/<lang>).
func RedirectMiddleware(pool *pgxpool.Pool, opts RouteOptions, next http.Handler) http.Handler {
	if opts.DefaultLang == "" {
		opts.DefaultLang = DefaultLang
	}
	cols, err := NormalizeCollections(opts.Collections)
	if err != nil {
		cols = nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		for _, col := range cols {
			base := col.BasePath
			// Page 1 is the index; a crawler or a stale link reaching it gets the
			// canonical URL instead of a duplicate list.
			if lang, ok := pageOnePathForBase(r.URL.Path, base, opts.DefaultLang, opts.MultiLang); ok {
				if lang != opts.DefaultLang {
					// Never 301 into a language that has no public entries; let
					// renderx answer 404 for the unknown prefix.
					published, err := LangPublished(r.Context(), pool, col.Key, lang)
					if err != nil || !published {
						next.ServeHTTP(w, r)
						return
					}
				}
				target := IndexPath(base, lang, opts.DefaultLang)
				if r.URL.RawQuery != "" {
					target += "?" + r.URL.RawQuery
				}
				w.Header().Set("Cache-Control", "public, max-age=300")
				http.Redirect(w, r, target, http.StatusMovedPermanently)
				return
			}
			lang, slug, ok := redirectPathForBase(r.URL.Path, base, opts.DefaultLang, opts.MultiLang)
			if !ok {
				continue
			}
			to, found, err := LookupRedirect(r.Context(), pool, col.Key, lang, slug)
			if err != nil || !found || to == "" || to == slug {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Cache-Control", "public, max-age=300")
			// http.Redirect does not carry the query over; campaign parameters and
			// anchors-in-query belong to the destination, not to the old slug.
			target := DetailPath(base, lang, to, opts.DefaultLang)
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusMovedPermanently)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// pageOnePathForBase matches <base>/page/1 and (when multiLang is enabled)
// <base>/lang/<lang>/page/1. The default language never lives under the
// prefix; a malformed or default-language prefix is left to renderx (404),
// not redirected into a live page.
func pageOnePathForBase(path, base, defaultLang string, multiLang bool) (string, bool) {
	base = cleanBase(base)
	if path == base+"/page/1" {
		return defaultLang, true
	}
	if !multiLang {
		return "", false
	}
	prefix := base + "/lang/"
	if !strings.HasPrefix(path, prefix) {
		return "", false
	}
	parts := strings.Split(strings.TrimPrefix(path, prefix), "/")
	if len(parts) != 3 || parts[1] != "page" || parts[2] != "1" {
		return "", false
	}
	lang := parts[0]
	if lang == defaultLang || !ValidLang(lang) {
		return "", false
	}
	return lang, true
}

func redirectPathForBase(path, base, defaultLang string, multiLang bool) (lang, slug string, ok bool) {
	base = cleanBase(base)
	if multiLang {
		if prefix := base + "/lang/"; strings.HasPrefix(path, prefix) {
			rest := strings.TrimPrefix(path, prefix)
			parts := strings.Split(rest, "/")
			if len(parts) != 2 {
				return "", "", false
			}
			lang, slug = parts[0], parts[1]
			if lang == defaultLang || !ValidLang(lang) || !validSlug(slug) || slug == "page" || slug == "tag" {
				return "", "", false
			}
			return lang, slug, true
		}
	}
	if !strings.HasPrefix(path, base+"/") {
		return "", "", false
	}
	rest := strings.TrimPrefix(path, base+"/")
	if rest == "" || strings.Contains(rest, "/") {
		return "", "", false
	}
	slug = rest
	if !validSlug(slug) || slug == "page" || slug == "tag" || slug == "lang" {
		return "", "", false
	}
	return defaultLang, slug, true
}
