package pgrepo

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/identity/app"
)

func (r *Repo) CreateChallenge(ctx context.Context, email, kind, secretHash string, expiresAt time.Time) error {
	return r.RunInTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		// Serialize per (email, kind) so concurrent creates cannot both leave a
		// pending row behind; then invalidate every earlier pending challenge of
		// the same kind before inserting the new one. Only one pending
		// challenge per (email, kind) can be valid at a time: an old reset or
		// verification link must not become usable again after the newer one
		// is consumed, and the resend cooldown must not fall back to an older
		// challenge's timestamp (C-007/C-036).
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`,
			"auth_challenge:"+email+"|"+kind); err != nil {
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE auth_challenge SET consumed_at = now()
			WHERE email = $1 AND kind = $2 AND consumed_at IS NULL`, email, kind); err != nil {
			return mapErr(err)
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO auth_challenge (email, kind, secret_hash, expires_at)
			VALUES ($1, $2, $3, $4)`, email, kind, secretHash, expiresAt)
		return mapErr(err)
	})
}

func (r *Repo) LatestPendingChallenge(ctx context.Context, email, kind string) (*app.Challenge, error) {
	var ch app.Challenge

	err := r.pool.QueryRow(ctx, `
		SELECT id, email, kind, secret_hash, attempts, expires_at, created_at
		FROM auth_challenge
		WHERE email = $1 AND kind = $2 AND consumed_at IS NULL
		ORDER BY created_at DESC LIMIT 1`, email, kind).
		Scan(&ch.ID, &ch.Email, &ch.Kind, &ch.SecretHash, &ch.Attempts, &ch.ExpiresAt, &ch.CreatedAt)
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &ch, nil
}

func (r *Repo) IncChallengeAttempts(ctx context.Context, id string) error {
	_, err := r.pool.Exec(ctx, `UPDATE auth_challenge SET attempts = attempts + 1 WHERE id = $1`, id)
	return mapErr(err)
}

// ReserveChallengeAttempt atomically checks the attempt ceiling and increments
// the counter (identity/app.ChallengeAttemptLimiter): concurrent guesses
// cannot all observe the same pre-increment count.
func (r *Repo) ReserveChallengeAttempt(ctx context.Context, id string, max int) (bool, error) {
	var attempts int
	err := r.pool.QueryRow(ctx, `
		UPDATE auth_challenge SET attempts = attempts + 1
		WHERE id = $1 AND consumed_at IS NULL AND attempts < $2
		RETURNING attempts`, id, max).Scan(&attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, mapErr(err)
	}
	return true, nil
}

func (r *Repo) ConsumeChallenge(ctx context.Context, id string) error {
	// Consume the target challenge and every other pending challenge of the
	// same (email, kind): a successful reset/verification must retire all older
	// links of that kind, not only the row whose token matched. RowsAffected is
	// zero only when the target itself was missing or already consumed.
	tag, err := r.pool.Exec(ctx, `
		WITH target AS (
			SELECT email, kind FROM auth_challenge
			WHERE id = $1 AND consumed_at IS NULL
		)
		UPDATE auth_challenge SET consumed_at = now()
		WHERE consumed_at IS NULL AND (email, kind) IN (SELECT email, kind FROM target)`, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return app.ErrNotFound
	}
	return nil
}

func (r *Repo) CountRecentAttempts(ctx context.Context, ipHash, identity string, since time.Time) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `
		SELECT count(*) FROM login_attempt
		WHERE ip_hash = $1 AND identity = $2 AND created_at >= $3 AND NOT success`,
		ipHash, identity, since).Scan(&n)
	return n, err
}

func (r *Repo) EarliestRecentAttempt(ctx context.Context, ipHash, identity string, since time.Time) (time.Time, bool, error) {
	var at time.Time
	err := r.pool.QueryRow(ctx, `
		SELECT created_at FROM login_attempt
		WHERE ip_hash = $1 AND identity = $2 AND created_at >= $3 AND NOT success
		ORDER BY created_at ASC LIMIT 1`,
		ipHash, identity, since).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return at, true, nil
}

// The per-IP pair drops the identity predicate. idx_login_attempt_window
// (ip_hash, identity, created_at) serves it from the leading ip_hash column;
// the created_at bound is a filter, not an index range, so the scan length is
// the number of rows this address left in the window — bounded in practice by
// the ceiling itself, because an over-ceiling IP is answered before it records
// another row.
func (r *Repo) CountRecentFailuresByIP(ctx context.Context, ipHash string, since time.Time) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `
		SELECT count(*) FROM login_attempt
		WHERE ip_hash = $1 AND created_at >= $2 AND NOT success`,
		ipHash, since).Scan(&n)
	return n, err
}

func (r *Repo) EarliestRecentFailureByIP(ctx context.Context, ipHash string, since time.Time) (time.Time, bool, error) {
	var at time.Time
	err := r.pool.QueryRow(ctx, `
		SELECT created_at FROM login_attempt
		WHERE ip_hash = $1 AND created_at >= $2 AND NOT success
		ORDER BY created_at ASC LIMIT 1`,
		ipHash, since).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return at, true, nil
}

func (r *Repo) RecordAttempt(ctx context.Context, ipHash, identity string, success bool, at time.Time) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO login_attempt (ip_hash, identity, success, created_at) VALUES ($1, $2, $3, $4)`,
		ipHash, identity, success, at)
	return mapErr(err)
}

func (r *Repo) CleanupAttempts(ctx context.Context, before time.Time) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM login_attempt WHERE created_at < $1`, before)
	return err
}
