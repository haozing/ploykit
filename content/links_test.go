package content

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/renderx"
)

func TestDetailBreadcrumbsPure(t *testing.T) {
	assert.Equal(t, "Product Guides", CollectionDisplayName("product_guides"))
	assert.Equal(t, "Blog", CollectionDisplayName("blog"))
	assert.Equal(t, "Content", CollectionDisplayName(""))

	crumbs := DetailBreadcrumbs("/guides", DefaultLang, "guides", "hello", "Hello World", DefaultLang)
	assert.Equal(t, []map[string]string{
		{"name": "Home", "url": "/"},
		{"name": "Guides", "url": "/guides"},
		{"name": "Hello World", "url": "/guides/hello"},
	}, crumbs)

	// Non-default language pages keep the language prefix in their trail.
	crumbs = DetailBreadcrumbs("/guides", "en", "product_guides", "hello", "Hello", DefaultLang)
	assert.Equal(t, []map[string]string{
		{"name": "Home", "url": "/"},
		{"name": "Product Guides", "url": "/guides/lang/en"},
		{"name": "Hello", "url": "/guides/lang/en/hello"},
	}, crumbs)
}

func setPublishedAt(t *testing.T, pool *pgxpool.Pool, id uuid.UUID, at *time.Time) {
	t.Helper()
	_, err := pool.Exec(context.Background(),
		`UPDATE content_entry SET published_at=$1 WHERE id=$2`, at, id)
	require.NoError(t, err)
}

func publishTimed(t *testing.T, svc *Service, pool *pgxpool.Pool, col, slug, lang, title string, tags []string, at time.Time) Entry {
	t.Helper()
	in := entryInput(slug, lang)
	in.Title = title
	in.Tags = tags
	e := createEntry(t, svc, col, in)
	e = publishEntry(t, svc, col, e.ID)
	setPublishedAt(t, pool, e.ID, &at)
	return e
}

func cardSlugs(cards []Card) []string {
	out := make([]string, 0, len(cards))
	for _, c := range cards {
		out = append(out, c.Slug)
	}
	return out
}

func TestRelatedPublished(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	otherCol := testCollection(t, pool)
	svc := NewService(pool, Hooks{})

	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	prefix := col + "-"

	targetSlug := prefix + "target"
	targetInput := entryInput(targetSlug, DefaultLang)
	targetInput.Tags = []string{"alpha", "beta", "gamma"}
	target := createEntry(t, svc, col, targetInput)
	publishEntry(t, svc, col, target.ID)

	// Shared tag counts / publish timestamps chosen to pin the ordering:
	// count DESC first, then published_at DESC.
	r3 := publishTimed(t, svc, pool, col, prefix+"r3", DefaultLang, "R3", []string{"alpha", "beta", "gamma"}, base.Add(1*time.Hour))
	r2a := publishTimed(t, svc, pool, col, prefix+"r2a", DefaultLang, "R2A", []string{"alpha", "beta", "zeta"}, base.Add(2*time.Hour))
	r2b := publishTimed(t, svc, pool, col, prefix+"r2b", DefaultLang, "R2B", []string{"alpha", "beta", "extra"}, base.Add(5*time.Hour))
	r2c := publishTimed(t, svc, pool, col, prefix+"r2c", DefaultLang, "R2C", []string{"beta", "gamma"}, base.Add(7*time.Hour))
	r1 := publishTimed(t, svc, pool, col, prefix+"r1", DefaultLang, "R1", []string{"gamma", "other"}, base.Add(8*time.Hour))
	r1b := publishTimed(t, svc, pool, col, prefix+"r1b", DefaultLang, "R1B", []string{"alpha"}, base.Add(4*time.Hour))
	// Excluded: draft, other language, other collection, no shared tag.
	draftIn := entryInput(prefix+"draft", DefaultLang)
	draftIn.Tags = []string{"alpha", "beta", "gamma"}
	createEntry(t, svc, col, draftIn)
	publishTimed(t, svc, pool, col, prefix+"otherlang", "en", "Other lang", []string{"alpha", "beta", "gamma"}, base.Add(9*time.Hour))
	otherIn := entryInput(prefix+"othercol", DefaultLang)
	otherIn.Tags = []string{"alpha", "beta", "gamma"}
	otherEntry := createEntry(t, svc, otherCol, otherIn)
	publishEntry(t, svc, otherCol, otherEntry.ID)
	publishTimed(t, svc, pool, col, prefix+"notags", DefaultLang, "No shared", []string{"delta"}, base.Add(10*time.Hour))

	got, err := RelatedPublished(ctx, pool, col, DefaultLang, targetSlug, []string{"alpha", "beta", "gamma"}, MaxRelated)
	require.NoError(t, err)
	// 6 sharing candidates; limit 5 drops the oldest share-1 entry (r1b).
	assert.Equal(t, []string{r3.Slug, r2c.Slug, r2b.Slug, r2a.Slug, r1.Slug}, cardSlugs(got))
	for _, c := range got {
		assert.NotEqual(t, targetSlug, c.Slug, "self must be excluded")
		assert.Equal(t, DefaultLang, c.Lang)
		assert.NotEqual(t, prefix+"draft", c.Slug)
		assert.NotEqual(t, prefix+"otherlang", c.Slug)
		assert.NotEqual(t, prefix+"othercol", c.Slug)
		assert.NotEmpty(t, c.Tags)
	}

	// Explicit smaller limit still respects ordering.
	got, err = RelatedPublished(ctx, pool, col, DefaultLang, targetSlug, []string{"alpha", "beta", "gamma"}, 2)
	require.NoError(t, err)
	assert.Equal(t, []string{r3.Slug, r2c.Slug}, cardSlugs(got))

	// A caller limit above the cap is clamped to MaxRelated.
	got, err = RelatedPublished(ctx, pool, col, DefaultLang, targetSlug, []string{"alpha", "beta", "gamma"}, 100)
	require.NoError(t, err)
	assert.Len(t, got, MaxRelated)

	// No tags → empty array, no error (and no scan of the whole table).
	got, err = RelatedPublished(ctx, pool, col, DefaultLang, targetSlug, nil, MaxRelated)
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.NotNil(t, got, "empty related must encode as [] rather than null")
	got, err = RelatedPublished(ctx, pool, col, DefaultLang, targetSlug, []string{}, MaxRelated)
	require.NoError(t, err)
	assert.Empty(t, got)

	// A tag nobody else carries yields an empty list, not the target itself.
	got, err = RelatedPublished(ctx, pool, col, DefaultLang, targetSlug, []string{"nobody-has-this"}, MaxRelated)
	require.NoError(t, err)
	assert.Empty(t, got)

	_ = r1b // used through ordering assertions above
}

