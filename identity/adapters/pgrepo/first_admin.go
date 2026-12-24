package pgrepo

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/identity/app"
)

// LockFirstAdminTx takes the transaction-scoped advisory lock keyed on
// 'ploykit_first_admin'. pg_advisory_xact_lock releases automatically at
// commit/rollback, so a failed create (hook error, duplicate email) never
// leaves the lock held. The lock serializes the count → insert → promote
// sequence of CreateFirstAdmin across concurrent callers/processes.
func (r *Repo) LockFirstAdminTx(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ploykit_first_admin'))`)
	return err
}

func (r *Repo) CountPlatformAdminsTx(ctx context.Context, tx pgx.Tx) (int, error) {
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user" WHERE is_platform_admin AND status = 'active'`).Scan(&n); err != nil {
		return 0, mapErr(err)
	}
	return n, nil
}

func (r *Repo) SetPlatformAdminTx(ctx context.Context, tx pgx.Tx, userID string) error {
	tag, err := tx.Exec(ctx, `UPDATE "user" SET is_platform_admin = true, updated_at = now() WHERE id = $1`, userID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return app.ErrNotFound
	}
	return nil
}
