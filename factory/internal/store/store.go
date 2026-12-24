// Package store owns the factory's PostgreSQL schema (gsc_daily and
// site_content_page) and all queries against it. The factory uses its own
// tables; it never touches framework tables or migrations.
package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// schemaStatements are created automatically (CREATE TABLE IF NOT EXISTS)
// by write paths before the first write. Read-only paths do not execute DDL.
var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS gsc_daily (
		site          text NOT NULL,
		date          date NOT NULL,
		query         text NOT NULL,
		page          text NOT NULL,
		dimension_key text NOT NULL DEFAULT '',
		clicks        double precision NOT NULL DEFAULT 0,
		impressions   double precision NOT NULL DEFAULT 0,
		position      double precision NOT NULL DEFAULT 0,
		updated_at    timestamptz NOT NULL DEFAULT now(),
		PRIMARY KEY (site, date, query, page, dimension_key)
	)`,
	`CREATE TABLE IF NOT EXISTS site_content_page (
		site         text NOT NULL,
		path         text NOT NULL,
		title        text NOT NULL DEFAULT '',
		slug         text NOT NULL DEFAULT '',
		tags         text[] NOT NULL DEFAULT '{}',
		text_snippet text NOT NULL DEFAULT '',
		description  text NOT NULL DEFAULT '',
		h1           text NOT NULL DEFAULT '',
		fetched_at   timestamptz NOT NULL DEFAULT now(),
		PRIMARY KEY (site, path)
	)`,
}

// Store wraps a pgx pool with factory queries.
type Store struct {
	pool *pgxpool.Pool

	schemaMu    sync.Mutex
	schemaReady bool
}

// Open connects to Postgres and verifies connectivity.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, errors.New("database URL is empty (set FACTORY_DATABASE_URL or database_url in factory.yaml)")
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases the connection pool.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// EnsureSchema creates the factory tables if they do not exist. It is
// idempotent and safe to call concurrently (guarded by a transaction-scoped
// advisory lock, because concurrent CREATE TABLE IF NOT EXISTS can otherwise
// race on the catalog). A successful run is cached per Store so read paths and
// repeat writes do not re-run DDL or take the advisory lock; a failed run is
// not cached and will be retried.
func (s *Store) EnsureSchema(ctx context.Context) error {
	s.schemaMu.Lock()
	defer s.schemaMu.Unlock()
	if s.schemaReady {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin ensure schema: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ploykit_factory_schema'))`); err != nil {
		return fmt.Errorf("lock ensure schema: %w", err)
	}
	for _, stmt := range schemaStatements {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("ensure schema: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit ensure schema: %w", err)
	}
	s.schemaReady = true
	return nil
}

// DailyRow is one Search Console row to replace into gsc_daily.
type DailyRow struct {
	Site         string
	Date         string
	Query        string
	Page         string
	DimensionKey string
	Clicks       float64
	Impressions  float64
	Position     float64
}

const upsertDailySQL = `
INSERT INTO gsc_daily
	(site, date, query, page, dimension_key, clicks, impressions, position, updated_at)
VALUES
	($1, $2::date, $3, $4, $5, $6, $7, $8, now())
ON CONFLICT (site, date, query, page, dimension_key) DO UPDATE SET
	clicks      = EXCLUDED.clicks,
	impressions = EXCLUDED.impressions,
	position    = EXCLUDED.position,
	updated_at  = now()
`

const batchChunkSize = 500

