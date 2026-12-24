package quota

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/platform/webx"
)

type Service struct {
	pool  *pgxpool.Pool
	hooks QuotaHooks
}

func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// WithHooks installs the observational hooks (see QuotaHooks). Call it during
// composition/boot only: it writes s.hooks without synchronization and is not
// safe to call concurrently with request handling.
func (s *Service) WithHooks(h QuotaHooks) *Service {
	s.hooks = h
	return s
}

// Period returns the UTC monthly period key (YYYY-MM) for now.
func Period(now time.Time) string { return now.UTC().Format("2006-01") }

// validPeriod reports whether period is a well-formed YYYY-MM monthly key.
func validPeriod(period string) bool {
	if len(period) != 7 || period[4] != '-' {
		return false
	}
	for _, i := range []int{0, 1, 2, 3, 5, 6} {
		if period[i] < '0' || period[i] > '9' {
			return false
		}
	}
	m := int(period[5]-'0')*10 + int(period[6]-'0')
	return m >= 1 && m <= 12
}

type Limits map[string]int64

func isQuotaDimKey(k string) bool {
	if strings.HasPrefix(k, "price_") || strings.HasPrefix(k, "metered_") {
		return false
	}
	return k != "trial_days" && k != "limit_mode"
}

const (
	LimitModeSoft = "soft"
	LimitModeHard = "hard"
)

func parseLimits(raw []byte) (Limits, string, error) {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, "", err
	}
	mode := LimitModeHard
	if m, ok := all["limit_mode"]; ok {
		var s string
		if err := json.Unmarshal(m, &s); err == nil && s == LimitModeSoft {
			mode = LimitModeSoft
		}
	}
	l := make(Limits, len(all))
	for k, v := range all {
		if !isQuotaDimKey(k) {
			continue
		}
		var n int64
		if err := json.Unmarshal(v, &n); err != nil {
			return nil, "", err
		}
		l[k] = n
	}
	return l, mode, nil
}

func quotaDims(l Limits) Limits {
	out := make(Limits, len(l))
	for k, v := range l {
		if isQuotaDimKey(k) {
			out[k] = v
		}
	}
	return out
}

func (s *Service) LimitsFor(ctx context.Context, workspaceID string) (Limits, string, error) {
	l, code, _, err := planLimitsFor(ctx, s.pool, workspaceID)
	return l, code, err
}

// LimitsAndModeFor returns the workspace plan's quota dimensions, plan code,
// and limit enforcement mode ("hard" or "soft") from one plan lookup.
func (s *Service) LimitsAndModeFor(ctx context.Context, workspaceID string) (Limits, string, string, error) {
	return planLimitsFor(ctx, s.pool, workspaceID)
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func planLimitsFor(ctx context.Context, q rowQuerier, workspaceID string) (Limits, string, string, error) {
	var raw []byte
	var code string
	err := q.QueryRow(ctx,
		`SELECT p.limits, p.code FROM plan p JOIN workspace w ON w.plan_code = p.code WHERE w.id = $1`,
		workspaceID).Scan(&raw, &code)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// The workspace (or its plan join) does not exist; returning a
			// fake "free" plan with empty limits would both mask the missing
			// workspace and silently deny every dimension.
			return nil, "", "", webx.NewNotFound("workspace plan not found: " + workspaceID)
		}
		return nil, "", "", err
	}
	l, mode, err := parseLimits(raw)
	if err != nil {
		return nil, "", "", err
	}
	return l, code, mode, nil
}

func (s *Service) Usage(ctx context.Context, workspaceID, key, period string) (int64, int64, error) {
	used, granted, _, err := s.usageOf(ctx, workspaceID, key, period)
	return used, granted, err
}

func (s *Service) usageOf(ctx context.Context, workspaceID, key, period string) (used, granted, reserved int64, err error) {
	err = s.pool.QueryRow(ctx,
		`SELECT COALESCE((SELECT used FROM quota_counter WHERE workspace_id=$1 AND period=$2 AND counter_key=$3), 0),
		        COALESCE((SELECT sum(amount) FROM quota_grant WHERE workspace_id=$1 AND period=$2 AND counter_key=$3), 0),
		        COALESCE((SELECT reserved FROM quota_counter WHERE workspace_id=$1 AND period=$2 AND counter_key=$3), 0)`,
		workspaceID, period, key).Scan(&used, &granted, &reserved)
	return used, granted, reserved, err
}

