package content

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

// --- Pure renderer tests --------------------------------------------------

type parsedRSSGUID struct {
	IsPermaLink string `xml:"isPermaLink,attr"`
	Value       string `xml:",chardata"`
}

type parsedRSSItem struct {
	Title       string        `xml:"title"`
	Link        string        `xml:"link"`
	GUID        parsedRSSGUID `xml:"guid"`
	PubDate     string        `xml:"pubDate"`
	Description string        `xml:"description"`
	Categories  []string      `xml:"category"`
}

type parsedRSS struct {
	Version string `xml:"version,attr"`
	Channel struct {
		Title       string          `xml:"title"`
		Link        string          `xml:"link"`
		Description string          `xml:"description"`
		Language    string          `xml:"language"`
		Items       []parsedRSSItem `xml:"item"`
	} `xml:"channel"`
}

func parseRSS(t *testing.T, body []byte) parsedRSS {
	t.Helper()
	var out parsedRSS
	require.NoError(t, xml.Unmarshal(body, &out), "feed must be valid XML: %s", body)
	return out
}

type parsedJSONFeedItem struct {
	ID            string   `json:"id"`
	URL           string   `json:"url"`
	Title         string   `json:"title"`
	ContentText   string   `json:"content_text"`
	DatePublished *string  `json:"date_published"`
	Tags          []string `json:"tags"`
}

type parsedJSONFeed struct {
	Version     string               `json:"version"`
	Title       string               `json:"title"`
	HomePageURL string               `json:"home_page_url"`
	FeedURL     string               `json:"feed_url"`
	Description string               `json:"description"`
	Language    string               `json:"language"`
	Items       []parsedJSONFeedItem `json:"items"`
}

func parseJSONFeed(t *testing.T, body []byte) parsedJSONFeed {
	t.Helper()
	require.True(t, json.Valid(body), "feed must be valid JSON: %s", body)
	var out parsedJSONFeed
	require.NoError(t, json.Unmarshal(body, &out))
	return out
}

func TestRenderRSSEscapesAndBuildsLinks(t *testing.T) {
	at := time.Date(2026, 12, 16, 9, 30, 0, 0, time.UTC)
	meta := FeedMeta{
		Collection:  "guides",
		BasePath:    "/blog",
		Lang:        DefaultLang,
		DefaultLang: DefaultLang,
		SiteURL:     "https://example.com/",
		Title:       `Guides & "more" <tag> 'x'`,
		Description: `Latest <entries> & news "here" 'ok'`,
	}
	items := []FeedItem{
		{
			Slug:        "a-b",
			Title:       `Tom & Jerry <"quoted"> 'single'`,
			Excerpt:     `Excerpt <b>&</b> "q" 's'`,
			Tags:        []string{`x&y`, `a<b>"c"'`},
			Lang:        DefaultLang,
			PublishedAt: &at,
		},
		{
			Slug:        "fallback",
			Title:       "Fallback",
			Excerpt:     "   ",
			Description: `Desc & <fallback> "ok"`,
			Lang:        DefaultLang,
			PublishedAt: &at,
		},
	}

	body, err := RenderRSS(meta, items)
	require.NoError(t, err)
	raw := string(body)
	assert.True(t, strings.HasPrefix(raw, xml.Header), "RSS starts with the XML declaration")
	assert.Contains(t, raw, "&amp;")
	assert.Contains(t, raw, "&lt;")
	assert.NotContains(t, raw, "<b>&</b>", "markup in an excerpt must be escaped, not emitted raw")

	got := parseRSS(t, body)
	assert.Equal(t, "2.0", got.Version)
	assert.Equal(t, meta.Title, got.Channel.Title)
	assert.Equal(t, meta.Description, got.Channel.Description)
	assert.Equal(t, "https://example.com/blog", got.Channel.Link, "trailing slash on SiteURL must not double up")
	assert.Equal(t, DefaultLang, got.Channel.Language)

	require.Len(t, got.Channel.Items, 2)
	first := got.Channel.Items[0]
	assert.Equal(t, items[0].Title, first.Title)
	assert.Equal(t, "https://example.com/blog/a-b", first.Link)
	assert.Equal(t, first.Link, first.GUID.Value)
	assert.Equal(t, "true", first.GUID.IsPermaLink)
	assert.Equal(t, at.Format(time.RFC1123Z), first.PubDate)
	assert.Equal(t, items[0].Excerpt, first.Description)
	assert.Equal(t, items[0].Tags, first.Categories)

	second := got.Channel.Items[1]
	assert.Equal(t, `Desc & <fallback> "ok"`, second.Description, "empty/blank excerpt falls back to description")
	assert.Empty(t, second.Categories)
}

