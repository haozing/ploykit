package main

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/app"
	"github.com/haozing/ploykit/content"
	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/webx"
)

func TestContentFeedsMountPatterns(t *testing.T) {
	mux := webx.NewMux()
	content.MountFeeds(mux,
		func(context.Context) (*pgxpool.Pool, error) {
			return nil, fmt.Errorf("no database in wiring test")
		},
		contentRouteOptions("zh-CN", "zh-CN", "https://example.com"))

	var patterns []string
	for _, r := range mux.Routes() {
		patterns = append(patterns, r.Pattern)
	}
	assert.ElementsMatch(t, []string{
		"GET /blog/feed.xml",
		"GET /blog/feed.json",
		"GET /blog/lang/{lang}/feed.xml",
		"GET /blog/lang/{lang}/feed.json",
	}, patterns)
}

func TestContentSitemapShardSizeEnv(t *testing.T) {
	assert.Equal(t, 0, contentSitemapShardSize(), "unset keeps single-file sitemap")
	t.Setenv("SITEMAP_SHARD_SIZE", "500")
	assert.Equal(t, 500, contentSitemapShardSize())
	t.Setenv("SITEMAP_SHARD_SIZE", "0")
	assert.Equal(t, 0, contentSitemapShardSize())
	t.Setenv("SITEMAP_SHARD_SIZE", "-3")
	assert.Equal(t, 0, contentSitemapShardSize())
	t.Setenv("SITEMAP_SHARD_SIZE", "abc")
	assert.Equal(t, 0, contentSitemapShardSize())
}

func TestContentSitemapAlternates(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."))

	colKey := fmt.Sprintf("cwa%d", time.Now().UnixNano())
	base := "/" + colKey
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM content_redirect WHERE collection=$1`, colKey)
		_, _ = pool.Exec(ctx, `DELETE FROM content_entry WHERE collection=$1`, colKey)
	})
	svc := content.NewService(pool, content.Hooks{})
	create := func(slug, lang, trKey string, publish bool) {
		t.Helper()
		in := content.EntryInput{
			Title: "Title " + slug, Slug: slug, Excerpt: "excerpt", Content: "## body\n",
			BodyFormat: "markdown", Lang: lang, TranslationKey: trKey, Tags: []string{},
		}
		require.NoError(t, content.ValidateEntryInput(&in, "zh-CN"))
		e, err := svc.Create(ctx, colKey, in, "test")
		require.NoError(t, err)
		if publish {
			_, err = svc.Publish(ctx, colKey, e.ID)
			require.NoError(t, err)
		}
	}

	tr := "tk-" + colKey
	create("hello-zh", "zh-CN", tr, true)
	create("hello-en", "en", tr, true)
	create("hello-fr", "fr", tr, false) // draft must be excluded from hreflang
	create("solo-de", "de", "", true)   // no translation group
	trNoDefault := "tk2-" + colKey
	create("only-en", "en", trNoDefault, true)
	create("nur-de", "de", trNoDefault, true)

	collections := []content.Collection{{Key: colKey, BasePath: base, PageSize: 12, Tags: true}}
	alts := app.ContentSitemapAlternates(pool, "zh-CN", collections)

	wantDefault := []renderx.SitemapAlternate{
		{Hreflang: "en", Href: base + "/lang/en/hello-en"},
		{Hreflang: "zh-CN", Href: base + "/hello-zh"},
		{Hreflang: "x-default", Href: base + "/hello-zh"},
	}
	assert.Equal(t, wantDefault, alts(base+"/hello-zh"))
	assert.Equal(t, wantDefault, alts(base+"/lang/en/hello-en"), "every translation lists the same published set")

	assert.Equal(t, []renderx.SitemapAlternate{
		{Hreflang: "de", Href: base + "/lang/de/nur-de"},
		{Hreflang: "en", Href: base + "/lang/en/only-en"},
	}, alts(base+"/lang/en/only-en"), "x-default only when a default-language version exists")

	assert.Nil(t, alts(base+"/lang/zh-CN/hello-zh"), "default language never lives under /lang/")
	assert.Nil(t, alts(base+"/hello-fr"), "drafts are not published alternates")
	assert.Nil(t, alts(base+"/solo-de"), "entry without a translation group has no alternates")
	assert.Nil(t, alts(base+"/tag/renderx"), "tag pages are not detail pages")
	assert.Nil(t, alts(base+"/page/2"), "paged lists are not detail pages")
	assert.Nil(t, alts(base+"/feed.xml"), "feed files are not detail pages")
	assert.Nil(t, alts("/elsewhere/hello"), "unknown collection")
}