type Status struct {
	Key     string `json:"key"`
	Limit   int64  `json:"limit"`
	Used    int64  `json:"used"`
	Granted int64  `json:"granted"`

	Reserved int64 `json:"reserved"`

	// Available is the remaining capacity for new work: max(0, Limit +
	// Granted - Used - Reserved) for finite limits. It is always 0 when
	// Unlimited is true — callers must check Unlimited instead of treating 0
	// as "nothing left".
	Available int64 `json:"available"`
	// Unlimited reports Limit < 0 ("no cap").
	Unlimited bool `json:"unlimited"`
	// Mode is the plan's limit enforcement mode: "hard" (default) or "soft".
	Mode string `json:"mode"`
	// OverLimit reports whether actual usage has reached or crossed capacity
	// under Mode. Finite hard mode: Used >= Limit+Granted (capacity filled or
	// exceeded). Finite soft mode: Used > Limit+Granted (usage actually went
	// past capacity). Unlimited quotas are never over limit. OverLimit ignores
	// Reserved; Exceeded() keeps its legacy semantics and is not redefined to
	// carry this projection.
	OverLimit bool `json:"over_limit"`
	// Exhausted reports whether the quota can no longer accept new work:
	// finite hard mode with Used+Reserved >= Limit+Granted. Soft mode and
	// unlimited quotas are always false (soft admits over-limit usage;
	// unlimited has no cap).
	Exhausted bool `json:"exhausted"`
	// ResetsAt is the start of the next UTC monthly period (when counters and
	// monthly grants roll over) for finite quotas; nil for unlimited quotas.
	ResetsAt *time.Time `json:"resets_at,omitempty"`

	Reservations []ReservationBrief `json:"reservations,omitempty"`
	Period       string             `json:"period"`
}

// Exceeded keeps the legacy compatibility predicate: a finite limit whose
// Used has reached Limit+Granted. It deliberately ignores Reserved, Mode and
// the new projection fields; existing tests pin this exact behavior. Use
// Exhausted (new work admission) or Available (remaining capacity) for the
// richer projection.
func (st Status) Exceeded() bool {
	return st.Limit >= 0 && st.Used >= st.Limit+st.Granted
}

// Project fills the derived availability projection fields on st from the
// plan limit mode and now. It is idempotent and safe to call on a Status that
// only carries the base fields (Key/Limit/Used/Granted/Reserved/Period).
func (st *Status) Project(mode string, now time.Time) {
	if mode != LimitModeSoft {
		mode = LimitModeHard
	}
	st.Mode = mode
	st.Unlimited = st.Limit < 0
	st.OverLimit = false
	st.Exhausted = false
	st.Available = 0
	st.ResetsAt = nil

	if st.Unlimited {
		return
	}
	capacity := st.Limit + st.Granted
	if mode == LimitModeSoft {
		// Soft mode allows overrun; "over limit" means actual usage went past
		// capacity (reaching capacity exactly is not overrun).
		st.OverLimit = st.Used > capacity
	} else {
		// Hard mode rejects usage at capacity, so reaching capacity counts as
		// over limit.
		st.OverLimit = st.Used >= capacity
		if st.Used+st.Reserved >= capacity {
			st.Exhausted = true
		}
	}
	if avail := capacity - st.Used - st.Reserved; avail > 0 {
		st.Available = avail
	}
	st.ResetsAt = nextPeriodStart(now)
}

