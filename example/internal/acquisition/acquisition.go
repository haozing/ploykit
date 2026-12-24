// Package acquisition implements the read-only acquisition funnel query for
// the example product's admin surface (ADR 0021 §5, plan Task 4.3).
//
// It lives in the product composition layer and asks the database directly
// with SQL over framework tables: user_attribution (migration 058),
// personal_access_token, analytics_event (event_type = 'mcp_tool_called'),
// and "order". It imports no ploykit business domain package, so it adds no
// lateral domain dependency (AGENTS.md).
//
// Definitions (also echoed in the API response's policy object):
//
//   - Window: rolling UTC window [end-days*24h, end), end = request time.
//   - Cohort: users whose first-touch row has first_seen_at in the window.
//     A user has at most one user_attribution row (user_id primary key), so
//     the cohort partitions cleanly by source/medium and totals are sums of
//     the per-source rows.
//   - Activity: PAT creation (personal_access_token.created_at), MCP tool
//     calls (analytics_event event_type='mcp_tool_called', any outcome;
//     payload is never selected or returned), and paid orders
//     ("order".paid_at) are counted only when they occur in the same window.
//   - Revenue: orders with status='paid' and paid_at in the window whose
//     purpose is subscription or credit_pack. metered_overage is excluded:
//     it settles postpaid usage for an already-acquired user rather than a
//     purchase decision attributable to the first touch. Amounts are grouped
//     by currency and reported in minor units (amount_minor).
package acquisition

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultDays is used when the days query parameter is omitted.
	DefaultDays = 30
	// MinDays and MaxDays bound the rolling window the endpoint accepts.
	MinDays = 1
	MaxDays = 365
)

// ErrInvalidDays is returned by ParseDays for malformed or out-of-range input.
var ErrInvalidDays = errors.New("days must be an integer between 1 and 365")

// ParseDays parses the optional "days" query parameter. Empty means
// DefaultDays; anything else must be an integer in [MinDays, MaxDays].
func ParseDays(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultDays, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < MinDays || n > MaxDays {
		return 0, ErrInvalidDays
	}
	return n, nil
}

