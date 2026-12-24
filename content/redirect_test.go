package content

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedirectPathForBase(t *testing.T) {
	cases := []struct {
		path       string
		lang, slug string
		ok         bool
	}{
		{"/blog/hello", "zh-CN", "hello", true},
		{"/blog/lang/en/hello", "en", "hello", true},
		// List/tag/page shapes are never redirect candidates.
		{"/blog/page/2", "", "", false},
		{"/blog/tag/renderx", "", "", false},
		{"/blog/lang/en", "", "", false},
		{"/blog/lang/en/page/2", "", "", false},
		{"/blog/lang/en/tag/renderx", "", "", false},
		{"/blog", "", "", false},
		{"/blog/", "", "", false},
		{"/pricing", "", "", false},
		// Reserved words, the default language under a prefix, and malformed values.
		{"/blog/lang", "", "", false},
		{"/blog/page", "", "", false},
		{"/blog/lang/en/tag", "", "", false},
		{"/blog/lang/zh-CN/hello", "", "", false},
		{"/blog/lang/x_y/hello", "", "", false},
		{"/blog/Hello", "", "", false},
		{"/blog/hello/", "", "", false},
	}
	for _, tc := range cases {
		lang, slug, ok := redirectPathForBase(tc.path, "/blog", "zh-CN", true)
		assert.Equal(t, tc.ok, ok, tc.path)
		if tc.ok {
			assert.Equal(t, tc.lang, lang, tc.path)
			assert.Equal(t, tc.slug, slug, tc.path)
		}
	}

	// A different base path works the same way.
	lang, slug, ok := redirectPathForBase("/guides/hello", "/guides", "en", false)
	require.True(t, ok)
	assert.Equal(t, "en", lang)
	assert.Equal(t, "hello", slug)

	// Without MultiLang the language-prefixed detail shape is not a redirect.
	_, _, ok = redirectPathForBase("/blog/lang/en/hello", "/blog", "zh-CN", false)
	assert.False(t, ok)
}

func mustCreatePublished(t *testing.T, svc *Service, col, lang, slug string) Entry {
	t.Helper()
	e := createEntry(t, svc, col, entryInput(slug, lang))
	return publishEntry(t, svc, col, e.ID)
}

// mustRename moves a published entry to a new slug. keep is what the caller
// sends back as redirect_from; nil models a caller that repeats nothing.
func mustRename(t *testing.T, svc *Service, col, lang string, id uuid.UUID, to string, keep []string) Entry {
	t.Helper()
	in := entryInput(to, lang)
	in.RedirectFrom = keep
	require.NoError(t, ValidateEntryInput(&in, lang))
	e, err := svc.Update(context.Background(), col, id, in)
	require.NoError(t, err)
	return e
}

func lookupRedirect(t *testing.T, pool *pgxpool.Pool, col, lang, from string) (string, bool) {
	t.Helper()
	to, ok, err := LookupRedirect(context.Background(), pool, col, lang, from)
	require.NoError(t, err)
	return to, ok
}

