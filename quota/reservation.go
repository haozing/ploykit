package quota

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/webx"
)

const (
	// CodeQuotaExhausted is kept for source compatibility; quota exhaustion
	// now uses the unified 402 E_QUOTA_EXCEEDED (webx.NewQuotaExceeded) on
	// every admission path (Reserve and Consume).
	CodeQuotaExhausted = "E_QUOTA_EXHAUSTED"

	// CodeQuotaUnavailable is the 503 returned when a fail-closed Reserve
	// cannot reach the quota store.
	CodeQuotaUnavailable = "E_QUOTA_UNAVAILABLE"
)

const (
	ReservationReserved = "reserved"
	ReservationSettled  = "settled"
	ReservationReleased = "released"
	ReservationExpired  = "expired"
)

const ReservationTTL = 24 * time.Hour

// ReserveOpts tunes Reserve behavior.
type ReserveOpts struct {
	// FailOpen admits the caller without a reservation when the quota store
	// is unavailable (ReserveResult{Degraded:true}, empty ReservationID).
	FailOpen bool
	// TTL overrides ReservationTTL (default 24h) for this hold.
	TTL time.Duration
}

// ReserveResult is the outcome of Reserve. Replay means the idempotency key
// matched an active reservation of the same amount. Degraded means FailOpen
// admitted without creating a reservation (no ReservationID; do not Settle).
type ReserveResult struct {
	ReservationID string

	Replay bool

	Degraded bool
}

// SettleResult is the outcome of Settle: Actual is the settled amount and
// Replay indicates the same idempotency key was already applied.
type SettleResult struct {
	Actual int64

	Replay bool
}

// ReleaseResult is the outcome of ReleaseReservation: Released is the amount
// released now (clamped to the outstanding hold), Remaining the outstanding
// hold after the call, Replay whether the idempotency key was already applied.
type ReleaseResult struct {
	Released int64

	Remaining int64

	Replay bool
}

// Reservation is one two-phase quota hold row.
type Reservation struct {
	ID             string     `json:"id"`
	WorkspaceID    string     `json:"workspace_id"`
	QuotaKey       string     `json:"quota_key"`
	PeriodKey      string     `json:"period_key"`
	Amount         int64      `json:"amount"`
	SettledAmount  int64      `json:"settled_amount"`
	ReleasedAmount int64      `json:"released_amount"`
	Status         string     `json:"status"`
	ExpiresAt      time.Time  `json:"expires_at"`
	CreatedAt      time.Time  `json:"created_at"`
	SettledAt      *time.Time `json:"settled_at,omitempty"`
	ReleasedAt     *time.Time `json:"released_at,omitempty"`
}

func (r Reservation) Outstanding() int64 { return r.Amount - r.ReleasedAmount }

// ReservationBrief is the compact reservation view embedded in GET /api/usage.
type ReservationBrief struct {
	ID        string    `json:"id"`
	Amount    int64     `json:"amount"`
	Status    string    `json:"status"`
	ExpiresAt time.Time `json:"expires_at"`
}

func errQuotaExhausted(key string, avail, want int64) *webx.Error {
	// Unified quota exhaustion semantics: 402 E_QUOTA_EXCEEDED on both
	// Reserve and Consume (a retryable-looking 429 made clients retry an
	// exhausted quota indefinitely).
	return webx.NewQuotaExceeded(
		fmt.Sprintf("quota exhausted for %s: available %d, want %d", key, avail, want))
}

func errQuotaUnavailable() *webx.Error {
	return webx.NewError(503, CodeQuotaUnavailable, "quota store unavailable, reserve failed closed")
}

