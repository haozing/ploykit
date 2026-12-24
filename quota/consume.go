package quota

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/haozing/ploykit/platform/webx"
)

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

type ConsumeOpts struct {
	// IdemKey is the caller-supplied idempotency key. Non-Tx wrappers
	// (ConsumeWith/Consume) return ConsumeResult{Replay:true}, nil on a
	// replay; the Tx variants (ConsumeWithTx) return ErrIdemReplay instead so
	// the caller can roll back its transaction.
	IdemKey string
}

type ConsumeResult struct {
	// Replay reports that the idempotency key was already applied and no
	// additional charge was made (ConsumeWith/ConsumeWithWallet semantics).
	Replay bool
}

// maxConsumeAmount bounds a single consume request so int64 arithmetic in
// the counter SQL (used + n) can never overflow to a Postgres numeric error.
const maxConsumeAmount = int64(1) << 40

func validateConsumeArgs(workspaceID, key string, n int64) error {
	if strings.TrimSpace(workspaceID) == "" {
		return webx.NewValidation("workspace_id is required")
	}
	if strings.TrimSpace(key) == "" {
		return webx.NewValidation("quota key is required")
	}
	if n <= 0 {
		return webx.NewValidation("consume amount must be > 0")
	}
	if n > maxConsumeAmount {
		return webx.NewValidation("consume amount is too large")
	}
	return nil
}

func (s *Service) Consume(ctx context.Context, workspaceID, key string, n int64, now time.Time) error {
	_, err := s.consume(ctx, workspaceID, key, n, now, ConsumeOpts{})
	return err
}

func (s *Service) ConsumeWith(ctx context.Context, workspaceID, key string, n int64, now time.Time, opts ConsumeOpts) (ConsumeResult, error) {
	return s.consume(ctx, workspaceID, key, n, now, opts)
}

func (s *Service) consume(ctx context.Context, workspaceID, key string, n int64, now time.Time, opts ConsumeOpts) (ConsumeResult, error) {
	if err := validateConsumeArgs(workspaceID, key, n); err != nil {
		return ConsumeResult{}, err
	}
	limits, _, mode, err := planLimitsFor(ctx, s.pool, workspaceID)
	if err != nil {
		return ConsumeResult{}, err
	}
	limit := limits[key]
	unlimited := limit < 0
	if unlimited {
		limit = 0
	}
	period := Period(now)
	// Unlimited quotas (limit < 0) admit unconditionally, which is the same
	// SQL path as soft mode (no capacity predicate, no bigint magic limit).
	soft := mode == LimitModeSoft || unlimited

	if idem := strings.TrimSpace(opts.IdemKey); idem == "" {

		applied, err := s.consumeOnce(ctx, s.pool, workspaceID, key, n, period, limit, soft)
		if err != nil {
			return ConsumeResult{}, err
		}
		if !applied {
			return ConsumeResult{}, s.exceeded(ctx, workspaceID, key)
		}
		s.nearLimit(ctx, workspaceID, key, now)
		return ConsumeResult{}, nil
	} else {
		return s.consumeIdem(ctx, workspaceID, key, n, period, limit, soft, idem, now)
	}
}

