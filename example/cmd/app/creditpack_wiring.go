package main

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/billing"

	"myproduct/internal/pricing"
)

// seedCreditPackPlans installs the example one-time credit pack offer row as
// an insert-only baseline: a fresh database gets the pack row with the unified
// example billing currency and the minor-unit price declared in
// internal/pricing, while an existing row is left untouched so admin edits to
// price/name/limits survive every restart.
//
// Wiring needed in example/cmd/app/main.go installExampleProducts (after
// billing.SeedPlans and before pricing.Validate):
//
//	if err := seedCreditPackPlans(ctx, pool, log, currency); err != nil {
//		return fail(log, "credit pack seed", err)
//	}
func seedCreditPackPlans(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger, currency string) error {
	return billing.SeedPlans(ctx, pool, log, []billing.PlanSeed{{
		Code:     pricing.CreditPackCode,
		Name:     pricing.CreditPackName,
		Currency: currency,
		Limits: map[string]int{
			"price_one_time_cents": pricing.CreditPackPriceCents,
			"tasks_monthly":        pricing.CreditPackAmount,
		},
		SortNo:     3,
		InsertOnly: true,
	}})
}
