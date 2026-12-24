package content

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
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
	require.NoError(t, pgmigrate.Up(context.Background(), pool, migrations.FS, "."), "framework migrations")
	return pool
}

var collectionSeq atomic.Int64

// testCollection returns a unique collection key and registers cleanup for
// every row/redirect created under it.
func testCollection(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	key := fmt.Sprintf("t%d-%d", time.Now().UnixNano(), collectionSeq.Add(1))
	ctx := context.Background()
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM content_redirect WHERE collection=$1`, key)
		_, _ = pool.Exec(ctx, `DELETE FROM content_entry WHERE collection=$1`, key)
	})
	return key
}

func entryInput(slug, lang string) EntryInput {
	return EntryInput{
		Title:      "Test " + slug,
		Slug:       slug,
		Excerpt:    "excerpt",
		Content:    "## body\n",
		BodyFormat: "markdown",
		Tags:       []string{"testing"},
		Lang:       lang,
	}
}

func createEntry(t *testing.T, svc *Service, col string, in EntryInput) Entry {
	t.Helper()
	require.NoError(t, ValidateEntryInput(&in, DefaultLang))
	e, err := svc.Create(context.Background(), col, in, "test")
	require.NoError(t, err)
	return e
}

func publishEntry(t *testing.T, svc *Service, col string, id uuid.UUID) Entry {
	t.Helper()
	e, err := svc.Publish(context.Background(), col, id)
	require.NoError(t, err)
	return e
}

type hookRecorder struct {
	changes    []Change
	afterCalls int
	afterErr   error
	onAfter    func(ctx context.Context, tx pgx.Tx, e Entry) error
}

func (h *hookRecorder) hooks() Hooks {
	return Hooks{
		OnChanged: func(_ context.Context, c Change) {
			h.changes = append(h.changes, c)
		},
		AfterIngestTx: func(ctx context.Context, tx pgx.Tx, e Entry) error {
			h.afterCalls++
			if h.afterErr != nil {
				return h.afterErr
			}
			if h.onAfter != nil {
				return h.onAfter(ctx, tx, e)
			}
			return nil
		},
	}
}

func lastChange(t *testing.T, h *hookRecorder) Change {
	t.Helper()
	require.NotEmpty(t, h.changes)
	return h.changes[len(h.changes)-1]
}

func TestStorePublishLifecycle(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	hooks := &hookRecorder{}
	svc := NewService(pool, hooks.hooks())

	in := entryInput(col+"-life", DefaultLang)
	e := createEntry(t, svc, col, in)
	require.Equal(t, StatusDraft, e.Status)
	require.Equal(t, col, e.Collection)
	require.Equal(t, DefaultTemplate, e.Template)
	require.Equal(t, ChangeCreated, lastChange(t, hooks).Kind)

	_, found, err := BySlugPublished(ctx, pool, col, DefaultLang, in.Slug)
	require.NoError(t, err)
	require.False(t, found)

	e, err = svc.Publish(ctx, col, e.ID)
	require.NoError(t, err)
	require.Equal(t, StatusPublished, e.Status)
	require.NotNil(t, e.PublishedAt)
	require.Equal(t, ChangePublished, lastChange(t, hooks).Kind)

	got, found, err := BySlugPublished(ctx, pool, col, DefaultLang, in.Slug)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "Test "+in.Slug, got.Title)

	_, err = svc.Unpublish(ctx, col, e.ID)
	require.NoError(t, err)
	require.Equal(t, ChangeUnpublished, lastChange(t, hooks).Kind)
	_, found, err = BySlugPublished(ctx, pool, col, DefaultLang, in.Slug)
	require.NoError(t, err)
	require.False(t, found)

	require.NoError(t, svc.Delete(ctx, col, e.ID))
	require.Equal(t, ChangeDeleted, lastChange(t, hooks).Kind)
	_, found, err = AdminGet(ctx, pool, col, e.ID)
	require.NoError(t, err)
	require.False(t, found)
}

func TestIngestUpsertBranches(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	hooks := &hookRecorder{}
	svc := NewService(pool, hooks.hooks())

	slug := col + "-ingest"
	ext := fmt.Sprintf("ext-%d", time.Now().UnixNano())
	f := Front{
		Title:      "Ingest " + slug,
		Slug:       slug,
		Excerpt:    "excerpt",
		Tags:       StringList{"testing"},
		Lang:       DefaultLang,
		ExternalID: ext,
	}
	require.NoError(t, ValidateFront(&f, DefaultLang))
	body := "## body\n"
	hash := CanonicalHash(f, body)

	res, err := svc.IngestUpsert(ctx, col, f, body, "pat:test", hash)
	require.NoError(t, err)
	require.True(t, res.Created)
	require.False(t, res.Unchanged)
	require.Equal(t, StatusDraft, res.Entry.Status)
	require.Equal(t, 1, hooks.afterCalls)
	require.Equal(t, ChangeCreated, lastChange(t, hooks).Kind)

	res, err = svc.IngestUpsert(ctx, col, f, body, "pat:test", hash)
	require.NoError(t, err)
	require.True(t, res.Unchanged)
	require.Equal(t, 1, hooks.afterCalls, "unchanged delivery is not a write")
	require.Len(t, hooks.changes, 1, "unchanged delivery emits no change")

	f.Title = "Ingest updated " + slug
	require.NoError(t, ValidateFront(&f, DefaultLang))
	body2 := "## body 2\n"
	hash2 := CanonicalHash(f, body2)
	res, err = svc.IngestUpsert(ctx, col, f, body2, "pat:test", hash2)
	require.NoError(t, err)
	require.True(t, res.Updated)
	require.Equal(t, f.Title, res.Entry.Title)
	require.Equal(t, 2, hooks.afterCalls)
	require.Equal(t, ChangeUpdated, lastChange(t, hooks).Kind)

	_, err = svc.Publish(ctx, col, res.Entry.ID)
	require.NoError(t, err)
	res, err = svc.IngestUpsert(ctx, col, f, "## body 3\n", "pat:test", CanonicalHash(f, "## body 3\n"))
	require.ErrorIs(t, err, ErrAlreadyPublished)
	require.False(t, res.Updated)
}

func TestIngestOnlyDataAndTemplateChanges(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})

	slug := col + "-data"
	ext := fmt.Sprintf("ext-data-%d", time.Now().UnixNano())
	f := Front{
		Title: "Data " + slug, Slug: slug, Excerpt: "e", Lang: DefaultLang,
		ExternalID: ext, Template: "article", Data: map[string]any{"a": 1, "nested": map[string]any{"x": "y"}},
	}
	require.NoError(t, ValidateFront(&f, DefaultLang))
	body := "## body\n"
	res, err := svc.IngestUpsert(ctx, col, f, body, "pat:test", CanonicalHash(f, body))
	require.NoError(t, err)
	require.True(t, res.Created)
	assert.Equal(t, "article", res.Entry.Template)
	assert.Equal(t, map[string]any{"a": float64(1), "nested": map[string]any{"x": "y"}}, res.Entry.Data)

	// Only data changed -> must be re-ingested as an update.
	f2 := f
	f2.Data = map[string]any{"a": 2, "nested": map[string]any{"x": "y"}}
	hash2 := CanonicalHash(f2, body)
	res, err = svc.IngestUpsert(ctx, col, f2, body, "pat:test", hash2)
	require.NoError(t, err)
	require.True(t, res.Updated, "only-data change must re-ingest")
	assert.Equal(t, map[string]any{"a": float64(2), "nested": map[string]any{"x": "y"}}, res.Entry.Data)

	// Only template changed -> must be re-ingested as an update.
	f3 := f2
	f3.Template = "comparison"
	hash3 := CanonicalHash(f3, body)
	res, err = svc.IngestUpsert(ctx, col, f3, body, "pat:test", hash3)
	require.NoError(t, err)
	require.True(t, res.Updated, "only-template change must re-ingest")
	assert.Equal(t, "comparison", res.Entry.Template)

	// Re-delivering key-order-variant data with the same template is unchanged.
	f4 := f3
	f4.Data = map[string]any{"nested": map[string]any{"x": "y"}, "a": 2}
	hash4 := CanonicalHash(f4, body)
	require.Equal(t, hash3, hash4)
	res, err = svc.IngestUpsert(ctx, col, f4, body, "pat:test", hash4)
	require.NoError(t, err)
	assert.True(t, res.Unchanged)

	// Admin read/round-trip preserves template and data.
	got, found, err := AdminGetBySlug(ctx, pool, col, DefaultLang, slug)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "comparison", got.Template)
	assert.Equal(t, map[string]any{"a": float64(2), "nested": map[string]any{"x": "y"}}, got.Data)
}

func TestIngestAfterIngestTx(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)

	t.Run("can use the transaction", func(t *testing.T) {
		hooks := &hookRecorder{}
		hooks.onAfter = func(ctx context.Context, tx pgx.Tx, e Entry) error {
			var ts time.Time
			return tx.QueryRow(ctx, `SELECT updated_at FROM content_entry WHERE id=$1`, e.ID).Scan(&ts)
		}
		svc := NewService(pool, hooks.hooks())
		f := Front{Title: "Tx hook", Slug: col + "-tx", Lang: DefaultLang, ExternalID: "ext-tx-" + col}
		require.NoError(t, ValidateFront(&f, DefaultLang))
		res, err := svc.IngestUpsert(ctx, col, f, "body", "pat:test", CanonicalHash(f, "body"))
		require.NoError(t, err)
		require.True(t, res.Created)
		require.Equal(t, 1, hooks.afterCalls)
	})

	t.Run("error rolls back ingest", func(t *testing.T) {
		hooks := &hookRecorder{afterErr: errors.New("extension write failed")}
		svc := NewService(pool, hooks.hooks())
		f := Front{Title: "Tx rollback", Slug: col + "-rollback", Lang: DefaultLang, ExternalID: "ext-rb-" + col}
		require.NoError(t, ValidateFront(&f, DefaultLang))
		_, err := svc.IngestUpsert(ctx, col, f, "body", "pat:test", CanonicalHash(f, "body"))
		require.ErrorContains(t, err, "extension write failed")
		require.Equal(t, 1, hooks.afterCalls)
		_, found, err := AdminGetBySlug(ctx, pool, col, DefaultLang, col+"-rollback")
		require.NoError(t, err)
		require.False(t, found, "hook error must roll back the whole ingest")
		require.Empty(t, hooks.changes, "no change event for a rolled-back ingest")
	})
}

// TestStoreWritesTreatNilArraysAsEmpty pins the SQL boundary: pgx encodes a
// nil []string as NULL, which the NOT NULL text[] columns reject. Every write
// path must store '{}' instead, and the write layer must normalize an empty
// translation_key to NULL (partial unique index semantics).
func TestStoreWritesTreatNilArraysAsEmpty(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})

	assertStored := func(id uuid.UUID) {
		t.Helper()
		var tags, redirects, template, data string
		var translationIsNull bool
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT tags::text, redirect_from::text, template, data::text, translation_key IS NULL
			 FROM content_entry WHERE id=$1`, id).Scan(&tags, &redirects, &template, &data, &translationIsNull))
		require.Equal(t, "{}", tags, "tags")
		require.Equal(t, "{}", redirects, "redirect_from")
		require.Equal(t, DefaultTemplate, template, "template")
		require.Equal(t, "{}", data, "data")
		require.True(t, translationIsNull, "empty translation_key must be stored as NULL")
	}

	create := EntryInput{Title: "Nil " + col, Slug: col + "-create", Content: "## body", BodyFormat: "markdown", Lang: DefaultLang}
	require.NoError(t, ValidateEntryInput(&create, DefaultLang))
	e, err := svc.Create(ctx, col, create, "test")
	require.NoError(t, err)
	assertStored(e.ID)

	upd := EntryInput{Title: "Nil updated", Slug: create.Slug, Content: "## body 2", BodyFormat: "markdown", Lang: DefaultLang}
	require.NoError(t, ValidateEntryInput(&upd, DefaultLang))
	e, err = svc.Update(ctx, col, e.ID, upd)
	require.NoError(t, err)
	assertStored(e.ID)

	f := Front{Title: "Nil ingest", Slug: col + "-ingest", Lang: DefaultLang, ExternalID: col + "-ext"}
	require.NoError(t, ValidateFront(&f, DefaultLang))
	res, err := svc.IngestUpsert(ctx, col, f, "## body", "test", CanonicalHash(f, "## body"))
	require.NoError(t, err)
	require.True(t, res.Created)
	assertStored(res.Entry.ID)

	// Unchanged slug: the update branch that used to write NULL.
	f.Title = "Nil ingest changed"
	require.NoError(t, ValidateFront(&f, DefaultLang))
	res, err = svc.IngestUpsert(ctx, col, f, "## changed", "test", CanonicalHash(f, "## changed"))
	require.NoError(t, err)
	require.True(t, res.Updated)
	assertStored(res.Entry.ID)
}

