// Package pgrepo is the PostgreSQL persistence adapter for the analytics
// domain.
package pgrepo

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/analytics/app"
)

// Repo implements app.Repo and its optional extensions against PostgreSQL.
type Repo struct {
	pool *pgxpool.Pool
	log  *slog.Logger
}

var (
	_ app.Repo                  = (*Repo)(nil)
	_ app.TrackingRepo          = (*Repo)(nil)
	_ app.RecentByTypeSinceRepo = (*Repo)(nil)
	_ app.WorkspaceRecentRepo   = (*Repo)(nil)
)

// New builds the analytics repository. A nil logger falls back to
// slog.Default().
func New(pool *pgxpool.Pool, log *slog.Logger) *Repo {
	if log == nil {
		log = slog.Default()
	}
	return &Repo{pool: pool, log: log}
}

// Track inserts one event best-effort: write failures are logged (Warn) and
// swallowed. Use TrackErr when the caller needs the error.
func (r *Repo) Track(ctx context.Context, e app.Event, now time.Time) {
	if err := r.TrackErr(ctx, e, now); err != nil {
		r.log.Warn("analytics track failed (non-blocking)", "event", e.Type, "err", err)
	}
}

// TrackErr inserts one event and returns the database error, if any.
func (r *Repo) TrackErr(ctx context.Context, e app.Event, now time.Time) error {
	var wsID, userID, entityType, entityID any
	if e.WorkspaceID != "" {
		wsID = e.WorkspaceID
	}
	if e.UserID != "" {
		userID = e.UserID
	}
	if e.EntityType != "" {
		entityType = e.EntityType
	}
	if e.EntityID != "" {
		entityID = e.EntityID
	}

	payload := map[string]any{}
	if len(e.Payload) > 0 {
		payload = e.Payload
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO analytics_event (workspace_id, user_id, event_type, entity_type, entity_id, payload, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		wsID, userID, e.Type, entityType, entityID, payload, now)
	return err
}

const selectEventColumns = `SELECT id, COALESCE(workspace_id::text,''), COALESCE(user_id::text,''),
       event_type, COALESCE(entity_type,''), COALESCE(entity_id,''),
       payload, created_at
	FROM analytics_event`

func scanEventRows(rows pgx.Rows) ([]app.EventRow, error) {
	defer rows.Close()
	out := []app.EventRow{}
	for rows.Next() {
		var e app.EventRow
		if err := rows.Scan(&e.ID, &e.WorkspaceID, &e.UserID, &e.Type, &e.EntityType, &e.EntityID, &e.Payload, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RecentByType returns platform-wide recent events of one type, newest first.
// Platform-wide cross-workspace read: callers MUST enforce platform-admin
// authorization.
func (r *Repo) RecentByType(ctx context.Context, eventType string, limit int) ([]app.EventRow, error) {
	rows, err := r.pool.Query(ctx, selectEventColumns+`
		WHERE event_type = $1
		ORDER BY created_at DESC, id DESC LIMIT $2`, eventType, limit)
	if err != nil {
		return nil, err
	}
	return scanEventRows(rows)
}

// RecentByTypeSince returns platform-wide events of one type at or after
// since, newest first. The time predicate enables partition pruning.
func (r *Repo) RecentByTypeSince(ctx context.Context, eventType string, since time.Time, limit int) ([]app.EventRow, error) {
	rows, err := r.pool.Query(ctx, selectEventColumns+`
		WHERE event_type = $1 AND created_at >= $2
		ORDER BY created_at DESC, id DESC LIMIT $3`, eventType, since, limit)
	if err != nil {
		return nil, err
	}
	return scanEventRows(rows)
}

// Recent returns platform-wide recent events at or after since, newest first.
// Platform-wide cross-workspace read: callers MUST enforce platform-admin
// authorization.
func (r *Repo) Recent(ctx context.Context, since time.Time, limit int) ([]app.EventRow, error) {
	rows, err := r.pool.Query(ctx, selectEventColumns+`
		WHERE created_at >= $1
		ORDER BY created_at DESC, id DESC LIMIT $2`, since, limit)
	if err != nil {
		return nil, err
	}
	return scanEventRows(rows)
}

// RecentInWorkspace returns recent events for one workspace at or after
// since, newest first. Workspace-scoped read safe for tenant callers.
func (r *Repo) RecentInWorkspace(ctx context.Context, workspaceID string, since time.Time, limit int) ([]app.EventRow, error) {
	rows, err := r.pool.Query(ctx, selectEventColumns+`
		WHERE workspace_id = $1 AND created_at >= $2
		ORDER BY created_at DESC, id DESC LIMIT $3`, workspaceID, since, limit)
	if err != nil {
		return nil, err
	}
	return scanEventRows(rows)
}

// RecentByTypeInWorkspace returns recent events of one type for one workspace
// at or after since, newest first. Workspace-scoped read safe for tenant
// callers.
func (r *Repo) RecentByTypeInWorkspace(ctx context.Context, workspaceID, eventType string, since time.Time, limit int) ([]app.EventRow, error) {
	rows, err := r.pool.Query(ctx, selectEventColumns+`
		WHERE workspace_id = $1 AND event_type = $2 AND created_at >= $3
		ORDER BY created_at DESC, id DESC LIMIT $4`, workspaceID, eventType, since, limit)
	if err != nil {
		return nil, err
	}
	return scanEventRows(rows)
}

// CountByType counts events of one type across ALL workspaces since the
// given time. Platform-wide cross-workspace read: callers MUST enforce
// platform-admin authorization.
func (r *Repo) CountByType(ctx context.Context, eventType string, since time.Time) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `
		SELECT count(*) FROM analytics_event
		WHERE event_type = $1 AND created_at >= $2`, eventType, since).Scan(&n)
	return n, err
}

// CountByTypeInWorkspace counts events of one type for a single workspace
// since the given time. Safe for workspace-scoped callers.
func (r *Repo) CountByTypeInWorkspace(ctx context.Context, workspaceID, eventType string, since time.Time) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `
		SELECT count(*) FROM analytics_event
		WHERE event_type = $1 AND created_at >= $2 AND workspace_id = $3`, eventType, since, workspaceID).Scan(&n)
	return n, err
}
