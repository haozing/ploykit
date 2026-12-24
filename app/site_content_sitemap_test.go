package app

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/content"
	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/renderx"
)

func TestContentSitemapCacheTTLEnv(t *testing.T) {
	envCfg := func(v string) Config {
		return Config{Env: func(string) string { return v }}
	}
	assert.Zero(t, contentSitemapCacheTTL(Config{}))
	assert.Zero(t, contentSitemapCacheTTL(envCfg("")))
	assert.Zero(t, contentSitemapCacheTTL(envCfg("0")))
	assert.Equal(t, 30*time.Second, contentSitemapCacheTTL(envCfg("30s")))
	assert.Equal(t, 5*time.Minute, contentSitemapCacheTTL(envCfg("5m")))
	assert.Zero(t, contentSitemapCacheTTL(envCfg("-1s")))
	assert.Zero(t, contentSitemapCacheTTL(envCfg("not-a-duration")))
}

func TestContentSitemapCallbacksNilPool(t *testing.T) {
	cols := []content.Collection{{Key: "blog", BasePath: "/blog"}}
	assert.False(t, func() bool {
		_, ok := ContentSitemapLastmod(nil, "en", cols)(context.Background(), renderx.RouteSpec{}, "/blog/hello", renderx.Params{"slug": "hello"})
		return ok
	}())
	alts, err := ContentSitemapAlternatesBatch(nil, "en", cols)(context.Background(), []renderx.SitemapQuery{{Location: "/blog/hello"}})
	require.NoError(t, err)
	assert.Empty(t, alts)
	times, err := ContentSitemapLastmodBatch(nil, "en", cols)(context.Background(), []renderx.SitemapQuery{{Location: "/blog/hello"}})
	require.NoError(t, err)
	assert.Empty(t, times)
}

func TestSitemapOptionsFromHooksMapsBatchCallbacks(t *testing.T) {
	var lastmodBatchCalled, altBatchCalled bool
	hooks := RenderHooks{
		SitemapLastmodBatch: func(_ context.Context, queries []renderx.SitemapQuery) (map[string]time.Time, error) {
			lastmodBatchCalled = true
			out := make(map[string]time.Time, len(queries))
			for _, q := range queries {
				out[q.Location] = time.Unix(0, 0).UTC()
			}
			return out, nil
		},
		SitemapAlternatesBatch: func(_ context.Context, queries []renderx.SitemapQuery) (map[string][]renderx.SitemapAlternate, error) {
			altBatchCalled = true
			out := make(map[string][]renderx.SitemapAlternate, len(queries))
			for _, q := range queries {
				out[q.Location] = []renderx.SitemapAlternate{{Hreflang: "en", Href: q.Location}}
			}
			return out, nil
		},
	}
	opts := sitemapOptionsFromHooks(hooks)
	require.NotNil(t, opts.LastmodBatch)
	require.NotNil(t, opts.AlternatesBatch)
	qs := []renderx.SitemapQuery{{Location: "/blog/hello"}}
	gotTimes, err := opts.LastmodBatch(context.Background(), qs)
	require.NoError(t, err)
	assert.True(t, lastmodBatchCalled)
	assert.Len(t, gotTimes, 1)
	gotAlts, err := opts.AlternatesBatch(context.Background(), qs)
	require.NoError(t, err)
	assert.True(t, altBatchCalled)
	assert.Equal(t, []renderx.SitemapAlternate{{Hreflang: "en", Href: "/blog/hello"}}, gotAlts["/blog/hello"])
}