func TestSameSlugAcrossLanguages(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	slug := col + "-i18n"

	for _, lang := range []string{"zh-CN", "en"} {
		in := entryInput(slug, lang)
		e := createEntry(t, svc, col, in)
		publishEntry(t, svc, col, e.ID)
	}
	for _, lang := range []string{"zh-CN", "en"} {
		_, found, err := BySlugPublished(ctx, pool, col, lang, slug)
		require.NoError(t, err)
		require.True(t, found, lang)
	}
}

func TestTagsAndTranslations(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	lang := DefaultLang
	prefix := col + "-tags"

	for _, slug := range []string{prefix + "-a", prefix + "-b"} {
		in := entryInput(slug, lang)
		in.Tags = []string{"shared", "two"}
		e := createEntry(t, svc, col, in)
		publishEntry(t, svc, col, e.ID)
	}
	tags, err := PublishedTagSlugs(ctx, pool, col, lang, 2)
	require.NoError(t, err)
	require.Contains(t, tags, "shared")
	cards, total, err := ListPublishedByTag(ctx, pool, col, lang, "shared", 50)
	require.NoError(t, err)
	require.Equal(t, 2, total)
	require.Len(t, cards, 2)

	// Tag language availability is per tag (not collection-wide): add an en
	// entry with "shared" and an en-only entry with "solo".
	enShared := entryInput(prefix+"-en-shared", "en")
	enShared.Tags = []string{"shared"}
	e := createEntry(t, svc, col, enShared)
	publishEntry(t, svc, col, e.ID)
	zhTagged := entryInput(prefix+"-zh-tagged", "zh-CN")
	zhTagged.Tags = []string{"shared"}
	e = createEntry(t, svc, col, zhTagged)
	publishEntry(t, svc, col, e.ID)
	soloTagged := entryInput(prefix+"-en-solo", "en")
	soloTagged.Tags = []string{"solo"}
	e = createEntry(t, svc, col, soloTagged)
	publishEntry(t, svc, col, e.ID)
	sharedLangs, err := TagLanguages(ctx, pool, col, "shared", "en")
	require.NoError(t, err)
	assert.Equal(t, []string{"en", "zh-CN"}, sharedLangs)
	soloLangs, err := TagLanguages(ctx, pool, col, "solo", "zh-CN")
	require.NoError(t, err)
	assert.Equal(t, []string{"en"}, soloLangs, "tag languages must not include a language without that tag")

	// The same translation_key is one version per language; a second zh-CN
	// version conflicts, while the en version is allowed.
	key := fmt.Sprintf("tk-%s", col)
	for _, pair := range []struct{ lang, slug string }{
		{"zh-CN", prefix + "-zh"},
		{"en", prefix + "-en"},
	} {
		in := entryInput(pair.slug, pair.lang)
		in.TranslationKey = key
		e := createEntry(t, svc, col, in)
		_ = e
	}
	tr, err := Translations(ctx, pool, col, key, true)
	require.NoError(t, err)
	require.Len(t, tr, 0) // drafts are not published yet

	in := entryInput(prefix+"-zh2", "zh-CN")
	in.TranslationKey = key
	require.NoError(t, ValidateEntryInput(&in, "zh-CN"))
	_, err = svc.Create(ctx, col, in, "test")
	require.Error(t, err)

	// The same translation_key is independent per collection.
	col2 := testCollection(t, pool)
	in2 := entryInput(col2+"-zh", "zh-CN")
	in2.TranslationKey = key
	e2, err := func() (Entry, error) {
		require.NoError(t, ValidateEntryInput(&in2, "zh-CN"))
		return svc.Create(ctx, col2, in2, "test")
	}()
	require.NoError(t, err)
	assert.Equal(t, key, e2.TranslationKey)
}

