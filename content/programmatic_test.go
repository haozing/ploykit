package content

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/renderx"
)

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
}
