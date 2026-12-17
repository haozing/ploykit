package app

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/quota"
)

// billingHooks returns the cross-domain billing hook set assembled by the
// composition layer. billing and quota never import each other: the
// OnOrderPaidTx / OnOrderRefundedTx hooks are wired here to the quota credit
// wallet, using the product-declared one-time credit pack offer mapping from
// BillingOptions.PlanCatalog.Offers.
func (s *fullState) billingHooks() billingapp.BillingHooks {
	return billingapp.BillingHooks{
		OnPaymentFailed: func(_ context.Context, workspaceID, orderID, reason string) error {
			s.a.log.Info("billing payment failed", "workspace", workspaceID, "order", orderID, "reason", reason)
			return nil
		},
		OnOrderPaidTx:     s.onOrderPaidTx,
		OnOrderRefundedTx: s.onOrderRefundedTx,
	}
}

func (s *fullState) creditPackOffer(planCode string) (billingapp.OfferSpec, bool) {
	spec, ok := s.opts.Billing.PlanCatalog.Offers[planCode]
	if !ok || spec.Purpose != billingapp.OfferPurposeCreditPack {
		return billingapp.OfferSpec{}, false
	}
	return spec, true
}

// onOrderPaidTx fulfills a credit_pack order inside the order transaction by
// granting persistent wallet credits through quota.CreditGrantTx. The grant
// rolls back together with the order CAS and payment_event marker on error.
func (s *fullState) onOrderPaidTx(ctx context.Context, tx pgx.Tx, order domain.Order) error {
	if s.quotaSvc == nil {
		return fmt.Errorf("app: credit_pack fulfillment requires the quota service")
	}
	if order.Purpose != domain.OrderPurposeCreditPack {
		return fmt.Errorf("app: OnOrderPaidTx invoked for purpose %q (want credit_pack)", order.Purpose)
	}
	spec, ok := s.creditPackOffer(order.PlanCode)
	if !ok {
		return fmt.Errorf("app: credit_pack order %s references plan %q without a credit_pack offer mapping", order.ID, order.PlanCode)
	}
	if spec.QuotaKey == "" || spec.Amount <= 0 {
		return fmt.Errorf("app: credit_pack offer %q has an invalid quota_key/amount mapping", order.PlanCode)
	}
	planLimits, err := loadPlanLimitsTx(ctx, tx, order.PlanCode)
	if err != nil {
		return fmt.Errorf("app: credit_pack order %s plan limits: %w", order.ID, err)
	}
	plan := domain.Plan{Code: order.PlanCode, Limits: planLimits}
	if err := billingapp.ValidateCreditPackOffer(plan, spec); err != nil {
		return fmt.Errorf("app: credit_pack order %s offer mapping invalid: %w", order.ID, err)
	}
	// Grant the validated plan limit amount (equal to spec.Amount after the
	// consistency check above) so catalog/HTML/MCP/Checkout and wallet agree.
	grantAmount := planLimits[spec.QuotaKey]
	_, err = s.quotaSvc.CreditGrantTx(ctx, tx, quota.CreditGrantRequest{
		WorkspaceID: order.WorkspaceID,
		QuotaKey:    spec.QuotaKey,
		Amount:      int64(grantAmount),
		Reason:      "credit_pack",
		RefID:       order.ID,
		IdemKey:     "credit_pack_grant:" + order.ID,
		RefOrderID:  order.ID,
		Now:         s.now(),
	})
	if err != nil {
		return fmt.Errorf("app: credit_pack grant for order %s: %w", order.ID, err)
	}
	return nil
}

func loadPlanLimitsTx(ctx context.Context, tx pgx.Tx, planCode string) (map[string]int, error) {
	var raw []byte
	if err := tx.QueryRow(ctx, `SELECT limits FROM plan WHERE code = $1 FOR SHARE`, planCode).Scan(&raw); err != nil {
		return nil, err
	}
	limits := map[string]int{}
	if err := json.Unmarshal(raw, &limits); err != nil {
		return nil, fmt.Errorf("decode plan limits: %w", err)
	}
	return limits, nil
}

// onOrderRefundedTx revokes the unconsumed wallet credits attributable to the
// refunded credit_pack order inside the refund transaction. Consumed credits
// are not clawed back by default (CreditRefundResult reports them). It never
// touches workspace plan/subscription state.
func (s *fullState) onOrderRefundedTx(ctx context.Context, tx pgx.Tx, order domain.Order) error {
	if s.quotaSvc == nil {
		return fmt.Errorf("app: credit_pack refund requires the quota service")
	}
	if order.Purpose != domain.OrderPurposeCreditPack {
		return fmt.Errorf("app: OnOrderRefundedTx invoked for purpose %q (want credit_pack)", order.Purpose)
	}
	quotaKey := ""
	if spec, ok := s.creditPackOffer(order.PlanCode); ok {
		quotaKey = spec.QuotaKey
	}
	_, err := s.quotaSvc.CreditRefundTx(ctx, tx, quota.CreditRefundRequest{
		WorkspaceID: order.WorkspaceID,
		QuotaKey:    quotaKey,
		RefID:       order.ID,
		RefOrderID:  order.ID,
		Policy:      quota.CreditRefundPolicyRevokeUnspent,
		IdemKey:     "credit_pack_refund:" + order.ID,
		Now:         s.now(),
	})
	if err != nil {
		return fmt.Errorf("app: credit_pack refund for order %s: %w", order.ID, err)
	}
	return nil
}
