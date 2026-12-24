package admin

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// BootstrapPlatformAdmin covers the zero-to-one platform-admin bootstrap: when
// no active platform admin exists yet, it promotes the active user identified
// by email (case-insensitive). The caller (product main.go) reads the env var
// and passes the address in — the framework function never touches the
// environment.
//
// Semantics (deliberately narrow):
//   - empty/blank email → info-skip (feature off);
//   - any active platform admin already exists → info-skip (only ever 0→1: a
//     post-compromise env flip cannot mint a second admin, and nothing here
//     ever demotes);
//   - the count/lock/update sequence runs in one transaction serialized by
//     the same advisory lock as identity's first-admin bootstrap, so racing
//     replicas can never promote two admins;
//   - only accounts with status='active' are counted and promoted: a disabled
//     or soft-deleted account is never lifted into the admin role;
//   - email not registered yet (or not active) → warn-skip, not an error
//     (deploy-before-register is a legal order; the next boot retries);
//   - no audit record: no principal exists at boot, the startup log is the
//     trail. Ongoing grants/revokes keep going through
//     PATCH /api/admin/users/{id}/admin.
//
// Idempotent on every boot; call once after migrations have run.
func BootstrapPlatformAdmin(ctx context.Context, pool *pgxpool.Pool, email string, log *slog.Logger) error {
	if log == nil {
		log = slog.Default()
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		log.Info("bootstrap admin: no bootstrap email configured, skipping")
		return nil
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("bootstrap admin: begin: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ploykit_first_admin'))`); err != nil {
		return fmt.Errorf("bootstrap admin: lock: %w", err)
	}
	var n int
	if err := tx.QueryRow(ctx,
		`SELECT count(*) FROM "user" WHERE is_platform_admin AND status = 'active'`).Scan(&n); err != nil {
		return fmt.Errorf("bootstrap admin: count platform admins: %w", err)
	}
	if n > 0 {
		log.Info("bootstrap admin: platform admin already exists, skipping", "admins", n)
		return nil
	}
	ct, err := tx.Exec(ctx,
		`UPDATE "user" SET is_platform_admin = true, updated_at = now() WHERE lower(email) = $1 AND status = 'active'`, email)
	if err != nil {
		return fmt.Errorf("bootstrap admin: promote %s: %w", email, err)
	}
	if ct.RowsAffected() == 0 {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM "user" WHERE lower(email) = $1)`, email).Scan(&exists); err != nil {
			return fmt.Errorf("bootstrap admin: check %s: %w", email, err)
		}
		if exists {
			log.Warn("bootstrap admin: account with this email is not active, skipping", "email", email)
		} else {
			log.Warn("bootstrap admin: no user with this email yet (register first), skipping", "email", email)
		}
		return nil
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("bootstrap admin: commit: %w", err)
	}
	log.Info("bootstrap admin: promoted first platform admin", "email", email)
	return nil
}
