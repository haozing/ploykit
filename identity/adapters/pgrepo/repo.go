package pgrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/platform/pg"
)

type Config struct {
	SessionTTL  time.Duration
	AbsoluteTTL time.Duration

	PATPrefix string
}

type Repo struct {
	pool *pgxpool.Pool
	cfg  Config
}

var _ app.Repo = (*Repo)(nil)

func New(pool *pgxpool.Pool, cfg Config) *Repo {
	if cfg.SessionTTL == 0 {
		cfg.SessionTTL = 7 * 24 * time.Hour
	}
	if cfg.AbsoluteTTL == 0 {
		cfg.AbsoluteTTL = 30 * 24 * time.Hour
	}
	// The session table enforces CHECK (absolute_expires_at >= expires_at):
	// an inverted or non-positive TTL pair would fail every login with an
	// opaque constraint error, so reject it at construction (C-034).
	if cfg.SessionTTL <= 0 || cfg.AbsoluteTTL <= 0 || cfg.SessionTTL > cfg.AbsoluteTTL {
		panic(fmt.Sprintf("identity/pgrepo: invalid TTL config: SessionTTL=%s AbsoluteTTL=%s (both must be > 0 and SessionTTL <= AbsoluteTTL)",
			cfg.SessionTTL, cfg.AbsoluteTTL))
	}
	return &Repo{pool: pool, cfg: cfg}
}

func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if pg.IsUniqueViolation(err, "") {
		// Keep errors.Is(err, app.ErrDuplicate) working while retaining the
		// constraint name/detail for logs and operational diagnosis.
		return fmt.Errorf("%w: %v", app.ErrDuplicate, err)
	}
	return err
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

func (r *Repo) RunInTx(ctx context.Context, fn func(ctx context.Context, tx pgx.Tx) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			// context.WithoutCancel ensures a canceled request context still
			// releases the transaction; the defer also covers panics in fn
			// (otherwise the transaction and its connection leak until the
			// process exits).
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	if err := fn(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	committed = true
	return nil
}

func (r *Repo) CreateUserWithPasswordTx(ctx context.Context, tx pgx.Tx, email, passwordHash, displayName string) (app.User, error) {
	name := displayName
	if name == "" {
		name = emailLocalPart(email)
	}
	u, err := scanUser(tx.QueryRow(ctx, `
		INSERT INTO "user" (email, display_name, password_hash, created_at, updated_at)
		VALUES ($1, $2, $3, now(), now())
		RETURNING `+userCols, email, name, passwordHash))
	return u, mapErr(err)
}
