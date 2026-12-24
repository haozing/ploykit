package content

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/renderx"
)

// auditFakeRenderer is the deterministic Renderer for AuditRoutes in the
// hundred-entry acceptance test. It records the loader-rendered props it
// receives and emits a complete SEO head (title, description, canonical,
// og:title/og:image, valid JSON-LD) unique per location.
type auditFakeRenderer struct {
	routes []renderx.RouteSpec
	seen   map[string]json.RawMessage
}

func (f *auditFakeRenderer) Routes(context.Context) ([]renderx.RouteSpec, error) {
	return f.routes, nil
}

func (f *auditFakeRenderer) Render(_ context.Context, pageID, location string, props json.RawMessage) (renderx.RenderResult, error) {
	f.seen[location] = append(json.RawMessage(nil), props...)
	entries := []renderx.HeadEntry{
		{Tag: "title", Children: "Title " + pageID + " " + location},
		{Tag: "meta", Attrs: map[string]string{"name": "description", "content": "Description " + location}},
		{Tag: "link", Attrs: map[string]string{"rel": "canonical", "href": "https://example.com" + location}},
		{Tag: "meta", Attrs: map[string]string{"property": "og:title", "content": "OG " + location}},
		{Tag: "meta", Attrs: map[string]string{"property": "og:image", "content": "https://example.com/og.png"}},
		{Tag: "script", Attrs: map[string]string{"type": "application/ld+json"}, Children: `{"@context":"https://schema.org","@type":"WebPage"}`},
	}
	payload, err := json.Marshal(entries)
	if err != nil {
		return renderx.RenderResult{}, err
	}
	sink := renderx.NewSink()
	sink.Append("head", payload)
	return renderx.RenderResult{HTML: "<main>" + pageID + "</main>", Sink: sink}, nil
}

// TestTemplateValidation covers the template field on both the ingest front
// matter and the admin EntryInput path: empty defaults to article, valid names
// are normalized, invalid names are rejected with a field-naming error.
func TestTemplateValidation(t *testing.T) {
	f, _, err := ParseIngest("text/markdown", []byte("---\ntitle: T\ntemplate: comparison\n---\n\nBody"))
	require.NoError(t, err)
	require.NoError(t, ValidateFront(&f, DefaultLang))
	assert.Equal(t, "comparison", f.Template)

	bad := Front{Title: "T", Slug: "t", Template: "Bad Template"}
	err = ValidateFront(&bad, DefaultLang)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "template")

	for _, invalid := range []string{"Bad", "a.b", "-leading", "has space", "中文"} {
		f := Front{Title: "T", Slug: "t", Template: invalid}
		err := ValidateFront(&f, DefaultLang)
		require.Error(t, err, invalid)
		assert.Contains(t, err.Error(), "template", invalid)
	}

	badInput := EntryInput{Title: "T", Slug: "t", Template: "Bad Template"}
	err = ValidateEntryInput(&badInput, DefaultLang)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "template")

	emptyInput := EntryInput{Title: "T", Slug: "t"}
	require.NoError(t, ValidateEntryInput(&emptyInput, DefaultLang))
	assert.Equal(t, DefaultTemplate, emptyInput.Template)

	comparisonInput := EntryInput{Title: "T", Slug: "t", Template: " comparison "}
	require.NoError(t, ValidateEntryInput(&comparisonInput, DefaultLang))
	assert.Equal(t, "comparison", comparisonInput.Template)
}

