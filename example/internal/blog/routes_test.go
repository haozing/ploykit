package blog

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/renderx"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordingRegistrar captures what RegisterRoutes wires, so the loaders can be
// exercised the way renderx calls them: by pattern, with path params.
type recordingRegistrar struct {
	loaders map[string]renderx.LoaderFn
	paths   map[string]renderx.PathsFn
	deps    []string
}

func newRegistrar() *recordingRegistrar {
	return &recordingRegistrar{loaders: map[string]renderx.LoaderFn{}, paths: map[string]renderx.PathsFn{}}
}

func (r *recordingRegistrar) RegisterPaths(pattern string, fn renderx.PathsFn) { r.paths[pattern] = fn }
func (r *recordingRegistrar) RegisterLoader(pattern string, fn renderx.LoaderFn) {
	r.loaders[pattern] = fn
}
func (r *recordingRegistrar) RegisterDep(page, dependsOn string) {
	r.deps = append(r.deps, page+" <- "+dependsOn)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// pathKey renders a PagePath as a stable, order-independent string.
func pathKey(p renderx.PagePath) string {
	keys := sortedKeys(p.Params)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+p.Params[k])
	}
	return strings.Join(parts, ",")
}

func pathKeys(paths []renderx.PagePath) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		out = append(out, pathKey(p))
	}
	sort.Strings(out)
	return out
}

var blogPatterns = []string{
	"/blog", "/blog/page/:n", "/blog/:slug", "/blog/tag/:tag",
	"/blog/lang/:lang", "/blog/lang/:lang/page/:n", "/blog/lang/:lang/:slug", "/blog/lang/:lang/tag/:tag",
}

func TestRegisterRoutesWiresTheEightPatterns(t *testing.T) {
	noDB := func(context.Context) (*pgxpool.Pool, error) {
		return nil, errors.New("no database")
	}
	reg := newRegistrar()
	RegisterRoutes(reg, noDB, RouteOptions{})

	// ElementsMatch is order-independent and still pins "each registered
	// exactly once".
	assert.ElementsMatch(t, blogPatterns, sortedKeys(reg.loaders))
	// The fixed index needs no enumeration; every parametrised pattern does.
	assert.ElementsMatch(t, blogPatterns[1:], sortedKeys(reg.paths))
	// Publishing a post invalidates every list shaped from article data.
	assert.Contains(t, reg.deps, "/blog <- /blog/:slug")
	assert.Contains(t, reg.deps, "/blog/lang/:lang/tag/:tag <- /blog/lang/:lang/:slug")

	// Without a database, enumeration reports the failure rather than an
	// empty site.
	for pattern, fn := range reg.paths {
		_, err := fn(context.Background())
		require.Error(t, err, pattern)
	}
	// ...and so does every loader. A list page must not degrade into a fresh
	// empty page with 200: the error is what lets renderx serve the last
	// good copy instead.
	for pattern, fn := range reg.loaders {
		_, err := fn(context.Background(), renderx.Params{"n": "2", "lang": "en", "slug": "x", "tag": "y"})
		require.Error(t, err, pattern)
	}
}

