package pgrepo

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/analytics/app"
	"github.com/haozing/ploykit/platform/attribution"
)

var _ app.AttributionRepo = (*Repo)(nil)

// RecordFirstTouch inserts the first-touch row for a user once. ON CONFLICT
// (user_id) DO NOTHING makes repeated registration/login attempts idempotent
// and guarantees later touches never overwrite the first one.
func (r *Repo) RecordFirstTouch(ctx context.Context, userID string, touch attribution.FirstTouch, now time.Time) error {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if touch.FirstSeenAt.IsZero() {
		touch.FirstSeenAt = now
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO user_attribution
			(user_id, source, medium, campaign, term, content, gclid,
			 landing_path, referrer_host, first_seen_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (user_id) DO NOTHING`,
		userID,
		touch.Source, touch.Medium, touch.Campaign, touch.Term, touch.Content,
		touch.GCLID, touch.LandingPath, touch.ReferrerHost,
		touch.FirstSeenAt.UTC(), now.UTC())
	return err
}

// GetFirstTouch reads the user's first-touch row. Missing rows return
// found=false with a nil error.
func (r *Repo) GetFirstTouch(ctx context.Context, userID string) (attribution.FirstTouch, bool, error) {
	var touch attribution.FirstTouch
	err := r.pool.QueryRow(ctx, `
		SELECT source, medium, campaign, term, content, gclid,
		       landing_path, referrer_host, first_seen_at
		FROM user_attribution
		WHERE user_id = $1`, userID).Scan(
		&touch.Source, &touch.Medium, &touch.Campaign, &touch.Term,
		&touch.Content, &touch.GCLID, &touch.LandingPath,
		&touch.ReferrerHost, &touch.FirstSeenAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return attribution.FirstTouch{}, false, nil
	}
	if err != nil {
		return attribution.FirstTouch{}, false, err
	}
	return touch, true, nil
}

// AggregateFirstTouch counts users grouped by source/medium. A zero since
// aggregates all time; otherwise only rows with first_seen_at >= since are
// counted.
func (r *Repo) AggregateFirstTouch(ctx context.Context, since time.Time) ([]app.FirstTouchAggregate, error) {
	const baseSQL = `
		SELECT source, medium, count(*)::int
		FROM user_attribution`
	const groupSQL = `
		GROUP BY source, medium
		ORDER BY count(*) DESC, source ASC, medium ASC`

	var (
		rows pgx.Rows
		err  error
	)
	if since.IsZero() {
		rows, err = r.pool.Query(ctx, baseSQL+groupSQL)
	} else {
		rows, err = r.pool.Query(ctx, baseSQL+`
		WHERE first_seen_at >= $1`+groupSQL, since.UTC())
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []app.FirstTouchAggregate{}
	for rows.Next() {
		var agg app.FirstTouchAggregate
		if err := rows.Scan(&agg.Source, &agg.Medium, &agg.Users); err != nil {
			return nil, err
		}
		out = append(out, agg)
	}
	return out, rows.Err()
}
