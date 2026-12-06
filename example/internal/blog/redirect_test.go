package blog

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedirectPath(t *testing.T) {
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
		lang, slug, ok := redirectPath(tc.path, "zh-CN")
		assert.Equal(t, tc.ok, ok, tc.path)
		if tc.ok {
			assert.Equal(t, tc.lang, lang, tc.path)
			assert.Equal(t, tc.slug, slug, tc.path)
		}
	}
}

// slugPrefix returns a unique slug-safe prefix and registers a cleanup that
// removes every post and redirect created under it, in the given language.
func slugPrefix(t *testing.T, pool *pgxpool.Pool, langs ...string) string {
	t.Helper()
	prefix := fmt.Sprintf("t%d-", time.Now().UnixNano())
	ctx := context.Background()
	t.Cleanup(func() {
		for _, lang := range langs {
			like := prefix + "%"
			_, _ = pool.Exec(ctx,
				`DELETE FROM blog_redirect WHERE lang=$1 AND (from_slug LIKE $2 OR to_slug LIKE $2)`, lang, like)
			_, _ = pool.Exec(ctx, `DELETE FROM blog_post WHERE lang=$1 AND slug LIKE $2`, lang, like)
		}
	})
	return prefix
}

func mustPublish(t *testing.T, pool *pgxpool.Pool, lang, slug string) {
	t.Helper()
	ctx := context.Background()
	in := input(slug, lang)
	require.NoError(t, ValidatePostInput(&in, lang))
	_, err := Create(ctx, pool, in, "test")
	require.NoError(t, err)
	_, err = Publish(ctx, pool, lang, slug)
	require.NoError(t, err)
}

// mustRename moves a published post to a new slug. keep is what the caller
// sends back as redirect_from; nil models a caller that repeats nothing.
func mustRename(t *testing.T, pool *pgxpool.Pool, lang, from, to string, keep []string) Post {
	t.Helper()
	ctx := context.Background()
	in := input(to, lang)
	in.RedirectFrom = keep
	require.NoError(t, ValidatePostInput(&in, lang))
	p, err := Update(ctx, pool, lang, from, in)
	require.NoError(t, err)
	return p
}

func lookup(t *testing.T, pool *pgxpool.Pool, lang, from string) (string, bool) {
	t.Helper()
	to, ok, err := LookupRedirect(context.Background(), pool, lang, from)
	require.NoError(t, err)
	return to, ok
}

func TestLookupRedirectGuardsBothEnds(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	prefix := slugPrefix(t, pool, DefaultLang)
	a, b := prefix+"ra", prefix+"rb"
	lang := DefaultLang

	mustPublish(t, pool, lang, a)
	mustRename(t, pool, lang, a, b, nil)
	to, ok := lookup(t, pool, lang, a)
	require.True(t, ok)
	require.Equal(t, b, to)

	// The freed slug is reused by a new post. While it is a draft the mapping
	// row is untouched, but the redirect is suspended...
	in := input(a, lang)
	require.NoError(t, ValidatePostInput(&in, lang))
	_, err := Create(ctx, pool, in, "test")
	require.NoError(t, err)
	var rows int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM blog_redirect WHERE lang=$1 AND from_slug=$2`, lang, a).Scan(&rows))
	require.Equal(t, 1, rows, "the mapping is suspended, not deleted, while the newcomer is a draft")
	_, ok = lookup(t, pool, lang, a)
	assert.False(t, ok, "a post that owns the source slug wins")

	// ...and publishing the newcomer retires the mapping.
	_, err = Publish(ctx, pool, lang, a)
	require.NoError(t, err)
	_, ok = lookup(t, pool, lang, a)
	assert.False(t, ok)

	// The target must be live: a mapping to a draft or to a missing slug is
	// never served, even when a row survives.
	x, y, d := prefix+"rx", prefix+"ry", prefix+"rd"
	draft := input(d, lang)
	require.NoError(t, ValidatePostInput(&draft, lang))
	_, err = Create(ctx, pool, draft, "test")
	require.NoError(t, err)
	_, err = pool.Exec(ctx,
		`INSERT INTO blog_redirect (lang, from_slug, to_slug) VALUES ($1,$2,$3), ($1,$4,$5)`,
		lang, x, d, y, prefix+"missing")
	require.NoError(t, err)
	for _, from := range []string{x, y} {
		_, ok := lookup(t, pool, lang, from)
		assert.False(t, ok, "%s must not 301 to a 404", from)
	}
}

func TestRenameTwiceStaysOneHop(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	prefix := slugPrefix(t, pool, DefaultLang)
	a, b, c := prefix+"ca", prefix+"cb", prefix+"cc"
	lang := DefaultLang

	mustPublish(t, pool, lang, a)
	mustRename(t, pool, lang, a, b, nil)
	mustRename(t, pool, lang, b, c, nil) // the caller repeats no earlier slug

	for _, from := range []string{a, b} {
		to, ok := lookup(t, pool, lang, from)
		require.True(t, ok, from)
		assert.Equal(t, c, to, "%s must reach the post in one hop", from)
	}
	var stale int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM blog_redirect WHERE lang=$1 AND to_slug=$2`, lang, b).Scan(&stale))
	assert.Zero(t, stale, "no row may keep pointing at the abandoned slug")
	got, found, err := AdminGet(ctx, pool, lang, c)
	require.NoError(t, err)
	require.True(t, found)
	assert.ElementsMatch(t, []string{a, b}, got.RedirectFrom)

	// Unpublishing drops the live entries; republishing rebuilds them.
	_, err = Unpublish(ctx, pool, lang, c)
	require.NoError(t, err)
	_, ok := lookup(t, pool, lang, a)
	assert.False(t, ok)
	_, err = Publish(ctx, pool, lang, c)
	require.NoError(t, err)
	to, ok := lookup(t, pool, lang, a)
	require.True(t, ok)
	assert.Equal(t, c, to)
}

