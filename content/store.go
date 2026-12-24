package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/platform/pg"
)

// MaxPage bounds page numbers accepted by the list readers. A page past the
// collection's totalPages (or this ceiling) is answered as an empty page;
// without the early return, (page-1)*size overflows int for huge inputs and
// produces a negative SQL OFFSET.
const MaxPage = 100000

// entryCols is the full admin/detail column list. translation_key is nullable
// in the schema (NULL = no translation group); COALESCE projects it to "" so
// the Go projection has one representation while the write path normalizes
// "" -> NULL.
const entryCols = `id, collection, slug, lang, COALESCE(translation_key, ''), status,
	title, excerpt, content, body_format, seo_title, keywords, description, cover_url,
	tags, template, data, source, external_id, content_hash, redirect_from,
	published_at, created_at, updated_at`

// Service is the content write surface: every mutation runs in one place so
// the Hooks contract (AfterIngestTx inside the tx, OnChanged after commit)
// holds for admin writes and ingest alike.
type Service struct {
	Pool  *pgxpool.Pool
	Hooks Hooks
}

// NewService builds the write service.
func NewService(pool *pgxpool.Pool, hooks Hooks) *Service {
	return &Service{Pool: pool, Hooks: hooks}
}

func (s *Service) ready(collection string) error {
	if s == nil || s.Pool == nil {
		return errors.New("content: service requires a pool")
	}
	if !ValidCollectionKey(collection) {
		return fmt.Errorf("%w: %q", ErrInvalidCollection, collection)
	}
	return nil
}

func normalizeInputDefaults(in *EntryInput) {
	if in.BodyFormat == "" {
		in.BodyFormat = "markdown"
	}
	if strings.TrimSpace(in.Template) == "" {
		in.Template = DefaultTemplate
	}
	in.TranslationKey = strings.TrimSpace(in.TranslationKey)
}

func normalizeFrontDefaults(f *Front) {
	if f.BodyFormat == "" {
		f.BodyFormat = "markdown"
	}
	if strings.TrimSpace(f.Template) == "" {
		f.Template = DefaultTemplate
	}
	f.TranslationKey = strings.TrimSpace(f.TranslationKey)
}

type rowScanner interface{ Scan(dest ...any) error }

func scanEntry(row rowScanner) (Entry, error) {
	var e Entry
	var published *time.Time
	var data []byte
	if err := row.Scan(&e.ID, &e.Collection, &e.Slug, &e.Lang, &e.TranslationKey,
		&e.Status, &e.Title, &e.Excerpt, &e.Content, &e.BodyFormat,
		&e.SeoTitle, &e.Keywords, &e.Description, &e.CoverURL, &e.Tags,
		&e.Template, &data, &e.Source, &e.ExternalID, &e.ContentHash,
		&e.RedirectFrom, &published, &e.CreatedAt, &e.UpdatedAt); err != nil {
		return Entry{}, err
	}
	e.PublishedAt = published
	if e.Tags == nil {
		e.Tags = []string{}
	}
	if e.RedirectFrom == nil {
		e.RedirectFrom = []string{}
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &e.Data); err != nil {
			return Entry{}, fmt.Errorf("content: decode data: %w", err)
		}
	}
	if e.Data == nil {
		e.Data = map[string]any{}
	}
	return e, nil
}

func scanCard(row rowScanner) (Card, error) {
	var c Card
	var published *time.Time
	if err := row.Scan(&c.Slug, &c.Title, &c.Excerpt, &c.CoverURL, &c.Tags, &c.Lang, &published); err != nil {
		return Card{}, err
	}
	if c.Tags == nil {
		c.Tags = []string{}
	}
	c.PublishedAt = published
	return c, nil
}

// conflictFor maps a unique violation to the field that caused it, so the
// HTTP layer can answer with a precise 409. Detection is the framework's
// pg.IsUniqueViolation; this only names the columns.
func conflictFor(err error) error {
	for _, c := range []struct{ constraint, field, message string }{
		{"content_entry_collection_lang_slug_key", "slug", "slug already exists in this language"},
		{"uq_content_entry_source", "external_id", "external_id already exists in this language"},
		{"uq_content_entry_translation", "translation_key", "translation_key already has a version in this language"},
	} {
		if pg.IsUniqueViolation(err, c.constraint) {
			return &ConflictError{Field: c.field, Message: c.message}
		}
	}
	return err
}

// --- Public reads ---------------------------------------------------------
// List projections never SELECT content/template/data: list pages stay small
// and the renderx props budget is spent on cards only.

