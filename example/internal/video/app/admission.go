package videoapp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"
)

// Product-side admission primitives (ADR 0021 §4, example-first):
//
//   - video_render_lease: DB concurrency leases, unique per (workspace, kind,
//     lease_key), counted under a per-workspace transaction advisory lock so
//     multiple service instances share one limit. Expired rows are reclaimed
//     lazily when the next lease is acquired and periodically by the render
//     reconciler. No in-process semaphore.
//   - video_budget_usage: rolling 24h budget rows (one per admitted render),
//     summed over the explicit half-open UTC window (now-24h, now]. Failed or
//     cancelled renders mark released_at so they stop consuming budget.
//
// Both are written in the same transaction as combined quota admission and
// the video_render row, so a rejected submission consumes nothing.
const (
	// LeaseKindRender is the lease kind for active video renders.
	LeaseKindRender = "video_render"
	// BudgetKindRender24h is the rolling 24h render budget kind.
	BudgetKindRender24h = "video_renders_24h"
)

// AdmissionLimits holds one tier's concurrency and rolling-budget limits.
// Non-positive values mean unlimited (0 disables the cap / budget check).
type AdmissionLimits struct {
	// MaxConcurrent caps active (non-expired) leases per workspace.
	MaxConcurrent int
	// Budget24h caps admitted renders in the trailing 24h window.
	Budget24h int64
}

// AdmissionPolicy configures the example product's free/paid admission
// limits. Free/paid selection is by the workspace's plan code: PaidPlanCodes
// overrides the classification; otherwise any plan except ""/"free" is paid.
type AdmissionPolicy struct {
	Free          AdmissionLimits
	Paid          AdmissionLimits
	LeaseTTL      time.Duration
	Window        time.Duration
	PaidPlanCodes map[string]bool
}

// DefaultAdmissionPolicy returns sensible defaults for the example product:
// free workspaces may run 1 render at a time and 5 per rolling 24h; paid
// workspaces may run 4 concurrently and 100 per rolling 24h.
func DefaultAdmissionPolicy() AdmissionPolicy {
	return AdmissionPolicy{
		Free:     AdmissionLimits{MaxConcurrent: 1, Budget24h: 5},
		Paid:     AdmissionLimits{MaxConcurrent: 4, Budget24h: 100},
		LeaseTTL: 2 * time.Hour,
		Window:   24 * time.Hour,
	}
}

func (p AdmissionPolicy) normalized() AdmissionPolicy {
	if p.LeaseTTL <= 0 {
		p.LeaseTTL = 2 * time.Hour
	}
	if p.Window <= 0 {
		p.Window = 24 * time.Hour
	}
	return p
}

func (p AdmissionPolicy) window() time.Duration {
	if p.Window > 0 {
		return p.Window
	}
	return 24 * time.Hour
}

func (p AdmissionPolicy) leaseTTL() time.Duration {
	if p.LeaseTTL > 0 {
		return p.LeaseTTL
	}
	return 2 * time.Hour
}

func (p AdmissionPolicy) isPaidPlan(code string) bool {
	code = strings.TrimSpace(code)
	if len(p.PaidPlanCodes) > 0 {
		return p.PaidPlanCodes[code]
	}
	return code != "" && code != "free"
}

func (p AdmissionPolicy) limitsFor(paid bool) AdmissionLimits {
	if paid {
		return p.Paid
	}
	return p.Free
}

// SetAdmissionPolicy overrides the product admission limits (feature wiring /
// tests). LeaseTTL and Window fall back to defaults when non-positive.
func (s *ProjectService) SetAdmissionPolicy(p AdmissionPolicy) {
	s.admission = p.normalized()
}

func concurrencyLimitError(limit int, retry time.Duration) *webx.Error {
	e := webx.NewRateLimitedRetry(
		fmt.Sprintf("workspace active render limit reached (%d concurrent); retry after %s", limit, retry.Round(time.Second)),
		retry)
	e.Code = "E_VIDEO_CONCURRENCY_LIMIT"
	return e
}

func budgetExceededError(limit int64, retry time.Duration) *webx.Error {
	e := webx.NewRateLimitedRetry(
		fmt.Sprintf("24h render budget exhausted (limit %d); retry after %s", limit, retry.Round(time.Second)),
		retry)
	e.Code = "E_VIDEO_BUDGET_EXCEEDED"
	return e
}

func budgetRetryAfter(oldest *time.Time, now time.Time, window time.Duration) time.Duration {
	if oldest == nil {
		return time.Second
	}
	d := oldest.Add(window).Sub(now)
	if d <= 0 {
		d = time.Second
	}
	if d > window {
		d = window
	}
	return d
}

// admissionPlanCode resolves the workspace plan code for free/paid policy
// selection. Plan lookup failures degrade to free (the stricter tier) rather
// than granting paid limits on a transient error.
func (s *ProjectService) admissionPlanCode(ctx context.Context, wsID string) string {
	if s.ports.Quota == nil {
		return "free"
	}
	code, err := s.ports.Quota.PlanCode(ctx, wsID)
	if err != nil {
		if s.log != nil {
			s.log.Warn("video admission: plan code lookup failed; using free limits", "workspace_id", wsID, "err", err)
		}
		return "free"
	}
	if strings.TrimSpace(code) == "" {
		return "free"
	}
	return code
}