func TestLoaders(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	prefix := slugPrefix(t, pool, DefaultLang, "en")
	tag := prefix + "tag"     // two zh-CN posts: an indexable archive
	solo := prefix + "solo"   // one zh-CN post: thin, never enumerated
	tagEn := prefix + "tagen" // two en posts
	key := prefix + "tk"
	p1, p2, p3 := prefix+"p1", prefix+"p2", prefix+"p3"
	publish := func(lang, slug string, tags []string, translationKey string) {
		t.Helper()
		in := input(slug, lang)
		in.Tags = tags
		in.TranslationKey = translationKey
		require.NoError(t, ValidatePostInput(&in, lang))
		_, err := Create(ctx, pool, in, "test")
		require.NoError(t, err)
		_, err = Publish(ctx, pool, lang, slug)
		require.NoError(t, err)
	}

	publish(DefaultLang, p1, []string{tag, "testing"}, key)
	publish(DefaultLang, p2, []string{tag, "testing"}, "")
	publish(DefaultLang, p3, []string{solo, "testing"}, "")
	publish("en", p1, []string{tagEn}, key) // the en version of p1
	publish("en", prefix+"p4", []string{tagEn}, "")
	draft := input(prefix+"draft", DefaultLang)
	require.NoError(t, ValidatePostInput(&draft, DefaultLang))
	_, err := Create(ctx, pool, draft, "test")
	require.NoError(t, err)

	poolFn := func(context.Context) (*pgxpool.Pool, error) { return pool, nil }
	reg := newRegistrar()
	RegisterRoutes(reg, poolFn, RouteOptions{
		DefaultLang: DefaultLang, SiteLang: "ja", SiteURL: "https://example.com", PageSize: 2,
	})
	load := func(t *testing.T, pattern string, params renderx.Params) map[string]any {
		t.Helper()
		got, err := reg.loaders[pattern](ctx, params)
		require.NoError(t, err, pattern)
		props, ok := got.(map[string]any)
		require.True(t, ok, "loader %s must return a props map", pattern)
		return props
	}
	notFound := func(t *testing.T, pattern string, params renderx.Params) {
		t.Helper()
		_, err := reg.loaders[pattern](ctx, params)
		require.ErrorIs(t, err, renderx.ErrPageNotFound, pattern)
	}
	slugsOf := func(v any) []string {
		items, _ := v.([]map[string]any)
		out := make([]string, 0, len(items))
		for _, it := range items {
			out = append(out, it["slug"].(string))
		}
		return out
	}

	t.Run("index", func(t *testing.T) {
		props := load(t, "/blog", renderx.Params{})
		assert.Equal(t, 1, props["page"])
		assert.Equal(t, DefaultLang, props["lang"])
		assert.Equal(t, DefaultLang, props["defaultLang"])
		assert.Equal(t, "ja", props["siteLang"], "site chrome language travels in props")
		assert.Equal(t, "https://example.com", props["siteURL"])
		// New posts sort first, so the first page is this test's own.
		got := slugsOf(props["posts"])
		require.Len(t, got, 2)
		for _, slug := range got {
			assert.True(t, strings.HasPrefix(slug, prefix), slug)
		}
		total, _ := props["totalPages"].(int)
		assert.GreaterOrEqual(t, total, 2)
		langs, _ := props["languages"].([]string)
		require.NotEmpty(t, langs)
		assert.Equal(t, DefaultLang, langs[0], "the default language leads the switch")
		assert.Contains(t, langs, "en")
	})

	t.Run("paged", func(t *testing.T) {
		props := load(t, "/blog/page/:n", renderx.Params{"n": "2"})
		assert.Equal(t, 2, props["page"])
		assert.NotEmpty(t, props["posts"])
		notFound(t, "/blog/page/:n", renderx.Params{"n": "1"}) // the index is /blog
		notFound(t, "/blog/page/:n", renderx.Params{"n": "0"})
		notFound(t, "/blog/page/:n", renderx.Params{"n": "999999"})
		notFound(t, "/blog/page/:n", renderx.Params{"n": "two"})
	})

	t.Run("detail", func(t *testing.T) {
		props := load(t, "/blog/:slug", renderx.Params{"slug": p1})
		post := props["post"].(map[string]any)
		assert.Equal(t, p1, post["slug"])
		assert.Equal(t, DefaultLang, post["lang"])
		assert.Contains(t, post["content_html"], "<h2>body</h2>", "Markdown is rendered for the page")
		assert.Equal(t, DefaultLang, props["lang"])

		alternates := alternateURLs(props["alternates"])
		assert.Equal(t, map[string]string{
			DefaultLang: "/blog/" + p1,
			"en":        "/blog/lang/en/" + p1,
		}, alternates, "a translation group yields its published members")

		// A post with no translation_key carries no alternates.
		props = load(t, "/blog/:slug", renderx.Params{"slug": p2})
		assert.Empty(t, props["alternates"])

		notFound(t, "/blog/:slug", renderx.Params{"slug": prefix + "nope"})
		notFound(t, "/blog/:slug", renderx.Params{"slug": prefix + "draft"}) // drafts are not public
	})

	t.Run("tag", func(t *testing.T) {
		props := load(t, "/blog/tag/:tag", renderx.Params{"tag": tag})
		assert.Equal(t, tag, props["tag"])
		assert.Equal(t, 2, props["count"])
		assert.ElementsMatch(t, []string{p1, p2}, slugsOf(props["posts"]))
		notFound(t, "/blog/tag/:tag", renderx.Params{"tag": prefix + "none"})
		notFound(t, "/blog/tag/:tag", renderx.Params{"tag": "Bad Tag"})
		notFound(t, "/blog/tag/:tag", renderx.Params{"tag": "中文"})
	})

	t.Run("language variants", func(t *testing.T) {
		props := load(t, "/blog/lang/:lang", renderx.Params{"lang": "en"})
		assert.Equal(t, "en", props["lang"])
		assert.Equal(t, DefaultLang, props["defaultLang"])
		assert.Contains(t, slugsOf(props["posts"]), p1)

		props = load(t, "/blog/lang/:lang/:slug", renderx.Params{"lang": "en", "slug": p1})
		assert.Equal(t, "en", props["post"].(map[string]any)["lang"])
		// The same translation group, seen from the other side.
		assert.Equal(t, map[string]string{
			DefaultLang: "/blog/" + p1,
			"en":        "/blog/lang/en/" + p1,
		}, alternateURLs(props["alternates"]))

		props = load(t, "/blog/lang/:lang/tag/:tag", renderx.Params{"lang": "en", "tag": tagEn})
		assert.Equal(t, 2, props["count"])
		assert.ElementsMatch(t, []string{p1, prefix + "p4"}, slugsOf(props["posts"]))

		// The default language never lives under the prefix, and neither do
		// malformed or empty languages.
		for _, pattern := range []string{"/blog/lang/:lang", "/blog/lang/:lang/page/:n", "/blog/lang/:lang/:slug", "/blog/lang/:lang/tag/:tag"} {
			params := renderx.Params{"n": "2", "slug": p1, "tag": tag}
			for _, lang := range []string{DefaultLang, "x_y", ""} {
				params["lang"] = lang
				notFound(t, pattern, params)
			}
		}
		notFound(t, "/blog/lang/:lang/page/:n", renderx.Params{"lang": "en", "n": "999999"})
		notFound(t, "/blog/lang/:lang/page/:n", renderx.Params{"lang": "en", "n": "1"})
	})

	t.Run("paths", func(t *testing.T) {
		enumerate := func(t *testing.T, pattern string) []string {
			t.Helper()
			paths, err := reg.paths[pattern](ctx)
			require.NoError(t, err, pattern)
			return pathKeys(paths)
		}
		for _, slug := range []string{p1, p2, p3} {
			assert.Contains(t, enumerate(t, "/blog/:slug"), "slug="+slug)
		}
		tagPaths := enumerate(t, "/blog/tag/:tag")
		assert.Contains(t, tagPaths, "tag="+tag)
		assert.NotContains(t, tagPaths, "tag="+solo,
			"a tag with a single post is thin (noindex) and is never enumerated for prerender or the sitemap")
		assert.Contains(t, enumerate(t, "/blog/lang/:lang"), "lang=en")
		assert.Contains(t, enumerate(t, "/blog/lang/:lang/:slug"), "lang=en,slug="+p1)
		assert.Contains(t, enumerate(t, "/blog/lang/:lang/:slug"), "lang=en,slug="+prefix+"p4")
		assert.Contains(t, enumerate(t, "/blog/lang/:lang/tag/:tag"), "lang=en,tag="+tagEn)
		// Pagination starts at 2 and stops at the last page.
		numbers := make([]int, 0)
		for _, key := range enumerate(t, "/blog/page/:n") {
			require.True(t, strings.HasPrefix(key, "n="), key)
			n, err := strconv.Atoi(strings.TrimPrefix(key, "n="))
			require.NoError(t, err)
			numbers = append(numbers, n)
		}
		require.NotEmpty(t, numbers)
		sort.Ints(numbers)
		assert.Equal(t, 2, numbers[0], "page 1 is the index itself")
		assert.Equal(t, len(numbers)+1, numbers[len(numbers)-1], "the enumeration is dense up to the last page")
	})
}

// alternateURLs indexes a loader's alternates by language.
func alternateURLs(v any) map[string]string {
	out := map[string]string{}
	for _, a := range v.([]map[string]string) {
		out[a["lang"]] = a["url"]
	}
	return out
}