func TestAdjacentPublished(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})

	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	prefix := col + "-"
	a := publishTimed(t, svc, pool, col, prefix+"a", DefaultLang, "A", []string{"t"}, base.Add(1*time.Hour))
	b := publishTimed(t, svc, pool, col, prefix+"b", DefaultLang, "B", []string{"t"}, base.Add(2*time.Hour))
	c := publishTimed(t, svc, pool, col, prefix+"c", DefaultLang, "C", []string{"t"}, base.Add(3*time.Hour))

	// Draft, other language, other collection are invisible to the chain.
	draftIn := entryInput(prefix+"draft", DefaultLang)
	createEntry(t, svc, col, draftIn)
	publishTimed(t, svc, pool, col, prefix+"otherlang", "en", "EN", []string{"t"}, base.Add(4*time.Hour))

	// Middle: prev = older (A), next = newer (C).
	prev, next, err := AdjacentPublished(ctx, pool, col, DefaultLang, b.Slug)
	require.NoError(t, err)
	require.NotNil(t, prev)
	require.NotNil(t, next)
	assert.Equal(t, a.Slug, prev.Slug)
	assert.Equal(t, c.Slug, next.Slug)

	// Newest: prev exists, next is nil.
	prev, next, err = AdjacentPublished(ctx, pool, col, DefaultLang, c.Slug)
	require.NoError(t, err)
	require.NotNil(t, prev)
	assert.Equal(t, b.Slug, prev.Slug)
	assert.Nil(t, next)

	// Oldest: prev is nil, next exists.
	prev, next, err = AdjacentPublished(ctx, pool, col, DefaultLang, a.Slug)
	require.NoError(t, err)
	assert.Nil(t, prev)
	require.NotNil(t, next)
	assert.Equal(t, b.Slug, next.Slug)

	// Unpublished / unknown entries have no neighbors.
	prev, next, err = AdjacentPublished(ctx, pool, col, DefaultLang, prefix+"draft")
	require.NoError(t, err)
	assert.Nil(t, prev)
	assert.Nil(t, next)
	prev, next, err = AdjacentPublished(ctx, pool, col, DefaultLang, prefix+"missing")
	require.NoError(t, err)
	assert.Nil(t, prev)
	assert.Nil(t, next)

	// Ties and NULL published_at break deterministically by the list order
	// (published_at DESC NULLS LAST, id DESC).
	idLow := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	idHigh := uuid.MustParse("00000000-0000-0000-0000-000000000002")
	tie := base.Add(10 * time.Hour)
	insertRaw := func(id uuid.UUID, slug string, at *time.Time) {
		t.Helper()
		_, err := pool.Exec(ctx,
			`INSERT INTO content_entry (id, collection, slug, lang, title, status, published_at)
			 VALUES ($1,$2,$3,$4,$5,'published',$6)`,
			id, col, slug, DefaultLang, "Tie "+slug, at)
		require.NoError(t, err)
	}
	insertRaw(idLow, prefix+"tie-low", &tie)
	insertRaw(idHigh, prefix+"tie-high", &tie)
	z := publishTimed(t, svc, pool, col, prefix+"z", DefaultLang, "Z", []string{"t"}, base.Add(5*time.Hour))
	nullEntry := publishTimed(t, svc, pool, col, prefix+"null", DefaultLang, "Null", []string{"t"}, base.Add(6*time.Hour))
	setPublishedAt(t, pool, nullEntry.ID, nil)

	// tie-high (higher id) is newer than tie-low at the same timestamp.
	prev, next, err = AdjacentPublished(ctx, pool, col, DefaultLang, prefix+"tie-low")
	require.NoError(t, err)
	require.NotNil(t, prev)
	require.NotNil(t, next)
	assert.Equal(t, z.Slug, prev.Slug, "older neighbor is the next timestamp down")
	assert.Equal(t, prefix+"tie-high", next.Slug, "same-timestamp larger id counts as newer")

	// NULL published_at sorts last: it is older than every non-null entry.
	prev, next, err = AdjacentPublished(ctx, pool, col, DefaultLang, prefix+"null")
	require.NoError(t, err)
	assert.Nil(t, prev, "nothing sorts older than NULLS LAST")
	require.NotNil(t, next)
	assert.Equal(t, a.Slug, next.Slug)
}