// nextPeriodStart returns the start of the next UTC monthly period for now.
func nextPeriodStart(now time.Time) *time.Time {
	if now.IsZero() {
		return nil
	}
	u := now.UTC()
	t := time.Date(u.Year(), u.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	return &t
}

func (s *Service) Check(ctx context.Context, workspaceID, key string, now time.Time) (Status, error) {
	limits, _, mode, err := planLimitsFor(ctx, s.pool, workspaceID)
	if err != nil {
		return Status{}, err
	}
	period := Period(now)
	used, granted, reserved, err := s.usageOf(ctx, workspaceID, key, period)
	if err != nil {
		return Status{}, err
	}
	st := Status{Key: key, Limit: limits[key], Used: used, Granted: granted, Reserved: reserved, Period: period}
	st.Project(mode, now)
	return st, nil
}

// Remaining returns the current read-only quota projection for key (ADR 0021
// §1; the ROADMAP QuotaPort trigger). It never reserves or consumes capacity
// and is a convenience wrapper around Check.
func (s *Service) Remaining(ctx context.Context, workspaceID, key string, now time.Time) (Status, error) {
	return s.Check(ctx, workspaceID, key, now)
}

// Statuses returns projected Status values for every key in keys using one
// plan lookup and one aggregated counter/grant query (no per-key N+1 and a
// consistent snapshot across dimensions). It returns the workspace plan code
// as well. Missing keys keep their plan limit (0) and zero usage.
func (s *Service) Statuses(ctx context.Context, workspaceID string, keys []string, now time.Time) (map[string]Status, string, error) {
	limits, planCode, mode, err := planLimitsFor(ctx, s.pool, workspaceID)
	if err != nil {
		return nil, "", err
	}
	out := make(map[string]Status, len(keys))
	if len(keys) == 0 {
		return out, planCode, nil
	}
	period := Period(now)
	rows, err := s.pool.Query(ctx, `
		WITH ks AS (SELECT unnest($3::text[]) AS k),
		grants AS (
			SELECT counter_key, sum(amount) AS granted
			FROM quota_grant
			WHERE workspace_id = $1 AND period = $2 AND counter_key = ANY($3::text[])
			GROUP BY counter_key
		)
		SELECT ks.k, COALESCE(c.used, 0), COALESCE(g.granted, 0), COALESCE(c.reserved, 0)
		FROM ks
		LEFT JOIN quota_counter c
		  ON c.workspace_id = $1 AND c.period = $2 AND c.counter_key = ks.k
		LEFT JOIN grants g ON g.counter_key = ks.k`, workspaceID, period, keys)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var used, granted, reserved int64
		if err := rows.Scan(&key, &used, &granted, &reserved); err != nil {
			return nil, "", err
		}
		st := Status{
			Key: key, Limit: limits[key], Used: used, Granted: granted,
			Reserved: reserved, Period: period,
		}
		st.Project(mode, now)
		out[key] = st
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	return out, planCode, nil
}

// Release subtracts n from the current period's used counter.
//
// Deprecated: Release binds Period(now), so a release after a month boundary
// decrements the wrong month (or matches no row) and can erase another
// task's current-period usage. Use ReleasePeriod or ReleaseTx with the
// consumption-time period instead.
func (s *Service) Release(ctx context.Context, workspaceID, key string, n int64, now time.Time) error {
	return s.ReleasePeriod(ctx, workspaceID, key, n, Period(now))
}

// grantSQL is the idempotent credit insert shared by Grant and GrantTx.
// Idempotency key is the uq_quota_grant_dedup unique index on
// (workspace_id, counter_key, reason, ref_id); ON CONFLICT DO NOTHING keeps
// replays silent.
const grantSQL = `
	INSERT INTO quota_grant (workspace_id, period, counter_key, amount, reason, ref_id)
	VALUES ($1, $2, $3, $4, $5, $6)
	ON CONFLICT DO NOTHING`

func grantOnce(ctx context.Context, db execer, workspaceID, key, reason, refID string, amount int, now time.Time) (bool, error) {
	if strings.TrimSpace(workspaceID) == "" {
		return false, webx.NewValidation("workspace_id is required")
	}
	if strings.TrimSpace(key) == "" {
		return false, webx.NewValidation("quota key is required")
	}
	if strings.TrimSpace(reason) == "" {
		return false, webx.NewValidation("grant reason is required")
	}
	if amount <= 0 {
		return false, webx.NewValidation("grant amount must be > 0")
	}
	if strings.TrimSpace(refID) == "" {
		return false, webx.NewValidation("refID required: Grant is idempotent on (workspace,key,reason,ref)")
	}
	tag, err := db.Exec(ctx, grantSQL, workspaceID, Period(now), key, amount, reason, refID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (s *Service) Grant(ctx context.Context, workspaceID, key, reason, refID string, amount int, now time.Time) (bool, error) {
	unlocked, err := grantOnce(ctx, s.pool, workspaceID, key, reason, refID, amount, now)
	if err != nil {
		return false, err
	}

	if unlocked && s.hooks.OnGrant != nil {
		if err := s.hooks.OnGrant(ctx, workspaceID, key, reason, refID, amount); err != nil {
			slog.Warn("quota OnGrant hook failed", "workspace", workspaceID, "key", key, "err", err)
		}
	}
	return unlocked, nil
}

// GrantTx runs the same idempotent insert as Grant on the CALLER's
// transaction (ADR 0016: provisioning grants credits inside the same
// transaction that inserts the personal workspace). It deliberately does NOT
// fire the OnGrant hook — hook timing inside a foreign transaction is not
// definable: the caller may still roll the grant back, and a hook side-fired
// here would have observed a grant that never committed. Callers that need
// the hook side-effect must fire it themselves after their transaction
// commits.
//
// Reserved key prefixes (2026-11-13 audit §3.6): the billing domain owns any
// key starting with "price_" or "metered_" (its plan-sync writes them; see
// isQuotaDimKey). Product-defined credit keys MUST NOT use these prefixes —
// a collision makes the billing plan sync overwrite the product's grants
// with plan-derived amounts. Same rule for Grant/GrantPeriodic/grantOnce.
func (s *Service) GrantTx(ctx context.Context, tx pgx.Tx, workspaceID, key, reason, refID string, amount int, now time.Time) (bool, error) {
	return grantOnce(ctx, tx, workspaceID, key, reason, refID, amount, now)
}