// UpsertDaily atomically replaces the gsc_daily rows for one site over the
// inclusive date range [startDate, endDate] with rows. Every existing row for
// the site in that range is deleted in the same transaction before inserting,
// so a date can only hold one dimension granularity at a time (switching the
// configured dimensions cannot leave old and split rows to be double-counted)
// and rows that disappeared from Search Console are removed. Calling it with
// zero rows still clears the range. Duplicate keys inside rows are collapsed
// (last row wins) so a single run never conflicts with itself. It returns the
// number of distinct rows written.
func (s *Store) UpsertDaily(ctx context.Context, site, startDate, endDate string, rows []DailyRow) (int64, error) {
	if strings.TrimSpace(site) == "" {
		return 0, errors.New("site is required")
	}
	start, err := time.Parse("2006-01-02", startDate)
	if err != nil {
		return 0, fmt.Errorf("invalid start date %q: %w", startDate, err)
	}
	end, err := time.Parse("2006-01-02", endDate)
	if err != nil {
		return 0, fmt.Errorf("invalid end date %q: %w", endDate, err)
	}
	if end.Before(start) {
		return 0, fmt.Errorf("end date %s is before start date %s", endDate, startDate)
	}
	validDates := make(map[string]bool, 8)
	for _, r := range rows {
		if r.Site != site {
			return 0, fmt.Errorf("row site %q does not match target site %q", r.Site, site)
		}
		ok, seen := validDates[r.Date]
		if !seen {
			d, err := time.Parse("2006-01-02", r.Date)
			if err != nil {
				return 0, fmt.Errorf("invalid row date %q: %w", r.Date, err)
			}
			ok = !d.Before(start) && !d.After(end)
			validDates[r.Date] = ok
		}
		if !ok {
			return 0, fmt.Errorf("row date %s is outside the replaced range %s..%s", r.Date, startDate, endDate)
		}
	}
	type pk struct{ date, query, page, key string }
	dedup := make(map[pk]DailyRow, len(rows))
	order := make([]pk, 0, len(rows))
	for _, r := range rows {
		k := pk{r.Date, r.Query, r.Page, r.DimensionKey}
		if _, exists := dedup[k]; !exists {
			order = append(order, k)
		}
		dedup[k] = r
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin upsert: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx,
		`DELETE FROM gsc_daily WHERE site = $1 AND date >= $2::date AND date <= $3::date`,
		site, startDate, endDate); err != nil {
		return 0, fmt.Errorf("clear gsc_daily range: %w", err)
	}

	for startIdx := 0; startIdx < len(order); startIdx += batchChunkSize {
		endIdx := startIdx + batchChunkSize
		if endIdx > len(order) {
			endIdx = len(order)
		}
		batch := &pgx.Batch{}
		for _, k := range order[startIdx:endIdx] {
			r := dedup[k]
			batch.Queue(upsertDailySQL,
				site, r.Date, r.Query, r.Page, r.DimensionKey,
				r.Clicks, r.Impressions, r.Position)
		}
		br := tx.SendBatch(ctx, batch)
		for i := startIdx; i < endIdx; i++ {
			if _, err := br.Exec(); err != nil {
				br.Close()
				return 0, fmt.Errorf("upsert gsc_daily row: %w", err)
			}
		}
		if err := br.Close(); err != nil {
			return 0, fmt.Errorf("close batch: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit upsert: %w", err)
	}
	return int64(len(order)), nil
}

// QueryPageAgg is an aggregated (query, page) row over a date window.
type QueryPageAgg struct {
	Query       string
	Page        string
	Clicks      float64
	Impressions float64
	Position    float64
}

const aggregateByQueryPageSQL = `
SELECT query, page,
       COALESCE(SUM(clicks), 0)::float8,
       COALESCE(SUM(impressions), 0)::float8,
       CASE WHEN SUM(impressions) > 0
            THEN (SUM(position * impressions) / SUM(impressions))::float8
            ELSE 0::float8 END
FROM gsc_daily
WHERE site = $1 AND date >= $2::date AND date <= $3::date
GROUP BY query, page
ORDER BY SUM(impressions) DESC, query ASC, page ASC
`

// AggregateByQueryPage aggregates gsc_daily over the inclusive date range,
// collapsing dimension_key splits (summing clicks/impressions and
// impression-weighting position).
func (s *Store) AggregateByQueryPage(ctx context.Context, site, startDate, endDate string) ([]QueryPageAgg, error) {
	rows, err := s.pool.Query(ctx, aggregateByQueryPageSQL, site, startDate, endDate)
	if err != nil {
		return nil, fmt.Errorf("aggregate gsc_daily: %w", err)
	}
	defer rows.Close()
	out := make([]QueryPageAgg, 0)
	for rows.Next() {
		var r QueryPageAgg
		if err := rows.Scan(&r.Query, &r.Page, &r.Clicks, &r.Impressions, &r.Position); err != nil {
			return nil, fmt.Errorf("scan aggregate row: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate aggregate rows: %w", err)
	}
	return out, nil
}

// PageMetric is an aggregated metric row for one page.
type PageMetric struct {
	Page        string  `json:"page"`
	Clicks      float64 `json:"clicks"`
	Impressions float64 `json:"impressions"`
	CTR         float64 `json:"ctr"`
	Position    float64 `json:"position"`
}

// QueryMetric is an aggregated metric row for one (query, page) pair.
type QueryMetric struct {
	Query       string  `json:"query"`
	Page        string  `json:"page"`
	Clicks      float64 `json:"clicks"`
	Impressions float64 `json:"impressions"`
	CTR         float64 `json:"ctr"`
	Position    float64 `json:"position"`
}

const pageMetricsSQL = `
SELECT page,
       COALESCE(SUM(clicks), 0)::float8,
       COALESCE(SUM(impressions), 0)::float8,
       CASE WHEN SUM(impressions) > 0 THEN (SUM(clicks) / SUM(impressions))::float8 ELSE 0::float8 END,
       CASE WHEN SUM(impressions) > 0 THEN (SUM(position * impressions) / SUM(impressions))::float8 ELSE 0::float8 END
FROM gsc_daily
WHERE site = $1 AND date >= $2::date AND date <= $3::date
  AND ($4::text = '' OR page = $4::text)
GROUP BY page
ORDER BY SUM(clicks) DESC, SUM(impressions) DESC, page ASC
LIMIT $5
`

// PageMetrics returns per-page aggregates ordered by clicks. When pageFilter
// is non-empty only that page is returned.
func (s *Store) PageMetrics(ctx context.Context, site, startDate, endDate, pageFilter string, limit int) ([]PageMetric, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, pageMetricsSQL, site, startDate, endDate, pageFilter, limit)
	if err != nil {
		return nil, fmt.Errorf("query page metrics: %w", err)
	}
	defer rows.Close()
	out := make([]PageMetric, 0)
	for rows.Next() {
		var r PageMetric
		if err := rows.Scan(&r.Page, &r.Clicks, &r.Impressions, &r.CTR, &r.Position); err != nil {
			return nil, fmt.Errorf("scan page metric: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate page metrics: %w", err)
	}
	return out, nil
}

const queryMetricsSQL = `
SELECT query, page,
       COALESCE(SUM(clicks), 0)::float8,
       COALESCE(SUM(impressions), 0)::float8,
       CASE WHEN SUM(impressions) > 0 THEN (SUM(clicks) / SUM(impressions))::float8 ELSE 0::float8 END,
       CASE WHEN SUM(impressions) > 0 THEN (SUM(position * impressions) / SUM(impressions))::float8 ELSE 0::float8 END
FROM gsc_daily
WHERE site = $1 AND date >= $2::date AND date <= $3::date
  AND ($4::text = '' OR page = $4::text)
GROUP BY query, page
ORDER BY SUM(clicks) DESC, SUM(impressions) DESC, query ASC, page ASC
LIMIT $5
`

// QueryMetrics returns per-(query, page) aggregates ordered by clicks. When
// pageFilter is non-empty only queries for that page are returned.
func (s *Store) QueryMetrics(ctx context.Context, site, startDate, endDate, pageFilter string, limit int) ([]QueryMetric, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, queryMetricsSQL, site, startDate, endDate, pageFilter, limit)
	if err != nil {
		return nil, fmt.Errorf("query metrics: %w", err)
	}
	defer rows.Close()
	out := make([]QueryMetric, 0)
	for rows.Next() {
		var r QueryMetric
		if err := rows.Scan(&r.Query, &r.Page, &r.Clicks, &r.Impressions, &r.CTR, &r.Position); err != nil {
			return nil, fmt.Errorf("scan query metric: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate query metrics: %w", err)
	}
	return out, nil
}

// ContentPage is one row of site_content_page.
type ContentPage struct {
	Site        string
	Path        string
	Title       string
	Slug        string
	Tags        []string
	TextSnippet string
	Description string
	H1          string
	FetchedAt   time.Time
}

const insertContentPageSQL = `
INSERT INTO site_content_page
	(site, path, title, slug, tags, text_snippet, description, h1, fetched_at)
VALUES
	($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (site, path) DO UPDATE SET
	title        = EXCLUDED.title,
	slug         = EXCLUDED.slug,
	tags         = EXCLUDED.tags,
	text_snippet = EXCLUDED.text_snippet,
	description  = EXCLUDED.description,
	h1           = EXCLUDED.h1,
	fetched_at   = EXCLUDED.fetched_at
`

// ReplaceSnapshot atomically replaces the content snapshot for one site. Only
// one row per path can exist (primary key (site, path)); if the input contains
// duplicate paths the last occurrence wins, and the returned count is the
// number of distinct rows written.
func (s *Store) ReplaceSnapshot(ctx context.Context, site string, pages []ContentPage) (int64, error) {
	if strings.TrimSpace(site) == "" {
		return 0, errors.New("site is required")
	}
	order := make([]string, 0, len(pages))
	byPath := make(map[string]ContentPage, len(pages))
	for _, p := range pages {
		if _, exists := byPath[p.Path]; !exists {
			order = append(order, p.Path)
		}
		byPath[p.Path] = p
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin snapshot replace: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM site_content_page WHERE site = $1`, site); err != nil {
		return 0, fmt.Errorf("clear snapshot: %w", err)
	}
	now := time.Now().UTC()
	for start := 0; start < len(order); start += batchChunkSize {
		end := start + batchChunkSize
		if end > len(order) {
			end = len(order)
		}
		batch := &pgx.Batch{}
		for _, pagePath := range order[start:end] {
			p := byPath[pagePath]
			tags := p.Tags
			if tags == nil {
				tags = []string{}
			}
			fetched := p.FetchedAt
			if fetched.IsZero() {
				fetched = now
			}
			batch.Queue(insertContentPageSQL,
				site, p.Path, p.Title, p.Slug, tags, p.TextSnippet, p.Description, p.H1, fetched)
		}
		br := tx.SendBatch(ctx, batch)
		for i := start; i < end; i++ {
			if _, err := br.Exec(); err != nil {
				br.Close()
				return 0, fmt.Errorf("insert content page: %w", err)
			}
		}
		if err := br.Close(); err != nil {
			return 0, fmt.Errorf("close snapshot batch: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit snapshot: %w", err)
	}
	return int64(len(order)), nil
}

const contentPagesSQL = `
SELECT site, path, title, slug, tags, text_snippet, description, h1, fetched_at
FROM site_content_page
WHERE site = $1
ORDER BY path ASC
`

// ContentPages returns the stored content snapshot for a site ordered by path.
func (s *Store) ContentPages(ctx context.Context, site string) ([]ContentPage, error) {
	rows, err := s.pool.Query(ctx, contentPagesSQL, site)
	if err != nil {
		return nil, fmt.Errorf("query content snapshot: %w", err)
	}
	defer rows.Close()
	out := make([]ContentPage, 0)
	for rows.Next() {
		var p ContentPage
		if err := rows.Scan(&p.Site, &p.Path, &p.Title, &p.Slug, &p.Tags, &p.TextSnippet, &p.Description, &p.H1, &p.FetchedAt); err != nil {
			return nil, fmt.Errorf("scan content page: %w", err)
		}
		if p.Tags == nil {
			p.Tags = []string{}
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate content snapshot: %w", err)
	}
	return out, nil
}