func TestNoTranslationGroupDoesNotConflict(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})

	// Write path: two entries with empty translation_key (normalized to NULL).
	for _, suffix := range []string{"a", "b"} {
		in := entryInput(col+"-none-"+suffix, DefaultLang)
		in.TranslationKey = ""
		e := createEntry(t, svc, col, in)
		assert.Empty(t, e.TranslationKey)
	}
	// Ingest path: same, without a translation key.
	for _, suffix := range []string{"c", "d"} {
		f := Front{Title: "No key " + suffix, Slug: col + "-none-" + suffix, Lang: DefaultLang,
			ExternalID: col + "-none-ext-" + suffix}
		require.NoError(t, ValidateFront(&f, DefaultLang))
		res, err := svc.IngestUpsert(ctx, col, f, "body", "pat:test", CanonicalHash(f, "body"))
		require.NoError(t, err)
		require.True(t, res.Created, suffix)
		assert.Empty(t, res.Entry.TranslationKey)
	}
	var count int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM content_entry WHERE collection=$1 AND translation_key IS NULL`, col).Scan(&count))
	require.Equal(t, 4, count)

	// Raw SQL: both NULL and '' are excluded by the partial unique index.
	_, err := pool.Exec(ctx,
		`INSERT INTO content_entry (collection, slug, lang, translation_key, title) VALUES
		 ($1,$2,'en',NULL,'null key'), ($1,$3,'en','','empty key')`,
		col, col+"-raw-null", col+"-raw-empty")
	require.NoError(t, err)

	// A non-empty key still conflicts within (collection, key, lang).
	_, err = pool.Exec(ctx,
		`INSERT INTO content_entry (collection, slug, lang, translation_key, title) VALUES
		 ($1,$2,'en','same-key','first'), ($1,$3,'en','same-key','second')`,
		col, col+"-dup-1", col+"-dup-2")
	require.Error(t, err)
}

func TestRedirectLifecycle(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	lang := DefaultLang
	oldSlug := col + "-old"
	newSlug := col + "-new"

	in := entryInput(oldSlug, lang)
	e := createEntry(t, svc, col, in)
	publishEntry(t, svc, col, e.ID)

	in.Slug = newSlug
	require.NoError(t, ValidateEntryInput(&in, lang))
	_, err := svc.Update(ctx, col, e.ID, in)
	require.NoError(t, err)

	to, ok, err := LookupRedirect(ctx, pool, col, lang, oldSlug)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, newSlug, to)

	// Unpublish removes active redirects (no 301 to 404); republish restores.
	_, err = svc.Unpublish(ctx, col, e.ID)
	require.NoError(t, err)
	_, ok, err = LookupRedirect(ctx, pool, col, lang, oldSlug)
	require.NoError(t, err)
	require.False(t, ok)
	_, err = svc.Publish(ctx, col, e.ID)
	require.NoError(t, err)
	to, ok, err = LookupRedirect(ctx, pool, col, lang, oldSlug)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, newSlug, to)

	// A draft slug change never creates a public redirect.
	draftOld := col + "-draft-old"
	draftNew := col + "-draft-new"
	d := createEntry(t, svc, col, entryInput(draftOld, lang))
	draftUpdate := entryInput(draftNew, lang)
	require.NoError(t, ValidateEntryInput(&draftUpdate, lang))
	_, err = svc.Update(ctx, col, d.ID, draftUpdate)
	require.NoError(t, err)
	_, ok, err = LookupRedirect(ctx, pool, col, lang, draftOld)
	require.NoError(t, err)
	assert.False(t, ok, "a draft rename never creates a public 301")
}

// TestExternalIDIsPerSource pins the (collection, source, external_id, lang)
// key: two agents that happen to pick the same external_id must not overwrite
// each other's drafts.
func TestExternalIDIsPerSource(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	prefix := col + "-src"
	ext := prefix + "-ext"
	lang := DefaultLang
	mk := func(source, slug string) IngestResult {
		t.Helper()
		f := Front{Title: "Per source " + slug, Slug: slug, Excerpt: "e", Lang: lang, ExternalID: ext}
		require.NoError(t, ValidateFront(&f, lang))
		res, err := svc.IngestUpsert(ctx, col, f, "body", source, CanonicalHash(f, "body"))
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
	res, err := svc.IngestUpsert(ctx, col, f, "body", "pat:agent-a", CanonicalHash(f, "body"))
	require.NoError(t, err)
	assert.True(t, res.Unchanged)

	// The same external_id is independent per collection.
	col2 := testCollection(t, pool)
	res, err = svc.IngestUpsert(ctx, col2, f, "body", "pat:agent-a", CanonicalHash(f, "body"))
	require.NoError(t, err)
	assert.True(t, res.Created)
}

func TestRedirectOwnershipConflict(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	a, b := col+"-own-a", col+"-own-b"
	old := col + "-old-url"

	in := entryInput(a, DefaultLang)
	in.RedirectFrom = []string{old}
	eA := createEntry(t, svc, col, in)

	// Another entry may not claim a slug A has already declared.
	in2 := entryInput(b, DefaultLang)
	in2.RedirectFrom = []string{old}
	require.NoError(t, ValidateEntryInput(&in2, DefaultLang))
	_, err := svc.Create(ctx, col, in2, "test")
	require.ErrorIs(t, err, ErrRedirectConflict, "create path")

	in2.RedirectFrom = nil
	eB := createEntry(t, svc, col, in2)
	steal := entryInput(b, DefaultLang)
	steal.RedirectFrom = []string{old}
	require.NoError(t, ValidateEntryInput(&steal, DefaultLang))
	_, err = svc.Update(ctx, col, eB.ID, steal)
	require.ErrorIs(t, err, ErrRedirectConflict, "update path")
	_ = eA
}

func TestDraftOccupyingOldSlugBlocksRedirect(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	target, old := col+"-target", col+"-reused"

	createEntry(t, svc, col, entryInput(old, DefaultLang)) // a draft now owns the old URL

	in := entryInput(target, DefaultLang)
	in.RedirectFrom = []string{old}
	e := createEntry(t, svc, col, in)
	publishEntry(t, svc, col, e.ID)

	_, ok, err := LookupRedirect(ctx, pool, col, DefaultLang, old)
	require.NoError(t, err)
	assert.False(t, ok, "a redirect must not shadow a draft that owns the slug (301 to 404)")
}

func TestStatusDefaultsToDraft(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	slug := col + "-default"
	// Deliberately omit status/template/data: the column defaults are the
	// fail-closed boundary.
	_, err := pool.Exec(ctx,
		`INSERT INTO content_entry (collection, slug, lang, title) VALUES ($1,$2,'en','T')`,
		col, slug)
	require.NoError(t, err)
	var status, template, data string
	var translationIsNull bool
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT status, template, data::text, translation_key IS NULL
		 FROM content_entry WHERE collection=$1 AND slug=$2`, col, slug).
		Scan(&status, &template, &data, &translationIsNull))
	assert.Equal(t, StatusDraft, status)
	assert.Equal(t, DefaultTemplate, template)
	assert.Equal(t, "{}", data)
	assert.True(t, translationIsNull)
}

