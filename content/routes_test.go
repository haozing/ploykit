package content

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/renderx"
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

func noDB(context.Context) (*pgxpool.Pool, error) {
	return nil, errors.New("no database")
}

func TestRouteCountFormula(t *testing.T) {
	assert.Equal(t, 0, RouteCount(0, false))
	assert.Equal(t, 0, RouteCount(-1, true))
	assert.Equal(t, 4, RouteCount(1, false))
	assert.Equal(t, 8, RouteCount(1, true))
	assert.Equal(t, 8, RouteCount(2, false))
	assert.Equal(t, 16, RouteCount(2, true))
	assert.Equal(t, 24, RouteCount(3, true))
}

func TestRegisterRoutesWiresTheEightPatterns(t *testing.T) {
	reg := newRegistrar()
	opts := RouteOptions{
		MultiLang:   true,
		Collections: []Collection{{Key: "blog", BasePath: "/blog", PageSize: 2, Tags: true}},
	}
	require.NoError(t, RegisterRoutes(reg, noDB, opts))

	// ElementsMatch is order-independent and still pins "each registered
	// exactly once".
	assert.ElementsMatch(t, blogPatterns, sortedKeys(reg.loaders))
	// The fixed index needs no enumeration; every parametrised pattern does.
	assert.ElementsMatch(t, blogPatterns[1:], sortedKeys(reg.paths))
	assert.Equal(t, RouteCount(1, true), len(reg.loaders))
	// Publishing an entry invalidates every list shaped from entry data.
	assert.Contains(t, reg.deps, "/blog <- /blog/:slug")
	assert.Contains(t, reg.deps, "/blog/lang/:lang/tag/:tag <- /blog/lang/:lang/:slug")
	assert.Contains(t, reg.deps, "/ <- /blog/:slug")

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

func TestRegisterRoutesMultiCollectionAndTagsDisabled(t *testing.T) {
	reg := newRegistrar()
	opts := RouteOptions{
		MultiLang: false,
		Collections: []Collection{
			{Key: "guides", BasePath: "/guides", PageSize: 2, Tags: true},
			{Key: "notes", BasePath: "/notes", PageSize: 2, Tags: false},
		},
	}
	require.NoError(t, RegisterRoutes(reg, noDB, opts))

	wantLoaders := []string{
		"/guides", "/guides/page/:n", "/guides/:slug", "/guides/tag/:tag",
		"/notes", "/notes/page/:n", "/notes/:slug", "/notes/tag/:tag",
	}
	assert.ElementsMatch(t, wantLoaders, sortedKeys(reg.loaders))
	wantPaths := []string{
		"/guides/page/:n", "/guides/:slug", "/guides/tag/:tag",
		"/notes/page/:n", "/notes/:slug", "/notes/tag/:tag",
	}
	assert.ElementsMatch(t, wantPaths, sortedKeys(reg.paths))
	assert.Equal(t, RouteCount(2, false), len(reg.loaders))
	assert.NotContains(t, reg.loaders, "/guides/lang/:lang")
	assert.Contains(t, reg.deps, "/guides <- /guides/:slug")
	assert.Contains(t, reg.deps, "/notes <- /notes/:slug")

	// Tags=false: the tag pattern stays registered, the Loader always 404s
	// and Paths returns an empty list — no database needed for either.
	_, err := reg.loaders["/notes/tag/:tag"](context.Background(), renderx.Params{"tag": "shared"})
	require.ErrorIs(t, err, renderx.ErrPageNotFound)
	paths, err := reg.paths["/notes/tag/:tag"](context.Background())
	require.NoError(t, err)
	assert.Empty(t, paths)

	// Tags=true keeps the DB-backed behavior (no DB -> real error, not 404).
	_, err = reg.loaders["/guides/tag/:tag"](context.Background(), renderx.Params{"tag": "shared"})
	require.Error(t, err)
	assert.False(t, errors.Is(err, renderx.ErrPageNotFound))
	_, err = reg.paths["/guides/tag/:tag"](context.Background())
	require.Error(t, err)

	// MultiLang=true adds the same four patterns per collection.
	regLang := newRegistrar()
	opts.MultiLang = true
	require.NoError(t, RegisterRoutes(regLang, noDB, opts))
	assert.Equal(t, RouteCount(2, true), len(regLang.loaders))
	for _, pattern := range []string{
		"/guides/lang/:lang", "/guides/lang/:lang/page/:n", "/guides/lang/:lang/:slug", "/guides/lang/:lang/tag/:tag",
		"/notes/lang/:lang", "/notes/lang/:lang/page/:n", "/notes/lang/:lang/:slug", "/notes/lang/:lang/tag/:tag",
	} {
		assert.Contains(t, regLang.loaders, pattern)
		assert.Contains(t, regLang.paths, pattern)
	}
}

func TestPagedLoadersRejectHugePageBeforeQuerying(t *testing.T) {
	reg := newRegistrar()
	require.NoError(t, RegisterRoutes(reg, noDB, RouteOptions{
		MultiLang:   true,
		Collections: []Collection{{Key: "blog", BasePath: "/blog", PageSize: 2, Tags: true}},
	}))
	for _, pattern := range []string{"/blog/page/:n", "/blog/lang/:lang/page/:n"} {
		_, err := reg.loaders[pattern](context.Background(), renderx.Params{
			"n": "9223372036854775807", "lang": "en",
		})
		require.ErrorIs(t, err, renderx.ErrPageNotFound, pattern)
	}
}

func TestRegisterRoutesErrors(t *testing.T) {
	reg := newRegistrar()
	require.Error(t, RegisterRoutes(nil, noDB, RouteOptions{Collections: []Collection{{Key: "a"}}}))
	require.Error(t, RegisterRoutes(reg, nil, RouteOptions{Collections: []Collection{{Key: "a"}}}))
	require.Error(t, RegisterRoutes(reg, noDB, RouteOptions{}))
	require.Error(t, RegisterRoutes(reg, noDB, RouteOptions{Collections: []Collection{{Key: "Bad Key"}}}))
	require.Error(t, RegisterRoutes(reg, noDB, RouteOptions{Collections: []Collection{
		{Key: "a", BasePath: "/same"}, {Key: "b", BasePath: "/same"},
	}}))
	require.Error(t, RegisterRoutes(reg, noDB, RouteOptions{Collections: []Collection{
		{Key: "a", BasePath: "/a"}, {Key: "a", BasePath: "/b"},
	}}))
}

func TestLoaders(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	prefix := col + "-"
	tag := prefix + "tag"     // two zh-CN entries: an indexable archive
	solo := prefix + "solo"   // one zh-CN entry: thin, never enumerated
	tagEn := prefix + "tagen" // two en entries
	key := prefix + "tk"
	p1, p2, p3 := prefix+"p1", prefix+"p2", prefix+"p3"

	publish := func(lang, slug string, tags []string, translationKey, template string, data map[string]any) {
		t.Helper()
		in := entryInput(slug, lang)
		in.Tags = tags
		in.TranslationKey = translationKey
		in.Template = template
		in.Data = data
		e := createEntry(t, svc, col, in)
		publishEntry(t, svc, col, e.ID)
	}

	publish(DefaultLang, p1, []string{tag, "testing"}, key, "comparison", map[string]any{"k": "v"})
	publish(DefaultLang, p2, []string{tag, "testing"}, "", "", nil)
	publish(DefaultLang, p3, []string{solo, "testing"}, "", "", nil)
	publish("en", p1, []string{tagEn}, key, "", nil) // the en version of p1
	publish("en", prefix+"p4", []string{tagEn}, "", "", nil)
	_ = createEntry(t, svc, col, entryInput(prefix+"draft", DefaultLang))

	poolFn := func(context.Context) (*pgxpool.Pool, error) { return pool, nil }
	reg := newRegistrar()
	require.NoError(t, RegisterRoutes(reg, poolFn, RouteOptions{
		DefaultLang: DefaultLang, SiteLang: "ja", SiteURL: "https://example.com",
		MultiLang:   true,
		Collections: []Collection{{Key: col, BasePath: "/blog", PageSize: 2, Tags: true}},
	}))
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
	entrySlugsOf := func(v any) []string {
		items, _ := v.([]map[string]any)
		out := make([]string, 0, len(items))
		for _, it := range items {
			out = append(out, it["slug"].(string))
		}
		return out
	}

	t.Run("index", func(t *testing.T) {
		props := load(t, "/blog", renderx.Params{})
		assert.Equal(t, col, props["collection"])
		assert.Equal(t, "/blog", props["basePath"])
		assert.Equal(t, 1, props["page"])
		assert.Equal(t, DefaultLang, props["lang"])
		assert.Equal(t, DefaultLang, props["defaultLang"])
		assert.Equal(t, "ja", props["siteLang"], "site chrome language travels in props")
		assert.Equal(t, "https://example.com", props["siteURL"])
		// New entries sort first, so the first page is this test's own.
		got := entrySlugsOf(props["entries"])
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
		assert.NotEmpty(t, props["entries"])
		notFound(t, "/blog/page/:n", renderx.Params{"n": "1"}) // the index is /blog
		notFound(t, "/blog/page/:n", renderx.Params{"n": "0"})
		notFound(t, "/blog/page/:n", renderx.Params{"n": "999999"})
		notFound(t, "/blog/page/:n", renderx.Params{"n": "two"})
	})

	t.Run("detail", func(t *testing.T) {
		props := load(t, "/blog/:slug", renderx.Params{"slug": p1})
		entry := props["entry"].(map[string]any)
		assert.Equal(t, "/blog", props["basePath"])
		assert.Equal(t, p1, entry["slug"])
		assert.Equal(t, col, entry["collection"])
		assert.Equal(t, DefaultLang, entry["lang"])
		assert.Contains(t, entry["content_html"], "<h2>body</h2>", "Markdown is rendered for the page")
		assert.Equal(t, DefaultLang, props["lang"])
		assert.Equal(t, "comparison", props["template"], "template travels at the top level for ContentEntry")
		assert.Equal(t, "comparison", entry["template"])
		assert.Equal(t, map[string]any{"k": "v"}, props["data"])
		assert.Equal(t, map[string]any{"k": "v"}, entry["data"])
		assert.Contains(t, props, "related")
		assert.Contains(t, props, "prev")
		assert.Contains(t, props, "next")
		assert.Contains(t, props, "breadcrumbs")

		alternates := alternateURLs(props["alternates"])
		assert.Equal(t, map[string]string{
			DefaultLang: "/blog/" + p1,
			"en":        "/blog/lang/en/" + p1,
		}, alternates, "a translation group yields its published members")

		// An entry with no translation_key carries no alternates.
		props = load(t, "/blog/:slug", renderx.Params{"slug": p2})
		assert.Empty(t, props["alternates"])
		assert.Equal(t, DefaultTemplate, props["template"])

		notFound(t, "/blog/:slug", renderx.Params{"slug": prefix + "nope"})
		notFound(t, "/blog/:slug", renderx.Params{"slug": prefix + "draft"}) // drafts are not public
	})

	t.Run("tag", func(t *testing.T) {
		props := load(t, "/blog/tag/:tag", renderx.Params{"tag": tag})
		assert.Equal(t, col, props["collection"])
		assert.Equal(t, "/blog", props["basePath"])
		assert.Equal(t, tag, props["tag"])
		assert.Equal(t, 2, props["count"])
		assert.ElementsMatch(t, []string{p1, p2}, entrySlugsOf(props["entries"]))
		notFound(t, "/blog/tag/:tag", renderx.Params{"tag": prefix + "none"})
		notFound(t, "/blog/tag/:tag", renderx.Params{"tag": "Bad Tag"})
		notFound(t, "/blog/tag/:tag", renderx.Params{"tag": "中文"})
	})

	t.Run("language variants", func(t *testing.T) {
		props := load(t, "/blog/lang/:lang", renderx.Params{"lang": "en"})
		assert.Equal(t, "en", props["lang"])
		assert.Equal(t, DefaultLang, props["defaultLang"])
		assert.Contains(t, entrySlugsOf(props["entries"]), p1)

		props = load(t, "/blog/lang/:lang/:slug", renderx.Params{"lang": "en", "slug": p1})
		assert.Equal(t, "en", props["entry"].(map[string]any)["lang"])
		// The same translation group, seen from the other side.
		assert.Equal(t, map[string]string{
			DefaultLang: "/blog/" + p1,
			"en":        "/blog/lang/en/" + p1,
		}, alternateURLs(props["alternates"]))

		props = load(t, "/blog/lang/:lang/tag/:tag", renderx.Params{"lang": "en", "tag": tagEn})
		assert.Equal(t, 2, props["count"])
		assert.ElementsMatch(t, []string{p1, prefix + "p4"}, entrySlugsOf(props["entries"]))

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
			"a tag with a single entry is thin (noindex) and is never enumerated for prerender or the sitemap")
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

func TestLoadersTagsDisabled(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	for i := 0; i < 2; i++ {
		slug := col + "-tags-" + strconv.Itoa(i)
		in := entryInput(slug, DefaultLang)
		in.Tags = []string{"shared"}
		e := createEntry(t, svc, col, in)
		publishEntry(t, svc, col, e.ID)
	}
	reg := newRegistrar()
	poolFn := func(context.Context) (*pgxpool.Pool, error) { return pool, nil }
	require.NoError(t, RegisterRoutes(reg, poolFn, RouteOptions{
		DefaultLang: DefaultLang, MultiLang: true,
		Collections: []Collection{{Key: col, BasePath: "/notes", PageSize: 12, Tags: false}},
	}))

	// Tag route is registered but its loader 404s (no need to hit the DB).
	_, err := reg.loaders["/notes/tag/:tag"](ctx, renderx.Params{"tag": "shared"})
	require.ErrorIs(t, err, renderx.ErrPageNotFound)
	_, err = reg.loaders["/notes/lang/:lang/tag/:tag"](ctx, renderx.Params{"lang": "en", "tag": "shared"})
	require.ErrorIs(t, err, renderx.ErrPageNotFound)
	paths, err := reg.paths["/notes/tag/:tag"](ctx)
	require.NoError(t, err)
	assert.Empty(t, paths)
	paths, err = reg.paths["/notes/lang/:lang/tag/:tag"](ctx)
	require.NoError(t, err)
	assert.Empty(t, paths)

	// List and detail pages still work.
	props, err := reg.loaders["/notes"](ctx, renderx.Params{})
	require.NoError(t, err)
	require.NotEmpty(t, props.(map[string]any)["entries"])
	entryPaths, err := reg.paths["/notes/:slug"](ctx)
	require.NoError(t, err)
	require.NotEmpty(t, entryPaths)
}

func TestLoadersTwoCollections(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	colA := testCollection(t, pool)
	colB := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	slugA, slugB := colA+"-entry", colB+"-entry"
	for col, slug := range map[string]string{colA: slugA, colB: slugB} {
		e := createEntry(t, svc, col, entryInput(slug, DefaultLang))
		publishEntry(t, svc, col, e.ID)
	}

	reg := newRegistrar()
	poolFn := func(context.Context) (*pgxpool.Pool, error) { return pool, nil }
	require.NoError(t, RegisterRoutes(reg, poolFn, RouteOptions{
		DefaultLang: DefaultLang,
		Collections: []Collection{
			{Key: colA, BasePath: "/guides", PageSize: 12, Tags: true},
			{Key: colB, BasePath: "/notes", PageSize: 12, Tags: true},
		},
	}))

	slugsOf := func(v any) []string {
		items, _ := v.([]map[string]any)
		out := make([]string, 0, len(items))
		for _, it := range items {
			out = append(out, it["slug"].(string))
		}
		return out
	}
	props, err := reg.loaders["/guides"](ctx, renderx.Params{})
	require.NoError(t, err)
	assert.Equal(t, colA, props.(map[string]any)["collection"])
	assert.Equal(t, "/guides", props.(map[string]any)["basePath"])
	assert.Equal(t, []string{slugA}, slugsOf(props.(map[string]any)["entries"]))

	props, err = reg.loaders["/notes"](ctx, renderx.Params{})
	require.NoError(t, err)
	assert.Equal(t, colB, props.(map[string]any)["collection"])
	assert.Equal(t, "/notes", props.(map[string]any)["basePath"])
	assert.Equal(t, []string{slugB}, slugsOf(props.(map[string]any)["entries"]))

	paths, err := reg.paths["/guides/:slug"](ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"slug=" + slugA}, pathKeys(paths))

	_, err = reg.loaders["/notes/:slug"](ctx, renderx.Params{"slug": slugA})
	require.ErrorIs(t, err, renderx.ErrPageNotFound)

	assert.Contains(t, reg.deps, "/ <- /guides/:slug")
	assert.Contains(t, reg.deps, "/ <- /notes/:slug")
}

// alternateURLs indexes a loader's alternates by language.
func alternateURLs(v any) map[string]string {
	out := map[string]string{}
	for _, a := range v.([]map[string]string) {
		out[a["lang"]] = a["url"]
	}
	return out
}