func TestRenderJSONFeedEscapesAndBuildsLinks(t *testing.T) {
	at := time.Date(2026, 12, 16, 9, 30, 0, 0, time.UTC)
	meta := FeedMeta{
		Collection:  "guides",
		BasePath:    "/blog",
		Lang:        "en",
		DefaultLang: DefaultLang,
		SiteURL:     "https://example.com/",
	}
	items := []FeedItem{
		{
			Slug:        "a-b",
			Title:       `Tom & Jerry <"quoted"> 'single'`,
			Excerpt:     `Excerpt <b>&</b> "q" 's'`,
			Tags:        []string{`x&y`, `a<b>"c"'`},
			Lang:        "en",
			PublishedAt: &at,
		},
		{
			Slug:        "fallback",
			Title:       "Fallback",
			Excerpt:     "",
			Description: `Desc & <fallback> "ok"`,
			Lang:        "en",
			PublishedAt: &at,
		},
	}

	body, err := RenderJSONFeed(meta, items)
	require.NoError(t, err)
	got := parseJSONFeed(t, body)
	assert.Equal(t, jsonFeedVersion, got.Version)
	assert.Equal(t, "guides", got.Title, "default channel title is the collection key")
	assert.Equal(t, "Latest guides entries", got.Description)
	assert.Equal(t, "https://example.com/blog/lang/en", got.HomePageURL)
	assert.Equal(t, "https://example.com/blog/lang/en/feed.json", got.FeedURL)
	assert.Equal(t, "en", got.Language)

	require.Len(t, got.Items, 2)
	first := got.Items[0]
	assert.Equal(t, "https://example.com/blog/lang/en/a-b", first.ID)
	assert.Equal(t, first.ID, first.URL)
	assert.Equal(t, items[0].Title, first.Title)
	assert.Equal(t, items[0].Excerpt, first.ContentText)
	require.NotNil(t, first.DatePublished)
	assert.Equal(t, at.Format(time.RFC3339), *first.DatePublished)
	assert.Equal(t, items[0].Tags, first.Tags)

	second := got.Items[1]
	assert.Equal(t, `Desc & <fallback> "ok"`, second.ContentText)
	assert.Equal(t, "https://example.com/blog/lang/en/fallback", second.URL)
	assert.Nil(t, second.Tags)
}

func TestRenderFeedsEmptyAndDefaultMeta(t *testing.T) {
	meta := FeedMeta{
		Collection:  "guides",
		BasePath:    "/blog",
		Lang:        DefaultLang,
		DefaultLang: DefaultLang,
		SiteURL:     "https://example.com",
	}

	rssBody, err := RenderRSS(meta, nil)
	require.NoError(t, err)
	assert.NotContains(t, string(rssBody), "<item>")
	rss := parseRSS(t, rssBody)
	assert.Equal(t, "guides", rss.Channel.Title)
	assert.Equal(t, "Latest guides entries", rss.Channel.Description)
	assert.Equal(t, "https://example.com/blog", rss.Channel.Link)
	assert.Empty(t, rss.Channel.Items)

	jsonBody, err := RenderJSONFeed(meta, nil)
	require.NoError(t, err)
	assert.Contains(t, string(jsonBody), `"items":[]`, "an empty feed emits an array, never null")
	jf := parseJSONFeed(t, jsonBody)
	assert.Equal(t, "guides", jf.Title)
	assert.Equal(t, "Latest guides entries", jf.Description)
	assert.Equal(t, "https://example.com/blog", jf.HomePageURL)
	assert.Equal(t, "https://example.com/blog/feed.json", jf.FeedURL)
	assert.Empty(t, jf.Items)
}

