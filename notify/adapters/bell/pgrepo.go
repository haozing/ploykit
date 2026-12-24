// Package pgrepo is the bell's SQL adapter over the notification table.
//
// Column contract: the adapter reads and writes the columns defined by
// framework migration 009 — user_id, workspace_id, type, title, body, link
// (legacy but referenced by every INSERT/SELECT here), dedup_key,
// once_per_month, read_at, created_at. Framework-table columns are
// framework-contract surface: product migrations must deprecate unused
// columns in product code but must NOT drop them — this SQL (and future
// framework migrations) references them (orkome field report #5: a product
// that retired link in its own code could not drop the column). Evolving the
// contract itself is a framework-side change.
package pgrepo

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/notify/app"
	"github.com/haozing/ploykit/platform/pg"
)

type Repo struct {
	pool *pgxpool.Pool
}

var (
	_ app.Repo                  = (*Repo)(nil)
	_ app.PageRepo              = (*Repo)(nil)
	_ app.ScopedMarkAllReadRepo = (*Repo)(nil)
)

func New(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

func (r *Repo) Insert(ctx context.Context, n app.NotifyInput, now time.Time) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		INSERT INTO notification (user_id, workspace_id, type, title, body, link, dedup_key, once_per_month, created_at)
		VALUES ($1, NULLIF($2, '')::uuid, $3, $4, $5, NULLIF($6, ''), NULLIF($7, ''), $8, $9)`,
		n.UserID, n.Workspace, n.Type, n.Title, n.Body, n.Link, n.DedupKey, n.OncePerMonth, now)
	if err != nil {

		if pg.IsUniqueViolation(err, "uq_notification_dedup") ||
			pg.IsUniqueViolation(err, "uq_notification_month") {
			return false, nil
		}
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ListInbox returns the newest page of the user's non-archived inbox, ordered
// by created_at DESC, id DESC (matches the OpenAPI "most recent first"
// contract). Use ListInboxPage for keyset pagination.
func (r *Repo) ListInbox(ctx context.Context, userID, workspaceID string, limit int) ([]app.Notification, error) {
	return r.ListInboxPage(ctx, userID, workspaceID, limit, nil)
}

func (r *Repo) ListInboxPage(ctx context.Context, userID, workspaceID string, limit int, cursor *app.InboxCursor) ([]app.Notification, error) {
	var before, beforeID any
	if cursor != nil {
		before = cursor.Before
		beforeID = cursor.BeforeID
	}
	rows, err := r.pool.Query(ctx, `
		SELECT id, type, title, body, link, COALESCE(workspace_id::text, ''), count, read_at, created_at
		FROM notification
		WHERE user_id = $1 AND archived_at IS NULL
		  AND ($2::uuid IS NULL OR workspace_id = $2::uuid)
		  AND ($4::timestamptz IS NULL OR (created_at, id) < ($4::timestamptz, $5::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $3`, userID, nilIfEmpty(workspaceID), limit, before, beforeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []app.Notification{}
	for rows.Next() {
		var n app.Notification
		var link *string
		if err := rows.Scan(&n.ID, &n.Type, &n.Title, &n.Body, &link, &n.Workspace, &n.Count, &n.ReadAt, &n.CreatedAt); err != nil {
			return nil, err
		}
		if link != nil {
			n.Link = *link
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (r *Repo) UnreadCount(ctx context.Context, userID, workspaceID string) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `
		SELECT count(*) FROM notification
		WHERE user_id = $1 AND read_at IS NULL AND archived_at IS NULL
		  AND ($2::uuid IS NULL OR workspace_id = $2::uuid)`, userID, nilIfEmpty(workspaceID)).Scan(&n)
	return n, err
}

// nilIfEmpty maps the Go-level "no filter" empty string to a SQL NULL for the
// ($n::uuid IS NULL OR ...) idiom.
func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (r *Repo) MarkRead(ctx context.Context, userID, notificationID string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE notification SET read_at = now()
		WHERE id = $2 AND user_id = $1 AND read_at IS NULL`, userID, notificationID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		return nil
	}

	var exists bool
	if err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM notification WHERE id = $2 AND user_id = $1)`,
		userID, notificationID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return app.ErrNotFound
	}
	return nil
}

// MarkAllRead marks the whole inbox read; see MarkAllReadInWorkspace.
func (r *Repo) MarkAllRead(ctx context.Context, userID string) error {
	return r.MarkAllReadInWorkspace(ctx, userID, "")
}

// MarkAllReadInWorkspace marks unread, non-archived notifications read,
// optionally restricted to one workspace (empty workspaceID = whole inbox,
// matching ListInbox/UnreadCount). Archived rows are excluded so a historical
// row that still has read_at NULL is not rewritten.
func (r *Repo) MarkAllReadInWorkspace(ctx context.Context, userID, workspaceID string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE notification SET read_at = now()
		WHERE user_id = $1 AND read_at IS NULL AND archived_at IS NULL
		  AND ($2::uuid IS NULL OR workspace_id = $2::uuid)`, userID, nilIfEmpty(workspaceID))
	return err
}

func (r *Repo) Archive(ctx context.Context, userID, notificationID string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE notification SET archived_at = now(), read_at = COALESCE(read_at, now())
		WHERE id = $2 AND user_id = $1`, userID, notificationID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	return app.ErrNotFound
}

// DeleteAged prunes expired notifications in batches (F8-4): archived rows
// older than archivedTTL and read-but-not-archived rows older than readTTL.
// Unread rows are never deleted — they are still the user's pending signal.
// Returns the number of rows deleted (batch-capped; run to a zero return or
// on the next tick to drain a large backlog).
//
// The two predicates are separate statements so each can use an index on its
// own column (an OR across archived_at/read_at defeats index use), and the
// subqueries order by the age column and take FOR UPDATE SKIP LOCKED so
// multiple instances running the same sweep do not block on each other's rows.
func (r *Repo) DeleteAged(ctx context.Context, archivedTTL, readTTL time.Duration, batch int) (int64, error) {
	if batch <= 0 {
		return 0, nil
	}
	deleted, err := r.deleteAgedArchived(ctx, archivedTTL, batch)
	if err != nil {
		return deleted, err
	}
	remaining := batch - int(deleted)
	if remaining <= 0 {
		return deleted, nil
	}
	n, err := r.deleteAgedRead(ctx, readTTL, remaining)
	return deleted + n, err
}

func (r *Repo) deleteAgedArchived(ctx context.Context, archivedTTL time.Duration, limit int) (int64, error) {
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM notification
		WHERE id IN (
			SELECT id FROM notification
			WHERE archived_at IS NOT NULL AND archived_at < now() - make_interval(secs => $1)
			ORDER BY archived_at
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)`, archivedTTL.Seconds(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (r *Repo) deleteAgedRead(ctx context.Context, readTTL time.Duration, limit int) (int64, error) {
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM notification
		WHERE id IN (
			SELECT id FROM notification
			WHERE archived_at IS NULL AND read_at IS NOT NULL AND read_at < now() - make_interval(secs => $1)
			ORDER BY read_at
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)`, readTTL.Seconds(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
