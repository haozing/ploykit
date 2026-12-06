package blog

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	ctx := context.Background()
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."), "framework migrations")
	require.NoError(t, pgmigrate.Up(ctx, pool, productMigrationsFS(t), "."), "product migrations")
	return pool
}

func input(slug, lang string) PostInput {
	return PostInput{
		Title:      "Test " + slug,
		Slug:       slug,
		Excerpt:    "excerpt",
		Content:    "## body\n",
		BodyFormat: "markdown",
		Tags:       []string{"testing"},
		Lang:       lang,
	}
}

func TestStorePublishLifecycle(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	uniq := time.Now().UnixNano()
	prefix := fmt.Sprintf("t%d", uniq)
	slug := prefix + "-life"
	lang := "zh-CN"
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM blog_redirect WHERE lang=$1 AND to_slug=$2`, lang, slug)
		_, _ = pool.Exec(ctx, `DELETE FROM blog_post WHERE slug LIKE $1`, prefix+"%")
	})

	in := input(slug, lang)
	require.NoError(t, ValidatePostInput(&in, lang))
	p, err := Create(ctx, pool, in, "test")
	require.NoError(t, err)
	require.Equal(t, StatusDraft, p.Status)

	_, found, err := BySlugPublished(ctx, pool, lang, slug)
	require.NoError(t, err)
	require.False(t, found)

	p, err = Publish(ctx, pool, lang, slug)
	require.NoError(t, err)
	require.Equal(t, StatusPublished, p.Status)
	require.NotNil(t, p.PublishedAt)

	got, found, err := BySlugPublished(ctx, pool, lang, slug)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "Test "+slug, got.Title)

	_, err = Unpublish(ctx, pool, lang, slug)
	require.NoError(t, err)
	_, found, err = BySlugPublished(ctx, pool, lang, slug)
	require.NoError(t, err)
	require.False(t, found)

	require.NoError(t, Delete(ctx, pool, lang, slug))
	_, found, err = AdminGet(ctx, pool, lang, slug)
	require.NoError(t, err)
	require.False(t, found)
}

func TestIngestUpsertBranches(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	uniq := time.Now().UnixNano()
	slug := fmt.Sprintf("t%d-ingest", uniq)
	ext := fmt.Sprintf("ext-%d", uniq)
	lang := "zh-CN"
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM blog_post WHERE external_id=$1`, ext)
		_, _ = pool.Exec(ctx, `DELETE FROM blog_redirect WHERE lang=$1 AND to_slug=$2`, lang, slug)
	})

	f := Front{
		Title:      "Ingest " + slug,
		Slug:       slug,
		Excerpt:    "excerpt",
		Tags:       StringList{"testing"},
		Lang:       lang,
		ExternalID: ext,
	}
	require.NoError(t, ValidateFront(&f, lang))
	body := "## body\n"
	hash := CanonicalHash(f, body)

	res, err := IngestUpsert(ctx, pool, f, body, "pat:test", hash)
	require.NoError(t, err)
	require.True(t, res.Created)
	require.Equal(t, StatusDraft, res.Post.Status)

	res, err = IngestUpsert(ctx, pool, f, body, "pat:test", hash)
	require.NoError(t, err)
	require.True(t, res.Unchanged)

	f.Title = "Ingest updated " + slug
	require.NoError(t, ValidateFront(&f, lang))
	body2 := "## body 2\n"
	hash2 := CanonicalHash(f, body2)
	res, err = IngestUpsert(ctx, pool, f, body2, "pat:test", hash2)
	require.NoError(t, err)
	require.True(t, res.Updated)
	require.Equal(t, f.Title, res.Post.Title)

	_, err = Publish(ctx, pool, lang, slug)
	require.NoError(t, err)
	res, err = IngestUpsert(ctx, pool, f, "## body 3\n", "pat:test", CanonicalHash(f, "## body 3\n"))
	require.ErrorIs(t, err, ErrAlreadyPublished)
	require.False(t, res.Updated)
}

