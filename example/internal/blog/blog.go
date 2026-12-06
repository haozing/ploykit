package blog

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/haozing/ploykit/platform/pg"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	StatusDraft     = "draft"
	StatusPublished = "published"
)

var (
	ErrNotFound         = errors.New("blog: post not found")
	ErrAlreadyPublished = errors.New("blog: post is already published; unpublish it first or edit it in the admin console")
	// ErrRedirectConflict: a redirect_from slug is already declared by another
	// post. Silently rewriting the mapping could steal another article's old
	// URL, so the write is refused and a human decides.
	ErrRedirectConflict = errors.New("blog: redirect_from slug is already claimed by another post")
)

// ConflictError describes a unique-key collision with the field that caused
// it, so the HTTP layer can return a precise 409 message.
type ConflictError struct {
	Field   string
	Message string
}

func (e *ConflictError) Error() string { return e.Message }

// Post is one article row (admin view). Public loader props are projected by
// props.go and never expose the Markdown source.
type Post struct {
	ID             int64      `json:"-"`
	Slug           string     `json:"slug"`
	Title          string     `json:"title"`
	Excerpt        string     `json:"excerpt"`
	Content        string     `json:"content"`
	BodyFormat     string     `json:"body_format"`
	Status         string     `json:"status"`
	SeoTitle       string     `json:"seo_title"`
	Keywords       string     `json:"keywords"`
	Description    string     `json:"description"`
	CoverURL       string     `json:"cover_url"`
	Tags           []string   `json:"tags"`
	Lang           string     `json:"lang"`
	TranslationKey string     `json:"translation_key"`
	Source         string     `json:"source"`
	ExternalID     string     `json:"external_id"`
	ContentHash    string     `json:"content_hash"`
	RedirectFrom   []string   `json:"redirect_from"`
	PublishedAt    *time.Time `json:"published_at"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// Summary is the list-page projection (no body).
type Summary struct {
	Slug        string     `json:"slug"`
	Title       string     `json:"title"`
	Excerpt     string     `json:"excerpt"`
	CoverURL    string     `json:"cover_url"`
	Tags        []string   `json:"tags"`
	Lang        string     `json:"lang"`
	PublishedAt *time.Time `json:"published_at"`
}

// AdminRow is the admin list projection (no body).
type AdminRow struct {
	Slug        string     `json:"slug"`
	Title       string     `json:"title"`
	Status      string     `json:"status"`
	Lang        string     `json:"lang"`
	Tags        []string   `json:"tags"`
	Source      string     `json:"source"`
	PublishedAt *time.Time `json:"published_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// Translation is one published language version of a translation group.
type Translation struct {
	Lang string `json:"lang"`
	Slug string `json:"slug"`
}

// PostInput is the admin create/update payload. Lang is only honored on
// create; slug changes on a published post produce a 301.
type PostInput struct {
	Title          string   `json:"title"`
	Slug           string   `json:"slug"`
	Excerpt        string   `json:"excerpt"`
	Content        string   `json:"content"`
	BodyFormat     string   `json:"body_format"`
	SeoTitle       string   `json:"seo_title"`
	Keywords       string   `json:"keywords"`
	Description    string   `json:"description"`
	CoverURL       string   `json:"cover_url"`
	Tags           []string `json:"tags"`
	Lang           string   `json:"lang"`
	TranslationKey string   `json:"translation_key"`
	RedirectFrom   []string `json:"redirect_from"`
}

// IngestResult reports what an AI ingest call did.
type IngestResult struct {
	Post      Post
	Created   bool
	Updated   bool
	Unchanged bool
}

const postCols = `id, slug, title, excerpt, content, body_format, status,
	seo_title, keywords, description, cover_url, tags, lang, translation_key,
	source, external_id, content_hash, redirect_from, published_at,
	created_at, updated_at`

type rowScanner interface{ Scan(dest ...any) error }

func scanPost(row rowScanner) (Post, error) {
	var p Post
	var published *time.Time
	if err := row.Scan(&p.ID, &p.Slug, &p.Title, &p.Excerpt, &p.Content, &p.BodyFormat,
		&p.Status, &p.SeoTitle, &p.Keywords, &p.Description, &p.CoverURL, &p.Tags,
		&p.Lang, &p.TranslationKey, &p.Source, &p.ExternalID, &p.ContentHash,
		&p.RedirectFrom, &published, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return Post{}, err
	}
	p.PublishedAt = published
	return p, nil
}

func scanSummary(row rowScanner) (Summary, error) {
	var s Summary
	var published *time.Time
	if err := row.Scan(&s.Slug, &s.Title, &s.Excerpt, &s.CoverURL, &s.Tags, &s.Lang, &published); err != nil {
		return Summary{}, err
	}
	s.PublishedAt = published
	return s, nil
}

// conflictFor maps a unique violation to the field that caused it, so the
// HTTP layer can answer with a precise 409. Detection is the framework's
// pg.IsUniqueViolation; this only names the columns.
func conflictFor(err error) error {
	for _, c := range []struct{ constraint, field, message string }{
		{"blog_post_lang_slug_key", "slug", "slug already exists in this language"},
		{"blog_post_external_uidx", "external_id", "external_id already exists in this language"},
		{"blog_post_translation_uidx", "translation_key", "translation_key already has a version in this language"},
	} {
		if pg.IsUniqueViolation(err, c.constraint) {
			return &ConflictError{Field: c.field, Message: c.message}
		}
	}
	return err
}

// --- Public reads ---------------------------------------------------------

func ListPublishedPage(ctx context.Context, pool *pgxpool.Pool, lang string, page, size int) ([]Summary, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 1
	}
	var total int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM blog_post WHERE lang=$1 AND status='published'`, lang).Scan(&total); err != nil {
		return nil, 0, err
	}
	totalPages := (total + size - 1) / size
	if total == 0 {
		return []Summary{}, 0, nil
	}
	rows, err := pool.Query(ctx,
		`SELECT slug, title, excerpt, cover_url, tags, lang, published_at
		 FROM blog_post WHERE lang=$1 AND status='published'
		 ORDER BY published_at DESC NULLS LAST, id DESC LIMIT $2 OFFSET $3`,
		lang, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Summary{}
	for rows.Next() {
		s, err := scanSummary(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, s)
	}
	return out, totalPages, rows.Err()
}

func BySlugPublished(ctx context.Context, pool *pgxpool.Pool, lang, slug string) (Post, bool, error) {
	row := pool.QueryRow(ctx,
		`SELECT `+postCols+` FROM blog_post WHERE lang=$1 AND slug=$2 AND status='published'`, lang, slug)
	p, err := scanPost(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Post{}, false, nil
	}
	if err != nil {
		return Post{}, false, err
	}
	return p, true, nil
}

func PublishedSlugs(ctx context.Context, pool *pgxpool.Pool, lang string) ([]string, error) {
	rows, err := pool.Query(ctx,
		`SELECT slug FROM blog_post WHERE lang=$1 AND status='published'
		 ORDER BY published_at DESC NULLS LAST, id DESC`, lang)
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

func PublishedLanguages(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	rows, err := pool.Query(ctx,
		`SELECT DISTINCT lang FROM blog_post WHERE status='published' ORDER BY lang`)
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

func PublishedTagSlugs(ctx context.Context, pool *pgxpool.Pool, lang string, minPosts int) ([]string, error) {
	if minPosts < 1 {
		minPosts = 1
	}
	rows, err := pool.Query(ctx,
		`SELECT t.tag FROM blog_post p, unnest(p.tags) AS t(tag)
		 WHERE p.lang=$1 AND p.status='published'
		 GROUP BY t.tag HAVING count(*) >= $2 ORDER BY t.tag`, lang, minPosts)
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

func ListPublishedByTag(ctx context.Context, pool *pgxpool.Pool, lang, tag string, limit int) ([]Summary, int, error) {
	if limit < 1 || limit > 200 {
		limit = 200
	}
	var total int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM blog_post WHERE lang=$1 AND status='published' AND tags @> ARRAY[$2]::text[]`,
		lang, tag).Scan(&total); err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []Summary{}, 0, nil
	}
	rows, err := pool.Query(ctx,
		`SELECT slug, title, excerpt, cover_url, tags, lang, published_at
		 FROM blog_post WHERE lang=$1 AND status='published' AND tags @> ARRAY[$2]::text[]
		 ORDER BY published_at DESC NULLS LAST, id DESC LIMIT $3`, lang, tag, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Summary{}
	for rows.Next() {
		s, err := scanSummary(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, s)
	}
	return out, total, rows.Err()
}