// Reserve holds amount capacity for (workspaceID, key) in the current monthly
// period. It rejects with 402 E_QUOTA_EXCEEDED when hard-mode capacity (limit
// + grants) cannot cover the hold. Idempotent on idemKey while the reservation
// is still reserved with the same amount; a terminal or expired reservation
// conflicts (409). With opts.FailOpen a storage outage degrades to
// ReserveResult{Degraded: true} and an empty ReservationID (which must not be
// passed to Settle). OnExhausted fires after the transaction rolls back.
func (s *Service) Reserve(ctx context.Context, workspaceID, key string, amount int64, idemKey string, opts ReserveOpts) (ReserveResult, error) {
	if amount <= 0 {
		return ReserveResult{}, webx.NewValidation("reserve amount must be > 0")
	}
	if idemKey == "" {
		return ReserveResult{}, webx.NewValidation("reserve idempotency key required")
	}

	id, err := reservationIDByIdemKey(ctx, s.pool, workspaceID, key, idemKey, amount, time.Now().UTC())
	if err == nil {
		return ReserveResult{ReservationID: id, Replay: true}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		var we *webx.Error
		if errors.As(err, &we) {
			return ReserveResult{}, err
		}
		return s.reserveFailure(workspaceID, key, opts, err)
	}

	res, err := s.reserveTx(ctx, workspaceID, key, amount, idemKey, opts)
	if err != nil {
		return s.reserveFailure(workspaceID, key, opts, err)
	}
	return res, nil
}

func (s *Service) reserveFailure(workspaceID, key string, opts ReserveOpts, err error) (ReserveResult, error) {
	var we *webx.Error
	if errors.As(err, &we) {
		return ReserveResult{}, err
	}
	if opts.FailOpen {
		slog.Warn("quota reserve fail-open: storage unavailable, admitted without reservation",
			"workspace", workspaceID, "key", key, "err", err)
		return ReserveResult{Degraded: true}, nil
	}
	return ReserveResult{}, errQuotaUnavailable()
}

func reservationIDByIdemKey(ctx context.Context, q rowQuerier, workspaceID, key, idemKey string, amount int64, now time.Time) (string, error) {
	var id, status string
	var recordedAmount int64
	var expiresAt time.Time
	err := q.QueryRow(ctx, `
		SELECT id, amount, status, expires_at FROM quota_reservation
		WHERE workspace_id=$1 AND quota_key=$2 AND idempotency_key=$3`,
		workspaceID, key, idemKey).Scan(&id, &recordedAmount, &status, &expiresAt)
	if err != nil {
		return "", err
	}
	if recordedAmount != amount {
		return "", webx.NewConflict("reservation idempotency key was already used with a different amount")
	}
	if status != ReservationReserved {
		return "", webx.NewConflict("reservation idempotency key already reached terminal state: " + status)
	}
	if !expiresAt.After(now) {
		return "", webx.NewConflict("reservation expired; reserve a new reservation")
	}
	return id, nil
}