func TestHooksChangePayload(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	hooks := &hookRecorder{}
	svc := NewService(pool, hooks.hooks())

	oldSlug := col + "-hook-a"
	newSlug := col + "-hook-b"
	in := entryInput(oldSlug, DefaultLang)
	in.Tags = []string{"alpha", "beta"}
	in.TranslationKey = "tk-old"
	e := createEntry(t, svc, col, in)

	c := lastChange(t, hooks)
	assert.Equal(t, ChangeCreated, c.Kind)
	assert.Equal(t, col, c.Collection)
	assert.Equal(t, DefaultLang, c.Lang)
	assert.Equal(t, oldSlug, c.Slug)
	assert.Equal(t, oldSlug, c.NewSlug)
	assert.Empty(t, c.OldSlug)
	assert.Equal(t, StatusDraft, c.Status)
	assert.Equal(t, []string{"alpha", "beta"}, c.Tags)
	assert.Nil(t, c.OldTags)
	assert.Equal(t, "tk-old", c.TranslationKey)
	assert.Empty(t, c.OldTranslationKey)

	e = publishEntry(t, svc, col, e.ID)
	c = lastChange(t, hooks)
	assert.Equal(t, ChangePublished, c.Kind)
	assert.Equal(t, StatusPublished, c.Status)
	assert.Equal(t, oldSlug, c.Slug)
	assert.Equal(t, oldSlug, c.OldSlug)
	assert.Equal(t, oldSlug, c.NewSlug)
	assert.Equal(t, []string{"alpha", "beta"}, c.OldTags)
	assert.Equal(t, "tk-old", c.OldTranslationKey)

	// Updating a published entry must emit ChangeUpdated and carry the old
	// slug/tags/translation key so the app can invalidate the abandoned URLs,
	// old tag pages, and the old hreflang group.
	upd := entryInput(newSlug, DefaultLang)
	upd.Tags = []string{"beta", "gamma"}
	upd.TranslationKey = "tk-new"
	upd.Title = "Published entry updated"
	require.NoError(t, ValidateEntryInput(&upd, DefaultLang))
	e, err := svc.Update(ctx, col, e.ID, upd)
	require.NoError(t, err)
	require.Equal(t, StatusPublished, e.Status)

	c = lastChange(t, hooks)
	assert.Equal(t, ChangeUpdated, c.Kind)
	assert.Equal(t, col, c.Collection)
	assert.Equal(t, DefaultLang, c.Lang)
	assert.Equal(t, newSlug, c.Slug)
	assert.Equal(t, newSlug, c.NewSlug)
	assert.Equal(t, oldSlug, c.OldSlug)
	assert.Equal(t, StatusPublished, c.Status)
	assert.Equal(t, []string{"beta", "gamma"}, c.Tags)
	assert.Equal(t, []string{"alpha", "beta"}, c.OldTags)
	assert.Equal(t, "tk-new", c.TranslationKey)
	assert.Equal(t, "tk-old", c.OldTranslationKey)

	to, ok, err := LookupRedirect(ctx, pool, col, DefaultLang, oldSlug)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, newSlug, to)

	_, err = svc.Unpublish(ctx, col, e.ID)
	require.NoError(t, err)
	c = lastChange(t, hooks)
	assert.Equal(t, ChangeUnpublished, c.Kind)
	assert.Equal(t, StatusDraft, c.Status)
	assert.Equal(t, newSlug, c.Slug)
	assert.Equal(t, newSlug, c.OldSlug)
	assert.Equal(t, []string{"beta", "gamma"}, c.Tags)
	assert.Equal(t, []string{"beta", "gamma"}, c.OldTags)
	assert.Equal(t, "tk-new", c.TranslationKey)
	assert.Equal(t, "tk-new", c.OldTranslationKey)

	require.NoError(t, svc.Delete(ctx, col, e.ID))
	c = lastChange(t, hooks)
	assert.Equal(t, ChangeDeleted, c.Kind)
	assert.Equal(t, "", c.Status, "delete has empty new status")
	assert.Equal(t, newSlug, c.Slug, "delete carries the deleted slug for invalidation")
	assert.Equal(t, newSlug, c.OldSlug)
	assert.Equal(t, "", c.NewSlug)
	assert.Equal(t, []string{"beta", "gamma"}, c.Tags)
	assert.Equal(t, []string{"beta", "gamma"}, c.OldTags)
	assert.Equal(t, "tk-new", c.TranslationKey)
	assert.Equal(t, "tk-new", c.OldTranslationKey)
}