func TestLookupRedirectGuardsBothEnds(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	lang := DefaultLang
	a, b := col+"-ra", col+"-rb"

	ea := mustCreatePublished(t, svc, col, lang, a)
	mustRename(t, svc, col, lang, ea.ID, b, nil)
	to, ok := lookupRedirect(t, pool, col, lang, a)
	require.True(t, ok)
	require.Equal(t, b, to)

	// The freed slug is reused by a new entry. While it is a draft the mapping
	// row is untouched, but the redirect is suspended...
	createEntry(t, svc, col, entryInput(a, lang))
	var rows int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM content_redirect WHERE collection=$1 AND lang=$2 AND from_slug=$3`,
		col, lang, a).Scan(&rows))
	require.Equal(t, 1, rows, "the mapping is suspended, not deleted, while the newcomer is a draft")
	_, ok = lookupRedirect(t, pool, col, lang, a)
	assert.False(t, ok, "an entry that owns the source slug wins")

	// ...and publishing the newcomer retires the mapping.
	newcomer, found, err := AdminGetBySlug(ctx, pool, col, lang, a)
	require.NoError(t, err)
	require.True(t, found)
	publishEntry(t, svc, col, newcomer.ID)
	_, ok = lookupRedirect(t, pool, col, lang, a)
	assert.False(t, ok)

	// The target must be live: a mapping to a draft or to a missing slug is
	// never served, even when a row survives.
	x, y, d := col+"-rx", col+"-ry", col+"-rd"
	createEntry(t, svc, col, entryInput(d, lang))
	_, err = pool.Exec(ctx,
		`INSERT INTO content_redirect (collection, lang, from_slug, to_slug) VALUES ($1,$2,$3,$4), ($1,$2,$5,$6)`,
		col, lang, x, d, y, col+"-missing")
	require.NoError(t, err)
	for _, from := range []string{x, y} {
		_, ok := lookupRedirect(t, pool, col, lang, from)
		assert.False(t, ok, "%s must not 301 to a 404", from)
	}
}

func TestRenameTwiceStaysOneHop(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	lang := DefaultLang
	a, b, c := col+"-ca", col+"-cb", col+"-cc"

	e := mustCreatePublished(t, svc, col, lang, a)
	e = mustRename(t, svc, col, lang, e.ID, b, nil)
	mustRename(t, svc, col, lang, e.ID, c, nil) // the caller repeats no earlier slug

	for _, from := range []string{a, b} {
		to, ok := lookupRedirect(t, pool, col, lang, from)
		require.True(t, ok, from)
		assert.Equal(t, c, to, "%s must reach the entry in one hop", from)
	}
	var stale int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM content_redirect WHERE collection=$1 AND lang=$2 AND to_slug=$3`,
		col, lang, b).Scan(&stale))
	assert.Zero(t, stale, "no row may keep pointing at the abandoned slug")
	got, found, err := AdminGetBySlug(ctx, pool, col, lang, c)
	require.NoError(t, err)
	require.True(t, found)
	assert.ElementsMatch(t, []string{a, b}, got.RedirectFrom)

	// Unpublishing drops the live entries; republishing rebuilds them.
	_, err = svc.Unpublish(ctx, col, e.ID)
	require.NoError(t, err)
	_, ok := lookupRedirect(t, pool, col, lang, a)
	assert.False(t, ok)
	_, err = svc.Publish(ctx, col, e.ID)
	require.NoError(t, err)
	to, ok := lookupRedirect(t, pool, col, lang, a)
	require.True(t, ok)
	assert.Equal(t, c, to)
}

func TestIngestRenameKeepsAccumulatedRedirects(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	lang := DefaultLang
	a, b, c := col+"-ia", col+"-ib", col+"-ic"

	f := Front{Title: "Ingest rename " + col, Slug: a, Excerpt: "e", Tags: StringList{"testing"},
		Lang: lang, ExternalID: col + "ext"}
	require.NoError(t, ValidateFront(&f, lang))
	res, err := svc.IngestUpsert(ctx, col, f, "## body", "test", CanonicalHash(f, "## body"))
	require.NoError(t, err)
	require.True(t, res.Created)
	publishEntry(t, svc, col, res.Entry.ID)
	mustRename(t, svc, col, lang, res.Entry.ID, b, nil) // A is now a redirect source
	_, err = svc.Unpublish(ctx, col, res.Entry.ID)
	require.NoError(t, err)

	// The AI re-delivers the same external_id under a new slug and repeats no
	// redirect_from: the sources the row accumulated must survive the rename.
	f.Slug = c
	require.NoError(t, ValidateFront(&f, lang))
	res, err = svc.IngestUpsert(ctx, col, f, "## body 2", "test", CanonicalHash(f, "## body 2"))
	require.NoError(t, err)
	require.True(t, res.Updated)
	assert.ElementsMatch(t, []string{a, b}, res.Entry.RedirectFrom)

	_, err = svc.Publish(ctx, col, res.Entry.ID)
	require.NoError(t, err)
	for _, from := range []string{a, b} {
		to, ok := lookupRedirect(t, pool, col, lang, from)
		require.True(t, ok, from)
		assert.Equal(t, c, to)
	}
}

