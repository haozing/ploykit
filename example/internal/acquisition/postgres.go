package acquisition

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNoPool is returned when a PostgresStore was built without a pool.
var ErrNoPool = errors.New("acquisition: database pool is not configured")

// Querier is the read-only data seam consumed by Handler. Tests substitute a
// fake; production uses PostgresStore.
type Querier interface {
	AcquisitionRows(ctx context.Context, window Window) ([]SourceRow, error)
}

// PostgresStore reads the acquisition funnel directly from the framework
// tables. It deliberately lives in the example composition package (not in a
// business domain) and imports no domain package.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore returns a read-only acquisition store over pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

// cohortCTE is shared by the activity queries. Keeping the cohort definition
// in one SQL fragment ensures PAT/MCP/paid metrics use exactly the same
// first-touch cohort as the registrations query.
const cohortCTE = `
	WITH cohort AS (
		SELECT user_id, source, medium
		  FROM user_attribution
		 WHERE first_seen_at >= $1 AND first_seen_at < $2
	)`

// AcquisitionRows runs the funnel queries and folds them into source/medium
// rows. The caller (Handler) owns window/prompt response shaping and sorting.
//
// Sensitive content: the MCP query never selects analytics_event.payload (it
// only joins on user_id/event_type/created_at), so tool arguments and results
// can never enter the response.
func (s *PostgresStore) AcquisitionRows(ctx context.Context, window Window) ([]SourceRow, error) {
	if s == nil || s.pool == nil {
		return nil, ErrNoPool
	}
	start, end := window.Start.UTC(), window.End.UTC()

	registrations, err := s.countBySourceMedium(ctx, `
		SELECT source, medium, count(DISTINCT user_id)::bigint
		  FROM user_attribution
		 WHERE first_seen_at >= $1 AND first_seen_at < $2
		 GROUP BY source, medium`, start, end)
	if err != nil {
		return nil, fmt.Errorf("acquisition registrations: %w", err)
	}

	patUsers, err := s.countBySourceMedium(ctx, cohortCTE+`
		SELECT c.source, c.medium, count(DISTINCT c.user_id)::bigint
		  FROM cohort c
		  JOIN personal_access_token p ON p.user_id = c.user_id
		 WHERE p.created_at >= $1 AND p.created_at < $2
		 GROUP BY c.source, c.medium`, start, end)
	if err != nil {
		return nil, fmt.Errorf("acquisition pat users: %w", err)
	}

	mcpUsers, err := s.countBySourceMedium(ctx, cohortCTE+`
		SELECT c.source, c.medium, count(DISTINCT c.user_id)::bigint
		  FROM cohort c
		  JOIN analytics_event e ON e.user_id = c.user_id
		 WHERE e.event_type = 'mcp_tool_called'
		   AND e.created_at >= $1 AND e.created_at < $2
		 GROUP BY c.source, c.medium`, start, end)
	if err != nil {
		return nil, fmt.Errorf("acquisition mcp users: %w", err)
	}

	paidUsers, err := s.countBySourceMedium(ctx, cohortCTE+`
		SELECT c.source, c.medium, count(DISTINCT c.user_id)::bigint
		  FROM cohort c
		  JOIN "order" o ON o.user_id = c.user_id
		 WHERE o.status = 'paid'
		   AND o.purpose IN ('subscription', 'credit_pack')
		   AND o.paid_at >= $1 AND o.paid_at < $2
		 GROUP BY c.source, c.medium`, start, end)
	if err != nil {
		return nil, fmt.Errorf("acquisition paid users: %w", err)
	}

	revenue, err := s.revenueBySourceMedium(ctx, start, end)
	if err != nil {
		return nil, fmt.Errorf("acquisition revenue: %w", err)
	}

	return assembleRows(registrations, patUsers, mcpUsers, paidUsers, revenue), nil
}

func (s *PostgresStore) countBySourceMedium(ctx context.Context, sql string, start, end time.Time) ([]funnelCount, error) {
	rows, err := s.pool.Query(ctx, sql, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []funnelCount
	for rows.Next() {
		var key sourceMedium
		var users int64
		if err := rows.Scan(&key.source, &key.medium, &users); err != nil {
			return nil, err
		}
		out = append(out, funnelCount{key: key, users: users})
	}
	return out, rows.Err()
}

func (s *PostgresStore) revenueBySourceMedium(ctx context.Context, start, end time.Time) ([]revenueAggregate, error) {
	rows, err := s.pool.Query(ctx, cohortCTE+`
		SELECT c.source, c.medium, o.currency,
		       COALESCE(sum(o.amount_cents), 0)::bigint,
		       count(*)::bigint
		  FROM cohort c
		  JOIN "order" o ON o.user_id = c.user_id
		 WHERE o.status = 'paid'
		   AND o.purpose IN ('subscription', 'credit_pack')
		   AND o.paid_at >= $1 AND o.paid_at < $2
		 GROUP BY c.source, c.medium, o.currency`, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []revenueAggregate
	for rows.Next() {
		var agg revenueAggregate
		if err := rows.Scan(&agg.key.source, &agg.key.medium, &agg.currency, &agg.amountMinor, &agg.paidOrders); err != nil {
			return nil, err
		}
		out = append(out, agg)
	}
	return out, rows.Err()
}
