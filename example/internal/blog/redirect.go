package blog

import (
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// RedirectMiddleware resolves old blog slugs to their current URL before the
// renderx handler runs. It only matches exact detail-shaped paths:
//
//	/blog/<slug>
//	/blog/lang/<lang>/<slug>
//
// List/tag/page paths return one or more extra segments and fall through
// untouched. The map is rebuilt on publish/unpublish/delete, so a 301 never
// points at a draft.
func RedirectMiddleware(pool *pgxpool.Pool, defaultLang string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		// Page 1 is the index; a crawler or a stale link reaching it gets the
		// canonical URL instead of a duplicate list.
		if lang, ok := pageOnePath(r.URL.Path, defaultLang); ok {
			if lang != defaultLang {
				// Never 301 into a language that has no public posts; let
				// renderx answer 404 for the unknown prefix.
				published, err := LangPublished(r.Context(), pool, lang)
				if err != nil || !published {
					next.ServeHTTP(w, r)
					return
				}
			}
			target := IndexPath(lang, defaultLang)
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			w.Header().Set("Cache-Control", "public, max-age=300")
			http.Redirect(w, r, target, http.StatusMovedPermanently)
			return
		}
		lang, slug, ok := redirectPath(r.URL.Path, defaultLang)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		to, found, err := LookupRedirect(r.Context(), pool, lang, slug)
		if err != nil || !found || to == "" || to == slug {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=300")
		// http.Redirect does not carry the query over; campaign parameters and
		// anchors-in-query belong to the destination, not to the old slug.
		target := DetailPath(lang, to, defaultLang)
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusMovedPermanently)
	})
}

// pageOnePath matches /blog/page/1 and /blog/lang/<lang>/page/1. The default
// language never lives under the prefix; a malformed or default-language
// prefix is left to renderx (404), not redirected into a live page.
func pageOnePath(path, defaultLang string) (string, bool) {
	if path == "/blog/page/1" {
		return defaultLang, true
	}
	const prefix = "/blog/lang/"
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

func redirectPath(path, defaultLang string) (lang, slug string, ok bool) {
	if strings.HasPrefix(path, "/blog/lang/") {
		rest := strings.TrimPrefix(path, "/blog/lang/")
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
	if !strings.HasPrefix(path, "/blog/") {
		return "", "", false
	}
	rest := strings.TrimPrefix(path, "/blog/")
	if strings.Contains(rest, "/") {
		return "", "", false
	}
	slug = rest
	if !validSlug(slug) || slug == "page" || slug == "tag" || slug == "lang" {
		return "", "", false
	}
	return defaultLang, slug, true
}
