// Package contentcfg declares the example product's content collections in one
// place so cmd/app (runtime) and cmd/render (prerender) register the same
// surface.
package contentcfg

import "github.com/haozing/ploykit/content"

const (
	// BlogKey is the collection key used by the example's demo blog.
	BlogKey = "blog"
	// BlogBasePath is the public URL prefix of the blog collection.
	BlogBasePath = "/blog"
)

// Collections returns the example's configured content collections. The blog
// collection keeps the 8 routes (/blog, /blog/page/:n, /blog/:slug,
// /blog/tag/:tag and the four /blog/lang/:lang/... variants) and 301/hreflang
// behavior the old product blog provided.
func Collections() []content.Collection {
	return []content.Collection{
		{Key: BlogKey, BasePath: BlogBasePath, PageSize: 12, Tags: true},
	}
}
