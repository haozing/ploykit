package pgrepo

import (
	"context"
	"fmt"
	"time"

	"github.com/haozing/ploykit/identity/app"
)

func (r *Repo) FindOAuthAccount(ctx context.Context, provider, subject string) (string, bool, error) {
	var userID string
	err := r.pool.QueryRow(ctx,
		`SELECT user_id FROM oauth_account WHERE provider = $1 AND subject = $2`, provider, subject).Scan(&userID)
	if isNoRows(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, mapErr(err)
	}
	return userID, true, nil
}

// LinkOAuthAccount binds (provider, subject) to a user. The old
// ON CONFLICT DO NOTHING implementation silently swallowed the "already linked
// to another user" conflict (OA-1, oauth-admin-config-audit-2026-10-31): two
// concurrent callbacks during an email change created a second user and
// logged it in while oauth_account stayed pointed at the first user — identity
// drift with no alert. On conflict the existing row is now read back and its
// user_id compared: a matching user (idempotent replay) succeeds; a different
// one fails closed with app.ErrOAuthLinkConflict — this login fails, and a
// retry hits FindOAuthAccount on the existing binding.
func (r *Repo) LinkOAuthAccount(ctx context.Context, provider, subject, userID, emailAtLink string, now time.Time) error {
	var linkedTo string
	err := r.pool.QueryRow(ctx, `
		INSERT INTO oauth_account (provider, subject, user_id, email_at_link, created_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (provider, subject) DO UPDATE SET user_id = oauth_account.user_id
		RETURNING user_id`, provider, subject, userID, emailAtLink, now).Scan(&linkedTo)
	if err != nil {
		return mapErr(err)
	}
	if linkedTo != userID {
		return fmt.Errorf("%w: %s/%s already linked to user %s (this login is user %s)",
			app.ErrOAuthLinkConflict, provider, subject, linkedTo, userID)
	}
	return nil
}
