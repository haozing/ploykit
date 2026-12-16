package app

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/haozing/ploykit/content"
)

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