// TestProgrammaticHundredEntries is the Task 5.1 acceptance path: 100
// programmatic entries ingest → publish → the registered Paths functions
// enumerate all 100 slugs and the correct number of list pages, and the detail
// loader carries the chosen template through to props.
func TestProgrammaticHundredEntries(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	const total = 100
	const pageSize = 12

	firstSlug := ""
	for i := 0; i < total; i++ {
		slug := fmt.Sprintf("%s-item-%03d", col, i)
		if firstSlug == "" {
			firstSlug = slug
		}
		f := Front{
			Title:      fmt.Sprintf("Item %d", i),
			Slug:       slug,
			Excerpt:    "programmatic entry",
			Tags:       StringList{"batch"},
			Lang:       DefaultLang,
			ExternalID: fmt.Sprintf("batch-%03d", i),
			Template:   "comparison",
			Data:       map[string]any{"index": i},
		}
		require.NoError(t, ValidateFront(&f, DefaultLang))
		body := "## body\n"
		res, err := svc.IngestUpsert(ctx, col, f, body, "test", CanonicalHash(f, body))
		require.NoError(t, err)
		require.True(t, res.Created, "entry %d created", i)
		require.Equal(t, "comparison", res.Entry.Template)
		_, err = svc.Publish(ctx, col, res.Entry.ID)
		require.NoError(t, err)
	}

	poolFn := func(context.Context) (*pgxpool.Pool, error) { return pool, nil }
	reg := newRegistrar()
	require.NoError(t, RegisterRoutes(reg, poolFn, RouteOptions{
		DefaultLang: DefaultLang,
		Collections: []Collection{{Key: col, BasePath: "/guides", PageSize: pageSize, Tags: true}},
	}))

	slugs, err := reg.paths["/guides/:slug"](ctx)
	require.NoError(t, err)
	assert.Len(t, slugs, total)
	seen := map[string]bool{}
	for _, p := range slugs {
		seen[p.Params["slug"]] = true
	}
	assert.Len(t, seen, total, "each slug appears exactly once")
	assert.True(t, seen[firstSlug])

	// 100 entries at 12 per page → 9 pages; pages 2..9 are enumerated.
	pages, err := reg.paths["/guides/page/:n"](ctx)
	require.NoError(t, err)
	assert.Len(t, pages, (total+pageSize-1)/pageSize-1)

	// One tag ("batch") has 100 entries (≥2) so it is enumerable.
	tags, err := reg.paths["/guides/tag/:tag"](ctx)
	require.NoError(t, err)
	assert.Len(t, tags, 1)
	assert.Equal(t, "batch", tags[0].Params["tag"])

	// Detail loader passes template/data through to the page shell.
	got, err := reg.loaders["/guides/:slug"](ctx, renderx.Params{"slug": firstSlug})
	require.NoError(t, err)
	props := got.(map[string]any)
	assert.Equal(t, "comparison", props["template"])
	assert.Equal(t, map[string]any{"index": float64(0)}, props["data"])
	assert.Equal(t, "comparison", props["entry"].(map[string]any)["template"])

	// --- DoD path: 100 entries ingest -> publish -> sitemap -> AuditRoutes ---
	routes := []renderx.RouteSpec{
		{Path: "/guides", PageID: "guides-index", Render: renderx.ModeStatic},
		{Path: "/guides/page/:n", PageID: "guides-page", Render: renderx.ModeStatic},
		{Path: "/guides/:slug", PageID: "guides-detail", Render: renderx.ModeStatic},
		{Path: "/guides/tag/:tag", PageID: "guides-tag", Render: renderx.ModeStatic},
	}
	sreg := renderx.NewRegistry()
	require.NoError(t, RegisterRoutes(sreg, poolFn, RouteOptions{
		DefaultLang: DefaultLang,
		Collections: []Collection{{Key: col, BasePath: "/guides", PageSize: pageSize, Tags: true}},
	}))

	// Sitemap base entries are generated from the same registered Paths
	// functions; compute the expected totals from Paths (not hard-coded only).
	pathCount := func(pattern string) int {
		fn, err := sreg.LookupPaths(pattern)
		require.NoError(t, err)
		instances, err := fn(ctx)
		require.NoError(t, err)
		return len(instances)
	}
	detailPaths := pathCount("/guides/:slug")
	listPaths := pathCount("/guides/page/:n")
	tagPaths := pathCount("/guides/tag/:tag")
	expectedPages := 1 + detailPaths + listPaths + tagPaths // +1 parameterless base
	assert.Equal(t, total, detailPaths)
	assert.Equal(t, (total+pageSize-1)/pageSize-1, listPaths)
	assert.Equal(t, 1, tagPaths)
	assert.Equal(t, 1+total+8+1, expectedPages)

	sitemap := renderx.SitemapHandler(routes, "https://example.com", renderx.SitemapOptions{Registry: sreg})
	rec := httptest.NewRecorder()
	sitemap.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var sitemapDoc struct {
		XMLName xml.Name `xml:"urlset"`
		URLs    []struct {
			Loc string `xml:"loc"`
		} `xml:"url"`
	}
	require.NoError(t, xml.Unmarshal(rec.Body.Bytes(), &sitemapDoc))

	const baseLoc = "https://example.com/guides"
	firstLoc := baseLoc + "/" + firstSlug
	var baseCount, detailCount, listCount, tagCount int
	firstSeen := false
	for _, u := range sitemapDoc.URLs {
		switch {
		case u.Loc == baseLoc:
			baseCount++
		case strings.HasPrefix(u.Loc, baseLoc+"/page/"):
			listCount++
		case strings.HasPrefix(u.Loc, baseLoc+"/tag/"):
			tagCount++
		case strings.HasPrefix(u.Loc, baseLoc+"/"):
			detailCount++
			if u.Loc == firstLoc {
				firstSeen = true
			}
		}
	}
	assert.Equal(t, total, detailCount, "/guides/:slug entries in sitemap")
	assert.Equal(t, 8, listCount, "/guides/page/:n entries in sitemap")
	assert.Equal(t, 1, tagCount, "/guides/tag/:tag entries in sitemap")
	assert.Equal(t, 1, baseCount, "/guides base entry in sitemap")
	assert.Len(t, sitemapDoc.URLs, expectedPages)
	assert.True(t, firstSeen, "sitemap must contain %s", firstLoc)

	// AuditRoutes over the full 100-entry route set: every static route
	// (base/list/tag/detail) renders through the registered content loaders
	// and the deterministic fake Renderer returns a complete SEO document.
	// Zero issues expected.
	fake := &auditFakeRenderer{routes: routes, seen: map[string]json.RawMessage{}}
	report, err := renderx.AuditRoutes(ctx, renderx.AuditRoutesDeps{
		Renderer: fake,
		Routes:   routes,
		Registry: sreg,
		Lang:     DefaultLang,
	})
	require.NoError(t, err)
	assert.Equal(t, expectedPages, report.Pages)
	assert.Empty(t, report.Issues, "all 100 pages + base/list/tag must be SEO-clean: %+v", report.Issues)
	assert.Len(t, fake.seen, expectedPages, "every audited page must reach the Renderer")

	// The detail loader props travel into the Renderer for the first entry.
	firstDetailPath := "/guides/" + firstSlug
	rawDetailProps, ok := fake.seen[firstDetailPath]
	require.True(t, ok, "detail page %s was not rendered", firstDetailPath)
	var detailProps map[string]any
	require.NoError(t, json.Unmarshal(rawDetailProps, &detailProps))
	assert.Equal(t, "comparison", detailProps["template"])
	assert.Equal(t, "comparison", detailProps["entry"].(map[string]any)["template"])
}
