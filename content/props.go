package content

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ValidLang is the exported language-tag predicate used at composition
// boundaries (LangFor, route params) and by tests. ValidateLang is a
// deprecated alias.
func ValidLang(s string) bool { return validLang(s) }

func cleanBase(base string) string {
	b := strings.TrimSuffix(strings.TrimSpace(base), "/")
	if b == "" {
		return "/"
	}
	return b
}

// DetailPath / IndexPath / PagePath / TagPath are the single source of URL
// shapes for one collection base path. Default-language pages stay unprefixed;
// other languages live under <base>/lang/<lang>/....
func DetailPath(base, lang, slug, defaultLang string) string {
	base = cleanBase(base)
	if lang == defaultLang {
		return base + "/" + slug
	}
	return base + "/lang/" + lang + "/" + slug
}

func IndexPath(base, lang, defaultLang string) string {
	base = cleanBase(base)
	if lang == defaultLang {
		return base
	}
	return base + "/lang/" + lang
}

func PagePath(base, lang string, n int, defaultLang string) string {
	base = cleanBase(base)
	if lang == defaultLang {
		return fmt.Sprintf("%s/page/%d", base, n)
	}
	return fmt.Sprintf("%s/lang/%s/page/%d", base, lang, n)
}

func TagPath(base, lang, tag, defaultLang string) string {
	base = cleanBase(base)
	if lang == defaultLang {
		return base + "/tag/" + tag
	}
	return base + "/lang/" + lang + "/tag/" + tag
}

func timeJSON(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

// CardJSON is the public list-card contract.
func CardJSON(c Card) map[string]any {
	tags := c.Tags
	if tags == nil {
		tags = []string{}
	}
	return map[string]any{
		"slug": c.Slug, "title": c.Title, "excerpt": c.Excerpt,
		"cover_url": c.CoverURL, "tags": tags, "lang": c.Lang,
		"published_at": timeJSON(c.PublishedAt),
	}
}

// DetailFromEntry builds the public detail projection from a stored entry and
// its already rendered/sanitized HTML.
func DetailFromEntry(e Entry, contentHTML string) Detail {
	data := e.Data
	if data == nil {
		data = map[string]any{}
	}
	tags := e.Tags
	if tags == nil {
		tags = []string{}
	}
	return Detail{
		Collection: e.Collection, Slug: e.Slug, Title: e.Title, Excerpt: e.Excerpt,
		ContentHTML: contentHTML, SeoTitle: e.SeoTitle, Keywords: e.Keywords,
		Description: e.Description, CoverURL: e.CoverURL, Tags: tags, Lang: e.Lang,
		Template: e.Template, Data: data, PublishedAt: e.PublishedAt, UpdatedAt: e.UpdatedAt,
	}
}

// DetailJSON is the public detail contract. content_html is already rendered
// and sanitized by RenderHTML; the Markdown source never leaves the admin/
// ingest surface.
func DetailJSON(d Detail) map[string]any {
	tags := d.Tags
	if tags == nil {
		tags = []string{}
	}
	data := d.Data
	if data == nil {
		data = map[string]any{}
	}
	return map[string]any{
		"collection": d.Collection, "slug": d.Slug, "title": d.Title, "excerpt": d.Excerpt,
		"content_html": d.ContentHTML, "seo_title": d.SeoTitle,
		"keywords": d.Keywords, "description": d.Description,
		"cover_url": d.CoverURL, "tags": tags, "lang": d.Lang,
		"template": d.Template, "data": data,
		"published_at": timeJSON(d.PublishedAt), "updated_at": timeJSON(&d.UpdatedAt),
	}
}

// Languages returns the collection's published language list with the default
// first. The default is always present so a fresh site still renders the
// language switch.
func Languages(ctx context.Context, pool *pgxpool.Pool, collection, defaultLang string) ([]string, error) {
	langs, err := PublishedLanguages(ctx, pool, collection)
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

// TagLanguages returns the languages that actually have published entries
// with tag, default language first when present. Unlike Languages it never
// injects defaultLang unconditionally: a tag page's language switch and
// hreflang alternates must only point at pages that exist.
func TagLanguages(ctx context.Context, pool *pgxpool.Pool, collection, tag, defaultLang string) ([]string, error) {
	langs, err := PublishedTagLanguages(ctx, pool, collection, tag)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(langs))
	for _, l := range langs {
		out = append(out, l)
	}
	if len(out) == 0 && defaultLang != "" {
		out = append(out, defaultLang)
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

// Alternates builds the published translation set as paths for hreflang. The
// caller composes absolute URLs with siteURL when needed.
func Alternates(ctx context.Context, pool *pgxpool.Pool, col Collection, translationKey, defaultLang string) ([]map[string]string, error) {
	if translationKey == "" {
		return nil, nil
	}
	tr, err := Translations(ctx, pool, col.Key, translationKey, true)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]string, 0, len(tr))
	for _, t := range tr {
		out = append(out, map[string]string{
			"lang": t.Lang,
			"url":  DetailPath(col.BasePath, t.Lang, t.Slug, defaultLang),
		})
	}
	return out, nil
}

// CollectionDisplayName mirrors the UI's collectionLabel: "product-guides"
// becomes "Product Guides", empty becomes "Content". Keeping the Go and TS
// rules identical makes the breadcrumb label match the list page heading.
func CollectionDisplayName(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return "Content"
	}
	parts := strings.FieldsFunc(key, func(r rune) bool { return r == '-' || r == '_' })
	for i, p := range parts {
		r := []rune(p)
		if len(r) > 0 {
			r[0] = unicode.ToUpper(r[0])
			parts[i] = string(r)
		}
	}
	return strings.Join(parts, " ")
}

// DetailBreadcrumbs is the public breadcrumb trail for a detail page:
// Home ("/") → collection index → the current entry. URLs are site-relative
// (the UI prepends siteURL for JSON-LD when needed) and follow the same
// language-prefixed shape as DetailPath/IndexPath.
func DetailBreadcrumbs(base, lang, collection, slug, title, defaultLang string) []map[string]string {
	return []map[string]string{
		{"name": "Home", "url": "/"},
		{"name": CollectionDisplayName(collection), "url": IndexPath(base, lang, defaultLang)},
		{"name": title, "url": DetailPath(base, lang, slug, defaultLang)},
	}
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
