package quota

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/haozing/ploykit/platform/webx"
)

const GrantCycleMonthly = "monthly"

// GrantIssue describes one periodic grant row materialized by
// RefreshPeriodicGrants.
type GrantIssued struct {
	WorkspaceID string
	Key         string
	Reason      string

	RefID  string
	Amount int
	Period string
}

// GrantPeriodic registers a recurring monthly grant template: the row is
// granted immediately for Period(now) and copied into each later period by
// RefreshPeriodicGrants. Idempotent on the lot natural key
// (workspace, key, reason, refID) — the dedup key does not include period, so
// re-registering with the same refID in a later period is a no-op. Use
// RetirePeriodicGrant to stop an old template before replacing it with a new
// refID.
func (s *Service) GrantPeriodic(ctx context.Context, workspaceID, key, reason, refID string, amount int, cycle string, now time.Time) (bool, error) {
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
		return false, webx.NewValidation("refID required: GrantPeriodic is idempotent on (workspace,key,reason,ref)")
	}
	if cycle != GrantCycleMonthly {
		return false, webx.NewValidation("unsupported grant cycle " + cycle + ": only 'monthly' is supported")
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO quota_grant (workspace_id, period, counter_key, amount, reason, ref_id, period_cycle)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT DO NOTHING`,
		workspaceID, Period(now), key, amount, reason, refID, cycle)
	if err != nil {
		return false, err
	}
	unlocked := tag.RowsAffected() > 0
	if unlocked && s.hooks.OnGrant != nil {
		if err := s.hooks.OnGrant(ctx, workspaceID, key, reason, refID, amount); err != nil {
			slog.Warn("quota OnGrant hook failed", "workspace", workspaceID, "key", key, "err", err)
		}
	}
	return unlocked, nil
}

// RefreshPeriodicGrants materializes this period's grants from every
// monthly template created in an EARLIER period (t.period < period; a template
// registered for a future month must not be copied early). Materialized rows
// are plain grants (period_cycle NULL) so they are not scanned again.
//
// It fires OnGrant for each newly issued row after the statement completes
// (same observational contract as Grant/GrantPeriodic). Rows skipped by a
// unique-key collision (e.g. an unrelated grant already using the same
// synthetic ref_id) are logged as a warning — the conflict cannot be
// distinguished from an already-issued row at the SQL level.
func (s *Service) RefreshPeriodicGrants(ctx context.Context, now time.Time) ([]GrantIssued, error) {
	period := Period(now)
	var eligible int
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM quota_grant
		WHERE period_cycle = $1 AND period < $2`, GrantCycleMonthly, period).Scan(&eligible); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		INSERT INTO quota_grant (workspace_id, period, counter_key, amount, reason, ref_id)
		SELECT t.workspace_id, $1, t.counter_key, t.amount, t.reason, t.ref_id || '#' || $1
		FROM quota_grant t
		WHERE t.period_cycle = $2 AND t.period < $1
		ON CONFLICT DO NOTHING
		RETURNING workspace_id, counter_key, reason, ref_id, amount`,
		period, GrantCycleMonthly)
	if err != nil {
		return nil, err
	}
	out := []GrantIssued{}
	for rows.Next() {
		var g GrantIssued
		if err := rows.Scan(&g.WorkspaceID, &g.Key, &g.Reason, &g.RefID, &g.Amount); err != nil {
			rows.Close()
			return nil, err
		}
		g.Period = period
		out = append(out, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if eligible > len(out) {
		slog.Warn("quota periodic grant refresh skipped rows (already issued or ref_id collision)",
			"period", period, "eligible_templates", eligible, "issued", len(out))
	}
	if s.hooks.OnGrant != nil {
		for _, g := range out {
			if err := s.hooks.OnGrant(ctx, g.WorkspaceID, g.Key, g.Reason, g.RefID, g.Amount); err != nil {
				slog.Warn("quota OnGrant hook failed", "workspace", g.WorkspaceID, "key", g.Key, "err", err)
			}
		}
	}
	return out, nil
}

// RetirePeriodicGrant stops future cycles for the periodic template
// identified by (workspace, key, reason, refID) by clearing its period_cycle.
// The template row remains as a historical grant. Returns true when a
// template was retired.
func (s *Service) RetirePeriodicGrant(ctx context.Context, workspaceID, key, reason, refID string) (bool, error) {
	if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(key) == "" ||
		strings.TrimSpace(reason) == "" || strings.TrimSpace(refID) == "" {
		return false, webx.NewValidation("workspace_id, key, reason and ref_id are required")
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE quota_grant SET period_cycle = NULL
		WHERE workspace_id = $1 AND counter_key = $2 AND reason = $3 AND ref_id = $4
		  AND period_cycle IS NOT NULL`,
		workspaceID, key, reason, refID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}