func (s *Service) consumeIdem(ctx context.Context, workspaceID, key string, n int64, period string, limit int64, soft bool, idem string, now time.Time) (ConsumeResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ConsumeResult{}, err
	}
	defer tx.Rollback(ctx)

	if err := checkConsumeCrossTrack(ctx, tx, workspaceID, idem); err != nil {
		return ConsumeResult{}, err
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO quota_consume_idem (workspace_id, counter_key, idem_key, period, amount)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT DO NOTHING`,
		workspaceID, key, idem, period, n)
	if err != nil {
		return ConsumeResult{}, err
	}
	if tag.RowsAffected() == 0 {
		if cerr := checkConsumeIdemReplay(ctx, tx, workspaceID, key, idem, period, n); cerr != nil {
			return ConsumeResult{}, cerr
		}
		return ConsumeResult{Replay: true}, nil
	}

	applied, err := s.consumeOnce(ctx, tx, workspaceID, key, n, period, limit, soft)
	if err != nil {
		return ConsumeResult{}, err
	}
	if !applied {

		if err := tx.Rollback(ctx); err != nil {
			return ConsumeResult{}, err
		}
		return ConsumeResult{}, s.exceeded(ctx, workspaceID, key)
	}
	if err := tx.Commit(ctx); err != nil {
		return ConsumeResult{}, err
	}
	s.nearLimit(ctx, workspaceID, key, now)
	return ConsumeResult{}, nil
}

// checkConsumeIdemReplay validates an idempotent consume hit against the
// recorded request: the same key with a different amount (or counter key) is
// a client conflict, not a successful replay — returning success would let
// the caller deliver more work than was charged. A key already used by the
// combined plan+wallet admission (quota_credit_op kind='combined') is also a
// conflict: that admission may have charged only the wallet (PlanAmount=0),
// so claiming the plan counter was incremented by n would be false.
func checkConsumeIdemReplay(ctx context.Context, q rowQuerier, workspaceID, key, idem, period string, n int64) error {
	var amount int64
	var recordedPeriod string
	err := q.QueryRow(ctx, `
		SELECT amount, period FROM quota_consume_idem
		WHERE workspace_id = $1 AND counter_key = $2 AND idem_key = $3`,
		workspaceID, key, idem).Scan(&amount, &recordedPeriod)
	if err != nil {
		return err
	}
	if amount != n {
		return webx.NewConflict(fmt.Sprintf("idempotency key %q was already used with amount %d (requested %d)", idem, amount, n))
	}
	_ = period
	return checkConsumeCrossTrack(ctx, q, workspaceID, idem)
}

// checkConsumeCrossTrack rejects an idempotency key already claimed by the
// combined plan+wallet track (or by a plain consume key when called from the
// combined path). The two tracks share quota_consume_idem but keep their
// authoritative result in quota_credit_op; colliding keys are a 409 conflict,
// never a fabricated replay.
func checkConsumeCrossTrack(ctx context.Context, q rowQuerier, workspaceID, idem string) error {
	var kind string
	err := q.QueryRow(ctx, `
		SELECT kind FROM quota_credit_op WHERE workspace_id = $1 AND idem_key = $2`,
		workspaceID, idem).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return webx.NewConflict(fmt.Sprintf("idempotency key %q is already claimed by a %s operation", idem, kind))
}

func (s *Service) consumeOnce(ctx context.Context, q execer, workspaceID, key string, n int64, period string, limit int64, soft bool) (bool, error) {
	var (
		tag pgconn.CommandTag
		err error
	)
	if soft {
		tag, err = q.Exec(ctx, `
			INSERT INTO quota_counter (workspace_id, period, counter_key, used, updated_at)
			VALUES ($1, $2, $3, $4, now())
			ON CONFLICT (workspace_id, period, counter_key)
			DO UPDATE SET used = quota_counter.used + $4, updated_at = now()`,
			workspaceID, period, key, n)
	} else {

		tag, err = q.Exec(ctx, `
			INSERT INTO quota_counter (workspace_id, period, counter_key, used, updated_at)
			SELECT $1, $2, $3, $4, now()
			WHERE $4 <= $5 + COALESCE((SELECT sum(amount) FROM quota_grant g
				WHERE g.workspace_id = $1 AND g.period = $2 AND g.counter_key = $3), 0)
			ON CONFLICT (workspace_id, period, counter_key)
			DO UPDATE SET used = quota_counter.used + $4, updated_at = now()
			WHERE quota_counter.used + $4 + quota_counter.reserved
			      <= $5 + COALESCE((SELECT sum(amount) FROM quota_grant g
			                         WHERE g.workspace_id = $1 AND g.period = $2 AND g.counter_key = $3), 0)`,
			workspaceID, period, key, n, limit)
	}
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (s *Service) exceeded(ctx context.Context, workspaceID, key string) error {
	if s.hooks.OnExhausted != nil {
		if err := s.hooks.OnExhausted(ctx, workspaceID, key); err != nil {
			slog.Warn("quota OnExhausted hook failed", "workspace", workspaceID, "key", key, "err", err)
		}
	}
	return webx.NewQuotaExceeded("quota exceeded for " + key)
}

func (s *Service) nearLimit(ctx context.Context, workspaceID, key string, now time.Time) {
	if s.hooks.OnNearLimit == nil {
		return
	}
	st, err := s.Check(ctx, workspaceID, key, now)
	if err != nil {
		slog.Warn("quota near-limit check failed", "workspace", workspaceID, "key", key, "err", err)
		return
	}
	// Capacity includes granted credits (limit + granted), matching the
	// admission check; the hook receives that effective capacity.
	if st.Limit < 0 {
		return
	}
	capacity := st.Limit + st.Granted
	if capacity <= 0 {
		return
	}
	if float64(st.Used) >= float64(capacity)*0.8 {
		if err := s.hooks.OnNearLimit(ctx, workspaceID, key, st.Used, capacity); err != nil {
			slog.Warn("quota OnNearLimit hook failed", "workspace", workspaceID, "key", key, "err", err)
		}
	}
}
