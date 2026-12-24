package app

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/haozing/ploykit/content"
)

func TestApplyContentUploadOverrides(t *testing.T) {
	cols := []content.Collection{
		{Key: "guides", BasePath: "/guides"},
		{Key: "news", BasePath: "/news"},
	}
	o := options{
		timeoutOverrides: map[string]time.Duration{"/api/content/guides/assets": 5 * time.Second},
		bodyLimitExempt:  []string{"/api/content/news/admin/assets" + bodyLimitOverrideSep + "1048576"},
	}
	applyContentUploadOverrides(&o, cols)

	assert.Equal(t, 5*time.Second, o.timeoutOverrides["/api/content/guides/assets"], "product override wins")
	assert.Equal(t, 30*time.Second, o.timeoutOverrides["/api/content/guides/admin/assets"])
	assert.Equal(t, 30*time.Second, o.timeoutOverrides["/api/content/news/assets"])

	limits := bodyLimitOverrides(o.bodyLimitExempt)
	assert.Equal(t, int64(4<<20), limits["/api/content/guides/assets"])
	assert.Equal(t, int64(4<<20), limits["/api/content/guides/admin/assets"])
	assert.Equal(t, int64(1<<20), limits["/api/content/news/admin/assets"], "product body limit wins")
	assert.Equal(t, int64(4<<20), limits["/api/content/news/assets"])
}

func TestContentDetailLocationRejectsInvalidSlugs(t *testing.T) {
	cols := []content.Collection{{Key: "guides", BasePath: "/guides"}}
	for _, loc := range []string{"/guides/feed.xml", "/guides/feed.json", "/guides/Bad.Slug", "/guides/UPPER"} {
		_, _, _, ok := ContentDetailLocation(cols, "en", loc)
		assert.False(t, ok, loc)
	}
	_, lang, slug, ok := ContentDetailLocation(cols, "en", "/guides/hello-world")
	assert.True(t, ok)
	assert.Equal(t, "en", lang)
	assert.Equal(t, "hello-world", slug)
}

func TestExportedSiteContentHelpers(t *testing.T) {
	site := SiteConfig{
		Lang:        "zh-CN",
		Collections: []content.Collection{{Key: "guides", BasePath: "/guides", Tags: true}},
	}

	// DefaultLang falls back to Lang, matching resolveSiteConfig.
	langFor := SiteLangFor(site)
	assert.Equal(t, "zh-CN", langFor("/guides"))
	assert.Equal(t, "zh-CN", langFor("/about"))
	assert.Equal(t, "fr", langFor("/guides/lang/fr/hello"))

	opts := SiteContentRouteOptions(site, "https://example.test")
	assert.Equal(t, "zh-CN", opts.DefaultLang)
	assert.Equal(t, "zh-CN", opts.SiteLang)
	assert.Equal(t, "https://example.test", opts.SiteURL)
	assert.False(t, opts.MultiLang)
	assert.Equal(t, site.Collections, opts.Collections)

	multi := site
	multi.DefaultLang = "en"
	multi.Lang = "fr"
	multi.MultiLang = true
	langFor = SiteLangFor(multi)
	assert.Equal(t, "en", langFor("/guides/hello"), "unprefixed content uses DefaultLang")
	assert.Equal(t, "fr", langFor("/about"), "non-content uses site Lang")

	opts = SiteContentRouteOptions(multi, "")
	assert.Equal(t, "en", opts.DefaultLang)
	assert.Equal(t, "fr", opts.SiteLang)
	assert.Equal(t, "", opts.SiteURL)
	assert.True(t, opts.MultiLang)
}