// TestOnChangedRunsAfterCommit proves the hook fires after the row is visible
// to other connections (post-commit, Observational).
func TestOnChangedRunsAfterCommit(t *testing.T) {
	pool := testPool(t)
	col := testCollection(t, pool)
	var sawCommitted bool
	svc := NewService(pool, Hooks{
		OnChanged: func(ctx context.Context, c Change) {
			if c.Kind != ChangeCreated {
				return
			}
			_, found, err := AdminGetBySlug(ctx, pool, col, c.Lang, c.Slug)
			if err == nil && found {
				sawCommitted = true
			}
		},
	})
	createEntry(t, svc, col, entryInput(col+"-commit", DefaultLang))
	assert.True(t, sawCommitted, "OnChanged must run after commit")
}

func TestMultiCollectionIsolation(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	colA := testCollection(t, pool)
	colB := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	slug := fmt.Sprintf("shared-slug-%d", time.Now().UnixNano())
	lang := DefaultLang

	eA := createEntry(t, svc, colA, entryInput(slug, lang))
	eB := createEntry(t, svc, colB, entryInput(slug, lang))
	require.NotEqual(t, eA.ID, eB.ID)
	publishEntry(t, svc, colA, eA.ID)

	_, foundA, err := BySlugPublished(ctx, pool, colA, lang, slug)
	require.NoError(t, err)
	require.True(t, foundA)
	_, foundB, err := BySlugPublished(ctx, pool, colB, lang, slug)
	require.NoError(t, err)
	require.False(t, foundB, "publishing in one collection must not leak into another")

	slugsA, err := PublishedSlugs(ctx, pool, colA, lang)
	require.NoError(t, err)
	assert.Equal(t, []string{slug}, slugsA)
	slugsB, err := PublishedSlugs(ctx, pool, colB, lang)
	require.NoError(t, err)
	assert.Empty(t, slugsB)

	langsA, err := PublishedLanguages(ctx, pool, colA)
	require.NoError(t, err)
	assert.Equal(t, []string{lang}, langsA)
	langsB, err := PublishedLanguages(ctx, pool, colB)
	require.NoError(t, err)
	assert.Empty(t, langsB)

	// Rename in A creates a redirect only in A.
	oldA := colA + "-old"
	newA := colA + "-new"
	e := createEntry(t, svc, colA, entryInput(oldA, lang))
	publishEntry(t, svc, colA, e.ID)
	upd := entryInput(newA, lang)
	require.NoError(t, ValidateEntryInput(&upd, lang))
	_, err = svc.Update(ctx, colA, e.ID, upd)
	require.NoError(t, err)
	to, ok, err := LookupRedirect(ctx, pool, colA, lang, oldA)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, newA, to)
	_, ok, err = LookupRedirect(ctx, pool, colB, lang, oldA)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestUpdateOptimisticLock(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	e := createEntry(t, svc, col, entryInput(col+"-opt", DefaultLang))

	// Matching precondition succeeds.
	upd := entryInput(e.Slug, DefaultLang)
	upd.Title = "matching"
	ts := e.UpdatedAt
	upd.UpdatedAt = &ts
	require.NoError(t, ValidateEntryInput(&upd, DefaultLang))
	got, err := svc.Update(ctx, col, e.ID, upd)
	require.NoError(t, err)
	assert.Equal(t, "matching", got.Title)

	// Stale precondition conflicts instead of overwriting the newer row.
	stale := e.UpdatedAt.Add(-time.Second)
	staleIn := entryInput(e.Slug, DefaultLang)
	staleIn.Title = "stale writer"
	staleIn.UpdatedAt = &stale
	require.NoError(t, ValidateEntryInput(&staleIn, DefaultLang))
	_, err = svc.Update(ctx, col, e.ID, staleIn)
	require.Error(t, err)
	var ce *ConflictError
	require.True(t, errors.As(err, &ce))
	assert.Equal(t, "updated_at", ce.Field)

	// Omitting updated_at keeps last-write-wins semantics for legacy clients.
	lww := entryInput(e.Slug, DefaultLang)
	lww.Title = "last writer wins"
	require.NoError(t, ValidateEntryInput(&lww, DefaultLang))
	got, err = svc.Update(ctx, col, e.ID, lww)
	require.NoError(t, err)
	assert.Equal(t, "last writer wins", got.Title)
}

