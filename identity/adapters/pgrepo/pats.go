package pgrepo

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/identity/domain"
	"github.com/haozing/ploykit/platform/webx"
)

func (r *Repo) CreatePAT(ctx context.Context, userID, name, tokenHash, prefix string, expiresAt *time.Time, scope *webx.CredentialScope) (app.PAT, error) {
	var ws, perms []string
	if scope != nil {
		ws, perms = scope.WorkspaceIDs, scope.Permissions
	}
	var p app.PAT
	var wsOut, permsOut []string
	err := r.pool.QueryRow(ctx, `
		INSERT INTO personal_access_token
			(user_id, name, token_hash, prefix, expires_at, scope_workspaces, scope_permissions)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, name, prefix, expires_at, last_used_at, created_at, scope_workspaces, scope_permissions`,
		userID, name, tokenHash, prefix, expiresAt, ws, perms).
		Scan(&p.ID, &p.Name, &p.Prefix, &p.ExpiresAt, &p.LastUsedAt, &p.CreatedAt, &wsOut, &permsOut)
	p.Scope = credentialScope(wsOut, permsOut)
	return p, mapErr(err)
}

func credentialScope(ws, perms []string) *webx.CredentialScope {
	if ws == nil && perms == nil {
		return nil
	}
	return &webx.CredentialScope{WorkspaceIDs: ws, Permissions: perms}
}

func (r *Repo) ResolvePAT(ctx context.Context, token string, now time.Time) (*webx.Principal, error) {
	if !domain.IsPATFormat(r.cfg.PATPrefix, token) {
		// F13: the caller sees an opaque 401 "invalid token"; a debug record with
		// the expected prefix turns the classic three-prefix misconfiguration
		// (webx / TokenService / pgrepo Config) into a one-line log diagnosis.
		// Token material is never logged.
		slog.Debug("pat auth rejected: token does not carry the configured prefix",
			"configured_prefix", effectivePATPrefix(r.cfg.PATPrefix),
			"token_length", len(token))
		return nil, nil
	}
	var p webx.Principal
	var patID string
	var ws, perms []string
	var touch bool
	// Read-only resolution; last_used_at is refreshed at most once a minute
	// (C-033) so concurrent requests carrying the same PAT do not serialize on
	// a single hot row. The tokens_valid_after predicate aligns PAT auth with
	// VerifySession: a password reset/change invalidates PATs issued before it
	// (C-023).
	err := r.pool.QueryRow(ctx, `
		SELECT t.id, u.id, u.email, u.display_name, u.is_platform_admin,
		       t.scope_workspaces, t.scope_permissions,
		       (t.last_used_at IS NULL OR t.last_used_at < $2::timestamptz - interval '1 minute')
		FROM personal_access_token t
		JOIN "user" u ON u.id = t.user_id
		WHERE t.token_hash = $1
		  AND t.revoked_at IS NULL
		  AND (t.expires_at IS NULL OR t.expires_at > $2)
		  AND u.status = 'active'
		  AND u.tokens_valid_after < t.created_at`,
		domain.HashPAT(token), now).
		Scan(&patID, &p.UserID, &p.Email, &p.Name, &p.IsPlatformAdmin, &ws, &perms, &touch)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// F13: distinguish "no active match" (unknown hash / revoked /
			// expired / user disabled) from the prefix mismatch above — same
			// external 401, different operational cause.
			slog.Debug("pat auth rejected: no active token match (unknown hash, revoked, expired, or user disabled)")
			return nil, nil
		}
		return nil, fmt.Errorf("resolve pat: %w", err)
	}
	if touch {
		if _, err := r.pool.Exec(ctx, `
			UPDATE personal_access_token SET last_used_at = $2
			WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < $2::timestamptz - interval '1 minute')`,
			patID, now); err != nil {
			// last_used_at is informational: a failed touch must not reject a
			// valid credential.
			slog.Warn("pat last_used_at update failed", "pat_id", patID, "err", err)
		}
	}
	p.Source = webx.SourcePAT
	p.PATID = patID
	p.Scope = credentialScope(ws, perms)
	return &p, nil
}

// effectivePATPrefix mirrors domain.IsPATFormat's empty-prefix fallback, for
// logging the prefix that was actually checked.
func effectivePATPrefix(cfgPrefix string) string {
	if cfgPrefix == "" {
		return domain.DefaultPATPrefix
	}
	return cfgPrefix
}

func (r *Repo) ListPATs(ctx context.Context, userID string) ([]app.PAT, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, prefix, expires_at, last_used_at, created_at,
		       scope_workspaces, scope_permissions
		FROM personal_access_token
		WHERE user_id = $1 AND revoked_at IS NULL
		ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []app.PAT{}
	for rows.Next() {
		var p app.PAT
		var ws, perms []string
		if err := rows.Scan(&p.ID, &p.Name, &p.Prefix, &p.ExpiresAt, &p.LastUsedAt, &p.CreatedAt, &ws, &perms); err != nil {
			return nil, err
		}
		p.Scope = credentialScope(ws, perms)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *Repo) RevokePAT(ctx context.Context, userID, patID string, now time.Time) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE personal_access_token SET revoked_at = $3
		WHERE id = $2 AND user_id = $1 AND revoked_at IS NULL`, userID, patID, now)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return app.ErrNotFound
	}
	return nil
}