// TestContentSitemapBatchAgainstDB is DB-gated (TEST_DATABASE_URL): it seeds a
// collection with published entries, tags, translation groups and drafts,
// calls the batch helpers with mixed locations, and asserts the maps match the
// single-callback behavior location-for-location.
func TestContentSitemapBatchAgainstDB(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; integration test needs a database")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."))

	colKey := fmt.Sprintf("appsb%d", time.Now().UnixNano())
	base := "/" + colKey
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM content_redirect WHERE collection=$1`, colKey)
		_, _ = pool.Exec(ctx, `DELETE FROM content_entry WHERE collection=$1`, colKey)
	})
	svc := content.NewService(pool, content.Hooks{})
	create := func(slug, lang string, tags []string, trKey string, publish bool) content.Entry {
		t.Helper()
		in := content.EntryInput{
			Title: "Title " + slug, Slug: slug, Excerpt: "excerpt", Content: "## body\n",
			BodyFormat: "markdown", Lang: lang, Tags: tags, TranslationKey: trKey,
		}
		require.NoError(t, content.ValidateEntryInput(&in, "zh-CN"))
		e, err := svc.Create(ctx, colKey, in, "test")
		require.NoError(t, err)
		if publish {
			e, err = svc.Publish(ctx, colKey, e.ID)
			require.NoError(t, err)
		}
		return e
	}

	tr := "tk-" + colKey
	tr2 := "tk2-" + colKey
	zh := create("hello-zh", "zh-CN", []string{"go", "web"}, tr, true)
	zh2 := create("hello-zh-2", "zh-CN", []string{"go"}, "", true)
	en := create("hello-en", "en", []string{"go"}, tr, true)
	create("hello-fr", "fr", []string{"go"}, tr, false)
	create("solo-de", "de", []string{"web"}, "", true)
	onlyEn := create("only-en", "en", []string{"solo-tag"}, tr2, true)
	create("nur-de", "de", []string{"web"}, tr2, true)

	collections := []content.Collection{{Key: colKey, BasePath: base, PageSize: 12, Tags: true}}
	const defaultLang = "zh-CN"

	maxEn := en.UpdatedAt
	if zh2.UpdatedAt.After(maxEn) {
		maxEn = zh2.UpdatedAt
	}
	// only-en belongs to the "en" language and is newer than hello-en.
	if onlyEn.UpdatedAt.After(maxEn) {
		maxEn = onlyEn.UpdatedAt
	}
	maxGo := zh.UpdatedAt
	if zh2.UpdatedAt.After(maxGo) {
		maxGo = zh2.UpdatedAt
	}

	// --- Lastmod batch ---
	queries := []renderx.SitemapQuery{
		{Location: base + "/hello-zh", Params: renderx.Params{"slug": "hello-zh"}},
		{Location: base + "/lang/en/hello-en", Params: renderx.Params{"lang": "en", "slug": "hello-en"}},
		{Location: base + "/hello-fr", Params: renderx.Params{"slug": "hello-fr"}},
		{Location: base + "/tag/go", Params: renderx.Params{"tag": "go"}},
		{Location: base, Params: nil},
		{Location: base + "/page/2", Params: renderx.Params{"n": "2"}},
		{Location: base + "/lang/en", Params: renderx.Params{"lang": "en"}},
		{Location: "/about", Params: nil},
	}
	times, err := ContentSitemapLastmodBatch(pool, defaultLang, collections)(ctx, queries)
	require.NoError(t, err)

	got, ok := times[base+"/hello-zh"]
	require.True(t, ok)
	assert.True(t, got.Equal(zh.UpdatedAt))
	got, ok = times[base+"/lang/en/hello-en"]
	require.True(t, ok)
	assert.True(t, got.Equal(en.UpdatedAt))
	got, ok = times[base+"/hello-fr"]
	require.True(t, ok, "draft detail must be present (handled) with zero time")
	assert.True(t, got.IsZero())
	got, ok = times[base+"/tag/go"]
	require.True(t, ok)
	assert.True(t, got.Equal(maxGo), "tag go = %v, want %v", got, maxGo)
	for _, loc := range []string{base, base + "/page/2"} {
		got, ok = times[loc]
		require.True(t, ok, loc)
		assert.True(t, got.Equal(maxGo), "%s = %v, want %v", loc, got, maxGo)
	}
	got, ok = times[base+"/lang/en"]
	require.True(t, ok)
	assert.True(t, got.Equal(maxEn), "en list max = %v, want %v", got, maxEn)
	_, ok = times["/about"]
	assert.False(t, ok, "non-content location is omitted so the single seam can handle it")

	// Parity with the single callback location-for-location.
	singleLastmod := ContentSitemapLastmod(pool, defaultLang, collections)
	for _, q := range queries {
		want, wantOK := singleLastmod(ctx, q.Route, q.Location, q.Params)
		gotT, inMap := times[q.Location]
		if q.Location == "/about" {
			assert.False(t, inMap)
			assert.False(t, wantOK)
			continue
		}
		require.True(t, inMap, q.Location)
		if wantOK {
			assert.True(t, gotT.Equal(want), "%s: batch %v != single %v", q.Location, gotT, want)
		} else {
			assert.True(t, gotT.IsZero(), "%s: batch %v != single unknown", q.Location, gotT)
		}
	}

	// --- Alternates batch ---
	altQueries := []renderx.SitemapQuery{
		{Location: base + "/hello-zh", Params: renderx.Params{"slug": "hello-zh"}},
		{Location: base + "/lang/en/hello-en", Params: renderx.Params{"lang": "en", "slug": "hello-en"}},
		{Location: base + "/hello-fr", Params: renderx.Params{"slug": "hello-fr"}},
		{Location: base + "/solo-de", Params: renderx.Params{"lang": "de", "slug": "solo-de"}},
		{Location: base + "/tag/go", Params: renderx.Params{"tag": "go"}},
		{Location: base, Params: nil},
		{Location: base + "/lang/en/only-en", Params: renderx.Params{"lang": "en", "slug": "only-en"}},
		{Location: "/elsewhere/hello", Params: nil},
	}
	alts, err := ContentSitemapAlternatesBatch(pool, defaultLang, collections)(ctx, altQueries)
	require.NoError(t, err)

	wantDefault := []renderx.SitemapAlternate{
		{Hreflang: "en", Href: base + "/lang/en/hello-en"},
		{Hreflang: "zh-CN", Href: base + "/hello-zh"},
		{Hreflang: "x-default", Href: base + "/hello-zh"},
	}
	assert.Equal(t, wantDefault, alts[base+"/hello-zh"])
	assert.Equal(t, wantDefault, alts[base+"/lang/en/hello-en"])
	assert.Nil(t, alts[base+"/hello-fr"], "draft detail is handled with nil alternates")
	assert.Nil(t, alts[base+"/solo-de"], "entry without translation group has no alternates")
	assert.Nil(t, alts[base+"/tag/go"], "tag page is handled with no alternates")
	assert.Nil(t, alts[base], "list page is handled with no alternates")
	// tr2 has en + de versions, no default-language (zh-CN) version: no x-default.
	assert.Equal(t, []renderx.SitemapAlternate{
		{Hreflang: "de", Href: base + "/lang/de/nur-de"},
		{Hreflang: "en", Href: base + "/lang/en/only-en"},
	}, alts[base+"/lang/en/only-en"])
	_, ok = alts["/elsewhere/hello"]
	assert.False(t, ok, "non-content location omitted")

	// Parity with the single callback location-for-location.
	singleAlternates := ContentSitemapAlternates(pool, defaultLang, collections)
	for _, q := range altQueries {
		want := singleAlternates(q.Location)
		gotAlts, inMap := alts[q.Location]
		if q.Location == "/elsewhere/hello" {
			assert.False(t, inMap)
			assert.Nil(t, want)
			continue
		}
		require.True(t, inMap, q.Location)
		assert.Equal(t, want, gotAlts, q.Location)
	}
}
