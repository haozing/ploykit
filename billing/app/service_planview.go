package app

import (
	"context"

	"github.com/haozing/ploykit/billing/domain"
)

// PlanView is the GET /api/billing/plans row shape. The original fields
// (code/name/currency/trial_days/sort_no/limits) stay byte-compatible; the
// derived public-catalog fields are additive so existing consumers keep
// working while the pricing page, API and checkout read the same numbers.
type PlanView struct {
	Code              string         `json:"code"`
	Name              string         `json:"name"`
	Currency          string         `json:"currency"`
	TrialDays         int            `json:"trial_days"`
	SortNo            int            `json:"sort_no"`
	Limits            map[string]int `json:"limits"`
	Monthly           int            `json:"monthly"`
	Yearly            int            `json:"yearly"`
	OneTime           int            `json:"one_time"`
	Features          []string       `json:"features"`
	RefundNote        string         `json:"refund_note"`
	SellableIntervals []string       `json:"sellable_intervals"`
}

// IsSubscriptionPlan reports whether the row belongs in a subscription
// plan-switch selector. One-time-only offers are excluded; a free tier with no
// priced interval remains selectable.
func (v PlanView) IsSubscriptionPlan() bool {
	for _, iv := range v.SellableIntervals {
		if iv == string(domain.IntervalMonthly) || iv == string(domain.IntervalYearly) {
			return true
		}
	}
	return len(v.SellableIntervals) == 0 && v.OneTime <= 0
}

func planViewFromPublic(p domain.Plan, pp PublicPlan) PlanView {
	return PlanView{
		Code:              pp.Code,
		Name:              pp.Name,
		Currency:          pp.Currency,
		TrialDays:         pp.TrialDays,
		SortNo:            p.SortNo,
		Limits:            pp.Limits,
		Monthly:           pp.Monthly,
		Yearly:            pp.Yearly,
		OneTime:           pp.OneTime,
		Features:          pp.Features,
		RefundNote:        pp.RefundNote,
		SellableIntervals: pp.SellableIntervals,
	}
}

func (s *BillingService) ListPlanViews(ctx context.Context) ([]PlanView, error) {
	return s.Catalog().ListViews(ctx)
}
