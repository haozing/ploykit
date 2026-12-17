package app

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/webx"
)

// MarkOrderPaid is the admin/manual redemption path. It follows the same
// transactional contract as webhook fulfillment (ADR 0020 §3): the manual
// order's pending -> paid CAS, the order_marked_paid event emission, purpose
// fulfillment (credit_pack grants wallet credits through OnOrderPaidTx), and
// the audit trail commit or roll back together.
//
// Subscription and metered_overage manual redemption keep the ROADMAP
// redemptions boundary: mark/event only, no automatic plan change. A
// credit_pack order without a registered OnOrderPaidTx returns the explicit
// configuration error before any mutation. Calling MarkOrderPaid on an
// already-paid order is an explicit idempotent no-op (no duplicate event, no
// duplicate fulfillment).
func (s *BillingService) MarkOrderPaid(ctx context.Context, actor *webx.Principal, orderID string) error {
	order, ok, err := s.repo.GetOrder(ctx, orderID)
	if err != nil {
		return err
	}
	if !ok {
		return webx.NewNotFound("order not found")
	}
	if order.Channel != ChannelManual {
		return webx.NewValidation("only manual orders can be marked paid")
	}
	if err := validateOrderPurpose(order); err != nil {
		return err
	}
	if order.Status == domain.OrderPaid {
		s.log.Info("manual mark-paid idempotent: order already paid", "order_id", orderID)
		return nil
	}
	// A credit_pack order needs OnOrderPaidTx; fail before any mutation so the
	// order is never paid without issuing the entitlement.
	if order.Purpose == domain.OrderPurposeCreditPack && s.hooks.OnOrderPaidTx == nil {
		return ErrCreditPackFulfillmentUnsupported
	}
	actorID := ""
	if actor != nil {
		actorID = actor.UserID
	}
	now := s.now()

	res, err := s.repo.PayOrderTx(ctx, orderID, now, OrderTxOpts{},
		func(tx pgx.Tx, _ OrderTxRepo, paidOrder domain.Order) error {
			if err := validateOrderPurpose(paidOrder); err != nil {
				return err
			}
			emit, err := s.orderMarkedPaidEmitFn(ctx, paidOrder, actorID, now)
			if err != nil {
				return err
			}
			if emit != nil {
				if err := emit(tx); err != nil {
					return err
				}
			}
			switch paidOrder.Purpose {
			case domain.OrderPurposeCreditPack:
				if s.hooks.OnOrderPaidTx == nil {
					return ErrCreditPackFulfillmentUnsupported
				}
				return s.hooks.OnOrderPaidTx(ctx, tx, paidOrder)
			case domain.OrderPurposeSubscription, domain.OrderPurposeMeteredOverage:
				// Manual subscription redemption keeps the ROADMAP event-only
				// boundary; metered_overage is mark/event only.
				return nil
			default:
				return fmt.Errorf("%w: %q", domain.ErrInvalidOrderPurpose, paidOrder.Purpose)
			}
		})
	if err != nil {
		return err
	}
	if res.AlreadyPaid {
		s.log.Info("manual mark-paid idempotent: order already paid", "order_id", orderID)
		return nil
	}
	if res.Ignored {
		return webx.NewConflict("order is not pending")
	}
	s.audit(ctx, &res.Order.WorkspaceID, actor, "billing.order_marked_paid", orderID, map[string]any{"admin": true})
	return nil
}