func TestRenderRSSEscapesCDATAAndControlCharacters(t *testing.T) {
	meta := FeedMeta{
		Collection:  "guides",
		BasePath:    "/blog",
		Lang:        DefaultLang,
		DefaultLang: DefaultLang,
		SiteURL:     "https://example.com",
		Title:       "Feed ]]> <injected>",
		Description: "Desc ]]> " + string(rune(0)) + " end",
	}
	items := []FeedItem{{
		Slug:        "a-b",
		Title:       "Title ]]> <script>alert(1)</script>",
		Excerpt:     "Excerpt ]]> " + string(rune(1)) + " " + string(rune(0x7f)),
		Description: "fallback",
		Tags:        []string{"tag]]>x"},
		Lang:        DefaultLang,
	}}

	rssBody, err := RenderRSS(meta, items)
	require.NoError(t, err)
	raw := string(rssBody)
	assert.NotContains(t, raw, "]]> <injected>", "]]> in text must not terminate markup")
	assert.NotContains(t, raw, "<script>alert(1)</script>")
	assert.NotContains(t, raw, string(rune(0)), "NUL must not be emitted raw into XML")
	assert.NotContains(t, raw, string(rune(1)), "control characters must not be emitted raw into XML")
	// The document must still be well-formed XML.
	got := parseRSS(t, rssBody)
	require.Len(t, got.Channel.Items, 1)
	it := got.Channel.Items[0]
	assert.Equal(t, "Title ]]> <script>alert(1)</script>", it.Title)
	assert.Contains(t, it.Description, "]]>")
	assert.NotContains(t, it.Description, string(rune(1)))

	jsonBody, err := RenderJSONFeed(meta, items)
	require.NoError(t, err)
	assert.NotContains(t, string(jsonBody), string(rune(0)), "JSON must escape NUL as a unicode escape")
	jf := parseJSONFeed(t, jsonBody)
	require.Len(t, jf.Items, 1)
	assert.Equal(t, items[0].Title, jf.Items[0].Title)
}

// --- Handler resolution / error paths (no database) -----------------------

func TestFeedHandlerResolve(t *testing.T) {
	opts, cols, err := normalizeFeedOptions(RouteOptions{
		DefaultLang: DefaultLang,
		MultiLang:   true,
		Collections: []Collection{
			{Key: "blog", BasePath: "/blog"},
			{Key: "guides", BasePath: "/docs/guides"},
			{Key: "deep", BasePath: "/docs/lang"},
		},
	})
	require.NoError(t, err)
	h := newFeedHandler(noDB, opts, cols, DefaultFeedLimit)

	type want struct {
		col    string
		lang   string
		format feedFormat
		ok     bool
	}
	cases := map[string]want{
		"/blog/feed.xml":                 {"blog", DefaultLang, feedFormatRSS, true},
		"/blog/feed.json":                {"blog", DefaultLang, feedFormatJSON, true},
		"/blog/lang/en/feed.xml":         {"blog", "en", feedFormatRSS, true},
		"/blog/lang/en/feed.json":        {"blog", "en", feedFormatJSON, true},
		"/docs/guides/feed.xml":          {"guides", DefaultLang, feedFormatRSS, true},
		"/docs/guides/lang/en/feed.json": {"guides", "en", feedFormatJSON, true},
		"/docs/lang/feed.xml":            {"deep", DefaultLang, feedFormatRSS, true},
		"/blog/lang/zh-CN/feed.xml":      {},
		"/blog/lang/bad_lang/feed.xml":   {},
		"/blog/lang/en/feed.atom":        {},
		"/blog/feed.xml/":                {},
		"/blog/tag/t/feed.xml":           {},
		"/blog/lang/en/extra/feed.xml":   {},
		"/unknown/feed.xml":              {},
		"/docs/lang/en/feed.xml":         {},
	}
	for path, w := range cases {
		col, lang, format, ok := h.resolve(path)
		assert.Equal(t, w.ok, ok, path)
		if !w.ok {
			continue
		}
		assert.Equal(t, w.col, col.Key, path)
		assert.Equal(t, w.lang, lang, path)
		assert.Equal(t, w.format, format, path)
	}

	// MultiLang=false: language paths are not part of the route surface.
	opts2, cols2, err := normalizeFeedOptions(RouteOptions{
		DefaultLang: DefaultLang,
		Collections: []Collection{{Key: "blog", BasePath: "/blog"}},
	})
	require.NoError(t, err)
	h2 := newFeedHandler(noDB, opts2, cols2, DefaultFeedLimit)
	_, _, _, ok := h2.resolve("/blog/lang/en/feed.xml")
	assert.False(t, ok)
	_, _, _, ok = h2.resolve("/blog/feed.xml")
	assert.True(t, ok)
}