func TestDetailLoaderInternalLinkProps(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	prefix := col + "-"

	// a: oldest, tag ["solo"]; b: middle, tags ["t1"]; c: newest, tags ["t1","t2"].
	publishTimed(t, svc, pool, col, prefix+"a", DefaultLang, "First", []string{"solo"}, base.Add(1*time.Hour))
	publishTimed(t, svc, pool, col, prefix+"b", DefaultLang, "Middle", []string{"t1"}, base.Add(2*time.Hour))
	publishTimed(t, svc, pool, col, prefix+"c", DefaultLang, "Last", []string{"t1", "t2"}, base.Add(3*time.Hour))

	// no-tags entry (newest) must render without related entries or errors.
	noTagsIn := entryInput(prefix+"notags", DefaultLang)
	noTagsIn.Title = "No Tags"
	noTagsIn.Tags = nil
	noTags := createEntry(t, svc, col, noTagsIn)
	noTags = publishEntry(t, svc, col, noTags.ID)
	setPublishedAt(t, pool, noTags.ID, ptrTime(base.Add(4*time.Hour)))

	poolFn := func(context.Context) (*pgxpool.Pool, error) { return pool, nil }
	reg := newRegistrar()
	require.NoError(t, RegisterRoutes(reg, poolFn, RouteOptions{
		DefaultLang: DefaultLang,
		Collections: []Collection{{Key: col, BasePath: "/blog", PageSize: 12, Tags: true}},
	}))
	load := func(slug string) map[string]any {
		t.Helper()
		got, err := reg.loaders["/blog/:slug"](ctx, renderx.Params{"slug": slug})
		require.NoError(t, err)
		return got.(map[string]any)
	}

	props := load(prefix + "b")
	related, ok := props["related"].([]map[string]any)
	require.True(t, ok, "related is an array of cards")
	require.Len(t, related, 1, "only entries sharing a tag are related")
	assert.Equal(t, prefix+"c", related[0]["slug"])
	assert.Equal(t, "Last", related[0]["title"])
	assert.Contains(t, related[0], "excerpt")
	assert.Contains(t, related[0], "cover_url")
	assert.Contains(t, related[0], "tags")
	assert.Contains(t, related[0], "lang")
	assert.Contains(t, related[0], "published_at")

	prev, ok := props["prev"].(map[string]any)
	require.True(t, ok, "middle entry has an older prev")
	assert.Equal(t, prefix+"a", prev["slug"])
	next, ok := props["next"].(map[string]any)
	require.True(t, ok, "middle entry has a newer next")
	assert.Equal(t, prefix+"c", next["slug"])

	assert.Equal(t, []map[string]string{
		{"name": "Home", "url": "/"},
		{"name": CollectionDisplayName(col), "url": "/blog"},
		{"name": "Middle", "url": "/blog/" + prefix + "b"},
	}, props["breadcrumbs"])

	// Boundaries: oldest has no prev; newest has no next.
	oldest := load(prefix + "a")
	assert.Nil(t, oldest["prev"])
	assert.NotNil(t, oldest["next"])

	// No tags: related is an empty JSON array and the page still loads.
	empty := load(prefix + "notags")
	emptyRelated, ok := empty["related"].([]map[string]any)
	require.True(t, ok)
	assert.Empty(t, emptyRelated)
	assert.NotNil(t, emptyRelated)
	assert.Equal(t, "No Tags", empty["entry"].(map[string]any)["title"])
	assert.NotNil(t, empty["prev"])

	// Newest published entry has no next.
	newest := load(prefix + "notags")
	assert.Nil(t, newest["next"])
}

func ptrTime(t time.Time) *time.Time { return &t }
