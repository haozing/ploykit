package app

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/billing/domain"
)

type BillingHooks struct {
	BeforeCheckout func(ctx context.Context, workspaceID, userID, planCode string) error

	OnPlanChanged func(ctx context.Context, workspaceID, from, to string) error

	OnPlanChangedTx func(ctx context.Context, tx pgx.Tx, workspaceID, from, to string) error

	OnPaymentFailed func(ctx context.Context, workspaceID, orderID, reason string) error

	OnSubscriptionRenewed func(ctx context.Context, workspaceID string, expiresAt time.Time) error

	OnMeteredOverage func(ctx context.Context, workspaceID, orderID, period string, items int, amountCents int64) error

	// OnOrderPaidTx fires only when an order FIRST transitions to paid
	// (pending -> paid, or canceled_by='expiry' -> paid revival, or manual
	// MarkOrderPaid for a credit_pack order), inside the same database
	// transaction as the order CAS and the payment_event processed marker.
	// Returning an error rolls the whole transaction back: the order stays
	// unpaid, no benefit is persisted, and no processed marker is written.
	// Callers dispatch by order.Purpose; credit_pack orders never change the
	// workspace plan or subscription fields.
	OnOrderPaidTx func(ctx context.Context, tx pgx.Tx, order domain.Order) error

	// OnOrderRefundedTx fires only when an order FIRST transitions from paid
	// to refunded, inside the same transaction as the order CAS and the
	// payment_event processed marker. Returning an error rolls the whole
	// transaction back. Duplicate refund events never re-run it.
	OnOrderRefundedTx func(ctx context.Context, tx pgx.Tx, order domain.Order) error
}