func TestConcurrentRedirectClaimSerialized(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	from := col + "-claimed"

	errs := make(chan error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		in := EntryInput{
			Title:        fmt.Sprintf("Claim %d", i),
			Slug:         fmt.Sprintf("%s-claim-%d", col, i),
			Content:      "body",
			Lang:         DefaultLang,
			RedirectFrom: []string{from},
		}
		wg.Add(1)
		go func(in EntryInput) {
			defer wg.Done()
			<-start
			_, err := svc.Create(ctx, col, in, "test")
			errs <- err
		}(in)
	}
	close(start)
	wg.Wait()
	close(errs)

	var okCount, conflictCount int
	for err := range errs {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, ErrRedirectConflict):
			conflictCount++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	assert.Equal(t, 1, okCount, "exactly one concurrent claim wins")
	assert.Equal(t, 1, conflictCount, "the other claimant gets ErrRedirectConflict")
}

func TestHugePageReturnsEmptyWithoutOverflow(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})
	publishEntry(t, svc, col, createEntry(t, svc, col, entryInput(col+"-pg", DefaultLang)).ID)

	cards, totalPages, err := ListPublishedPage(ctx, pool, col, DefaultLang, 1<<62, 12)
	require.NoError(t, err)
	assert.Empty(t, cards)
	assert.Equal(t, 1, totalPages)

	rows, adminPages, err := AdminList(ctx, pool, col, "", "", 1<<62, 20)
	require.NoError(t, err)
	assert.Empty(t, rows)
	assert.Equal(t, 1, adminPages)
}