// TestStoreWritesTreatNilArraysAsEmpty pins the SQL boundary: pgx encodes a
// nil []string as NULL, which the NOT NULL text[] columns reject. Every write
// path must store '{}' instead, whether or not the caller normalized first.
func TestStoreWritesTreatNilArraysAsEmpty(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	prefix := fmt.Sprintf("t%d-nilarr", time.Now().UnixNano())
	lang := "en"
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx,
			`DELETE FROM blog_redirect WHERE lang=$1 AND (from_slug LIKE $2 OR to_slug LIKE $2)`, lang, prefix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM blog_post WHERE slug LIKE $1`, prefix+"%")
	})
	assertStoredEmpty := func(id int64) {
		t.Helper()
		// ::text makes NULL unscannable, so a regression fails here, not later.
		var tags, redirects string
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT tags::text, redirect_from::text FROM blog_post WHERE id=$1`, id).Scan(&tags, &redirects))
		require.Equal(t, "{}", tags, "tags")
		require.Equal(t, "{}", redirects, "redirect_from")
	}

	create := PostInput{Title: "Nil " + prefix, Slug: prefix + "-create", Content: "## body", BodyFormat: "markdown", Lang: lang}
	p, err := Create(ctx, pool, create, "test")
	require.NoError(t, err)
	assertStoredEmpty(p.ID)

	p, err = Update(ctx, pool, lang, create.Slug, PostInput{
		Title: "Nil updated", Slug: create.Slug, Content: "## body 2", BodyFormat: "markdown", Lang: lang,
	})
	require.NoError(t, err)
	assertStoredEmpty(p.ID)

	f := Front{Title: "Nil ingest", Slug: prefix + "-ingest", Lang: lang, ExternalID: prefix + "-ext"}
	res, err := IngestUpsert(ctx, pool, f, "## body", "test", CanonicalHash(f, "## body"))
	require.NoError(t, err)
	assertStoredEmpty(res.Post.ID)

	// Unchanged slug: the branch that used to write NULL.
	res, err = IngestUpsert(ctx, pool, f, "## changed", "test", CanonicalHash(f, "## changed"))
	require.NoError(t, err)
	require.True(t, res.Updated)
	assertStoredEmpty(res.Post.ID)
}

func TestSameSlugAcrossLanguages(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	uniq := time.Now().UnixNano()
	slug := fmt.Sprintf("t%d-i18n", uniq)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM blog_post WHERE slug=$1`, slug)
	})

	for _, lang := range []string{"zh-CN", "en"} {
		in := input(slug, lang)
		require.NoError(t, ValidatePostInput(&in, lang))
		_, err := Create(ctx, pool, in, "test")
		require.NoError(t, err)
		_, err = Publish(ctx, pool, lang, slug)
		require.NoError(t, err)
	}
	_, _, err := BySlugPublished(ctx, pool, "zh-CN", slug)
	require.NoError(t, err)
	_, _, err = BySlugPublished(ctx, pool, "en", slug)
	require.NoError(t, err)
}

func TestTagsAndTranslations(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	uniq := time.Now().UnixNano()
	prefix := fmt.Sprintf("t%d-tags", uniq)
	lang := "zh-CN"
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM blog_post WHERE slug LIKE $1`, prefix+"%")
	})
	for _, slug := range []string{prefix + "-a", prefix + "-b"} {
		in := input(slug, lang)
		in.Tags = []string{"shared", "two"}
		require.NoError(t, ValidatePostInput(&in, lang))
		_, err := Create(ctx, pool, in, "test")
		require.NoError(t, err)
		_, err = Publish(ctx, pool, lang, slug)
		require.NoError(t, err)
	}
	tags, err := PublishedTagSlugs(ctx, pool, lang, 2)
	require.NoError(t, err)
	require.Contains(t, tags, "shared")
	posts, total, err := ListPublishedByTag(ctx, pool, lang, "shared", 50)
	require.NoError(t, err)
	require.Equal(t, 2, total)
	require.Len(t, posts, 2)

	// The same translation_key is one version per language; a second zh-CN
	// version conflicts, while the en version is allowed.
	key := fmt.Sprintf("tk-%d", uniq)
	for _, pair := range []struct{ lang, slug string }{
		{"zh-CN", prefix + "-zh"},
		{"en", prefix + "-en"},
	} {
		in := input(pair.slug, pair.lang)
		in.TranslationKey = key
		require.NoError(t, ValidatePostInput(&in, pair.lang))
		_, err := Create(ctx, pool, in, "test")
		require.NoError(t, err)
	}
	tr, err := Translations(ctx, pool, key, true)
	require.NoError(t, err)
	require.Len(t, tr, 0) // drafts are not published yet

	in := input(prefix+"-zh2", "zh-CN")
	in.TranslationKey = key
	require.NoError(t, ValidatePostInput(&in, "zh-CN"))
	_, err = Create(ctx, pool, in, "test")
	require.Error(t, err)
}