func MaxPublishedUpdated(ctx context.Context, pool *pgxpool.Pool, lang string) (time.Time, bool, error) {
	var t *time.Time
	if err := pool.QueryRow(ctx,
		`SELECT max(updated_at) FROM blog_post WHERE lang=$1 AND status='published'`, lang).Scan(&t); err != nil {
		return time.Time{}, false, err
	}
	if t == nil {
		return time.Time{}, false, nil
	}
	return *t, true, nil
}

func PostUpdated(ctx context.Context, pool *pgxpool.Pool, lang, slug string) (time.Time, bool, error) {
	var t time.Time
	err := pool.QueryRow(ctx,
		`SELECT updated_at FROM blog_post WHERE lang=$1 AND slug=$2 AND status='published'`, lang, slug).Scan(&t)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return t, true, nil
}

func TagUpdated(ctx context.Context, pool *pgxpool.Pool, lang, tag string) (time.Time, bool, error) {
	var t *time.Time
	if err := pool.QueryRow(ctx,
		`SELECT max(updated_at) FROM blog_post WHERE lang=$1 AND status='published' AND tags @> ARRAY[$2]::text[]`,
		lang, tag).Scan(&t); err != nil {
		return time.Time{}, false, err
	}
	if t == nil {
		return time.Time{}, false, nil
	}
	return *t, true, nil
}