func TestFeedHandlerMethodAndErrors(t *testing.T) {
	opts := RouteOptions{
		DefaultLang: DefaultLang,
		SiteURL:     "https://example.com",
		MultiLang:   true,
		Collections: []Collection{{Key: "blog", BasePath: "/blog"}},
	}
	h := FeedHandler(noDB, opts)
	serve := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	t.Run("non-GET/HEAD is 405 with Allow", func(t *testing.T) {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
			rec := serve(method, "/blog/feed.xml")
			assert.Equal(t, http.StatusMethodNotAllowed, rec.Code, method)
			assert.Equal(t, "GET, HEAD", rec.Header().Get("Allow"), method)
		}
	})

	t.Run("unknown collection/format/language is 404", func(t *testing.T) {
		for _, path := range []string{
			"/unknown/feed.xml",
			"/blog/feed.atom",
			"/blog/lang/" + DefaultLang + "/feed.xml",
			"/blog/lang/bad_lang/feed.xml",
			"/blog/lang/en/extra/feed.xml",
		} {
			rec := serve(http.MethodGet, path)
			assert.Equal(t, http.StatusNotFound, rec.Code, path)
		}
	})

	t.Run("database error is 500 without leaking the cause", func(t *testing.T) {
		rec := serve(http.MethodGet, "/blog/feed.xml")
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.NotContains(t, rec.Body.String(), "no database", "internal error text must stay out of the response")
	})

	t.Run("MultiLang=false hides language paths", func(t *testing.T) {
		off := FeedHandler(noDB, RouteOptions{
			DefaultLang: DefaultLang,
			MultiLang:   false,
			Collections: []Collection{{Key: "blog", BasePath: "/blog"}},
		})
		req := httptest.NewRequest(http.MethodGet, "/blog/lang/en/feed.xml", nil)
		rec := httptest.NewRecorder()
		off.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusNotFound, rec.Code)

		req = httptest.NewRequest(http.MethodGet, "/blog/feed.xml", nil)
		rec = httptest.NewRecorder()
		off.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusInternalServerError, rec.Code, "default route resolves and reaches the pool")
	})
}