func (s *Service) reserveTx(ctx context.Context, workspaceID, key string, amount int64, idemKey string, opts ReserveOpts) (ReserveResult, error) {
	now := time.Now().UTC()
	period := Period(now)
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = ReservationTTL
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ReserveResult{}, err
	}
	defer tx.Rollback(ctx)

	var used, reserved int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO quota_counter (workspace_id, period, counter_key, used, reserved, updated_at)
		VALUES ($1, $2, $3, 0, 0, now())
		ON CONFLICT (workspace_id, period, counter_key)
		DO UPDATE SET updated_at = now()
		RETURNING used, reserved`, workspaceID, period, key).Scan(&used, &reserved); err != nil {
		return ReserveResult{}, err
	}

	if id, err := reservationIDByIdemKey(ctx, tx, workspaceID, key, idemKey, amount, now); err == nil {
		return ReserveResult{ReservationID: id, Replay: true}, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		var we *webx.Error
		if errors.As(err, &we) {
			return ReserveResult{}, err
		}
		return ReserveResult{}, err
	}

	limits, _, mode, err := planLimitsFor(ctx, tx, workspaceID)
	if err != nil {
		return ReserveResult{}, err
	}
	limit := limits[key]
	if limit < 0 {
		limit = 1 << 62
	}
	var grants int64
	if err := tx.QueryRow(ctx,
		`SELECT COALESCE(sum(amount), 0) FROM quota_grant WHERE workspace_id=$1 AND period=$2 AND counter_key=$3`,
		workspaceID, period, key).Scan(&grants); err != nil {
		return ReserveResult{}, err
	}
	if mode != LimitModeSoft {
		if avail := limit + grants - used - reserved; avail < amount {
			// End the transaction (releasing the counter row lock and the pool
			// connection) BEFORE running the observational hook: hooks must
			// never fire inside an open transaction (ADR 0020 §4.3) and the
			// default notifyOwner hook issues its own pool queries.
			if rerr := tx.Rollback(ctx); rerr != nil && !errors.Is(rerr, pgx.ErrTxClosed) {
				return ReserveResult{}, rerr
			}
			if s.hooks.OnExhausted != nil {
				if herr := s.hooks.OnExhausted(ctx, workspaceID, key); herr != nil {
					slog.Warn("quota OnExhausted hook failed", "workspace", workspaceID, "key", key, "err", herr)
				}
			}
			return ReserveResult{}, errQuotaExhausted(key, avail, amount)
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE quota_counter SET reserved = reserved + $4, updated_at = now()
		WHERE workspace_id=$1 AND period=$2 AND counter_key=$3`,
		workspaceID, period, key, amount); err != nil {
		return ReserveResult{}, err
	}
	id := ids.NewV7().String()
	tag, err := tx.Exec(ctx, `
		INSERT INTO quota_reservation (id, workspace_id, quota_key, period_key, amount, idempotency_key, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, now() + make_interval(secs => $7))
		ON CONFLICT (workspace_id, quota_key, idempotency_key) DO NOTHING`,
		id, workspaceID, key, period, amount, idemKey, ttl.Seconds())
	if err != nil {
		return ReserveResult{}, err
	}
	if tag.RowsAffected() == 0 {
		existID, rerr := reservationIDByIdemKey(ctx, tx, workspaceID, key, idemKey, amount, now)
		if rerr != nil {
			return ReserveResult{}, rerr
		}
		return ReserveResult{ReservationID: existID, Replay: true}, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return ReserveResult{}, err
	}
	return ReserveResult{ReservationID: id}, nil
}

// Settle finalizes a reserved hold with the actual consumed amount. actual may
// be lower or higher than the outstanding hold; an overage above the hold is
// only admitted when the workspace is soft-mode or the extra capacity fits the
// hard limit + grants (otherwise 409). Settling is idempotent on idemKey;
// settling a released/expired reservation conflicts (409).
func (s *Service) Settle(ctx context.Context, reservationID string, actual int64, idemKey string) (SettleResult, error) {
	if actual < 0 {
		return SettleResult{}, webx.NewValidation("settle actual must be >= 0")
	}
	if idemKey == "" {
		return SettleResult{}, webx.NewValidation("settle idempotency key required")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SettleResult{}, err
	}
	defer tx.Rollback(ctx)

	var r Reservation
	var settleKey *string
	if err := tx.QueryRow(ctx, `
		SELECT id, workspace_id, quota_key, period_key, amount, settled_amount, released_amount, status, settle_idempotency_key
		FROM quota_reservation WHERE id = $1 FOR UPDATE`, reservationID).
		Scan(&r.ID, &r.WorkspaceID, &r.QuotaKey, &r.PeriodKey, &r.Amount, &r.SettledAmount,
			&r.ReleasedAmount, &r.Status, &settleKey); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SettleResult{}, webx.NewNotFound("reservation not found")
		}
		return SettleResult{}, err
	}

	switch r.Status {
	case ReservationSettled:
		if settleKey != nil && *settleKey == idemKey {
			return SettleResult{Actual: r.SettledAmount, Replay: true}, nil
		}
		return SettleResult{}, webx.NewConflict("reservation already settled")
	case ReservationReleased:
		return SettleResult{}, webx.NewConflict("reservation already released")
	case ReservationExpired:
		return SettleResult{}, webx.NewConflict("reservation expired, no capacity left to settle")
	}

	// Settling above the outstanding reservation consumes extra capacity.
	// Under hard mode that overage must still fit the plan limit + grants:
	// without this check a 1-unit reservation could be settled to an
	// arbitrary amount, bypassing hard admission. Soft mode keeps its
	// declared overrun semantics.
	if overage := actual - r.Outstanding(); overage > 0 {
		limits, _, mode, err := planLimitsFor(ctx, tx, r.WorkspaceID)
		if err != nil {
			return SettleResult{}, err
		}
		if limit := limits[r.QuotaKey]; limit >= 0 && mode != LimitModeSoft {
			var used, reserved int64
			err := tx.QueryRow(ctx, `
				SELECT used, reserved FROM quota_counter
				WHERE workspace_id = $1 AND period = $2 AND counter_key = $3
				FOR UPDATE`, r.WorkspaceID, r.PeriodKey, r.QuotaKey).Scan(&used, &reserved)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return SettleResult{}, err
			}
			var granted int64
			if err := tx.QueryRow(ctx, `
				SELECT COALESCE(sum(amount), 0) FROM quota_grant
				WHERE workspace_id = $1 AND period = $2 AND counter_key = $3`,
				r.WorkspaceID, r.PeriodKey, r.QuotaKey).Scan(&granted); err != nil {
				return SettleResult{}, err
			}
			newReserved := reserved - r.Outstanding()
			if newReserved < 0 {
				newReserved = 0
			}
			if used+actual+newReserved > limit+granted {
				return SettleResult{}, webx.NewError(409, webx.CodeConflict,
					"settle actual exceeds hard quota capacity; consume the overage first")
			}
		}
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO quota_counter (workspace_id, period, counter_key, used, reserved, updated_at)
		VALUES ($1, $2, $3, $4, 0, now())
		ON CONFLICT (workspace_id, period, counter_key)
		DO UPDATE SET used = quota_counter.used + $4,
		              reserved = GREATEST(0, quota_counter.reserved - $5),
		              updated_at = now()`,
		r.WorkspaceID, r.PeriodKey, r.QuotaKey, actual, r.Outstanding()); err != nil {
		return SettleResult{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE quota_reservation
		SET status = 'settled', settled_amount = $2, settle_idempotency_key = $3, settled_at = now()
		WHERE id = $1 AND status = 'reserved'`,
		reservationID, actual, idemKey); err != nil {
		return SettleResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SettleResult{}, err
	}
	return SettleResult{Actual: actual}, nil
}