// Translations returns the language versions of one translation group.
// publishedOnly filters drafts out for the public hreflang surface.
func Translations(ctx context.Context, pool *pgxpool.Pool, key string, publishedOnly bool) ([]Translation, error) {
	if key == "" {
		return []Translation{}, nil
	}
	q := `SELECT lang, slug FROM blog_post WHERE translation_key=$1`
	if publishedOnly {
		q += ` AND status='published'`
	}
	q += ` ORDER BY lang`
	rows, err := pool.Query(ctx, q, key)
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

func AdminList(ctx context.Context, pool *pgxpool.Pool, status, lang string, page, size int) ([]AdminRow, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	var total int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM blog_post
		 WHERE ($1 = '' OR status=$1) AND ($2 = '' OR lang=$2)`, status, lang).Scan(&total); err != nil {
		return nil, 0, err
	}
	totalPages := (total + size - 1) / size
	if total == 0 {
		return []AdminRow{}, 0, nil
	}
	rows, err := pool.Query(ctx,
		`SELECT slug, title, status, lang, tags, source, published_at, updated_at
		 FROM blog_post WHERE ($1 = '' OR status=$1) AND ($2 = '' OR lang=$2)
		 ORDER BY updated_at DESC, id DESC LIMIT $3 OFFSET $4`,
		status, lang, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AdminRow{}
	for rows.Next() {
		var r AdminRow
		var published *time.Time
		if err := rows.Scan(&r.Slug, &r.Title, &r.Status, &r.Lang, &r.Tags, &r.Source, &published, &r.UpdatedAt); err != nil {
			return nil, 0, err
		}
		r.PublishedAt = published
		out = append(out, r)
	}
	return out, totalPages, rows.Err()
}

func AdminGet(ctx context.Context, pool *pgxpool.Pool, lang, slug string) (Post, bool, error) {
	row := pool.QueryRow(ctx,
		`SELECT `+postCols+` FROM blog_post WHERE lang=$1 AND slug=$2`, lang, slug)
	p, err := scanPost(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Post{}, false, nil
	}
	if err != nil {
		return Post{}, false, err
	}
	return p, true, nil
}

// --- Writes ---------------------------------------------------------------

func Create(ctx context.Context, pool *pgxpool.Pool, in PostInput, source string) (Post, error) {
	if in.BodyFormat == "" {
		in.BodyFormat = "markdown"
	}
	if err := checkRedirectOwnership(ctx, pool, in.Lang, 0, in.RedirectFrom); err != nil {
		return Post{}, err
	}
	row := pool.QueryRow(ctx,
		`INSERT INTO blog_post
		 (slug, title, excerpt, content, body_format, status, seo_title, keywords,
		  description, cover_url, tags, lang, translation_key, source,
		  redirect_from, published_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,'draft',$6,$7,$8,$9,$10,$11,$12,$13,$14,NULL,now())
		 RETURNING `+postCols,
		in.Slug, in.Title, in.Excerpt, in.Content, in.BodyFormat, in.SeoTitle,
		in.Keywords, in.Description, in.CoverURL, textArray(in.Tags), in.Lang,
		in.TranslationKey, source, textArray(in.RedirectFrom))
	p, err := scanPost(row)
	if err != nil {
		return Post{}, conflictFor(err)
	}
	return p, nil
}

// Update is the human/admin edit path. A published slug change appends the old
// slug to redirect_from and syncs the 301 map in the same transaction.
func Update(ctx context.Context, pool *pgxpool.Pool, lang, slug string, in PostInput) (Post, error) {
	if in.BodyFormat == "" {
		in.BodyFormat = "markdown"
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Post{}, err
	}
	defer tx.Rollback(ctx)

	old, err := getForUpdate(ctx, tx, lang, slug)
	if err != nil {
		return Post{}, err
	}
	wasPublished := old.Status == StatusPublished || old.PublishedAt != nil
	redirects := append([]string(nil), in.RedirectFrom...)
	if in.Slug != slug {
		if wasPublished {
			// Every URL that ever resolved to this post keeps doing so in one
			// hop: the old slug joins the sources the row already accumulated.
			redirects = append(redirects, slug)
			redirects = append(redirects, old.RedirectFrom...)
		}
		if err := ensureSlugFree(ctx, tx, lang, in.Slug, old.ID); err != nil {
			return Post{}, err
		}
		// Rows pointing at the old slug belonged to this post; they are
		// rebuilt below from the new list, so no A→B→C chain can survive.
		if err := dropRedirectsToTx(ctx, tx, lang, slug); err != nil {
			return Post{}, err
		}
	}
	redirects, err = NormalizeRedirectFrom(redirects, in.Slug)
	if err != nil {
		return Post{}, err
	}
	if err := checkRedirectOwnership(ctx, tx, lang, old.ID, redirects); err != nil {
		return Post{}, err
	}

	row := tx.QueryRow(ctx,
		`UPDATE blog_post SET slug=$1, title=$2, excerpt=$3, content=$4, body_format=$5,
		 seo_title=$6, keywords=$7, description=$8, cover_url=$9, tags=$10,
		 translation_key=$11, redirect_from=$12, updated_at=now()
		 WHERE id=$13 RETURNING `+postCols,
		in.Slug, in.Title, in.Excerpt, in.Content, in.BodyFormat, in.SeoTitle,
		in.Keywords, in.Description, in.CoverURL, textArray(in.Tags), in.TranslationKey,
		textArray(redirects), old.ID)
	p, err := scanPost(row)
	if err != nil {
		return Post{}, conflictFor(err)
	}
	if err := syncRedirectsTx(ctx, tx, lang, p.Slug, redirects, wasPublished && p.Status == StatusPublished); err != nil {
		return Post{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Post{}, err
	}
	return p, nil
}

func Publish(ctx context.Context, pool *pgxpool.Pool, lang, slug string) (Post, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Post{}, err
	}
	defer tx.Rollback(ctx)
	row := tx.QueryRow(ctx,
		`UPDATE blog_post SET status='published',
		 published_at=COALESCE(published_at, now()), updated_at=now()
		 WHERE lang=$1 AND slug=$2 RETURNING `+postCols, lang, slug)
	p, err := scanPost(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Post{}, ErrNotFound
	}
	if err != nil {
		return Post{}, err
	}
	if err := syncRedirectsTx(ctx, tx, lang, p.Slug, p.RedirectFrom, true); err != nil {
		return Post{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Post{}, err
	}
	return p, nil
}

func Unpublish(ctx context.Context, pool *pgxpool.Pool, lang, slug string) (Post, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Post{}, err
	}
	defer tx.Rollback(ctx)
	row := tx.QueryRow(ctx,
		`UPDATE blog_post SET status='draft', updated_at=now()
		 WHERE lang=$1 AND slug=$2 RETURNING `+postCols, lang, slug)
	p, err := scanPost(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Post{}, ErrNotFound
	}
	if err != nil {
		return Post{}, err
	}
	// A 301 to a draft would be a 301 to a 404; keep redirect_from for a later
	// republish, but drop the active map entries.
	if err := dropRedirectsToTx(ctx, tx, lang, p.Slug); err != nil {
		return Post{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Post{}, err
	}
	return p, nil
}

func Delete(ctx context.Context, pool *pgxpool.Pool, lang, slug string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM blog_post WHERE lang=$1 AND slug=$2`, lang, slug)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	// Redirects pointing AT the deleted post die with it.
	if _, err := tx.Exec(ctx,
		`DELETE FROM blog_redirect WHERE lang=$1 AND to_slug=$2`, lang, slug); err != nil {
		return err
	}
	// A row whose SOURCE is this slug may not belong to the deleted post: the
	// slug can have been temporarily occupied by a draft while another post
	// still declares it in redirect_from. Deleting such a row would silently
	// break that post's 301; keeping it lets the redirect resume now that the
	// slug is free again. Only rows no remaining post re-declares are removed.
	if _, err := tx.Exec(ctx,
		`DELETE FROM blog_redirect r
		 WHERE r.lang=$1 AND r.from_slug=$2
		   AND NOT EXISTS (
		     SELECT 1 FROM blog_post p
		     WHERE p.lang=r.lang AND p.slug=r.to_slug
		       AND r.from_slug = ANY(p.redirect_from)
		   )`, lang, slug); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// IngestUpsert implements the AI contract: create drafts, update the matching
// draft (external_id + lang), no-op identical re-delivery, and refuse to
// overwrite published content.
func IngestUpsert(ctx context.Context, pool *pgxpool.Pool, f Front, body, source, hash string) (IngestResult, error) {
	if f.BodyFormat == "" {
		f.BodyFormat = "markdown"
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return IngestResult{}, err
	}
	defer tx.Rollback(ctx)

	var existing Post
	var found bool
	if f.ExternalID != "" {
		existing, found, err = ingestLookup(ctx, tx, source, f.Lang, f.ExternalID)
		if err != nil {
			return IngestResult{}, err
		}
	}

	if found {
		if existing.ContentHash == hash {
			return IngestResult{Post: existing, Unchanged: true}, nil
		}
		if existing.Status == StatusPublished {
			return IngestResult{}, ErrAlreadyPublished
		}
		redirects := append([]string(nil), f.RedirectFrom...)
		if existing.Slug != f.Slug {
			if existing.PublishedAt != nil {
				// Same rule as the admin path: a post that has been published
				// keeps its accumulated sources across a rename, even when the
				// new front matter does not repeat them.
				redirects = append(redirects, existing.Slug)
				redirects = append(redirects, existing.RedirectFrom...)
			}
			if err := ensureSlugFree(ctx, tx, f.Lang, f.Slug, existing.ID); err != nil {
				return IngestResult{}, err
			}
			if err := dropRedirectsToTx(ctx, tx, f.Lang, existing.Slug); err != nil {
				return IngestResult{}, err
			}
		}
		redirects, err = NormalizeRedirectFrom(redirects, f.Slug)
		if err != nil {
			return IngestResult{}, err
		}
		if err := checkRedirectOwnership(ctx, tx, f.Lang, existing.ID, redirects); err != nil {
			return IngestResult{}, err
		}
		row := tx.QueryRow(ctx,
			`UPDATE blog_post SET slug=$1, title=$2, excerpt=$3, content=$4, body_format=$5,
			 seo_title=$6, keywords=$7, description=$8, cover_url=$9, tags=$10,
			 translation_key=$11, redirect_from=$12, source=$13, content_hash=$14,
			 updated_at=now() WHERE id=$15 RETURNING `+postCols,
			f.Slug, f.Title, f.Excerpt, body, f.BodyFormat, f.SeoTitle, f.Keywords,
			f.Description, f.Cover, textArray(f.Tags), f.TranslationKey, textArray(redirects),
			source, hash, existing.ID)
		p, err := scanPost(row)
		if err != nil {
			return IngestResult{}, conflictFor(err)
		}
		// Still a draft: no active 301 to a 404.
		if err := syncRedirectsTx(ctx, tx, f.Lang, p.Slug, redirects, false); err != nil {
			return IngestResult{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return IngestResult{}, err
		}
		return IngestResult{Post: p, Updated: true}, nil
	}

	// Create path. external_id-less clients can only create, never update.
	if f.BodyFormat == "" {
		f.BodyFormat = "markdown"
	}
	if err := checkRedirectOwnership(ctx, tx, f.Lang, 0, f.RedirectFrom); err != nil {
		return IngestResult{}, err
	}
	row := tx.QueryRow(ctx,
		`INSERT INTO blog_post
		 (slug, title, excerpt, content, body_format, status, seo_title, keywords,
		  description, cover_url, tags, lang, translation_key, source,
		  external_id, content_hash, redirect_from, published_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,'draft',$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,NULL,now())
		 RETURNING `+postCols,
		f.Slug, f.Title, f.Excerpt, body, f.BodyFormat, f.SeoTitle, f.Keywords,
		f.Description, f.Cover, textArray(f.Tags), f.Lang, f.TranslationKey, source,
		f.ExternalID, hash, textArray(f.RedirectFrom))
	p, err := scanPost(row)
	if err != nil {
		return IngestResult{}, conflictFor(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return IngestResult{}, err
	}
	return IngestResult{Post: p, Created: true}, nil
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

func ingestLookup(ctx context.Context, tx pgx.Tx, source, lang, externalID string) (Post, bool, error) {
	row := tx.QueryRow(ctx,
		`SELECT `+postCols+` FROM blog_post
		 WHERE source=$1 AND external_id=$2 AND lang=$3 FOR UPDATE`, source, externalID, lang)
	p, err := scanPost(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Post{}, false, nil
	}
	if err != nil {
		return Post{}, false, err
	}
	return p, true, nil
}

func getForUpdate(ctx context.Context, tx pgx.Tx, lang, slug string) (Post, error) {
	row := tx.QueryRow(ctx,
		`SELECT `+postCols+` FROM blog_post WHERE lang=$1 AND slug=$2 FOR UPDATE`, lang, slug)
	p, err := scanPost(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Post{}, ErrNotFound
	}
	if err != nil {
		return Post{}, err
	}
	return p, nil
}

func ensureSlugFree(ctx context.Context, tx pgx.Tx, lang, slug string, exceptID int64) error {
	var exists bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM blog_post WHERE lang=$1 AND slug=$2 AND id <> $3)`,
		lang, slug, exceptID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return &ConflictError{Field: "slug", Message: "slug already exists in this language"}
	}
	// A live post wins over an old redirect with the same source.
	if _, err := tx.Exec(ctx,
		`DELETE FROM blog_redirect WHERE lang=$1 AND from_slug=$2`, lang, slug); err != nil {
		return err
	}
	return nil
}

// syncRedirectsTx rebuilds the active 301 map for one post. active=false
// (draft) removes entries pointing at the post; redirect_from is retained on
// the row for a later republish.
func syncRedirectsTx(ctx context.Context, tx pgx.Tx, lang, slug string, redirects []string, active bool) error {
	if _, err := tx.Exec(ctx,
		`DELETE FROM blog_redirect WHERE lang=$1 AND (from_slug=$2 OR to_slug=$2)`, lang, slug); err != nil {
		return err
	}
	if !active {
		return nil
	}
	for _, from := range redirects {
		if from == "" || from == slug {
			continue
		}
		// Any post owning the source slug wins, draft included: a 301 to a
		// draft would be a 301 to a 404.
		var taken bool
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM blog_post WHERE lang=$1 AND slug=$2)`,
			lang, from).Scan(&taken); err != nil {
			return err
		}
		if taken {
			continue
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO blog_redirect (lang, from_slug, to_slug) VALUES ($1,$2,$3)
			 ON CONFLICT (lang, from_slug) DO UPDATE SET to_slug=EXCLUDED.to_slug`,
			lang, from, slug); err != nil {
			return err
		}
	}
	return nil
}

// rowQuerier is the one method both *pgxpool.Pool and pgx.Tx expose, so the
// redirect ownership check can run inside a write transaction or standalone.
type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// checkRedirectOwnership rejects a redirect_from slug that another post has
// already declared: stealing another article's old URL is a data conflict, not
// a last-writer-wins update.
func checkRedirectOwnership(ctx context.Context, q rowQuerier, lang string, exceptID int64, redirects []string) error {
	for _, from := range redirects {
		var owner string
		err := q.QueryRow(ctx,
			`SELECT slug FROM blog_post
			 WHERE lang=$1 AND $2 = ANY(redirect_from) AND id <> $3
			 LIMIT 1`, lang, from, exceptID).Scan(&owner)
		if err == nil {
			return fmt.Errorf("%w: %q is already declared by %q", ErrRedirectConflict, from, owner)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	return nil
}

// LangPublished reports whether a language has at least one published post.
func LangPublished(ctx context.Context, pool *pgxpool.Pool, lang string) (bool, error) {
	var ok bool
	err := pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM blog_post WHERE lang=$1 AND status='published')`,
		lang).Scan(&ok)
	return ok, err
}

// LanguagesForSlug lists the languages a slug exists in, used to resolve an
// omitted ?lang= on the admin API: one match is unambiguous, several are not.
func LanguagesForSlug(ctx context.Context, pool *pgxpool.Pool, slug string) ([]string, error) {
	rows, err := pool.Query(ctx,
		`SELECT lang FROM blog_post WHERE slug=$1 ORDER BY lang`, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var lang string
		if err := rows.Scan(&lang); err != nil {
			return nil, err
		}
		out = append(out, lang)
	}
	return out, rows.Err()
}

// dropRedirectsToTx removes the map entries pointing at slug: the post stops
// answering there (renamed away, unpublished, or being rebuilt from its list).
func dropRedirectsToTx(ctx context.Context, tx pgx.Tx, lang, slug string) error {
	_, err := tx.Exec(ctx, `DELETE FROM blog_redirect WHERE lang=$1 AND to_slug=$2`, lang, slug)
	return err
}

// LookupRedirect returns the active 301 target for an old slug. Both ends are
// checked against the posts table so the map can never drift into a bad
// redirect: a post that now owns the source slug wins (a freed slug may be
// reused by a new post), and the target must be a live published post (a 301
// must never lead to a 404).
func LookupRedirect(ctx context.Context, pool *pgxpool.Pool, lang, fromSlug string) (string, bool, error) {
	var to string
	err := pool.QueryRow(ctx,
		`SELECT r.to_slug FROM blog_redirect r
		 WHERE r.lang=$1 AND r.from_slug=$2
		   AND NOT EXISTS (SELECT 1 FROM blog_post p WHERE p.lang=r.lang AND p.slug=r.from_slug)
		   AND EXISTS (SELECT 1 FROM blog_post t
		               WHERE t.lang=r.lang AND t.slug=r.to_slug AND t.status='published')`,
		lang, fromSlug).Scan(&to)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return to, true, nil
}

// ValidatePostInput normalizes an admin payload through the same Front
// validator so the admin and AI paths cannot drift.
func ValidatePostInput(in *PostInput, defaultLang string) error {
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
	if f.BodyFormat == "" {
		f.BodyFormat = "markdown"
	}
	in.BodyFormat = f.BodyFormat
	return nil
}