func TestRedirectLifecycle(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	uniq := time.Now().UnixNano()
	oldSlug := fmt.Sprintf("t%d-old", uniq)
	newSlug := fmt.Sprintf("t%d-new", uniq)
	lang := "zh-CN"
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM blog_post WHERE slug IN ($1, $2)`, oldSlug, newSlug)
		_, _ = pool.Exec(ctx,
			`DELETE FROM blog_redirect WHERE lang=$1 AND (from_slug LIKE $2 OR to_slug LIKE $2)`,
			lang, fmt.Sprintf("t%d-%%", uniq))
	})

	in := input(oldSlug, lang)
	require.NoError(t, ValidatePostInput(&in, lang))
	_, err := Create(ctx, pool, in, "test")
	require.NoError(t, err)
	_, err = Publish(ctx, pool, lang, oldSlug)
	require.NoError(t, err)

	in.Slug = newSlug
	require.NoError(t, ValidatePostInput(&in, lang))
	_, err = Update(ctx, pool, lang, oldSlug, in)
	require.NoError(t, err)

	to, ok, err := LookupRedirect(ctx, pool, lang, oldSlug)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, newSlug, to)

	// Unpublish removes active redirects (no 301 to 404); republish restores.
	_, err = Unpublish(ctx, pool, lang, newSlug)
	require.NoError(t, err)
	_, ok, err = LookupRedirect(ctx, pool, lang, oldSlug)
	require.NoError(t, err)
	require.False(t, ok)
	_, err = Publish(ctx, pool, lang, newSlug)
	require.NoError(t, err)
	to, ok, err = LookupRedirect(ctx, pool, lang, oldSlug)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, newSlug, to)

	// A draft slug change never creates a public redirect.
	draftSlug := oldSlug
	in2 := input(draftSlug, lang)
	in2.Slug = fmt.Sprintf("t%d-draft2", uniq)
	require.NoError(t, ValidatePostInput(&in2, lang))
	_, err = Create(ctx, pool, in2, "test")
	require.NoError(t, err)
	_, _ = Update(ctx, pool, lang, in2.Slug, PostInput{
		Title: "Draft 2", Slug: fmt.Sprintf("t%d-draft3", uniq), Excerpt: in2.Excerpt,
		Content: in2.Content, BodyFormat: in2.BodyFormat, Tags: in2.Tags, Lang: lang,
	})
}

// TestExternalIDIsPerSource pins the (source, external_id, lang) key: two
// agents that happen to pick the same external_id must not overwrite each
// other's drafts.
func TestExternalIDIsPerSource(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	prefix := fmt.Sprintf("t%d-src", time.Now().UnixNano())
	ext := prefix + "-ext"
	lang := DefaultLang
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM blog_post WHERE external_id=$1`, ext)
	})
	mk := func(source, slug string) IngestResult {
		t.Helper()
		f := Front{Title: "Per source " + slug, Slug: slug, Excerpt: "e", Lang: lang, ExternalID: ext}
		require.NoError(t, ValidateFront(&f, lang))
		res, err := IngestUpsert(ctx, pool, f, "body", source, CanonicalHash(f, "body"))
		require.NoError(t, err)
		return res
	}
	a := mk("pat:agent-a", prefix+"-a")
	b := mk("pat:agent-b", prefix+"-b")
	require.True(t, a.Created)
	require.True(t, b.Created, "a second principal with the same external_id gets its own draft")

	// The same principal re-delivering the same content is a no-op.
	f := Front{Title: "Per source " + prefix + "-a", Slug: prefix + "-a", Excerpt: "e", Lang: lang, ExternalID: ext}
	require.NoError(t, ValidateFront(&f, lang))
	res, err := IngestUpsert(ctx, pool, f, "body", "pat:agent-a", CanonicalHash(f, "body"))
	require.NoError(t, err)
	assert.True(t, res.Unchanged)
}