func TestRedirectMiddleware(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	a, b := col+"-ma", col+"-mb"
	ea := mustCreatePublished(t, svc, col, DefaultLang, a)
	mustRename(t, svc, col, DefaultLang, ea.ID, b, nil)
	e1, e2 := col+"-me1", col+"-me2"
	ee := mustCreatePublished(t, svc, col, "en", e1)
	mustRename(t, svc, col, "en", ee.ID, e2, nil)

	var passed int
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		passed++
		w.WriteHeader(http.StatusTeapot)
	})
	opts := RouteOptions{
		DefaultLang: DefaultLang,
		MultiLang:   true,
		Collections: []Collection{{Key: col, BasePath: "/blog", PageSize: 12, Tags: true}},
	}
	mw := RedirectMiddleware(pool, opts, next)
	do := func(method, target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
		return rec
	}

	rec := do(http.MethodGet, "/blog/"+a+"?utm_source=newsletter")
	assert.Equal(t, http.StatusMovedPermanently, rec.Code)
	assert.Equal(t, "/blog/"+b+"?utm_source=newsletter", rec.Header().Get("Location"))
	assert.Equal(t, "public, max-age=300", rec.Header().Get("Cache-Control"))

	rec = do(http.MethodHead, "/blog/"+a)
	assert.Equal(t, http.StatusMovedPermanently, rec.Code)
	assert.Empty(t, rec.Body.String())

	rec = do(http.MethodGet, "/blog/lang/en/"+e1)
	assert.Equal(t, http.StatusMovedPermanently, rec.Code)
	assert.Equal(t, "/blog/lang/en/"+e2, rec.Header().Get("Location"))
	assert.Zero(t, passed, "redirects must not reach the page handler")

	// Page 1 is the index, in either language shape, and keeps the query.
	rec = do(http.MethodGet, "/blog/page/1?utm=x")
	assert.Equal(t, http.StatusMovedPermanently, rec.Code)
	assert.Equal(t, "/blog?utm=x", rec.Header().Get("Location"))
	rec = do(http.MethodGet, "/blog/lang/en/page/1")
	assert.Equal(t, http.StatusMovedPermanently, rec.Code)
	assert.Equal(t, "/blog/lang/en", rec.Header().Get("Location"))

	// Everything that is not a live detail-shaped redirect falls through.
	passthrough := []string{
		"/blog/page/2", "/blog/tag/renderx", "/blog/lang/en", "/blog/lang/en/page/2",
		"/blog/lang/en/tag/renderx", "/blog/" + col + "unknown", "/blog", "/pricing",
		"/blog/lang/zh-CN/" + a,
		"/blog/lang/xx/page/1", // no published entries in that language: 404, not 301
	}
	for _, target := range passthrough {
		rec := do(http.MethodGet, target)
		assert.Equal(t, http.StatusTeapot, rec.Code, target)
		assert.Empty(t, rec.Header().Get("Location"), target)
	}
	assert.Equal(t, len(passthrough), passed)
	rec = do(http.MethodPost, "/blog/"+a)
	assert.Equal(t, http.StatusTeapot, rec.Code, "non-GET/HEAD never redirect")

	// No live target: step aside instead of 301-ing into a 404.
	_, err := svc.Unpublish(ctx, col, ea.ID)
	require.NoError(t, err)
	rec = do(http.MethodGet, "/blog/"+a)
	assert.Equal(t, http.StatusTeapot, rec.Code)
}

func TestRedirectMiddlewareMultiCollectionIsolation(t *testing.T) {
	pool := testPool(t)
	colA := testCollection(t, pool)
	colB := testCollection(t, pool)
	svc := NewService(pool, Hooks{})

	run := func(col, base string) {
		oldSlug, newSlug := col+"-old", col+"-new"
		e := mustCreatePublished(t, svc, col, DefaultLang, oldSlug)
		mustRename(t, svc, col, DefaultLang, e.ID, newSlug, nil)
	}
	run(colA, "/blog")
	run(colB, "/guides")

	var passed int
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		passed++
		w.WriteHeader(http.StatusTeapot)
	})
	opts := RouteOptions{
		DefaultLang: DefaultLang,
		MultiLang:   true,
		Collections: []Collection{
			{Key: colA, BasePath: "/blog"},
			{Key: colB, BasePath: "/guides"},
		},
	}
	mw := RedirectMiddleware(pool, opts, next)
	do := func(target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		return rec
	}
	rec := do("/blog/" + colA + "-old")
	require.Equal(t, http.StatusMovedPermanently, rec.Code)
	assert.Equal(t, "/blog/"+colA+"-new", rec.Header().Get("Location"))
	rec = do("/guides/" + colB + "-old")
	require.Equal(t, http.StatusMovedPermanently, rec.Code)
	assert.Equal(t, "/guides/"+colB+"-new", rec.Header().Get("Location"))
	// One collection's slug map is not visible under the other's base path.
	rec = do("/guides/" + colA + "-old")
	assert.Equal(t, http.StatusTeapot, rec.Code)
	assert.Equal(t, 1, passed, "only the cross-collection lookup reached next")
}