// Window is the rolling UTC acquisition window [Start, End). Days is echoed
// in the response so consumers can tell which days value produced the range.
type Window struct {
	Days  int       `json:"days"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// NewWindow builds the rolling UTC window ending at now (truncated to the
// instant; no calendar-day alignment). Callers pass a validated days value.
func NewWindow(now time.Time, days int) Window {
	end := now.UTC()
	start := end.Add(-time.Duration(days) * 24 * time.Hour)
	return Window{Days: days, Start: start, End: end}
}

// RevenueRow is one currency's paid revenue for a source/medium row.
// AmountMinor is in minor units (cents for USD, etc.).
type RevenueRow struct {
	Currency    string `json:"currency"`
	AmountMinor int64  `json:"amount_minor"`
	PaidOrders  int64  `json:"paid_orders"`
}

// SourceRow is one first-touch source/medium funnel row.
type SourceRow struct {
	Source         string       `json:"source"`
	Medium         string       `json:"medium"`
	Registrations  int64        `json:"registrations"`
	PATUsers       int64        `json:"pat_users"`
	MCPActiveUsers int64        `json:"mcp_active_users"`
	PaidUsers      int64        `json:"paid_users"`
	Revenue        []RevenueRow `json:"revenue"`
}

// Totals sums the source rows. Because user_attribution is unique per user,
// each cohort user belongs to exactly one row, so paid_users and the other
// user counts are true distinct totals. Revenue is grouped by currency.
type Totals struct {
	Registrations  int64        `json:"registrations"`
	PATUsers       int64        `json:"pat_users"`
	MCPActiveUsers int64        `json:"mcp_active_users"`
	PaidUsers      int64        `json:"paid_users"`
	Revenue        []RevenueRow `json:"revenue"`
}

// Policy documents the funnel's counting rules in the response so an admin
// reading the numbers does not have to guess the window/cohort semantics.
type Policy struct {
	Timezone                string   `json:"timezone"`
	Cohort                  string   `json:"cohort"`
	ActivityWindow          string   `json:"activity_window"`
	RevenueIncludedPurposes []string `json:"revenue_included_purposes"`
	RevenueExcludedPurposes []string `json:"revenue_excluded_purposes"`
	RevenueExclusionReason  string   `json:"revenue_exclusion_reason"`
}

func currentPolicy() Policy {
	return Policy{
		Timezone: "UTC",
		Cohort: "Users whose first-touch row (user_attribution.first_seen_at) " +
			"falls in [start, end).",
		ActivityWindow: "PAT creation (personal_access_token.created_at), MCP tool calls " +
			"(analytics_event event_type='mcp_tool_called', any outcome, payload never read), " +
			"and paid orders (\"order\".paid_at) are counted only inside [start, end).",
		RevenueIncludedPurposes: []string{"subscription", "credit_pack"},
		RevenueExcludedPurposes: []string{"metered_overage"},
		RevenueExclusionReason: "metered_overage settles postpaid usage for an already-acquired " +
			"user rather than a purchase attributable to the first touch; refunded, canceled, " +
			"failed and pending orders are excluded by status='paid'.",
	}
}

// Report is the response body of GET /api/admin/acquisition.
type Report struct {
	Window Window      `json:"window"`
	Policy Policy      `json:"policy"`
	Rows   []SourceRow `json:"rows"`
	Totals Totals      `json:"totals"`
}

// buildReport maps querier rows into the response shape: stable sorting
// (source asc, medium asc; revenue currency asc), non-nil arrays, and totals.
func buildReport(window Window, rows []SourceRow) Report {
	out := make([]SourceRow, len(rows))
	for i := range rows {
		out[i] = rows[i]
		if out[i].Revenue == nil {
			out[i].Revenue = []RevenueRow{}
		} else {
			out[i].Revenue = append([]RevenueRow(nil), rows[i].Revenue...)
		}
		sort.SliceStable(out[i].Revenue, func(a, b int) bool {
			return out[i].Revenue[a].Currency < out[i].Revenue[b].Currency
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Source != out[j].Source {
			return out[i].Source < out[j].Source
		}
		return out[i].Medium < out[j].Medium
	})

	totals := Totals{Revenue: []RevenueRow{}}
	byCurrency := map[string]*RevenueRow{}
	var currencies []string
	for _, row := range out {
		totals.Registrations += row.Registrations
		totals.PATUsers += row.PATUsers
		totals.MCPActiveUsers += row.MCPActiveUsers
		totals.PaidUsers += row.PaidUsers
		for _, rev := range row.Revenue {
			t, ok := byCurrency[rev.Currency]
			if !ok {
				t = &RevenueRow{Currency: rev.Currency}
				byCurrency[rev.Currency] = t
				currencies = append(currencies, rev.Currency)
			}
			t.AmountMinor += rev.AmountMinor
			t.PaidOrders += rev.PaidOrders
		}
	}
	sort.Strings(currencies)
	for _, currency := range currencies {
		totals.Revenue = append(totals.Revenue, *byCurrency[currency])
	}
	return Report{
		Window: window,
		Policy: currentPolicy(),
		Rows:   out,
		Totals: totals,
	}
}

// sourceMedium is the grouping key for a funnel row.
type sourceMedium struct {
	source string
	medium string
}

type funnelCount struct {
	key   sourceMedium
	users int64
}

type revenueAggregate struct {
	key         sourceMedium
	currency    string
	amountMinor int64
	paidOrders  int64
}

// assembleRows folds the per-metric SQL aggregates into one SourceRow per
// (source, medium). Pure function: unit-tested without a database.
func assembleRows(
	registrations, patUsers, mcpActiveUsers, paidUsers []funnelCount,
	revenue []revenueAggregate,
) []SourceRow {
	byKey := map[sourceMedium]*SourceRow{}
	var order []sourceMedium
	rowFor := func(key sourceMedium) *SourceRow {
		row, ok := byKey[key]
		if !ok {
			row = &SourceRow{
				Source:  key.source,
				Medium:  key.medium,
				Revenue: []RevenueRow{},
			}
			byKey[key] = row
			order = append(order, key)
		}
		return row
	}
	for _, c := range registrations {
		rowFor(c.key).Registrations += c.users
	}
	for _, c := range patUsers {
		rowFor(c.key).PATUsers += c.users
	}
	for _, c := range mcpActiveUsers {
		rowFor(c.key).MCPActiveUsers += c.users
	}
	for _, c := range paidUsers {
		rowFor(c.key).PaidUsers += c.users
	}
	for _, r := range revenue {
		row := rowFor(r.key)
		row.Revenue = append(row.Revenue, RevenueRow{
			Currency:    r.currency,
			AmountMinor: r.amountMinor,
			PaidOrders:  r.paidOrders,
		})
	}
	out := make([]SourceRow, 0, len(order))
	for _, key := range order {
		out = append(out, *byKey[key])
	}
	return out
}