// ReleaseReservation releases part (amount > 0) or all (amount <= 0) of an
// active reservation back to the period's capacity. Releases accumulate and
// are idempotent per idemKey; releasing past the outstanding hold clamps to
// it. A fully released reservation is terminal and cannot be settled.
func (s *Service) ReleaseReservation(ctx context.Context, reservationID string, amount int64, idemKey string) (ReleaseResult, error) {
	if idemKey == "" {
		return ReleaseResult{}, webx.NewValidation("release idempotency key required")
	}
	if amount < 0 {
		return ReleaseResult{}, webx.NewValidation("release amount must be >= 0")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ReleaseResult{}, err
	}
	defer tx.Rollback(ctx)

	var r Reservation
	var releaseKeys []string
	if err := tx.QueryRow(ctx, `
		SELECT id, workspace_id, quota_key, period_key, amount, settled_amount, released_amount, status, release_idempotency_keys
		FROM quota_reservation WHERE id = $1 FOR UPDATE`, reservationID).
		Scan(&r.ID, &r.WorkspaceID, &r.QuotaKey, &r.PeriodKey, &r.Amount, &r.SettledAmount,
			&r.ReleasedAmount, &r.Status, &releaseKeys); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ReleaseResult{}, webx.NewNotFound("reservation not found")
		}
		return ReleaseResult{}, err
	}

	if slices.Contains(releaseKeys, idemKey) {
		return ReleaseResult{Remaining: r.Outstanding(), Replay: true}, nil
	}
	if r.Status != ReservationReserved {
		return ReleaseResult{}, webx.NewConflict("reservation already " + r.Status)
	}

	amt := amount
	if amt <= 0 {
		amt = r.Outstanding()
	}
	if amt > r.Outstanding() {
		amt = r.Outstanding()
	}

	if _, err := tx.Exec(ctx, `
		UPDATE quota_counter SET reserved = GREATEST(0, reserved - $4), updated_at = now()
		WHERE workspace_id=$1 AND period=$2 AND counter_key=$3`,
		r.WorkspaceID, r.PeriodKey, r.QuotaKey, amt); err != nil {
		return ReleaseResult{}, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE quota_reservation
		SET released_amount = released_amount + $2,
		    release_idempotency_keys = array_append(release_idempotency_keys, $3),
		    status = CASE WHEN released_amount + $2 >= amount THEN 'released' ELSE status END,
		    released_at = CASE WHEN released_amount + $2 >= amount THEN now() ELSE released_at END
		WHERE id = $1 AND status = 'reserved'`,
		reservationID, amt, idemKey); err != nil {
		return ReleaseResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ReleaseResult{}, err
	}
	return ReleaseResult{Released: amt, Remaining: r.Outstanding() - amt}, nil
}

// ExpireDueReservations marks up to limit due reservations expired and returns
// their outstanding reserved capacity to the counters in one transaction.
// OnReservationExpired fires after commit, once per expired row.
func (s *Service) ExpireDueReservations(ctx context.Context, now time.Time, limit int) ([]Reservation, error) {
	if limit <= 0 {
		limit = 100
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		UPDATE quota_reservation SET status = 'expired'
		WHERE id IN (SELECT id FROM quota_reservation
		             WHERE status = 'reserved' AND expires_at <= $1
		             ORDER BY expires_at, id
		             LIMIT $2
		             FOR UPDATE SKIP LOCKED)
		RETURNING id, workspace_id, quota_key, period_key, amount, settled_amount, released_amount, status, expires_at, created_at`,
		now, limit)
	if err != nil {
		return nil, err
	}
	expired, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Reservation, error) {
		var r Reservation
		err := row.Scan(&r.ID, &r.WorkspaceID, &r.QuotaKey, &r.PeriodKey, &r.Amount,
			&r.SettledAmount, &r.ReleasedAmount, &r.Status, &r.ExpiresAt, &r.CreatedAt)
		return r, err
	})
	if err != nil {
		return nil, err
	}
	if len(expired) == 0 {
		return expired, tx.Commit(ctx)
	}

	ws := make([]string, len(expired))
	periods := make([]string, len(expired))
	keys := make([]string, len(expired))
	outstanding := make([]int64, len(expired))
	for i, r := range expired {
		ws[i], periods[i], keys[i], outstanding[i] = r.WorkspaceID, r.PeriodKey, r.QuotaKey, r.Outstanding()
	}
	if _, err := tx.Exec(ctx, `
		UPDATE quota_counter c
		SET reserved = GREATEST(0, c.reserved - v.outstanding), updated_at = now()
		FROM (SELECT t.ws, t.period, t.ckey, sum(t.outstanding) AS outstanding
		      FROM unnest($1::uuid[], $2::text[], $3::text[], $4::bigint[]) AS t(ws, period, ckey, outstanding)
		      GROUP BY t.ws, t.period, t.ckey) v
		WHERE c.workspace_id = v.ws AND c.period = v.period AND c.counter_key = v.ckey`,
		ws, periods, keys, outstanding); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	for _, r := range expired {
		if s.hooks.OnReservationExpired != nil {
			if herr := s.hooks.OnReservationExpired(ctx, r.ID, r.WorkspaceID, r.QuotaKey, r.Outstanding()); herr != nil {
				slog.Warn("quota OnReservationExpired hook failed", "reservation", r.ID, "err", herr)
			}
		}
	}
	return expired, nil
}

// ActiveReservations lists the still-reserved reservations for a workspace and
// period, grouped by quota key (feeds GET /api/usage's reservations detail).
func (s *Service) ActiveReservations(ctx context.Context, workspaceID, period string) (map[string][]ReservationBrief, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, quota_key, amount, expires_at FROM quota_reservation
		WHERE workspace_id=$1 AND period_key=$2 AND status='reserved'
		ORDER BY expires_at`, workspaceID, period)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]ReservationBrief{}
	for rows.Next() {
		var b ReservationBrief
		var key string
		if err := rows.Scan(&b.ID, &key, &b.Amount, &b.ExpiresAt); err != nil {
			return nil, err
		}
		b.Status = ReservationReserved
		out[key] = append(out[key], b)
	}
	return out, rows.Err()
}