func TestIngestRenameKeepsAccumulatedRedirects(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	prefix := slugPrefix(t, pool, DefaultLang)
	a, b, c := prefix+"ia", prefix+"ib", prefix+"ic"
	lang := DefaultLang

	f := Front{Title: "Ingest rename " + prefix, Slug: a, Excerpt: "e", Tags: StringList{"testing"}, Lang: lang, ExternalID: prefix + "ext"}
	require.NoError(t, ValidateFront(&f, lang))
	res, err := IngestUpsert(ctx, pool, f, "## body", "test", CanonicalHash(f, "## body"))
	require.NoError(t, err)
	require.True(t, res.Created)
	_, err = Publish(ctx, pool, lang, a)
	require.NoError(t, err)
	mustRename(t, pool, lang, a, b, nil) // A is now a redirect source
	_, err = Unpublish(ctx, pool, lang, b)
	require.NoError(t, err)

	// The AI re-delivers the same external_id under a new slug and repeats no
	// redirect_from: the sources the row accumulated must survive the rename.
	f.Slug = c
	require.NoError(t, ValidateFront(&f, lang))
	res, err = IngestUpsert(ctx, pool, f, "## body 2", "test", CanonicalHash(f, "## body 2"))
	require.NoError(t, err)
	require.True(t, res.Updated)
	assert.ElementsMatch(t, []string{a, b}, res.Post.RedirectFrom)

	_, err = Publish(ctx, pool, lang, c)
	require.NoError(t, err)
	for _, from := range []string{a, b} {
		to, ok := lookup(t, pool, lang, from)
		require.True(t, ok, from)
		assert.Equal(t, c, to)
	}
}

func TestRedirectMiddleware(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	prefix := slugPrefix(t, pool, DefaultLang, "en")
	a, b := prefix+"ma", prefix+"mb"
	mustPublish(t, pool, DefaultLang, a)
	mustRename(t, pool, DefaultLang, a, b, nil)
	e1, e2 := prefix+"me1", prefix+"me2"
	mustPublish(t, pool, "en", e1)
	mustRename(t, pool, "en", e1, e2, nil)

	var passed int
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		passed++
		w.WriteHeader(http.StatusTeapot)
	})
	mw := RedirectMiddleware(pool, DefaultLang, next)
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
		"/blog/lang/en/tag/renderx", "/blog/" + prefix + "unknown", "/blog", "/pricing",
		"/blog/lang/zh-CN/" + a,
		"/blog/lang/xx/page/1", // no published posts in that language: 404, not 301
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
	_, err := Unpublish(ctx, pool, DefaultLang, b)
	require.NoError(t, err)
	rec = do(http.MethodGet, "/blog/"+a)
	assert.Equal(t, http.StatusTeapot, rec.Code)
}

// TestDeleteDraftRestoresOriginalRedirect: a draft may temporarily occupy a
// slug that another post declares in redirect_from. Deleting that draft must
// not delete the other post's mapping — the 301 resumes once the slug is free.
func TestDeleteDraftRestoresOriginalRedirect(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	prefix := slugPrefix(t, pool, DefaultLang)
	oldSlug, newSlug := prefix+"da", prefix+"db"
	lang := DefaultLang

	mustPublish(t, pool, lang, oldSlug)
	mustRename(t, pool, lang, oldSlug, newSlug, nil)
	to, ok := lookup(t, pool, lang, oldSlug)
	require.True(t, ok)
	require.Equal(t, newSlug, to)

	draft := input(oldSlug, lang)
	require.NoError(t, ValidatePostInput(&draft, lang))
	_, err := Create(ctx, pool, draft, "test")
	require.NoError(t, err)
	_, ok = lookup(t, pool, lang, oldSlug)
	assert.False(t, ok, "the draft owns the slug while it exists")

	require.NoError(t, Delete(ctx, pool, lang, oldSlug))
	to, ok = lookup(t, pool, lang, oldSlug)
	assert.True(t, ok, "the original post's 301 must survive the draft's deletion")
	assert.Equal(t, newSlug, to)

	// Deleting the target itself still removes the mappings that die with it.
	require.NoError(t, Delete(ctx, pool, lang, newSlug))
	_, ok = lookup(t, pool, lang, oldSlug)
	assert.False(t, ok)
}