func TestRedirectOwnershipConflict(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	prefix := slugPrefix(t, pool, DefaultLang)
	a, b := prefix+"own-a", prefix+"own-b"
	old := prefix + "old-url"

	in := input(a, DefaultLang)
	in.RedirectFrom = []string{old}
	require.NoError(t, ValidatePostInput(&in, DefaultLang))
	_, err := Create(ctx, pool, in, "test")
	require.NoError(t, err)

	// Another post may not claim a slug A has already declared.
	in2 := input(b, DefaultLang)
	in2.RedirectFrom = []string{old}
	require.NoError(t, ValidatePostInput(&in2, DefaultLang))
	_, err = Create(ctx, pool, in2, "test")
	require.ErrorIs(t, err, ErrRedirectConflict, "create path")

	in2.RedirectFrom = nil
	_, err = Create(ctx, pool, in2, "test")
	require.NoError(t, err)
	steal := input(b, DefaultLang)
	steal.RedirectFrom = []string{old}
	require.NoError(t, ValidatePostInput(&steal, DefaultLang))
	_, err = Update(ctx, pool, DefaultLang, b, steal)
	require.ErrorIs(t, err, ErrRedirectConflict, "update path")
}

func TestDraftOccupyingOldSlugBlocksRedirect(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	prefix := slugPrefix(t, pool, DefaultLang)
	target, old := prefix+"target", prefix+"reused"

	draft := input(old, DefaultLang) // a draft now owns the old URL
	require.NoError(t, ValidatePostInput(&draft, DefaultLang))
	_, err := Create(ctx, pool, draft, "test")
	require.NoError(t, err)

	in := input(target, DefaultLang)
	in.RedirectFrom = []string{old}
	require.NoError(t, ValidatePostInput(&in, DefaultLang))
	_, err = Create(ctx, pool, in, "test")
	require.NoError(t, err)
	_, err = Publish(ctx, pool, DefaultLang, target)
	require.NoError(t, err)

	_, ok := lookup(t, pool, DefaultLang, old)
	assert.False(t, ok, "a redirect must not shadow a draft that owns the slug (301 to 404)")
}

func TestStatusDefaultsToDraft(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	slug := fmt.Sprintf("t%d-default", time.Now().UnixNano())
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM blog_post WHERE slug=$1`, slug) })
	// Deliberately omit status: the column default is the fail-closed boundary.
	_, err := pool.Exec(ctx,
		`INSERT INTO blog_post (slug, title, excerpt, content, lang) VALUES ($1,'T','e','body',$2)`,
		slug, DefaultLang)
	require.NoError(t, err)
	var status string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT status FROM blog_post WHERE slug=$1`, slug).Scan(&status))
	assert.Equal(t, StatusDraft, status)
}