// precheckAdmission is the cheap, read-only fast-reject step of the admission
// order (validate -> precheck -> single-tx combined admission + lease +
// budget + render row). It never writes; the transaction is authoritative.
func (s *ProjectService) precheckAdmission(ctx context.Context, wsID string, now time.Time, limits AdmissionLimits) error {
	if s.pool != nil && limits.Budget24h > 0 {
		if err := s.precheckBudget(ctx, wsID, now, limits.Budget24h); err != nil {
			return err
		}
	}
	if s.ports.Quota == nil {
		return nil
	}
	st, err := s.ports.Quota.Remaining(ctx, wsID, QuotaKey, now)
	if err != nil {
		// Read-only precheck failure is not authoritative; the transaction
		// will surface a real error if quota is truly unavailable.
		if s.log != nil {
			s.log.Warn("video admission precheck: quota remaining failed", "workspace_id", wsID, "err", err)
		}
		return nil
	}
	planOK := st.Unlimited || st.Available > 0 || st.Mode == quota.LimitModeSoft
	if planOK {
		return nil
	}
	bal, berr := s.ports.Quota.CreditBalance(ctx, wsID, QuotaKey, now)
	if berr != nil {
		if s.log != nil {
			s.log.Warn("video admission precheck: wallet balance failed", "workspace_id", wsID, "err", berr)
		}
		return nil
	}
	if bal.Available > 0 {
		return nil
	}
	return webx.NewQuotaExceeded(fmt.Sprintf(
		"quota exceeded for %s: plan available %d, wallet available %d, want 1",
		QuotaKey, st.Available, bal.Available))
}

func (s *ProjectService) precheckBudget(ctx context.Context, wsID string, now time.Time, limit int64) error {
	window := s.admission.window()
	cutoff := now.Add(-window)
	used, oldest, err := queryBudgetWindow(ctx, s.pool, wsID, cutoff)
	if err != nil {
		if s.log != nil {
			s.log.Warn("video admission precheck: budget window failed", "workspace_id", wsID, "err", err)
		}
		return nil
	}
	if used < limit {
		return nil
	}
	return budgetExceededError(limit, budgetRetryAfter(oldest, now, window))
}

type budgetQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func queryBudgetWindow(ctx context.Context, q budgetQuerier, wsID string, cutoff time.Time) (int64, *time.Time, error) {
	var used int64
	var oldest *time.Time
	err := q.QueryRow(ctx, `
		SELECT COALESCE(sum(units), 0), min(occurred_at)
		FROM video_budget_usage
		WHERE workspace_id = $1 AND kind = $2 AND released_at IS NULL AND occurred_at > $3`,
		wsID, BudgetKindRender24h, cutoff).Scan(&used, &oldest)
	return used, oldest, err
}

func (s *ProjectService) consumeBudgetTx(ctx context.Context, tx pgx.Tx, wsID, refKey string, now time.Time, limit int64) error {
	window := s.admission.window()
	used, oldest, err := queryBudgetWindow(ctx, tx, wsID, now.Add(-window))
	if err != nil {
		return err
	}
	if used >= limit {
		return budgetExceededError(limit, budgetRetryAfter(oldest, now, window))
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO video_budget_usage (id, workspace_id, kind, ref_key, units, occurred_at)
		VALUES ($1, $2, $3, $4, 1, $5)`,
		ids.NewV7().String(), wsID, BudgetKindRender24h, refKey, now)
	return err
}

// acquireRenderSlotTx enforces the workspace concurrency limit and rolling
// 24h budget and records both inside the caller's transaction. The
// per-workspace advisory lock serializes lease count+insert and budget
// deduction across multiple service instances; expired leases are reclaimed
// lazily before counting (crash recovery).
func (s *ProjectService) acquireRenderSlotTx(ctx context.Context, tx pgx.Tx, wsID, renderID string, now time.Time, limits AdmissionLimits) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		"video_admission:"+wsID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM video_render_lease
		WHERE workspace_id = $1 AND kind = $2 AND expires_at <= $3`,
		wsID, LeaseKindRender, now); err != nil {
		return err
	}
	if limits.MaxConcurrent > 0 {
		var active int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM video_render_lease
			WHERE workspace_id = $1 AND kind = $2`,
			wsID, LeaseKindRender).Scan(&active); err != nil {
			return err
		}
		if active >= limits.MaxConcurrent {
			var next *time.Time
			if err := tx.QueryRow(ctx, `
				SELECT min(expires_at) FROM video_render_lease
				WHERE workspace_id = $1 AND kind = $2`,
				wsID, LeaseKindRender).Scan(&next); err != nil {
				return err
			}
			retry := time.Second
			if next != nil {
				if d := next.Sub(now); d > 0 {
					retry = d
				}
			}
			return concurrencyLimitError(limits.MaxConcurrent, retry)
		}
	}
	if limits.Budget24h > 0 {
		if err := s.consumeBudgetTx(ctx, tx, wsID, renderID, now, limits.Budget24h); err != nil {
			return err
		}
	}
	ttl := s.admission.leaseTTL()
	_, err := tx.Exec(ctx, `
		INSERT INTO video_render_lease (id, workspace_id, kind, lease_key, expires_at, created_at, ttl_seconds)
		VALUES ($1, $2, $3, $4, $5, $5, $6)`,
		ids.NewV7().String(), wsID, LeaseKindRender, renderID, now.Add(ttl), ttl.Seconds())
	return err
}

// ReclaimExpiredLeases removes abandoned leases past their expiry (crash
// recovery). Lease acquisition already reclaims lazily; this is exposed for
// periodic cleanup and tests.
func (s *ProjectService) ReclaimExpiredLeases(ctx context.Context, now time.Time) (int64, error) {
	if s.pool == nil {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM video_render_lease WHERE expires_at <= $1`, now.UTC())
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
