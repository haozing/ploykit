package blog

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ValidLang is the exported form used by the composition root's LangFor.
func ValidLang(s string) bool { return validLang(s) }

// DetailPath / IndexPath / PagePath / TagPath are the single source of URL
// shapes. Default-language pages stay unprefixed; other languages live under
// /blog/lang/<lang>/....
func DetailPath(lang, slug, defaultLang string) string {
	if lang == defaultLang {
		return "/blog/" + slug
	}
	return "/blog/lang/" + lang + "/" + slug
}

func IndexPath(lang, defaultLang string) string {
	if lang == defaultLang {
		return "/blog"
	}
	return "/blog/lang/" + lang
}

func PagePath(lang string, n int, defaultLang string) string {
	if lang == defaultLang {
		return fmt.Sprintf("/blog/page/%d", n)
	}
	return fmt.Sprintf("/blog/lang/%s/page/%d", lang, n)
}

func TagPath(lang, tag, defaultLang string) string {
	if lang == defaultLang {
		return "/blog/tag/" + tag
	}
	return "/blog/lang/" + lang + "/tag/" + tag
}

func timeJSON(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

// SummaryJSON is the public list-card contract.
func SummaryJSON(s Summary) map[string]any {
	return map[string]any{
		"slug": s.Slug, "title": s.Title, "excerpt": s.Excerpt,
		"cover_url": s.CoverURL, "tags": s.Tags, "lang": s.Lang,
		"published_at": timeJSON(s.PublishedAt),
	}
}

// PostJSON is the public detail contract. content_html is already rendered and
// sanitized by RenderHTML; the Markdown source never leaves the admin surface.
func PostJSON(p Post, contentHTML string) map[string]any {
	return map[string]any{
		"slug": p.Slug, "title": p.Title, "excerpt": p.Excerpt,
		"content_html": contentHTML, "seo_title": p.SeoTitle,
		"keywords": p.Keywords, "description": p.Description,
		"cover_url": p.CoverURL, "tags": p.Tags, "lang": p.Lang,
		"published_at": timeJSON(p.PublishedAt), "updated_at": timeJSON(&p.UpdatedAt),
	}
}

// Languages returns the published language list with the default first. The
// default is always present so a fresh site still renders the language switch.
func Languages(ctx context.Context, pool *pgxpool.Pool, defaultLang string) ([]string, error) {
	langs, err := PublishedLanguages(ctx, pool)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(langs)+1)
	seen := map[string]bool{}
	if defaultLang != "" {
		out = append(out, defaultLang)
		seen[defaultLang] = true
	}
	for _, l := range langs {
		if !seen[l] {
			out = append(out, l)
			seen[l] = true
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if i == j {
			return false
		}
		if out[i] == defaultLang {
			return true
		}
		if out[j] == defaultLang {
			return false
		}
		return out[i] < out[j]
	})
	return out, nil
}

// Alternates builds the published translation set as absolute URLs for
// hreflang. SiteURL must be an absolute origin; an empty value yields relative
// paths (the caller decides whether to emit them).
func Alternates(ctx context.Context, pool *pgxpool.Pool, translationKey, defaultLang string) ([]map[string]string, error) {
	if translationKey == "" {
		return nil, nil
	}
	tr, err := Translations(ctx, pool, translationKey, true)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]string, 0, len(tr))
	for _, t := range tr {
		out = append(out, map[string]string{
			"lang": t.Lang,
			"url":  DetailPath(t.Lang, t.Slug, defaultLang),
		})
	}
	return out, nil
}

// TagFromPath protects the tag loader from path values that cannot be a tag
// (the router already gives us a single segment, but decoded values can carry
// spaces or slashes).
func TagFromPath(p string) (string, bool) {
	if !validSlug(p) {
		return "", false
	}
	return p, true
}
