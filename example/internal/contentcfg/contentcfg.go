// Package contentcfg declares the example product's content collections in one
// place so cmd/app (runtime) and cmd/render (prerender) register the same
// surface.
package contentcfg

import (
	"log/slog"
	"os"
	"strings"

	"github.com/haozing/ploykit/content"
)

const (
	// BlogKey is the collection key used by the example's demo blog.
	BlogKey = "blog"
	// BlogBasePath is the public URL prefix of the blog collection.
	BlogBasePath = "/blog"
)

// DefaultLang resolves the default content language from the process env:
// CONTENT_DEFAULT_LANG, falling back to the legacy BLOG_DEFAULT_LANG, then the
// site language. Shared by cmd/app (runtime) and cmd/render (prerender) so the
// runtime SSR <html lang> and build-time routes agree.
func DefaultLang(siteLang string) string {
	raw := strings.TrimSpace(os.Getenv("CONTENT_DEFAULT_LANG"))
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("BLOG_DEFAULT_LANG"))
	}
	if raw == "" {
		raw = siteLang
	}
	lang := content.NormalizeLang(raw)
	if !content.ValidLang(lang) {
		slog.Warn("CONTENT_DEFAULT_LANG 非法，回落到站点语言", "value", lang)
		return siteLang
	}
	return lang
}

// Collections returns the example's configured content collections. The blog
// collection keeps the 8 routes (/blog, /blog/page/:n, /blog/:slug,
// /blog/tag/:tag and the four /blog/lang/:lang/... variants) and 301/hreflang
// behavior the old product blog provided.
func Collections() []content.Collection {
	return []content.Collection{
		{Key: BlogKey, BasePath: BlogBasePath, PageSize: 12, Tags: true},
	}
}