func TestMountFeedsRouteSurfaceAndPanics(t *testing.T) {
	opts := RouteOptions{
		DefaultLang: DefaultLang,
		SiteURL:     "https://example.com",
		Collections: []Collection{{Key: "blog", BasePath: "/blog"}},
	}

	t.Run("patterns without MultiLang", func(t *testing.T) {
		mux := webx.NewMux()
		MountFeeds(mux, noDB, opts)
		patterns := make([]string, 0, len(mux.Routes()))
		for _, rt := range mux.Routes() {
			patterns = append(patterns, rt.Pattern)
		}
		assert.ElementsMatch(t, []string{"GET /blog/feed.xml", "GET /blog/feed.json"}, patterns)

		req := httptest.NewRequest(http.MethodGet, "/blog/lang/en/feed.xml", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusNotFound, rec.Code)

		req = httptest.NewRequest(http.MethodPost, "/blog/feed.xml", nil)
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
		assert.Equal(t, "GET, HEAD", rec.Header().Get("Allow"))
	})

	t.Run("patterns with MultiLang", func(t *testing.T) {
		multi := opts
		multi.MultiLang = true
		mux := webx.NewMux()
		MountFeeds(mux, noDB, multi)
		patterns := make([]string, 0, len(mux.Routes()))
		for _, rt := range mux.Routes() {
			patterns = append(patterns, rt.Pattern)
		}
		assert.ElementsMatch(t, []string{
			"GET /blog/feed.xml", "GET /blog/feed.json",
			"GET /blog/lang/{lang}/feed.xml", "GET /blog/lang/{lang}/feed.json",
		}, patterns)

		// The language route is matched by the mux and reaches the handler.
		req := httptest.NewRequest(http.MethodGet, "/blog/lang/en/feed.xml", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	})

	t.Run("configuration mistakes panic at boot", func(t *testing.T) {
		assert.Panics(t, func() { MountFeeds(nil, noDB, opts) })
		assert.Panics(t, func() { MountFeeds(webx.NewMux(), nil, opts) })
		assert.Panics(t, func() { MountFeeds(webx.NewMux(), noDB, RouteOptions{}) })
		assert.Panics(t, func() {
			MountFeeds(webx.NewMux(), noDB, RouteOptions{Collections: []Collection{{Key: "bad key"}}})
		})
		assert.Panics(t, func() { FeedHandler(nil, opts) })
		assert.Panics(t, func() { FeedHandler(noDB, RouteOptions{}) })
	})
}

// --- Database-backed tests ------------------------------------------------

func feedTestOpts(col, base string, multiLang bool) RouteOptions {
	return RouteOptions{
		DefaultLang: DefaultLang,
		SiteLang:    "en",
		SiteURL:     "https://example.com",
		MultiLang:   multiLang,
		Collections: []Collection{{Key: col, BasePath: base, PageSize: 12, Tags: true}},
	}
}

func feedEntryInput(slug, lang, title, excerpt, description string, tags []string) EntryInput {
	return EntryInput{
		Title:       title,
		Slug:        slug,
		Excerpt:     excerpt,
		Description: description,
		Content:     "## body\nsecret feed body",
		BodyFormat:  "markdown",
		Tags:        tags,
		Lang:        lang,
	}
}

func publishFeedEntry(t *testing.T, pool *pgxpool.Pool, svc *Service, col string, in EntryInput, publishedAt *time.Time) Entry {
	t.Helper()
	e := createEntry(t, svc, col, in)
	e = publishEntry(t, svc, col, e.ID)
	var arg any
	if publishedAt != nil {
		arg = *publishedAt
	}
	_, err := pool.Exec(context.Background(),
		`UPDATE content_entry SET published_at=$1 WHERE id=$2`, arg, e.ID)
	require.NoError(t, err)
	return e
}

func assertFeedHeaders(t *testing.T, rec *httptest.ResponseRecorder, contentType string) {
	t.Helper()
	assert.Equal(t, contentType, rec.Header().Get("Content-Type"))
	assert.Equal(t, "public, max-age=60", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
}

func TestFeedsPublishedPerLanguage(t *testing.T) {
	pool := testPool(t)
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	tOld := base
	tMid := base.Add(time.Hour)
	tNew := base.Add(2 * time.Hour)

	oldSlug := col + "-old"
	midSlug := col + "-mid"
	newSlug := col + "-new"
	nullSlug := col + "-nulldate"
	draftSlug := col + "-draft"
	enSlug := col + "-en"

	publishFeedEntry(t, pool, svc, col,
		feedEntryInput(oldSlug, DefaultLang, "Oldest", "old excerpt", "old description", []string{"alpha", "beta"}), &tOld)
	publishFeedEntry(t, pool, svc, col,
		feedEntryInput(midSlug, DefaultLang, `Middle & <tag>`, "", "mid description", []string{"gamma"}), &tMid)
	publishFeedEntry(t, pool, svc, col,
		feedEntryInput(newSlug, DefaultLang, "Newest", "new excerpt", "new description", nil), &tNew)
	// Published row with no timestamp: NULLS LAST keeps it after dated entries
	// and its feed item simply omits the date.
	publishFeedEntry(t, pool, svc, col,
		feedEntryInput(nullSlug, DefaultLang, "No date", "no date excerpt", "", nil), nil)
	// Drafts are never part of a feed.
	createEntry(t, svc, col,
		feedEntryInput(draftSlug, DefaultLang, "Draft secret", "draft excerpt", "", nil))
	// Another language only appears under its language path.
	enAt := base.Add(30 * time.Minute)
	publishFeedEntry(t, pool, svc, col,
		feedEntryInput(enSlug, "en", "English entry", "en excerpt", "en description", []string{"english"}), &enAt)

	poolFn := func(context.Context) (*pgxpool.Pool, error) { return pool, nil }
	mux := webx.NewMux()
	MountFeeds(mux, poolFn, feedTestOpts(col, "/blog", true))

	get := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	t.Run("rss default language", func(t *testing.T) {
		rec := get(http.MethodGet, "/blog/feed.xml")
		require.Equal(t, http.StatusOK, rec.Code)
		assertFeedHeaders(t, rec, "application/rss+xml; charset=utf-8")
		raw := rec.Body.String()
		assert.Contains(t, raw, "Middle &amp; &lt;tag&gt;")
		assert.NotContains(t, raw, "Draft secret")
		assert.NotContains(t, raw, draftSlug)
		assert.NotContains(t, raw, "English entry")
		assert.NotContains(t, raw, "secret feed body")

		rss := parseRSS(t, rec.Body.Bytes())
		assert.Equal(t, "2.0", rss.Version)
		assert.Equal(t, col, rss.Channel.Title)
		assert.Equal(t, "https://example.com/blog", rss.Channel.Link)
		assert.Equal(t, "Latest "+col+" entries", rss.Channel.Description)
		assert.Equal(t, DefaultLang, rss.Channel.Language)

		require.Len(t, rss.Channel.Items, 4)
		want := []struct {
			title, link, description, pubDate string
			tags                              []string
		}{
			{"Newest", "https://example.com/blog/" + newSlug, "new excerpt", tNew.Format(time.RFC1123Z), nil},
			{`Middle & <tag>`, "https://example.com/blog/" + midSlug, "mid description", tMid.Format(time.RFC1123Z), []string{"gamma"}},
			{"Oldest", "https://example.com/blog/" + oldSlug, "old excerpt", tOld.Format(time.RFC1123Z), []string{"alpha", "beta"}},
			{"No date", "https://example.com/blog/" + nullSlug, "no date excerpt", "", nil},
		}
		for i, w := range want {
			it := rss.Channel.Items[i]
			assert.Equal(t, w.title, it.Title, "item %d", i)
			assert.Equal(t, w.link, it.Link, "item %d", i)
			assert.Equal(t, w.link, it.GUID.Value, "guid is the permalink")
			assert.Equal(t, "true", it.GUID.IsPermaLink, "item %d", i)
			assert.Equal(t, w.pubDate, it.PubDate, "item %d", i)
			assert.Equal(t, w.description, it.Description, "item %d", i)
			assert.Equal(t, w.tags, it.Categories, "item %d", i)
		}
	})

	t.Run("json feed default language", func(t *testing.T) {
		rec := get(http.MethodGet, "/blog/feed.json")
		require.Equal(t, http.StatusOK, rec.Code)
		assertFeedHeaders(t, rec, "application/feed+json; charset=utf-8")
		raw := rec.Body.String()
		assert.NotContains(t, raw, "Draft secret")
		assert.NotContains(t, raw, draftSlug)
		assert.NotContains(t, raw, "English entry")
		assert.NotContains(t, raw, "secret feed body")

		jf := parseJSONFeed(t, rec.Body.Bytes())
		assert.Equal(t, jsonFeedVersion, jf.Version)
		assert.Equal(t, col, jf.Title)
		assert.Equal(t, "https://example.com/blog", jf.HomePageURL)
		assert.Equal(t, "https://example.com/blog/feed.json", jf.FeedURL)
		assert.Equal(t, "Latest "+col+" entries", jf.Description)
		assert.Equal(t, DefaultLang, jf.Language)

		require.Len(t, jf.Items, 4)
		type wantItem struct {
			title, url, contentText string
			published               *string
			tags                    []string
		}
		iso := func(tm time.Time) *string {
			s := tm.Format(time.RFC3339)
			return &s
		}
		want := []wantItem{
			{"Newest", "https://example.com/blog/" + newSlug, "new excerpt", iso(tNew), nil},
			{`Middle & <tag>`, "https://example.com/blog/" + midSlug, "mid description", iso(tMid), []string{"gamma"}},
			{"Oldest", "https://example.com/blog/" + oldSlug, "old excerpt", iso(tOld), []string{"alpha", "beta"}},
			{"No date", "https://example.com/blog/" + nullSlug, "no date excerpt", nil, nil},
		}
		for i, w := range want {
			it := jf.Items[i]
			assert.Equal(t, w.url, it.ID, "item %d", i)
			assert.Equal(t, w.url, it.URL, "item %d", i)
			assert.Equal(t, w.title, it.Title, "item %d", i)
			assert.Equal(t, w.contentText, it.ContentText, "item %d", i)
			if w.published == nil {
				assert.Nil(t, it.DatePublished, "item %d has no timestamp", i)
			} else {
				require.NotNil(t, it.DatePublished, "item %d", i)
				assert.Equal(t, *w.published, *it.DatePublished, "item %d", i)
			}
			assert.Equal(t, w.tags, it.Tags, "item %d", i)
		}
	})

	t.Run("language feeds", func(t *testing.T) {
		rec := get(http.MethodGet, "/blog/lang/en/feed.xml")
		require.Equal(t, http.StatusOK, rec.Code)
		assertFeedHeaders(t, rec, "application/rss+xml; charset=utf-8")
		rss := parseRSS(t, rec.Body.Bytes())
		assert.Equal(t, col, rss.Channel.Title)
		assert.Equal(t, "https://example.com/blog/lang/en", rss.Channel.Link)
		assert.Equal(t, "en", rss.Channel.Language)
		require.Len(t, rss.Channel.Items, 1)
		it := rss.Channel.Items[0]
		assert.Equal(t, "English entry", it.Title)
		assert.Equal(t, "https://example.com/blog/lang/en/"+enSlug, it.Link)
		assert.Equal(t, "en excerpt", it.Description)
		assert.Equal(t, enAt.Format(time.RFC1123Z), it.PubDate)
		assert.Equal(t, []string{"english"}, it.Categories)

		rec = get(http.MethodGet, "/blog/lang/en/feed.json")
		require.Equal(t, http.StatusOK, rec.Code)
		assertFeedHeaders(t, rec, "application/feed+json; charset=utf-8")
		jf := parseJSONFeed(t, rec.Body.Bytes())
		assert.Equal(t, "https://example.com/blog/lang/en", jf.HomePageURL)
		assert.Equal(t, "https://example.com/blog/lang/en/feed.json", jf.FeedURL)
		assert.Equal(t, "en", jf.Language)
		require.Len(t, jf.Items, 1)
		assert.Equal(t, "https://example.com/blog/lang/en/"+enSlug, jf.Items[0].URL)
		assert.Equal(t, "English entry", jf.Items[0].Title)
		assert.Equal(t, "en excerpt", jf.Items[0].ContentText)
		assert.Equal(t, []string{"english"}, jf.Items[0].Tags)

		// A valid non-default language with no entries is still a valid empty feed.
		rec = get(http.MethodGet, "/blog/lang/fr/feed.xml")
		require.Equal(t, http.StatusOK, rec.Code)
		fr := parseRSS(t, rec.Body.Bytes())
		assert.Equal(t, "fr", fr.Channel.Language)
		assert.Empty(t, fr.Channel.Items)

		// The default language never lives under /lang/:lang, matching the
		// public renderx loaders.
		rec = get(http.MethodGet, "/blog/lang/"+DefaultLang+"/feed.xml")
		assert.Equal(t, http.StatusNotFound, rec.Code)
		rec = get(http.MethodGet, "/blog/lang/"+DefaultLang+"/feed.json")
		assert.Equal(t, http.StatusNotFound, rec.Code)
		rec = get(http.MethodGet, "/blog/lang/bad_lang/feed.xml")
		assert.Equal(t, http.StatusNotFound, rec.Code)
	})

	t.Run("empty collection is a valid empty feed", func(t *testing.T) {
		emptyCol := testCollection(t, pool)
		createEntry(t, svc, emptyCol,
			feedEntryInput(emptyCol+"-draft", DefaultLang, "Empty draft", "draft excerpt", "", nil))
		emptyPool := func(context.Context) (*pgxpool.Pool, error) { return pool, nil }
		muxEmpty := webx.NewMux()
		MountFeeds(muxEmpty, emptyPool, feedTestOpts(emptyCol, "/empty", false))
		do := func(path string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()
			muxEmpty.ServeHTTP(rec, req)
			return rec
		}

		rec := do("/empty/feed.xml")
		require.Equal(t, http.StatusOK, rec.Code)
		assertFeedHeaders(t, rec, "application/rss+xml; charset=utf-8")
		rss := parseRSS(t, rec.Body.Bytes())
		assert.Equal(t, emptyCol, rss.Channel.Title)
		assert.Equal(t, "https://example.com/empty", rss.Channel.Link)
		assert.Empty(t, rss.Channel.Items)
		assert.NotContains(t, rec.Body.String(), "Empty draft")

		rec = do("/empty/feed.json")
		require.Equal(t, http.StatusOK, rec.Code)
		assertFeedHeaders(t, rec, "application/feed+json; charset=utf-8")
		assert.Contains(t, rec.Body.String(), `"items":[]`)
		jf := parseJSONFeed(t, rec.Body.Bytes())
		assert.Empty(t, jf.Items)
		assert.Equal(t, "https://example.com/empty/feed.json", jf.FeedURL)
	})

	t.Run("HEAD returns headers and no body", func(t *testing.T) {
		for _, tc := range []struct{ path, contentType string }{
			{"/blog/feed.xml", "application/rss+xml; charset=utf-8"},
			{"/blog/feed.json", "application/feed+json; charset=utf-8"},
		} {
			rec := get(http.MethodHead, tc.path)
			require.Equal(t, http.StatusOK, rec.Code, tc.path)
			assert.Equal(t, 0, rec.Body.Len(), tc.path)
			assert.Equal(t, tc.contentType, rec.Header().Get("Content-Type"), tc.path)
			assert.Equal(t, "public, max-age=60", rec.Header().Get("Cache-Control"), tc.path)
		}
	})

	t.Run("non-GET/HEAD through mux is 405 with Allow", func(t *testing.T) {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
			for _, path := range []string{"/blog/feed.xml", "/blog/feed.json"} {
				rec := get(method, path)
				assert.Equal(t, http.StatusMethodNotAllowed, rec.Code, method+" "+path)
				assert.Equal(t, "GET, HEAD", rec.Header().Get("Allow"), method+" "+path)
			}
		}
	})
}

func TestFeedLimitTruncates(t *testing.T) {
	pool := testPool(t)
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})

	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 4; i++ {
		slug := col + "-entry-" + string(rune('a'+i))
		at := base.Add(time.Duration(i) * time.Hour)
		publishFeedEntry(t, pool, svc, col,
			feedEntryInput(slug, DefaultLang, "Entry "+slug, "excerpt", "", nil), &at)
	}

	poolFn := func(context.Context) (*pgxpool.Pool, error) { return pool, nil }
	opts, cols, err := normalizeFeedOptions(feedTestOpts(col, "/blog", false))
	require.NoError(t, err)
	h := newFeedHandler(poolFn, opts, cols, 2)
	assert.Equal(t, DefaultFeedLimit, newFeedHandler(poolFn, opts, cols, 0).limit,
		"a non-positive limit falls back to the exported default")

	req := httptest.NewRequest(http.MethodGet, "/blog/feed.xml", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	rss := parseRSS(t, rec.Body.Bytes())
	require.Len(t, rss.Channel.Items, 2)
	assert.Equal(t, "Entry "+col+"-entry-d", rss.Channel.Items[0].Title, "newest entry first")
	assert.Equal(t, "Entry "+col+"-entry-c", rss.Channel.Items[1].Title)

	req = httptest.NewRequest(http.MethodGet, "/blog/feed.json", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	jf := parseJSONFeed(t, rec.Body.Bytes())
	require.Len(t, jf.Items, 2)
	assert.Equal(t, "Entry "+col+"-entry-d", jf.Items[0].Title)
	assert.Equal(t, "Entry "+col+"-entry-c", jf.Items[1].Title)
}