func ListPublishedPage(ctx context.Context, pool *pgxpool.Pool, collection, lang string, page, size int) ([]Card, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 1
	}
	var total int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM content_entry
		 WHERE collection=$1 AND lang=$2 AND status='published'`, collection, lang).Scan(&total); err != nil {
		return nil, 0, err
	}
	totalPages := (total + size - 1) / size
	if total == 0 || page > totalPages || page > MaxPage {
		return []Card{}, totalPages, nil
	}
	rows, err := pool.Query(ctx,
		`SELECT slug, title, excerpt, cover_url, tags, lang, published_at
		 FROM content_entry WHERE collection=$1 AND lang=$2 AND status='published'
		 ORDER BY published_at DESC NULLS LAST, id DESC LIMIT $3 OFFSET $4`,
		collection, lang, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Card{}
	for rows.Next() {
		c, err := scanCard(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, totalPages, rows.Err()
}

func BySlugPublished(ctx context.Context, pool *pgxpool.Pool, collection, lang, slug string) (Entry, bool, error) {
	row := pool.QueryRow(ctx,
		`SELECT `+entryCols+` FROM content_entry
		 WHERE collection=$1 AND lang=$2 AND slug=$3 AND status='published'`, collection, lang, slug)
	e, err := scanEntry(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, false, nil
	}
	if err != nil {
		return Entry{}, false, err
	}
	return e, true, nil
}

func PublishedSlugs(ctx context.Context, pool *pgxpool.Pool, collection, lang string) ([]string, error) {
	rows, err := pool.Query(ctx,
		`SELECT slug FROM content_entry
		 WHERE collection=$1 AND lang=$2 AND status='published'
		 ORDER BY published_at DESC NULLS LAST, id DESC`, collection, lang)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func PublishedLanguages(ctx context.Context, pool *pgxpool.Pool, collection string) ([]string, error) {
	rows, err := pool.Query(ctx,
		`SELECT DISTINCT lang FROM content_entry
		 WHERE collection=$1 AND status='published' ORDER BY lang`, collection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// PublishedTagLanguages returns the languages with at least one published
// entry carrying tag in the collection (ordered by lang).
func PublishedTagLanguages(ctx context.Context, pool *pgxpool.Pool, collection, tag string) ([]string, error) {
	rows, err := pool.Query(ctx,
		`SELECT DISTINCT lang FROM content_entry
		 WHERE collection=$1 AND status='published' AND tags @> ARRAY[$2]::text[]
		 ORDER BY lang`, collection, tag)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func PublishedTagSlugs(ctx context.Context, pool *pgxpool.Pool, collection, lang string, minEntries int) ([]string, error) {
	if minEntries < 1 {
		minEntries = 1
	}
	rows, err := pool.Query(ctx,
		`SELECT t.tag FROM content_entry p, unnest(p.tags) AS t(tag)
		 WHERE p.collection=$1 AND p.lang=$2 AND p.status='published'
		 GROUP BY t.tag HAVING count(*) >= $3 ORDER BY t.tag`, collection, lang, minEntries)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			return nil, err
		}
		out = append(out, tag)
	}
	return out, rows.Err()
}

func ListPublishedByTag(ctx context.Context, pool *pgxpool.Pool, collection, lang, tag string, limit int) ([]Card, int, error) {
	if limit < 1 || limit > 200 {
		limit = 200
	}
	var total int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM content_entry
		 WHERE collection=$1 AND lang=$2 AND status='published' AND tags @> ARRAY[$3]::text[]`,
		collection, lang, tag).Scan(&total); err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []Card{}, 0, nil
	}
	rows, err := pool.Query(ctx,
		`SELECT slug, title, excerpt, cover_url, tags, lang, published_at
		 FROM content_entry
		 WHERE collection=$1 AND lang=$2 AND status='published' AND tags @> ARRAY[$3]::text[]
		 ORDER BY published_at DESC NULLS LAST, id DESC LIMIT $4`,
		collection, lang, tag, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Card{}
	for rows.Next() {
		c, err := scanCard(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// MaxRelated caps the related-entries list on a detail page.
const MaxRelated = 5

// RelatedPublished returns up to limit published entries in the same
// collection and language that share at least one tag with tags, excluding
// excludeSlug (the current entry). Ordering is deterministic: most shared tags
// first, then newest published_at, then id DESC (the same total order the list
// pages use). A missing/empty tag set yields an empty slice and no query.
func RelatedPublished(ctx context.Context, pool *pgxpool.Pool, collection, lang, excludeSlug string, tags []string, limit int) ([]Card, error) {
	if len(tags) == 0 {
		return []Card{}, nil
	}
	if limit <= 0 || limit > MaxRelated {
		limit = MaxRelated
	}
	rows, err := pool.Query(ctx,
		`SELECT c.slug, c.title, c.excerpt, c.cover_url, c.tags, c.lang, c.published_at
		 FROM content_entry c
		 WHERE c.collection=$1 AND c.lang=$2 AND c.status='published'
		   AND c.slug <> $3
		   AND c.tags && $4::text[]
		 ORDER BY (SELECT count(*) FROM unnest(c.tags) AS t(tag) WHERE t.tag = ANY($4::text[])) DESC,
		          c.published_at DESC NULLS LAST, c.id DESC
		 LIMIT $5`,
		collection, lang, excludeSlug, textArray(tags), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Card{}
	for rows.Next() {
		c, err := scanCard(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AdjacentPublished returns the published neighbors of slug in the same
// collection and language.
//
// Direction (documented contract, matches blog chronology):
//
//	prev = older  (published earlier: lower published_at, or same timestamp
//	               with a smaller id)
//	next = newer  (published later: higher published_at, or same timestamp
//	               with a larger id)
//
// Both follow the list-page total order published_at DESC NULLS LAST, id DESC,
// so ties and NULL published_at resolve deterministically and prev/next always
// agree with what the index pages show. Missing neighbors are returned as nil.
// The current entry is excluded from its own neighborhood; if slug is not a
// published entry the result is (nil, nil, nil).
func AdjacentPublished(ctx context.Context, pool *pgxpool.Pool, collection, lang, slug string) (prev, next *Card, err error) {
	rows, err := pool.Query(ctx,
		`WITH ordered AS (
		   SELECT id, slug, title, excerpt, cover_url, tags, lang, published_at,
		          row_number() OVER (ORDER BY published_at DESC NULLS LAST, id DESC) AS rn
		   FROM content_entry
		   WHERE collection=$1 AND lang=$2 AND status='published'
		 ), cur AS (
		   SELECT rn FROM ordered WHERE slug=$3
		 )
		 SELECT o.slug, o.title, o.excerpt, o.cover_url, o.tags, o.lang, o.published_at,
		        CASE WHEN o.rn < cur.rn THEN 'next' ELSE 'prev' END AS side
		 FROM ordered o, cur
		 WHERE o.rn IN (cur.rn - 1, cur.rn + 1)`,
		collection, lang, slug)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c Card
		var published *time.Time
		var side string
		if err := rows.Scan(&c.Slug, &c.Title, &c.Excerpt, &c.CoverURL, &c.Tags, &c.Lang, &published, &side); err != nil {
			return nil, nil, err
		}
		if c.Tags == nil {
			c.Tags = []string{}
		}
		c.PublishedAt = published
		if side == "next" {
			card := c
			next = &card
		} else {
			card := c
			prev = &card
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return prev, next, nil
}

func MaxPublishedUpdated(ctx context.Context, pool *pgxpool.Pool, collection, lang string) (time.Time, bool, error) {
	var t *time.Time
	if err := pool.QueryRow(ctx,
		`SELECT max(updated_at) FROM content_entry
		 WHERE collection=$1 AND lang=$2 AND status='published'`, collection, lang).Scan(&t); err != nil {
		return time.Time{}, false, err
	}
	if t == nil {
		return time.Time{}, false, nil
	}
	return *t, true, nil
}

func EntryUpdated(ctx context.Context, pool *pgxpool.Pool, collection, lang, slug string) (time.Time, bool, error) {
	var t time.Time
	err := pool.QueryRow(ctx,
		`SELECT updated_at FROM content_entry
		 WHERE collection=$1 AND lang=$2 AND slug=$3 AND status='published'`,
		collection, lang, slug).Scan(&t)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return t, true, nil
}

func TagUpdated(ctx context.Context, pool *pgxpool.Pool, collection, lang, tag string) (time.Time, bool, error) {
	var t *time.Time
	if err := pool.QueryRow(ctx,
		`SELECT max(updated_at) FROM content_entry
		 WHERE collection=$1 AND lang=$2 AND status='published' AND tags @> ARRAY[$3]::text[]`,
		collection, lang, tag).Scan(&t); err != nil {
		return time.Time{}, false, err
	}
	if t == nil {
		return time.Time{}, false, nil
	}
	return *t, true, nil
}

// Translations returns the language versions of one translation group.
// publishedOnly filters drafts out for the public hreflang surface.
// --- Bulk sitemap reads ----------------------------------------------------
// These helpers batch the per-URL reads a sitemap materializer would otherwise
// issue one row at a time (lastmod, translation keys, translations, tag
// lastmod): one query per (collection, language, kind) group of URLs.

// EntriesUpdatedBulk returns slug -> updated_at for published entries in one
// query. Slugs that do not exist or are not published are absent from the map.
// An empty slug list returns an empty map without querying.
func EntriesUpdatedBulk(ctx context.Context, pool *pgxpool.Pool, collection, lang string, slugs []string) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	if len(slugs) == 0 {
		return out, nil
	}
	rows, err := pool.Query(ctx,
		`SELECT slug, updated_at FROM content_entry
		 WHERE collection=$1 AND lang=$2 AND status='published'
		   AND slug = ANY($3::text[])`,
		collection, lang, textArray(slugs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var slug string
		var updated time.Time
		if err := rows.Scan(&slug, &updated); err != nil {
			return nil, err
		}
		out[slug] = updated
	}
	return out, rows.Err()
}

// EntriesTranslationKeysBulk returns slug -> translation_key for published
// entries in one query. Entries without a translation group map to "" (so
// callers can tell "published but ungrouped" from a slug absent from the map).
// An empty slug list returns an empty map without querying.
func EntriesTranslationKeysBulk(ctx context.Context, pool *pgxpool.Pool, collection, lang string, slugs []string) (map[string]string, error) {
	out := map[string]string{}
	if len(slugs) == 0 {
		return out, nil
	}
	rows, err := pool.Query(ctx,
		`SELECT slug, COALESCE(translation_key, '') FROM content_entry
		 WHERE collection=$1 AND lang=$2 AND status='published'
		   AND slug = ANY($3::text[])`,
		collection, lang, textArray(slugs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var slug, key string
		if err := rows.Scan(&slug, &key); err != nil {
			return nil, err
		}
		out[slug] = key
	}
	return out, rows.Err()
}

// TranslationsBulk returns translation_key -> published translations for the
// given keys in one query (ordered by translation_key, lang — the same order
// Translations returns). Keys with no published entries are absent. An empty
// key list returns an empty map without querying.
func TranslationsBulk(ctx context.Context, pool *pgxpool.Pool, collection string, keys []string) (map[string][]Translation, error) {
	out := map[string][]Translation{}
	if len(keys) == 0 {
		return out, nil
	}
	rows, err := pool.Query(ctx,
		`SELECT translation_key, lang, slug FROM content_entry
		 WHERE collection=$1 AND status='published'
		   AND translation_key = ANY($2::text[])
		 ORDER BY translation_key, lang`,
		collection, textArray(keys))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var t Translation
		if err := rows.Scan(&key, &t.Lang, &t.Slug); err != nil {
			return nil, err
		}
		out[key] = append(out[key], t)
	}
	return out, rows.Err()
}

// TagsUpdatedBulk returns tag -> max(updated_at) across published entries in
// one query. Tags with no published entries are absent. An empty tag list
// returns an empty map without querying.
func TagsUpdatedBulk(ctx context.Context, pool *pgxpool.Pool, collection, lang string, tags []string) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	if len(tags) == 0 {
		return out, nil
	}
	rows, err := pool.Query(ctx,
		`SELECT t.tag, max(p.updated_at)
		 FROM content_entry p, unnest(p.tags) AS t(tag)
		 WHERE p.collection=$1 AND p.lang=$2 AND p.status='published'
		   AND t.tag = ANY($3::text[])
		 GROUP BY t.tag`,
		collection, lang, textArray(tags))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var tag string
		var updated time.Time
		if err := rows.Scan(&tag, &updated); err != nil {
			return nil, err
		}
		out[tag] = updated
	}
	return out, rows.Err()
}

func Translations(ctx context.Context, pool *pgxpool.Pool, collection, key string, publishedOnly bool) ([]Translation, error) {
	if key == "" {
		return []Translation{}, nil
	}
	q := `SELECT lang, slug FROM content_entry WHERE collection=$1 AND translation_key=$2`
	if publishedOnly {
		q += ` AND status='published'`
	}
	q += ` ORDER BY lang`
	rows, err := pool.Query(ctx, q, collection, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Translation{}
	for rows.Next() {
		var t Translation
		if err := rows.Scan(&t.Lang, &t.Slug); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// --- Admin reads ----------------------------------------------------------

// AdminList lists entries. collection/status/lang are optional filters; ""
// means all (the MCP content_list tool aggregates across collections this
// way, the HTTP admin surface always pins the path collection).
func AdminList(ctx context.Context, pool *pgxpool.Pool, collection, status, lang string, page, size int) ([]AdminRow, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	var total int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM content_entry
		 WHERE ($1 = '' OR collection=$1) AND ($2 = '' OR status=$2) AND ($3 = '' OR lang=$3)`,
		collection, status, lang).Scan(&total); err != nil {
		return nil, 0, err
	}
	totalPages := (total + size - 1) / size
	if total == 0 || page > totalPages || page > MaxPage {
		return []AdminRow{}, totalPages, nil
	}
	rows, err := pool.Query(ctx,
		`SELECT id, collection, slug, title, status, lang, tags, source, template,
		        COALESCE(translation_key, ''), published_at, updated_at
		 FROM content_entry
		 WHERE ($1 = '' OR collection=$1) AND ($2 = '' OR status=$2) AND ($3 = '' OR lang=$3)
		 ORDER BY updated_at DESC, id DESC LIMIT $4 OFFSET $5`,
		collection, status, lang, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AdminRow{}
	for rows.Next() {
		var r AdminRow
		var published *time.Time
		if err := rows.Scan(&r.ID, &r.Collection, &r.Slug, &r.Title, &r.Status, &r.Lang,
			&r.Tags, &r.Source, &r.Template, &r.TranslationKey, &published, &r.UpdatedAt); err != nil {
			return nil, 0, err
		}
		if r.Tags == nil {
			r.Tags = []string{}
		}
		r.PublishedAt = published
		out = append(out, r)
	}
	return out, totalPages, rows.Err()
}

func AdminGet(ctx context.Context, pool *pgxpool.Pool, collection string, id uuid.UUID) (Entry, bool, error) {
	row := pool.QueryRow(ctx,
		`SELECT `+entryCols+` FROM content_entry WHERE collection=$1 AND id=$2`, collection, id)
	e, err := scanEntry(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, false, nil
	}
	if err != nil {
		return Entry{}, false, err
	}
	return e, true, nil
}

// AdminGetBySlug looks up an entry by its human-facing identity (collection,
// lang, slug) regardless of status. Used by MCP tools that accept a slug and
// by tests; admin HTTP routes address entries by id.
func AdminGetBySlug(ctx context.Context, pool *pgxpool.Pool, collection, lang, slug string) (Entry, bool, error) {
	row := pool.QueryRow(ctx,
		`SELECT `+entryCols+` FROM content_entry
		 WHERE collection=$1 AND lang=$2 AND slug=$3`, collection, lang, slug)
	e, err := scanEntry(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, false, nil
	}
	if err != nil {
		return Entry{}, false, err
	}
	return e, true, nil
}

// LangPublished reports whether a language has at least one published entry
// in the collection.
func LangPublished(ctx context.Context, pool *pgxpool.Pool, collection, lang string) (bool, error) {
	var ok bool
	err := pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM content_entry
		 WHERE collection=$1 AND lang=$2 AND status='published')`, collection, lang).Scan(&ok)
	return ok, err
}

// --- Writes ---------------------------------------------------------------

// Create inserts a draft. It emits OnChanged(created) after the row commits.
// The redirect-ownership check runs inside the same transaction as the insert
// so two concurrent creates cannot both claim the same redirect_from slug.
func (s *Service) Create(ctx context.Context, collection string, in EntryInput, source string) (Entry, error) {
	if err := s.ready(collection); err != nil {
		return Entry{}, err
	}
	normalizeInputDefaults(&in)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Entry{}, err
	}
	defer tx.Rollback(ctx)
	redirects, err := NormalizeRedirectFrom(in.RedirectFrom, in.Slug)
	if err != nil {
		return Entry{}, err
	}
	if err := checkRedirectOwnership(ctx, tx, collection, in.Lang, uuid.Nil, redirects); err != nil {
		return Entry{}, err
	}
	row := tx.QueryRow(ctx,
		`INSERT INTO content_entry
		 (collection, slug, title, excerpt, content, body_format, status, seo_title, keywords,
		  description, cover_url, tags, template, data, lang, translation_key, source,
		  redirect_from, published_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,'draft',$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,NULL,now())
		 RETURNING `+entryCols,
		collection, in.Slug, in.Title, in.Excerpt, in.Content, in.BodyFormat, in.SeoTitle,
		in.Keywords, in.Description, in.CoverURL, textArray(in.Tags), in.Template,
		dataParam(in.Data), in.Lang, nullableString(in.TranslationKey), source,
		textArray(redirects))
	e, err := scanEntry(row)
	if err != nil {
		return Entry{}, conflictFor(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Entry{}, err
	}
	s.Hooks.emitChanged(ctx, buildChange(ChangeCreated, collection, nil, &e))
	return e, nil
}

// Update is the human/admin edit path: a full replacement of every editable
// field (last-write-wins unless EntryInput.UpdatedAt carries an optimistic-lock
// precondition, in which case a stale value returns a ConflictError). A
// published slug change appends the old slug to redirect_from and syncs the
// 301 map in the same transaction. It always emits OnChanged(updated) after
// commit (the entry may have been published, so list/tag/hreflang pages must
// be invalidated).
func (s *Service) Update(ctx context.Context, collection string, id uuid.UUID, in EntryInput) (Entry, error) {
	if err := s.ready(collection); err != nil {
		return Entry{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Entry{}, err
	}
	defer tx.Rollback(ctx)

	old, err := getForUpdateByID(ctx, tx, collection, id)
	if err != nil {
		return Entry{}, err
	}
	if err := checkUpdatedAtPrecondition(in, old); err != nil {
		return Entry{}, err
	}
	// Lang is immutable after create: the row's language is authoritative.
	in.Lang = old.Lang
	normalizeInputDefaults(&in)
	wasPublished := old.Status == StatusPublished || old.PublishedAt != nil
	rename := in.Slug != old.Slug
	redirects, err := resolveUpdateRedirects(in.RedirectFrom, old, wasPublished, in.Slug)
	if err != nil {
		return Entry{}, err
	}
	if rename {
		if err := ensureSlugFree(ctx, tx, collection, old.Lang, in.Slug, old.ID); err != nil {
			return Entry{}, err
		}
		// Rows pointing at the old slug belonged to this entry; they are
		// rebuilt below from the new list, so no A→B→C chain can survive.
		if err := dropRedirectsToTx(ctx, tx, collection, old.Lang, old.Slug); err != nil {
			return Entry{}, err
		}
	}
	if err := checkRedirectOwnership(ctx, tx, collection, old.Lang, old.ID, redirects); err != nil {
		return Entry{}, err
	}

	row := tx.QueryRow(ctx,
		`UPDATE content_entry SET slug=$1, title=$2, excerpt=$3, content=$4, body_format=$5,
		 seo_title=$6, keywords=$7, description=$8, cover_url=$9, tags=$10,
		 translation_key=$11, redirect_from=$12, template=$13, data=$14, updated_at=now()
		 WHERE id=$15 AND collection=$16 RETURNING `+entryCols,
		in.Slug, in.Title, in.Excerpt, in.Content, in.BodyFormat, in.SeoTitle,
		in.Keywords, in.Description, in.CoverURL, textArray(in.Tags),
		nullableString(in.TranslationKey), textArray(redirects), in.Template,
		dataParam(in.Data), old.ID, collection)
	e, err := scanEntry(row)
	if err != nil {
		return Entry{}, conflictFor(err)
	}
	if err := syncRedirectsTx(ctx, tx, collection, e.Lang, e.Slug, redirects, wasPublished && e.Status == StatusPublished); err != nil {
		return Entry{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Entry{}, err
	}
	s.Hooks.emitChanged(ctx, buildChange(ChangeUpdated, collection, &old, &e))
	return e, nil
}

// Publish flips an entry to published (stamping published_at once) and
// activates its 301 map. Emits OnChanged(published) after commit.
func (s *Service) Publish(ctx context.Context, collection string, id uuid.UUID) (Entry, error) {
	if err := s.ready(collection); err != nil {
		return Entry{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Entry{}, err
	}
	defer tx.Rollback(ctx)
	old, err := getForUpdateByID(ctx, tx, collection, id)
	if err != nil {
		return Entry{}, err
	}
	row := tx.QueryRow(ctx,
		`UPDATE content_entry SET status='published',
		 published_at=COALESCE(published_at, now()), updated_at=now()
		 WHERE id=$1 AND collection=$2 RETURNING `+entryCols, id, collection)
	e, err := scanEntry(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Entry{}, ErrNotFound
		}
		return Entry{}, err
	}
	if err := syncRedirectsTx(ctx, tx, collection, e.Lang, e.Slug, e.RedirectFrom, true); err != nil {
		return Entry{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Entry{}, err
	}
	s.Hooks.emitChanged(ctx, buildChange(ChangePublished, collection, &old, &e))
	return e, nil
}

// Unpublish flips an entry back to draft and removes its active 301 map
// entries (no 301 to a 404). Emits OnChanged(unpublished) after commit.
func (s *Service) Unpublish(ctx context.Context, collection string, id uuid.UUID) (Entry, error) {
	if err := s.ready(collection); err != nil {
		return Entry{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Entry{}, err
	}
	defer tx.Rollback(ctx)
	old, err := getForUpdateByID(ctx, tx, collection, id)
	if err != nil {
		return Entry{}, err
	}
	row := tx.QueryRow(ctx,
		`UPDATE content_entry SET status='draft', updated_at=now()
		 WHERE id=$1 AND collection=$2 RETURNING `+entryCols, id, collection)
	e, err := scanEntry(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Entry{}, ErrNotFound
		}
		return Entry{}, err
	}
	// A 301 to a draft would be a 301 to a 404; keep redirect_from for a later
	// republish, but drop the active map entries.
	if err := dropRedirectsToTx(ctx, tx, collection, e.Lang, e.Slug); err != nil {
		return Entry{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Entry{}, err
	}
	s.Hooks.emitChanged(ctx, buildChange(ChangeUnpublished, collection, &old, &e))
	return e, nil
}

// Delete removes an entry and the redirects pointing at it. Emits
// OnChanged(deleted) after commit.
func (s *Service) Delete(ctx context.Context, collection string, id uuid.UUID) error {
	if err := s.ready(collection); err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	old, err := getForUpdateByID(ctx, tx, collection, id)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM content_entry WHERE collection=$1 AND id=$2`, collection, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	// Redirects pointing AT the deleted entry die with it.
	if _, err := tx.Exec(ctx,
		`DELETE FROM content_redirect WHERE collection=$1 AND lang=$2 AND to_slug=$3`,
		collection, old.Lang, old.Slug); err != nil {
		return err
	}
	// A row whose SOURCE is this slug may not belong to the deleted entry: the
	// slug can have been temporarily occupied by a draft while another entry
	// still declares it in redirect_from. Deleting such a row would silently
	// break that entry's 301; keeping it lets the redirect resume now that the
	// slug is free again. Only rows no remaining entry re-declares are removed.
	if _, err := tx.Exec(ctx,
		`DELETE FROM content_redirect r
		 WHERE r.collection=$1 AND r.lang=$2 AND r.from_slug=$3
		   AND NOT EXISTS (
		     SELECT 1 FROM content_entry p
		     WHERE p.collection=r.collection AND p.lang=r.lang AND p.slug=r.to_slug
		       AND r.from_slug = ANY(p.redirect_from)
		   )`, collection, old.Lang, old.Slug); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Hooks.emitChanged(ctx, buildChange(ChangeDeleted, collection, &old, nil))
	return nil
}

// IngestUpsert implements the AI contract: create drafts, update the matching
// draft (collection + source + external_id + lang), no-op identical
// re-delivery, and refuse to overwrite published content. A changed hash
// replaces the matching draft's editable fields (last-write-wins; the hash is
// the change detector, there is no per-field merge).
//
// AfterIngestTx runs inside the transaction for created/updated writes (an
// error rolls the ingest back). OnChanged(created|updated) runs after commit.
func (s *Service) IngestUpsert(ctx context.Context, collection string, f Front, body, source, hash string) (IngestResult, error) {
	if err := s.ready(collection); err != nil {
		return IngestResult{}, err
	}
	normalizeFrontDefaults(&f)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return IngestResult{}, err
	}
	defer tx.Rollback(ctx)

	var existing Entry
	var found bool
	if f.ExternalID != "" {
		existing, found, err = ingestLookup(ctx, tx, collection, source, f.Lang, f.ExternalID)
		if err != nil {
			return IngestResult{}, err
		}
	}

	if found {
		if existing.ContentHash == hash {
			return IngestResult{Entry: existing, Unchanged: true}, nil
		}
		if existing.Status == StatusPublished {
			return IngestResult{}, ErrAlreadyPublished
		}
		redirects, err := resolveUpdateRedirects(f.RedirectFrom, existing, existing.PublishedAt != nil, f.Slug)
		if err != nil {
			return IngestResult{}, err
		}
		if existing.Slug != f.Slug {
			if err := ensureSlugFree(ctx, tx, collection, f.Lang, f.Slug, existing.ID); err != nil {
				return IngestResult{}, err
			}
			if err := dropRedirectsToTx(ctx, tx, collection, f.Lang, existing.Slug); err != nil {
				return IngestResult{}, err
			}
		}
		if err := checkRedirectOwnership(ctx, tx, collection, f.Lang, existing.ID, redirects); err != nil {
			return IngestResult{}, err
		}
		row := tx.QueryRow(ctx,
			`UPDATE content_entry SET slug=$1, title=$2, excerpt=$3, content=$4, body_format=$5,
			 seo_title=$6, keywords=$7, description=$8, cover_url=$9, tags=$10,
			 translation_key=$11, redirect_from=$12, template=$13, data=$14,
			 source=$15, content_hash=$16, updated_at=now()
			 WHERE id=$17 AND collection=$18 RETURNING `+entryCols,
			f.Slug, f.Title, f.Excerpt, body, f.BodyFormat, f.SeoTitle, f.Keywords,
			f.Description, f.Cover, textArray(f.Tags), nullableString(f.TranslationKey),
			textArray(redirects), f.Template, dataParam(f.Data), source, hash,
			existing.ID, collection)
		e, err := scanEntry(row)
		if err != nil {
			return IngestResult{}, conflictFor(err)
		}
		// Still a draft: no active 301 to a 404.
		if err := syncRedirectsTx(ctx, tx, collection, e.Lang, e.Slug, redirects, false); err != nil {
			return IngestResult{}, err
		}
		if err := s.afterIngestTx(ctx, tx, e); err != nil {
			return IngestResult{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return IngestResult{}, err
		}
		s.Hooks.emitChanged(ctx, buildChange(ChangeUpdated, collection, &existing, &e))
		return IngestResult{Entry: e, Updated: true}, nil
	}

	// Create path. external_id-less clients can only create, never update.
	// Normalize here too: direct Service callers bypass ValidateFront, and an
	// unnormalized list would both miss ownership checks and store values the
	// DB CHECK would only reject at an awkward boundary.
	redirects, err := NormalizeRedirectFrom(f.RedirectFrom, f.Slug)
	if err != nil {
		return IngestResult{}, err
	}
	if err := checkRedirectOwnership(ctx, tx, collection, f.Lang, uuid.Nil, redirects); err != nil {
		return IngestResult{}, err
	}
	row := tx.QueryRow(ctx,
		`INSERT INTO content_entry
		 (collection, slug, title, excerpt, content, body_format, status, seo_title, keywords,
		  description, cover_url, tags, template, data, lang, translation_key, source,
		  external_id, content_hash, redirect_from, published_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,'draft',$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,NULL,now())
		 RETURNING `+entryCols,
		collection, f.Slug, f.Title, f.Excerpt, body, f.BodyFormat, f.SeoTitle, f.Keywords,
		f.Description, f.Cover, textArray(f.Tags), f.Template, dataParam(f.Data), f.Lang,
		nullableString(f.TranslationKey), source, f.ExternalID, hash, textArray(redirects))
	e, err := scanEntry(row)
	if err != nil {
		return IngestResult{}, conflictFor(err)
	}
	if err := s.afterIngestTx(ctx, tx, e); err != nil {
		return IngestResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return IngestResult{}, err
	}
	s.Hooks.emitChanged(ctx, buildChange(ChangeCreated, collection, nil, &e))
	return IngestResult{Entry: e, Created: true}, nil
}

func (s *Service) afterIngestTx(ctx context.Context, tx pgx.Tx, e Entry) error {
	if s.Hooks.AfterIngestTx == nil {
		return nil
	}
	return s.Hooks.AfterIngestTx(ctx, tx, e)
}

// textArray guards the NOT NULL text[] columns against pgx's nil-slice → NULL
// encoding. The copy idiom append([]string(nil), src...) yields nil whenever
// src is empty, so "no tags" and "no redirects" must be pinned to '{}' here,
// at the SQL boundary, rather than relying on callers normalizing first.
func textArray(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// nullableString maps "" to SQL NULL. Used for translation_key: NULL and ”
// both mean "no translation group"; the write layer stores NULL so the
// partial unique index (WHERE translation_key IS NOT NULL AND <> ”) lets
// any number of ungrouped entries coexist.
func nullableString(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return s
}

func dataParam(v map[string]any) []byte {
	return []byte(canonicalDataJSON(v))
}

func ingestLookup(ctx context.Context, tx pgx.Tx, collection, source, lang, externalID string) (Entry, bool, error) {
	row := tx.QueryRow(ctx,
		`SELECT `+entryCols+` FROM content_entry
		 WHERE collection=$1 AND source=$2 AND external_id=$3 AND lang=$4 FOR UPDATE`,
		collection, source, externalID, lang)
	e, err := scanEntry(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, false, nil
	}
	if err != nil {
		return Entry{}, false, err
	}
	return e, true, nil
}

func getForUpdateByID(ctx context.Context, tx pgx.Tx, collection string, id uuid.UUID) (Entry, error) {
	row := tx.QueryRow(ctx,
		`SELECT `+entryCols+` FROM content_entry WHERE collection=$1 AND id=$2 FOR UPDATE`, collection, id)
	e, err := scanEntry(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, ErrNotFound
	}
	if err != nil {
		return Entry{}, err
	}
	return e, nil
}

func ensureSlugFree(ctx context.Context, tx pgx.Tx, collection, lang, slug string, exceptID uuid.UUID) error {
	var exists bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM content_entry
		 WHERE collection=$1 AND lang=$2 AND slug=$3 AND id <> $4)`,
		collection, lang, slug, exceptID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return &ConflictError{Field: "slug", Message: "slug already exists in this language"}
	}
	// A live entry wins over an old redirect with the same source.
	if _, err := tx.Exec(ctx,
		`DELETE FROM content_redirect WHERE collection=$1 AND lang=$2 AND from_slug=$3`,
		collection, lang, slug); err != nil {
		return err
	}
	return nil
}

// syncRedirectsTx rebuilds the active 301 map for one entry. active=false
// (draft) removes entries pointing at the entry; redirect_from is retained on
// the row for a later republish.
func syncRedirectsTx(ctx context.Context, tx pgx.Tx, collection, lang, slug string, redirects []string, active bool) error {
	if _, err := tx.Exec(ctx,
		`DELETE FROM content_redirect
		 WHERE collection=$1 AND lang=$2 AND (from_slug=$3 OR to_slug=$3)`,
		collection, lang, slug); err != nil {
		return err
	}
	if !active {
		return nil
	}
	for _, from := range redirects {
		if from == "" || from == slug {
			continue
		}
		// Any entry owning the source slug wins, draft included: a 301 to a
		// draft would be a 301 to a 404.
		var taken bool
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM content_entry
			 WHERE collection=$1 AND lang=$2 AND slug=$3)`,
			collection, lang, from).Scan(&taken); err != nil {
			return err
		}
		if taken {
			continue
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO content_redirect (collection, lang, from_slug, to_slug)
			 VALUES ($1,$2,$3,$4)
			 ON CONFLICT (collection, lang, from_slug) DO UPDATE SET to_slug=EXCLUDED.to_slug`,
			collection, lang, from, slug); err != nil {
			return err
		}
	}
	return nil
}

// resolveUpdateRedirects computes the redirect_from list stored by an update.
//
// A nil incoming slice means the caller omitted the field: the entry keeps its
// accumulated redirect_from list. A non-nil slice is authoritative (an
// explicit [] clears the list), so a console/API client can remove an obsolete
// redirect. Renaming an entry that was published always adds the previous
// slug, keeping every URL that ever resolved to the entry alive in one hop.
func resolveUpdateRedirects(incoming []string, old Entry, wasPublished bool, newSlug string) ([]string, error) {
	base := incoming
	if base == nil {
		base = old.RedirectFrom
	}
	normalized, err := NormalizeRedirectFrom(base, newSlug)
	if err != nil {
		return nil, err
	}
	if newSlug == old.Slug || !wasPublished {
		return normalized, nil
	}
	merged := make([]string, 0, len(normalized)+1+len(old.RedirectFrom))
	merged = append(merged, normalized...)
	merged = append(merged, old.Slug)
	if incoming == nil {
		// Renaming without repeating the list keeps everything the row
		// accumulated before (matching the pre-existing rename behavior).
		merged = append(merged, old.RedirectFrom...)
	}
	out, err := NormalizeRedirectFrom(merged, newSlug)
	if err != nil {
		if errors.Is(err, ErrRedirectLimit) {
			return nil, fmt.Errorf("%w: renaming adds %q to the redirect_from entries; remove one entry from redirect_from to stay within %d",
				ErrRedirectLimit, old.Slug, MaxRedirects)
		}
		return nil, err
	}
	return out, nil
}

// checkUpdatedAtPrecondition enforces EntryInput.UpdatedAt when the caller
// supplied one: a stale timestamp means another writer committed since the
// client loaded the row, so the full-row update is refused instead of
// silently overwriting that edit.
func checkUpdatedAtPrecondition(in EntryInput, old Entry) error {
	if in.UpdatedAt == nil || in.UpdatedAt.IsZero() {
		return nil
	}
	if !in.UpdatedAt.Equal(old.UpdatedAt) {
		return &ConflictError{Field: "updated_at", Message: "entry was modified since it was loaded; reload and retry"}
	}
	return nil
}

// checkRedirectOwnership rejects a redirect_from slug that another entry has
// already declared: stealing another entry's old URL is a data conflict, not
// a last-writer-wins update. It must run inside the write transaction: a
// transaction-scoped advisory lock per (collection, lang, from) serializes
// concurrent claims so two writers cannot both pass the check before either
// commits, and keys are locked in sorted order to avoid deadlocks.
func checkRedirectOwnership(ctx context.Context, tx pgx.Tx, collection, lang string, exceptID uuid.UUID, redirects []string) error {
	if err := lockRedirectClaims(ctx, tx, collection, lang, redirects); err != nil {
		return err
	}
	for _, from := range redirects {
		var owner string
		err := tx.QueryRow(ctx,
			`SELECT slug FROM content_entry
			 WHERE collection=$1 AND lang=$2 AND $3 = ANY(redirect_from) AND id <> $4
			 LIMIT 1`, collection, lang, from, exceptID).Scan(&owner)
		if err == nil {
			return fmt.Errorf("%w: %q is already declared by %q", ErrRedirectConflict, from, owner)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	return nil
}

// lockRedirectClaims takes the transaction-scoped advisory locks that make the
// redirect ownership check and its subsequent write atomic per source slug.
func lockRedirectClaims(ctx context.Context, tx pgx.Tx, collection, lang string, redirects []string) error {
	if len(redirects) == 0 {
		return nil
	}
	keys := make([]string, 0, len(redirects))
	seen := map[string]bool{}
	for _, from := range redirects {
		if from == "" || seen[from] {
			continue
		}
		seen[from] = true
		keys = append(keys, from)
	}
	sort.Strings(keys)
	scope := collection + "\x00" + lang
	for _, from := range keys {
		if _, err := tx.Exec(ctx,
			`SELECT pg_advisory_xact_lock(hashtext($1), hashtext($2))`,
			scope, from); err != nil {
			return err
		}
	}
	return nil
}

// dropRedirectsToTx removes the map entries pointing at slug: the entry stops
// answering there (renamed away, unpublished, or being rebuilt from its list).
func dropRedirectsToTx(ctx context.Context, tx pgx.Tx, collection, lang, slug string) error {
	_, err := tx.Exec(ctx,
		`DELETE FROM content_redirect WHERE collection=$1 AND lang=$2 AND to_slug=$3`,
		collection, lang, slug)
	return err
}

// LookupRedirect returns the active 301 target for an old slug. Both ends are
// checked against the entries table so the map can never drift into a bad
// redirect: an entry that now owns the source slug wins (a freed slug may be
// reused by a new entry), and the target must be a live published entry (a 301
// must never lead to a 404).
func LookupRedirect(ctx context.Context, pool *pgxpool.Pool, collection, lang, fromSlug string) (string, bool, error) {
	var to string
	err := pool.QueryRow(ctx,
		`SELECT r.to_slug FROM content_redirect r
		 WHERE r.collection=$1 AND r.lang=$2 AND r.from_slug=$3
		   AND NOT EXISTS (SELECT 1 FROM content_entry p
		                   WHERE p.collection=r.collection AND p.lang=r.lang AND p.slug=r.from_slug)
		   AND EXISTS (SELECT 1 FROM content_entry t
		               WHERE t.collection=r.collection AND t.lang=r.lang
		                 AND t.slug=r.to_slug AND t.status='published')`,
		collection, lang, fromSlug).Scan(&to)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return to, true, nil
}

// ValidateEntryInput normalizes an admin payload through the same Front
// validator so the admin and AI paths cannot drift.
func ValidateEntryInput(in *EntryInput, defaultLang string) error {
	f := Front{
		Title:          in.Title,
		Slug:           in.Slug,
		Excerpt:        in.Excerpt,
		Tags:           StringList(in.Tags),
		SeoTitle:       in.SeoTitle,
		Keywords:       in.Keywords,
		Description:    in.Description,
		Cover:          in.CoverURL,
		Lang:           in.Lang,
		TranslationKey: in.TranslationKey,
		RedirectFrom:   StringList(in.RedirectFrom),
		BodyFormat:     in.BodyFormat,
		Template:       in.Template,
		Data:           in.Data,
	}
	if err := ValidateFront(&f, defaultLang); err != nil {
		return err
	}
	if err := ValidateContent(in.Content, f.BodyFormat); err != nil {
		return err
	}
	in.Title = f.Title
	in.Slug = f.Slug
	in.Excerpt = f.Excerpt
	in.Tags = f.Tags
	in.SeoTitle = f.SeoTitle
	in.Keywords = f.Keywords
	in.Description = f.Description
	in.CoverURL = f.Cover
	in.Lang = f.Lang
	in.TranslationKey = f.TranslationKey
	in.RedirectFrom = f.RedirectFrom
	in.BodyFormat = f.BodyFormat
	in.Template = f.Template
	in.Data = f.Data
	return nil
}
