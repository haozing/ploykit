package pgrepo

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/identity/domain"
)

const userCols = `id, email, display_name, avatar_url, password_hash, status, is_platform_admin, email_verified_at, created_at, updated_by`

var _ app.UnverifiedUserCreator = (*Repo)(nil)

func scanUser(row pgx.Row) (app.User, error) {
	var u app.User
	var avatar, passwordHash, updatedBy *string
	var emailVerifiedAt *time.Time
	err := row.Scan(&u.ID, &u.Email, &u.DisplayName, &avatar, &passwordHash, &u.Status, &u.IsPlatformAdmin, &emailVerifiedAt, &u.CreatedAt, &updatedBy)
	if err != nil {
		return app.User{}, err
	}
	if avatar != nil {
		u.AvatarURL = *avatar
	}
	if passwordHash != nil {
		u.PasswordHash = *passwordHash
	}
	if updatedBy != nil {
		u.UpdatedBy = *updatedBy
	}
	u.EmailVerified = emailVerifiedAt != nil
	return u, nil
}

func (r *Repo) UpsertUserByEmail(ctx context.Context, email string, now time.Time) (app.User, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO "user" (email, display_name, email_verified_at, created_at, updated_at)
		VALUES ($1, $2, $3, $3, $3)
		ON CONFLICT (email) DO UPDATE SET updated_at = EXCLUDED.updated_at
		RETURNING `+userCols, email, jitDisplayName(email), now)
	u, err := scanUser(row)
	return u, mapErr(err)
}

// CreateUnverifiedUserByEmail inserts a JIT user without stamping
// email_verified_at (identity/app.UnverifiedUserCreator): federated login is
// configured per workspace and its email assertion is not global mailbox
// proof, so these accounts must not be born verified.
func (r *Repo) CreateUnverifiedUserByEmail(ctx context.Context, email string, now time.Time) (app.User, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO "user" (email, display_name, created_at, updated_at)
		VALUES ($1, $2, $3, $3)
		RETURNING `+userCols, email, jitDisplayName(email), now)
	u, err := scanUser(row)
	return u, mapErr(err)
}

func (r *Repo) GetUser(ctx context.Context, id string) (app.User, error) {
	u, err := scanUser(r.pool.QueryRow(ctx, `SELECT `+userCols+` FROM "user" WHERE id = $1 AND status = 'active'`, id))
	if isNoRows(err) {
		return app.User{}, app.ErrNotFound
	}
	return u, mapErr(err)
}

func (r *Repo) GetUserByEmail(ctx context.Context, email string) (app.User, bool, error) {
	u, err := scanUser(r.pool.QueryRow(ctx, `SELECT `+userCols+` FROM "user" WHERE email = $1`, email))
	if isNoRows(err) {
		return app.User{}, false, nil
	}
	if err != nil {
		return app.User{}, false, mapErr(err)
	}
	return u, true, nil
}

func (r *Repo) UpdateProfile(ctx context.Context, id, displayName, avatarURL string) (app.User, error) {
	var avatar any
	if avatarURL != "" {
		avatar = avatarURL
	}
	u, err := scanUser(r.pool.QueryRow(ctx, `
		UPDATE "user" SET display_name = $2, avatar_url = $3, updated_at = now(), updated_by = $1
		WHERE id = $1 AND status = 'active'
		RETURNING `+userCols, id, displayName, avatar))
	if isNoRows(err) {
		return app.User{}, app.ErrNotFound
	}
	return u, mapErr(err)
}

func (r *Repo) CreateUserWithPassword(ctx context.Context, email, passwordHash, displayName string) (app.User, error) {
	name := displayName
	if name == "" {
		name = emailLocalPart(email)
	}
	u, err := scanUser(r.pool.QueryRow(ctx, `
		INSERT INTO "user" (email, display_name, password_hash, created_at, updated_at)
		VALUES ($1, $2, $3, now(), now())
		RETURNING `+userCols, email, name, passwordHash))
	return u, mapErr(err)
}

func (r *Repo) SetPasswordHash(ctx context.Context, userID, passwordHash string, now time.Time) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE "user" SET password_hash = $2, tokens_valid_after = $3, updated_at = $3
		WHERE id = $1`, userID, passwordHash, now)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return app.ErrNotFound
	}
	return nil
}

func (r *Repo) SetEmailVerified(ctx context.Context, userID string, at time.Time) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE "user"
		SET email_verified_at = COALESCE(email_verified_at, $2),
		    updated_at = CASE WHEN email_verified_at IS NULL THEN $2 ELSE updated_at END
		WHERE id = $1 AND status = 'active'`, userID, at)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return app.ErrNotFound
	}
	return nil
}

func emailLocalPart(email string) string {
	for i := 0; i < len(email); i++ {
		if email[i] == '@' {
			return email[:i]
		}
	}
	return email
}

func jitDisplayName(email string) string {
	name, ok := domain.NormalizeDisplayName(emailLocalPart(email))
	if ok {
		return name
	}
	r := []rune(name)
	if len(r) > domain.DisplayNameMaxLen {
		r = r[:domain.DisplayNameMaxLen]
	}
	return string(r)
}

// ListUsersByIDs batch-resolves users (aifengkong #7); unlike GetUser it
// returns rows regardless of status (a disabled author still deserves a name
// on audit trails) and skips missing ids instead of failing.
func (r *Repo) ListUsersByIDs(ctx context.Context, ids []string) ([]app.User, error) {
	if len(ids) == 0 {
		return []app.User{}, nil
	}
	rows, err := r.pool.Query(ctx, `SELECT `+userCols+` FROM "user" WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []app.User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, mapErr(err)
		}
		out = append(out, u)
	}
	return out, mapErr(rows.Err())
}