// TestDeleteDraftRestoresOriginalRedirect: a draft may temporarily occupy a
// slug that another entry declares in redirect_from. Deleting that draft must
// not delete the other entry's mapping — the 301 resumes once the slug is free.
func TestDeleteDraftRestoresOriginalRedirect(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	oldSlug, newSlug := col+"-da", col+"-db"
	lang := DefaultLang

	e := mustCreatePublished(t, svc, col, lang, oldSlug)
	mustRename(t, svc, col, lang, e.ID, newSlug, nil)
	to, ok := lookupRedirect(t, pool, col, lang, oldSlug)
	require.True(t, ok)
	require.Equal(t, newSlug, to)

	d := createEntry(t, svc, col, entryInput(oldSlug, lang))
	_, ok = lookupRedirect(t, pool, col, lang, oldSlug)
	assert.False(t, ok, "the draft owns the slug while it exists")

	require.NoError(t, svc.Delete(ctx, col, d.ID))
	to, ok = lookupRedirect(t, pool, col, lang, oldSlug)
	assert.True(t, ok, "the original entry's 301 must survive the draft's deletion")
	assert.Equal(t, newSlug, to)

	// Deleting the target itself still removes the mappings that die with it.
	require.NoError(t, svc.Delete(ctx, col, e.ID))
	_, ok = lookupRedirect(t, pool, col, lang, oldSlug)
	assert.False(t, ok)
}

// TestSameSlugUpdateRedirectSemantics: omitting redirect_from on a same-slug
// update keeps the accumulated 301s (the REST API default), while an explicit
// empty list clears them (how the admin console removes a redirect).
func TestSameSlugUpdateRedirectSemantics(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	lang := DefaultLang
	oldSlug, newSlug := col+"-sa", col+"-sb"

	e := mustCreatePublished(t, svc, col, lang, oldSlug)
	e = mustRename(t, svc, col, lang, e.ID, newSlug, nil)
	require.Equal(t, []string{oldSlug}, e.RedirectFrom)

	// Omitted redirect_from (nil after decoding) preserves the accumulated list.
	in := entryInput(newSlug, lang)
	in.Title = "Edited title"
	require.NoError(t, ValidateEntryInput(&in, lang))
	require.Nil(t, in.RedirectFrom)
	e, err := svc.Update(ctx, col, e.ID, in)
	require.NoError(t, err)
	assert.Equal(t, []string{oldSlug}, e.RedirectFrom)
	to, ok := lookupRedirect(t, pool, col, lang, oldSlug)
	require.True(t, ok, "omitted redirect_from must not drop the 301")
	assert.Equal(t, newSlug, to)

	// An explicit empty list clears both the row field and the active map.
	clear := entryInput(newSlug, lang)
	clear.RedirectFrom = []string{}
	require.NoError(t, ValidateEntryInput(&clear, lang))
	require.NotNil(t, clear.RedirectFrom)
	e, err = svc.Update(ctx, col, e.ID, clear)
	require.NoError(t, err)
	assert.Empty(t, e.RedirectFrom)
	_, ok = lookupRedirect(t, pool, col, lang, oldSlug)
	assert.False(t, ok, "an explicit [] clears the redirect map")
}

// TestRenameAtRedirectLimit: an entry that already carries the maximum number
// of redirect_from entries cannot silently append a 17th; the rename returns
// an actionable ErrRedirectLimit and succeeds once the caller trims the list.
func TestRenameAtRedirectLimit(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	lang := DefaultLang
	slug := col + "-cur"
	next := col + "-next"

	sources := make([]string, 0, MaxRedirects)
	in := entryInput(slug, lang)
	for i := 0; i < MaxRedirects; i++ {
		sources = append(sources, fmt.Sprintf("%s-r%02d", col, i))
	}
	in.RedirectFrom = sources
	require.NoError(t, ValidateEntryInput(&in, lang))
	e, err := svc.Create(ctx, col, in, "test")
	require.NoError(t, err)
	publishEntry(t, svc, col, e.ID)

	rename := entryInput(next, lang)
	require.NoError(t, ValidateEntryInput(&rename, lang))
	_, err = svc.Update(ctx, col, e.ID, rename)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrRedirectLimit)
	assert.Contains(t, err.Error(), "remove one entry")

	// Trimming one entry leaves room for the auto-added old slug.
	trimmed := entryInput(next, lang)
	trimmed.RedirectFrom = append([]string{}, sources[:MaxRedirects-1]...)
	require.NoError(t, ValidateEntryInput(&trimmed, lang))
	e, err = svc.Update(ctx, col, e.ID, trimmed)
	require.NoError(t, err)
	assert.Len(t, e.RedirectFrom, MaxRedirects)
	assert.Contains(t, e.RedirectFrom, slug)
	to, ok := lookupRedirect(t, pool, col, lang, slug)
	require.True(t, ok)
	assert.Equal(t, next, to)
}
