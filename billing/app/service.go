package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/webx"
)

type Config struct {
	SuccessURL string
	CancelURL  string

	Currency string

	// Locale is passed through to channel checkout pages ("en"/"zh"…);
	// empty = channel default (F19).
	Locale string

	// AutoRegisterCatalog lets CreateCheckout register a missing catalog
	// product on the fly for catalog-based channels that implement
	// ProductRegistrar (BC-7). Default false: an unmapped plan+interval fails
	// checkout with a "register it in the admin billing page" validation so
	// products never get silently created on the channel side.
	AutoRegisterCatalog bool
}

// BuyerEmailResolver resolves a checkout buyer's email from the identity side
// (user table). Injected by the product's main.go — billing must not import
// identity. Returning an error degrades to no email prefill, never fails checkout.
type BuyerEmailResolver func(ctx context.Context, userID string) (string, error)

type BillingService struct {
	repo     Repo
	channels ChannelSet
	hooks    BillingHooks
	auditor  Auditor
	cfg      Config
	now      Clock
	log      *slog.Logger

	meters MeterRegistry

	eventEmit EventEmit

	buyerEmail BuyerEmailResolver
}

func NewBillingService(repo Repo, channels ChannelSet, cfg Config, hooks BillingHooks, auditor Auditor, now Clock, log *slog.Logger) *BillingService {
	if cfg.Currency == "" {
		cfg.Currency = "CNY"
	}
	if log == nil {
		log = slog.Default()
	}
	return &BillingService{repo: repo, channels: channels, hooks: hooks, cfg: cfg, auditor: auditor, now: now, log: log}
}

func (s *BillingService) audit(ctx context.Context, wsID *string, p *webx.Principal, action, resourceID string, meta map[string]any) {
	if s.auditor != nil {
		s.auditor.Record(ctx, wsID, p, action, "order", resourceID, meta)
	}
}

// WithBuyerEmailResolver injects the identity-side email lookup used to
// prefill checkout (F2). nil = checkout without email prefill.
func (s *BillingService) WithBuyerEmailResolver(fn BuyerEmailResolver) *BillingService {
	s.buyerEmail = fn
	return s
}

// resolveBuyerEmail never fails checkout: a missing resolver or lookup error
// degrades to an empty prefill with a warn log.
func (s *BillingService) resolveBuyerEmail(ctx context.Context, userID string) string {
	if s.buyerEmail == nil {
		return ""
	}
	email, err := s.buyerEmail(ctx, userID)
	if err != nil {
		s.log.Warn("resolve buyer email failed, checkout without email prefill", "user_id", userID, "err", err)
		return ""
	}
	return email
}

func (s *BillingService) CreateCheckout(ctx context.Context, p *webx.Principal, workspaceID, planCode string, interval domain.BillingInterval, channelName string) (*domain.CheckoutSession, error) {

	if s.hooks.BeforeCheckout != nil {
		if err := s.hooks.BeforeCheckout(ctx, workspaceID, p.UserID, planCode); err != nil {
			return nil, err
		}
	}

	purpose, err := checkoutPurpose(interval)
	if err != nil {
		return nil, err
	}

	plan, ok, err := s.repo.GetPlan(ctx, planCode)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, webx.NewNotFound("plan not found: " + planCode)
	}

	channel, ok := s.channels.Get(channelName)
	if !ok {
		return nil, webx.NewValidation("unknown payment channel: " + channelName)
	}

	amount := planAmountCents(plan, interval)

	if amount <= 0 {
		return nil, webx.NewValidation("plan is not priced for this interval: " + planCode)
	}

	// Sellability is enforced from the same PublicPlanCatalog rules the HTTP
	// API, /pricing SSR page and MCP quote tools project: requested interval
	// must appear in sellable_intervals, one_time requires a validated
	// credit_pack offer mapping (metered_overage is never checkout-able), and a
	// plan declared as a one-time offer cannot be bought as a subscription.
	cat := s.Catalog()
	if err := validatePlan(plan, cat.opts); err != nil {
		return nil, webx.NewValidation(err.Error())
	}
	pub, err := cat.publicPlan(plan)
	if err != nil {
		return nil, webx.NewValidation(err.Error())
	}
	if !slicesContains(pub.SellableIntervals, string(interval)) {
		return nil, webx.NewValidation(fmt.Sprintf("plan %s is not sellable for interval %s", planCode, interval))
	}
	if interval == domain.IntervalOneTime {
		offer, ok := cat.opts.Offers[planCode]
		if !ok || offer.Purpose != OfferPurposeCreditPack {
			return nil, webx.NewValidation(fmt.Sprintf("plan %s has no credit_pack offer mapping", planCode))
		}
		purpose = domain.OrderPurposeCreditPack
	}

	// BC-7: catalog-based channels need a channel-side product for the
	// plan+interval before any session can be created; resolve it up front so
	// an unmapped catalog fails BEFORE a pending order row exists.
	channelProductID, err := s.resolveChannelProduct(ctx, channel, channelName, plan, interval, amount)
	if err != nil {
		return nil, err
	}

	order, err := s.repo.CreateOrder(ctx, domain.Order{
		WorkspaceID: workspaceID,
		UserID:      p.UserID,
		PlanCode:    planCode,
		Interval:    interval,
		Purpose:     purpose,
		AmountCents: amount,
		Currency:    planCurrency(plan, s.cfg.Currency),
		Channel:     channelName,
		Status:      domain.OrderPending,
		TrialDays:   plan.Limits["trial_days"],
	})
	if err != nil {
		return nil, err
	}

	session, err := channel.CreateCheckout(ctx, CheckoutRequest{
		Order:      order,
		SuccessURL: s.cfg.SuccessURL,
		CancelURL:  s.cfg.CancelURL,
		BuyerEmail: s.resolveBuyerEmail(ctx, order.UserID),
		Locale:     s.cfg.Locale,

		ChannelProductID: channelProductID,
	})
	if err != nil {

		_ = s.repo.UpdateOrderStatus(ctx, order.ID, domain.OrderPending, domain.OrderFailed, s.now())
		return nil, fmt.Errorf("create checkout: %w", err)
	}

	_ = s.repo.SetOrderChannelRefAndExpiry(ctx, order.ID, session.SessionRef, session.ExpiresAt)
	s.audit(ctx, &workspaceID, p, "billing.checkout_created", order.ID, map[string]any{
		"plan": planCode, "channel": channelName, "amount_cents": amount,
	})
	return &session, nil
}

func (s *BillingService) HandleWebhook(ctx context.Context, channelName string, req WebhookRequest) error {
	channel, ok := s.channels.Get(channelName)
	if !ok {
		return webx.NewNotFound("unknown channel: " + channelName)
	}

	event, err := channel.ParseWebhook(ctx, req)
	if err != nil {
		// Never echo the parse/transport error in the response body; log the
		// real cause so a wrong signing secret is distinguishable from an API
		// version / payload contract problem.
		s.log.Warn("webhook parse failed", "channel", channelName, "err", err)
		var we *webx.Error
		if errors.As(err, &we) {
			if we.Code == webx.CodeValidation {
				return webx.NewUnauthenticated("webhook signature verification failed")
			}
			if we.Status >= http.StatusInternalServerError {
				return webx.NewError(http.StatusServiceUnavailable, webx.CodeUnavailable,
					"webhook verification temporarily unavailable")
			}
		}
		return webx.NewValidation("webhook rejected")
	}

	isNew, err := s.claimPaymentEvent(ctx, event)
	if err != nil {
		return err
	}
	if !isNew {
		s.log.Info("webhook duplicate, ignored", "channel", channelName, "event_id", event.ChannelEventID)
		return nil
	}

	switch event.Type {
	case domain.EventCheckoutCompleted:
		return s.handlePaid(ctx, event)
	case domain.EventPaymentFailed:
		return s.handleFailed(ctx, event)
	case domain.EventSubscriptionPaymentFailed:
		return s.handleSubscriptionPaymentFailed(ctx, event)
	case domain.EventRefundCreated:
		return s.handleRefund(ctx, event)
	case domain.EventSubscriptionRenewed:
		return s.handleRenewed(ctx, event)
	case domain.EventSubscriptionCanceled:
		return s.handleCanceled(ctx, event)
	default:
		s.log.Info("webhook event ignored", "type", event.Type, "channel", channelName)
		return s.repo.MarkEventProcessed(ctx, event.Channel, event.ChannelEventID)
	}
}

// handleSubscriptionPaymentFailed reacts to a failed renewal charge for an
// existing subscription: the historical order stays paid (it was paid in an
// earlier period); the workspace is resolved through the order or the
// subscription reference and the payment-failed notification hook fires so
// product dunning can react instead of waiting for the expiry sweeper.
func (s *BillingService) handleSubscriptionPaymentFailed(ctx context.Context, event domain.PaymentEvent) error {
	var orderID, workspaceID string
	order, ok, err := s.resolveOrder(ctx, event)
	if err != nil {
		return s.failEvent(ctx, event, err)
	}
	if ok {
		orderID, workspaceID = order.ID, order.WorkspaceID
	}
	if workspaceID == "" && event.SubscriptionRef != "" {
		if ws, _, ok, err := s.repo.FindWorkspaceBySubscription(ctx, event.SubscriptionRef); err != nil {
			return s.failEvent(ctx, event, err)
		} else if ok {
			workspaceID = ws
		}
	}
	if workspaceID == "" {
		s.log.Warn("subscription payment failed for unknown subscription/order, ignored",
			"channel", event.Channel, "event_id", event.ChannelEventID,
			"order_id", event.OrderID, "subscription_ref", event.SubscriptionRef)
		return s.repo.MarkEventProcessed(ctx, event.Channel, event.ChannelEventID)
	}
	if s.hooks.OnPaymentFailed != nil {
		if err := s.hooks.OnPaymentFailed(ctx, workspaceID, orderID, "renewal payment failed"); err != nil {
			s.log.Error("OnPaymentFailed hook failed", "err", err)
		}
	}
	s.audit(ctx, &workspaceID, nil, "billing.subscription_payment_failed", orderID, map[string]any{
		"channel": event.Channel, "event_id": event.ChannelEventID,
		"subscription_ref": event.SubscriptionRef,
	})
	return s.repo.MarkEventProcessed(ctx, event.Channel, event.ChannelEventID)
}

// claimPaymentEvent atomically claims the event row. A fresh in-flight claim
// returns a retryable 503 (never 200) so a channel redelivers instead of
// concluding the event was handled while another handler may still crash.
func (s *BillingService) claimPaymentEvent(ctx context.Context, event domain.PaymentEvent) (bool, error) {
	claimer, ok := s.repo.(PaymentEventClaimer)
	if !ok {
		return s.repo.InsertPaymentEvent(ctx, event)
	}
	state, err := claimer.ClaimPaymentEvent(ctx, event)
	if err != nil {
		return false, err
	}
	switch state {
	case PaymentEventClaimed:
		return true, nil
	case PaymentEventInFlight:
		s.log.Warn("webhook event is already being processed; asking channel to retry",
			"channel", event.Channel, "event_id", event.ChannelEventID)
		return false, webx.NewError(http.StatusServiceUnavailable, webx.CodeUnavailable,
			"webhook event is being processed; retry shortly")
	default:
		return false, nil
	}
}

// eventMarkTimeout bounds the out-of-band payment_event error write.
const eventMarkTimeout = 5 * time.Second

func (s *BillingService) failEvent(ctx context.Context, event domain.PaymentEvent, processErr error) error {
	// The processing error is often a request timeout or a disconnected
	// client — the original ctx may already be canceled. Persist the error
	// marker on a fresh short-lived context so a redelivery can reclaim the
	// event instead of leaving it stuck in 'received'.
	markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), eventMarkTimeout)
	defer cancel()
	if err := s.repo.MarkEventError(markCtx, event.Channel, event.ChannelEventID, processErr.Error()); err != nil {
		s.log.Error("mark payment event error failed", "channel", event.Channel, "event_id", event.ChannelEventID, "err", err)
	}
	return processErr
}

func (s *BillingService) handlePaid(ctx context.Context, event domain.PaymentEvent) error {

	order, ok, err := s.resolveOrder(ctx, event)
	if err != nil {
		return s.failEvent(ctx, event, err)
	}
	if !ok {
		return s.repo.MarkEventProcessed(ctx, event.Channel, event.ChannelEventID)
	}

	if err := validateOrderPurpose(order); err != nil {
		return s.failEvent(ctx, event, err)
	}
	// A credit_pack order requires a registered OnOrderPaidTx fulfillment
	// hook. Fail before any mutation instead of marking it paid without the
	// entitlement. An already-paid duplicate only marks the event processed
	// and never re-runs fulfillment, so it needs no hook.
	if order.Purpose == domain.OrderPurposeCreditPack && order.Status != domain.OrderPaid && s.hooks.OnOrderPaidTx == nil {
		return s.failEvent(ctx, event, ErrCreditPackFulfillmentUnsupported)
	}
	if order.Purpose == domain.OrderPurposeSubscription && event.SubscriptionRef != "" && !isSubscriptionInterval(order.Interval) {
		return s.failEvent(ctx, event, fmt.Errorf(
			"billing: subscription order %s has non-subscription interval %q", order.ID, order.Interval))
	}

	if amountMismatch(order, event) {
		s.log.Error("payment amount mismatch, refusing to credit order",
			"order_id", order.ID, "order_amount_cents", order.AmountCents,
			"event_amount_cents", event.AmountCents,
			"order_currency", order.Currency, "event_currency", event.Currency,
			"channel", event.Channel, "event_id", event.ChannelEventID)
		s.audit(ctx, &order.WorkspaceID, nil, "billing.amount_mismatch", order.ID, map[string]any{
			"order_amount_cents": order.AmountCents, "event_amount_cents": event.AmountCents,
			"order_currency": order.Currency, "event_currency": event.Currency,
		})
		return s.repo.MarkEventProcessed(ctx, event.Channel, event.ChannelEventID)
	}

	now := s.now()
	var post []func()
	res, err := s.repo.PayOrderTx(ctx, order.ID, now,
		OrderTxOpts{Event: &event, PaymentIntentRef: event.PaymentIntentRef, SubscriptionRef: event.SubscriptionRef},
		func(tx pgx.Tx, txr OrderTxRepo, paidOrder domain.Order) error {
			return s.fulfillOrderPaidTx(ctx, tx, txr, event, paidOrder, now, &post)
		})
	if err != nil {
		return s.failEvent(ctx, event, err)
	}
	for _, fn := range post {
		fn()
	}
	switch {
	case res.Applied:
		if res.Revived {
			s.log.Warn("late paid event revived expiry-canceled order; grace window missed the webhook",
				"order_id", order.ID, "workspace_id", order.WorkspaceID,
				"channel", event.Channel, "event_id", event.ChannelEventID)
			s.audit(ctx, &order.WorkspaceID, nil, "billing.order_revived_after_expiry", order.ID, map[string]any{
				"channel": event.Channel, "event_id": event.ChannelEventID,
			})
		}
		if res.RevivedFromFailed {
			s.log.Warn("late paid event revived failed order; honoring the real payment",
				"order_id", order.ID, "workspace_id", order.WorkspaceID,
				"channel", event.Channel, "event_id", event.ChannelEventID)
			s.audit(ctx, &order.WorkspaceID, nil, "billing.order_revived_after_failed", order.ID, map[string]any{
				"channel": event.Channel, "event_id": event.ChannelEventID,
			})
		}
	case res.AlreadyPaid:
		s.log.Info("paid event for already-paid order, fulfillment skipped",
			"order_id", order.ID, "channel", event.Channel, "event_id", event.ChannelEventID)
	case res.Ignored:
		s.log.Warn("paid event for non-pending order, ignored",
			"order_id", order.ID, "status", res.Order.Status, "event_id", event.ChannelEventID)
		s.handleIgnoredPaidEvent(ctx, res.Order, event)
	}
	return nil
}

// handleIgnoredPaidEvent reacts to a real payment that cannot be fulfilled
// because the order is in a terminal state (user/admin-canceled, refunded,
// …). The money was charged: record an audit trail and, when the channel
// created a subscription, stop its future billing so the buyer is not
// charged again with zero entitlement.
func (s *BillingService) handleIgnoredPaidEvent(ctx context.Context, order domain.Order, event domain.PaymentEvent) {
	meta := map[string]any{
		"channel": event.Channel, "event_id": event.ChannelEventID,
		"status": string(order.Status),
	}
	if event.SubscriptionRef != "" {
		meta["subscription_ref"] = event.SubscriptionRef
	}
	canceled := false
	if order.Status == domain.OrderCanceled && event.SubscriptionRef != "" {
		if ch, ok := s.channels.Get(event.Channel); ok {
			if canceller, ok := ch.(SubscriptionCanceller); ok {
				if cerr := canceller.CancelSubscription(ctx, event.SubscriptionRef); cerr != nil {
					s.log.Error("late payment for canceled order: channel subscription cancel failed — future charges may continue",
						"order_id", order.ID, "workspace_id", order.WorkspaceID,
						"channel", event.Channel, "subscription_ref", event.SubscriptionRef, "err", cerr)
				} else {
					canceled = true
					s.log.Warn("late payment for canceled order: channel subscription canceled to stop future billing",
						"order_id", order.ID, "workspace_id", order.WorkspaceID,
						"channel", event.Channel, "subscription_ref", event.SubscriptionRef)
				}
			}
		}
	}
	meta["subscription_canceled"] = canceled
	s.audit(ctx, &order.WorkspaceID, nil, "billing.late_payment_on_canceled_order", order.ID, meta)
}

// fulfillOrderPaidTx is the purpose dispatch executed inside the order
// transaction. Returning an error rolls back the order CAS, any plan or
// wallet side effects, and the payment_event processed marker together.
func (s *BillingService) fulfillOrderPaidTx(ctx context.Context, tx pgx.Tx, txr OrderTxRepo, event domain.PaymentEvent, order domain.Order, now time.Time, post *[]func()) error {
	if err := validateOrderPurpose(order); err != nil {
		return err
	}
	switch order.Purpose {
	case domain.OrderPurposeSubscription:
		from, err := txr.GetWorkspacePlan(ctx, order.WorkspaceID)
		if err != nil {
			return err
		}
		if _, err := txr.ChangeWorkspacePlan(ctx, order.WorkspaceID, order.PlanCode,
			"webhook:"+event.Channel, "order:"+order.ID, now); err != nil {
			return err
		}
		if s.hooks.OnPlanChangedTx != nil {
			if err := s.hooks.OnPlanChangedTx(ctx, tx, order.WorkspaceID, from, order.PlanCode); err != nil {
				return err
			}
		}
		if event.SubscriptionRef != "" {
			expiresAt := s.subscriptionExpiry(ctx, order, now)
			if expiresAt.IsZero() {
				return fmt.Errorf("billing: subscription order %s has no subscription expiry for interval %q", order.ID, order.Interval)
			}
			if err := txr.SetWorkspaceSubscription(ctx, order.WorkspaceID, event.SubscriptionRef, expiresAt, now); err != nil {
				return err
			}
		}
		// LC-4: a completed (re)subscribe clears any stale cancel request.
		if err := txr.ClearWorkspaceCancelRequested(ctx, order.WorkspaceID); err != nil {
			return err
		}
		wsID, planCode := order.WorkspaceID, order.PlanCode
		if from != planCode {
			*post = append(*post, func() {
				if s.hooks.OnPlanChanged != nil {
					if err := s.hooks.OnPlanChanged(ctx, wsID, from, planCode); err != nil {
						s.log.Error("OnPlanChanged hook failed", "err", err)
					}
				}
				s.audit(ctx, &wsID, nil, "billing.order_paid", order.ID, nil)
			})
		}
		return nil
	case domain.OrderPurposeCreditPack:
		if s.hooks.OnOrderPaidTx == nil {
			return ErrCreditPackFulfillmentUnsupported
		}
		if err := s.hooks.OnOrderPaidTx(ctx, tx, order); err != nil {
			return err
		}
		wsID := order.WorkspaceID
		*post = append(*post, func() {
			s.audit(ctx, &wsID, nil, "billing.order_paid", order.ID, map[string]any{"purpose": string(order.Purpose)})
		})
		return nil
	case domain.OrderPurposeMeteredOverage:
		// Overage invoices only move order/event state; no plan, credit, or
		// subscription mutation.
		s.log.Info("metered overage order paid",
			"order_id", order.ID, "workspace_id", order.WorkspaceID,
			"channel", event.Channel, "event_id", event.ChannelEventID)
		return nil
	default:
		return fmt.Errorf("%w: %q", domain.ErrInvalidOrderPurpose, order.Purpose)
	}
}

func amountMismatch(order domain.Order, event domain.PaymentEvent) bool {
	// trial sessions carry amount_total=0 and are covered by the <=0 guard
	// below; a trial-days plan must still reconcile any non-zero payment.
	if event.AmountCents <= 0 {
		return false
	}
	if order.AmountCents != event.AmountCents {
		return true
	}
	if event.Currency != "" && order.Currency != "" && !strings.EqualFold(event.Currency, order.Currency) {
		return true
	}
	return false
}

func (s *BillingService) handleFailed(ctx context.Context, event domain.PaymentEvent) error {

	order, ok, err := s.resolveOrder(ctx, event)
	if err != nil {
		return s.failEvent(ctx, event, err)
	}
	if !ok {
		return s.repo.MarkEventProcessed(ctx, event.Channel, event.ChannelEventID)
	}

	now := s.now()
	emit, err := s.paymentFailedEmitFn(ctx, order, event, now)
	if err != nil {
		return s.failEvent(ctx, event, err)
	}
	if err := s.repo.FailOrder(ctx, order, event, emit, now); err != nil {
		if errors.Is(err, domain.ErrStatusConflict) {
			// A failed event for a non-pending order is an out-of-order or
			// duplicate notification (e.g. the late first attempt after a
			// retry succeeded). Do not fire OnPaymentFailed for an order that
			// is already paid/failed — product hooks react by suspending
			// access or dunning a paying customer.
			s.log.Warn("payment failed event for non-pending order, ignored",
				"order_id", order.ID, "status", order.Status, "event_id", event.ChannelEventID)
			return s.repo.MarkEventProcessed(ctx, event.Channel, event.ChannelEventID)
		}
		return s.failEvent(ctx, event, err)
	}
	s.firePaymentFailedHook(ctx, order)
	return nil
}

func (s *BillingService) firePaymentFailedHook(ctx context.Context, order domain.Order) {
	if s.hooks.OnPaymentFailed != nil {
		if err := s.hooks.OnPaymentFailed(ctx, order.WorkspaceID, order.ID, "payment failed"); err != nil {
			s.log.Error("OnPaymentFailed hook failed", "err", err)
		}
	}
}

func (s *BillingService) handleRefund(ctx context.Context, event domain.PaymentEvent) error {

	order, ok, err := s.resolveOrder(ctx, event)
	if err != nil {
		return s.failEvent(ctx, event, err)
	}
	if !ok {
		// A refund we cannot tie to an order means money left the merchant
		// account without local reconciliation (e.g. a subscription charge
		// whose payment intent was never anchored). Never consume it as
		// processed: audit, mark error and return a retryable error so the
		// channel redelivers (and an operator sees the error row) instead of
		// silently keeping the entitlement.
		ref := event.OrderID
		if ref == "" {
			ref = event.PaymentIntentRef
		}
		if ref == "" {
			ref = event.ChannelRef
		}
		s.log.Error("refund event could not be matched to an order",
			"channel", event.Channel, "event_id", event.ChannelEventID,
			"order_id", event.OrderID, "payment_intent", event.PaymentIntentRef,
			"channel_ref", event.ChannelRef, "subscription_ref", event.SubscriptionRef)
		s.audit(ctx, nil, nil, "billing.refund_unmatched", ref, map[string]any{
			"channel": event.Channel, "event_id": event.ChannelEventID,
			"channel_ref": event.ChannelRef, "payment_intent": event.PaymentIntentRef,
			"subscription_ref": event.SubscriptionRef,
		})
		return s.failEvent(ctx, event, fmt.Errorf("%w: channel=%s event_id=%s",
			ErrRefundOrderUnresolved, event.Channel, event.ChannelEventID))
	}
	if err := validateOrderPurpose(order); err != nil {
		return s.failEvent(ctx, event, err)
	}
	if reason := refundAmountIssue(order, event); reason != "" {
		s.log.Warn("refund event is not a full refund of the order, rights unchanged",
			"order_id", order.ID, "reason", reason,
			"order_amount_cents", order.AmountCents, "event_amount_cents", event.AmountCents,
			"order_currency", order.Currency, "event_currency", event.Currency,
			"channel", event.Channel, "event_id", event.ChannelEventID)
		action := "billing.refund_partial_ignored"
		if reason == "currency_mismatch" {
			action = "billing.refund_currency_mismatch"
			s.log.Error("refund currency mismatch, refusing to revoke entitlement",
				"order_id", order.ID, "order_currency", order.Currency, "event_currency", event.Currency,
				"channel", event.Channel, "event_id", event.ChannelEventID)
		}
		s.audit(ctx, &order.WorkspaceID, nil, action, order.ID, map[string]any{
			"reason": reason, "order_amount_cents": order.AmountCents, "event_amount_cents": event.AmountCents,
			"order_currency": order.Currency, "event_currency": event.Currency,
		})
		return s.repo.MarkEventProcessed(ctx, event.Channel, event.ChannelEventID)
	}
	// credit_pack refunds revoke wallet credits through OnOrderRefundedTx;
	// without the hook the order must not be marked refunded silently. An
	// already-refunded duplicate only marks the event processed.
	if order.Purpose == domain.OrderPurposeCreditPack && order.Status == domain.OrderPaid && s.hooks.OnOrderRefundedTx == nil {
		return s.failEvent(ctx, event, ErrCreditPackFulfillmentUnsupported)
	}

	now := s.now()
	var post []func()
	res, err := s.repo.RefundOrderTx(ctx, order.ID, now, OrderTxOpts{Event: &event},
		func(tx pgx.Tx, txr OrderTxRepo, refundedOrder domain.Order) error {
			return s.fulfillOrderRefundedTx(ctx, tx, txr, event, refundedOrder, now, &post)
		})
	if err != nil {
		return s.failEvent(ctx, event, err)
	}
	for _, fn := range post {
		fn()
	}
	switch {
	case res.Applied:
	case res.AlreadyRefunded:
		s.log.Info("refund event for already-refunded order, fulfillment skipped",
			"order_id", order.ID, "channel", event.Channel, "event_id", event.ChannelEventID)
	case res.Ignored:
		s.log.Info("refund event for non-paid order, ignored",
			"order_id", order.ID, "status", res.Order.Status, "event_id", event.ChannelEventID)
	}
	return nil
}

// ErrRefundOrderUnresolved is returned (wrapped) when a refund event carries
// no usable order reference. The event is left retryable instead of silently
// consumed.
var ErrRefundOrderUnresolved = errors.New("billing: refund event order unresolved")

// refundAmountIssue reports why a refund event must not be treated as a full
// refund of the order: "" = treat as full refund; "currency_mismatch" = the
// event currency differs from the order currency; "partial" = the event
// amount is strictly lower than the order amount. Events without an amount
// (legacy/synthetic payloads) are treated as full.
func refundAmountIssue(order domain.Order, event domain.PaymentEvent) string {
	if event.Currency != "" && order.Currency != "" && !strings.EqualFold(event.Currency, order.Currency) {
		return "currency_mismatch"
	}
	if event.AmountCents > 0 && order.AmountCents > 0 && event.AmountCents < order.AmountCents {
		return "partial"
	}
	return ""
}

// fulfillOrderRefundedTx is the purpose dispatch for a first paid -> refunded
// transition, running inside the same transaction as the order CAS and event
// processed marker.
func (s *BillingService) fulfillOrderRefundedTx(ctx context.Context, tx pgx.Tx, txr OrderTxRepo, event domain.PaymentEvent, order domain.Order, now time.Time, post *[]func()) error {
	if err := validateOrderPurpose(order); err != nil {
		return err
	}
	switch order.Purpose {
	case domain.OrderPurposeSubscription:
		subMatch, currentSub, err := s.subscriptionRefundMatches(ctx, txr, order, event)
		if err != nil {
			return err
		}
		if !subMatch {
			return nil
		}
		if _, err := txr.ChangeWorkspacePlan(ctx, order.WorkspaceID, "free",
			"webhook:"+event.Channel, "refund:"+order.ID, now); err != nil {
			return err
		}
		if s.hooks.OnPlanChangedTx != nil {
			if err := s.hooks.OnPlanChangedTx(ctx, tx, order.WorkspaceID, order.PlanCode, "free"); err != nil {
				return err
			}
		}
		if event.SubscriptionRef != "" || currentSub != "" {
			if err := txr.SetWorkspaceSubscription(ctx, order.WorkspaceID, "", time.Time{}, now); err != nil {
				return err
			}
			// LC-4: the subscription is revoked — any recorded cancel request
			// is resolved (out of the operator queue).
			if err := txr.ClearWorkspaceCancelRequested(ctx, order.WorkspaceID); err != nil {
				return err
			}
		}
		wsID, fromPlan := order.WorkspaceID, order.PlanCode
		*post = append(*post, func() {
			if s.hooks.OnPlanChanged != nil {
				if err := s.hooks.OnPlanChanged(ctx, wsID, fromPlan, "free"); err != nil {
					s.log.Error("OnPlanChanged hook failed", "err", err)
				}
			}
		})
		return nil
	case domain.OrderPurposeCreditPack:
		if s.hooks.OnOrderRefundedTx == nil {
			return ErrCreditPackFulfillmentUnsupported
		}
		return s.hooks.OnOrderRefundedTx(ctx, tx, order)
	case domain.OrderPurposeMeteredOverage:
		// Overage refunds only move order/event state.
		return nil
	default:
		return fmt.Errorf("%w: %q", domain.ErrInvalidOrderPurpose, order.Purpose)
	}
}

func (s *BillingService) resolveOrder(ctx context.Context, event domain.PaymentEvent) (domain.Order, bool, error) {
	if event.OrderID != "" {
		return s.repo.GetOrder(ctx, event.OrderID)
	}
	if event.ChannelRef != "" {
		if o, ok, err := s.repo.FindOrderByChannelRef(ctx, event.Channel, event.ChannelRef); err != nil {
			return domain.Order{}, false, err
		} else if ok {
			return o, true, nil
		}
	}
	pi := event.PaymentIntentRef
	if pi == "" {
		pi = event.ChannelRef
	}
	if pi != "" {
		if o, ok, err := s.repo.FindOrderByPaymentIntent(ctx, pi); err != nil {
			return domain.Order{}, false, err
		} else if ok {
			return o, true, nil
		}
	}
	if event.SubscriptionRef != "" {
		if f, ok := s.repo.(OrderBySubscriptionFinder); ok {
			return f.FindOrderBySubscriptionRef(ctx, event.SubscriptionRef)
		}
	}
	return domain.Order{}, false, nil
}

// anchorRenewalRefs persists the renewal event's payment-intent and
// subscription references on the order it belongs to and returns the resolved
// order id ("" when no order could be found). OrderID is preferred; when
// absent (e.g. a PayPal SALE without custom_id) the order is resolved through
// its channel_ref (= subscription id) or the workspace's active subscription
// so the anchor is still recorded.
func (s *BillingService) anchorRenewalRefs(ctx context.Context, event domain.PaymentEvent) (string, error) {
	if event.PaymentIntentRef == "" && event.SubscriptionRef == "" {
		return event.OrderID, nil
	}
	orderID := event.OrderID
	if orderID == "" && event.SubscriptionRef != "" {
		if o, ok, err := s.repo.FindOrderByChannelRef(ctx, event.Channel, event.SubscriptionRef); err != nil {
			return "", err
		} else if ok {
			orderID = o.ID
		} else if wsID, _, ok, err := s.repo.FindWorkspaceBySubscription(ctx, event.SubscriptionRef); err != nil {
			return "", err
		} else if ok {
			orders, err := s.repo.ListOrdersByWorkspace(ctx, wsID, 20)
			if err != nil {
				return "", err
			}
			for _, o := range orders {
				if o.Status == domain.OrderPaid && o.Purpose == domain.OrderPurposeSubscription {
					orderID = o.ID
					break
				}
			}
		}
	}
	if orderID == "" {
		return "", nil
	}
	if event.PaymentIntentRef != "" {
		if err := s.repo.SetOrderPaymentIntentRef(ctx, orderID, event.PaymentIntentRef); err != nil {
			return orderID, err
		}
	}
	if event.SubscriptionRef != "" {
		if setter, ok := s.repo.(OrderSubscriptionRefSetter); ok {
			if err := setter.SetOrderSubscriptionRef(ctx, orderID, event.SubscriptionRef); err != nil {
				return orderID, err
			}
		}
	}
	return orderID, nil
}

func (s *BillingService) handleRenewed(ctx context.Context, event domain.PaymentEvent) error {
	// Anchor the renewal event's payment-intent / subscription references on
	// the order it belongs to (resolving the order through its channel_ref or
	// the workspace's subscription when the payload has no order id) so an
	// older-period refund stays resolvable.
	resolvedOrderID, err := s.anchorRenewalRefs(ctx, event)
	if err != nil {
		return s.failEvent(ctx, event, err)
	}
	// First-payment event for a still-pending order (e.g. PayPal's
	// SALE.COMPLETED racing ahead of BILLING.SUBSCRIPTION.ACTIVATED): fulfill
	// it as checkout completion instead of running the renewal path. This
	// routes the first payment through handlePaid's amount reconciliation and
	// grants the initial period once, regardless of event order.
	if resolvedOrderID != "" {
		if o, ok, err := s.repo.GetOrder(ctx, resolvedOrderID); err != nil {
			return s.failEvent(ctx, event, err)
		} else if ok && o.Status == domain.OrderPending {
			paidEvent := event
			paidEvent.Type = domain.EventCheckoutCompleted
			if paidEvent.OrderID == "" {
				paidEvent.OrderID = o.ID
			}
			return s.handlePaid(ctx, paidEvent)
		}
	}
	// Reconciliation compares the charged amount/currency against the ORDER
	// SNAPSHOT and the current catalog price. An anomaly (neither matches) is
	// logged and audited as billing.amount_mismatch, and catalog drift as
	// billing.plan_price_drift, but neither blocks an already-charged
	// renewal: the money is real and rights follow the payment (a coupon,
	// proration, or a price change synced to the channel must not strand a
	// paying customer).
	if event.OrderID != "" {
		rc, err := s.checkRenewalAmount(ctx, event)
		if err != nil {
			return s.failEvent(ctx, event, err)
		}
		if rc.amountMismatch || rc.currencyMismatch {
			s.log.Error("renewal amount/currency differs from order snapshot and catalog; honoring the charge but auditing",
				"order_id", event.OrderID, "order_amount_cents", rc.orderCents,
				"plan_price_cents", rc.planCents, "event_amount_cents", event.AmountCents,
				"order_currency", rc.orderCurrency, "plan_currency", rc.planCurrency,
				"event_currency", event.Currency,
				"channel", event.Channel, "event_id", event.ChannelEventID)
			s.audit(ctx, &rc.workspaceID, nil, "billing.amount_mismatch", event.OrderID, map[string]any{
				"phase": "renewal", "order_amount_cents": rc.orderCents,
				"plan_price_cents": rc.planCents, "event_amount_cents": event.AmountCents,
				"order_currency": rc.orderCurrency, "plan_currency": rc.planCurrency,
				"event_currency": event.Currency,
			})
		}
		s.auditRenewalPriceDrift(ctx, event, rc)
	}

	wsID, currentPlan, ok, err := s.repo.FindWorkspaceBySubscription(ctx, event.SubscriptionRef)
	if err != nil {
		return s.failEvent(ctx, event, err)
	}
	if !ok {
		s.log.Info("renewal for unknown subscription, ignored", "subscription_ref", event.SubscriptionRef)
		return s.repo.MarkEventProcessed(ctx, event.Channel, event.ChannelEventID)
	}

	// LC-4 guard: a renewal charged on a workspace with a recorded cancel
	// request means the channel-side auto-renewal was NOT stopped (no channel
	// canceller, or the operator has not finished the queue item yet). The
	// money is already charged, so rights follow the payment — the extension
	// below proceeds and NO automatic refund is issued; the loud ERROR log is
	// the operator-intervention signal and the request stays in the queue.
	if reqAt, pending, err := s.repo.GetWorkspaceCancelRequested(ctx, wsID); err != nil {
		return s.failEvent(ctx, event, err)
	} else if pending {
		s.log.Error("renewal charged after cancel request; channel-side auto-renewal was not stopped, operator intervention required",
			"workspace_id", wsID, "subscription_ref", event.SubscriptionRef,
			"cancel_requested_at", reqAt, "channel", event.Channel, "event_id", event.ChannelEventID)
	}

	now := s.now()
	interval := domain.IntervalMonthly
	if iv, ok, err := s.repo.LatestPaidOrderInterval(ctx, wsID); err != nil {
		return s.failEvent(ctx, event, err)
	} else if ok {
		interval = domain.BillingInterval(iv)
	}
	expiresAt := addInterval(now, interval, 0)

	var res SubscriptionTxResult
	isTx := false
	if txr, ok := s.repo.(SubscriptionTxRepo); ok {
		isTx = true
		res, err = txr.ApplySubscriptionTx(ctx, wsID, now, SubscriptionTxOpts{
			Event:              &event,
			SubscriptionRef:    event.SubscriptionRef,
			ExpiresAt:          expiresAt,
			UpgradeFromOrderID: event.OrderID,
			Actor:              "webhook:" + event.Channel,
			Reason:             "renewal:" + event.OrderID,
		}, func(tx pgx.Tx, fromPlan, toPlan string) error {
			if s.hooks.OnPlanChangedTx == nil {
				return nil
			}
			return s.hooks.OnPlanChangedTx(ctx, tx, wsID, fromPlan, toPlan)
		})
		if err != nil {
			return s.failEvent(ctx, event, err)
		}
	} else {
		if err := s.repo.SetWorkspaceSubscription(ctx, wsID, event.SubscriptionRef, expiresAt, now); err != nil {
			return s.failEvent(ctx, event, err)
		}
		if event.OrderID != "" && currentPlan == "free" {
			if o, ok, err := s.repo.GetOrder(ctx, event.OrderID); err != nil {
				return s.failEvent(ctx, event, err)
			} else if ok && o.PlanCode != "" && o.PlanCode != currentPlan {
				if err := s.repo.ChangeWorkspacePlan(ctx, wsID, o.PlanCode, "webhook:"+event.Channel,
					"renewal:"+event.OrderID, now, s.planChangedTx(ctx, wsID, o.PlanCode)); err != nil {
					return s.failEvent(ctx, event, err)
				}
				res = SubscriptionTxResult{FromPlan: currentPlan, ToPlan: o.PlanCode, Changed: true}
			}
		}
	}

	if res.Changed && s.hooks.OnPlanChanged != nil {
		if err := s.hooks.OnPlanChanged(ctx, wsID, res.FromPlan, res.ToPlan); err != nil {
			s.log.Error("OnPlanChanged hook failed", "err", err)
		}
	}
	if s.hooks.OnSubscriptionRenewed != nil {
		if err := s.hooks.OnSubscriptionRenewed(ctx, wsID, expiresAt); err != nil {
			s.log.Error("OnSubscriptionRenewed hook failed", "err", err)
		}
	}
	s.auditWS(ctx, wsID, "billing.subscription_renewed", map[string]any{"subscription_ref": event.SubscriptionRef})
	if isTx {
		return nil
	}
	if err := s.repo.MarkEventProcessed(ctx, event.Channel, event.ChannelEventID); err != nil {
		return s.failEvent(ctx, event, err)
	}
	return nil
}

// renewalCheck carries the reconciliation facts for a renewal event.
type renewalCheck struct {
	workspaceID      string
	orderCents       int    // order snapshot amount
	orderCurrency    string // order snapshot currency
	planFound        bool
	planCents        int
	planCurrency     string
	amountMismatch   bool
	currencyMismatch bool
	priceDrift       bool
}

// checkRenewalAmount reconciles a renewal event's amount/currency against the
// order snapshot and the current catalog price. The charge is considered
// consistent when it matches EITHER candidate (coupons/proration and price
// changes synced to the channel both produce legitimate differences from one
// of them). Skipped when the event carries no amount or the order is unknown.
func (s *BillingService) checkRenewalAmount(ctx context.Context, event domain.PaymentEvent) (renewalCheck, error) {
	var rc renewalCheck
	if event.AmountCents <= 0 {
		return rc, nil
	}
	order, ok, err := s.repo.GetOrder(ctx, event.OrderID)
	if err != nil || !ok {
		return rc, err
	}
	rc.workspaceID = order.WorkspaceID
	rc.orderCents = order.AmountCents
	rc.orderCurrency = order.Currency

	plan, planOK, err := s.repo.GetPlan(ctx, order.PlanCode)
	if err != nil {
		return rc, err
	}
	if planOK {
		rc.planFound = true
		rc.planCents = planAmountCents(plan, order.Interval)
		rc.planCurrency = planCurrency(plan, s.cfg.Currency)
	}

	hasAmount := false
	amountOK := false
	if rc.orderCents > 0 {
		hasAmount = true
		if rc.orderCents == event.AmountCents {
			amountOK = true
		}
	}
	if rc.planCents > 0 {
		hasAmount = true
		if rc.planCents == event.AmountCents {
			amountOK = true
		}
	}
	rc.amountMismatch = hasAmount && !amountOK

	if event.Currency != "" {
		currencyOK := false
		hasCurrency := false
		for _, candidate := range []string{rc.orderCurrency, rc.planCurrency} {
			if candidate == "" {
				continue
			}
			hasCurrency = true
			if strings.EqualFold(candidate, event.Currency) {
				currencyOK = true
			}
		}
		rc.currencyMismatch = hasCurrency && !currencyOK
	}

	if rc.planFound && rc.planCents > 0 && rc.orderCents > 0 {
		rc.priceDrift = rc.planCents != rc.orderCents ||
			(rc.planCurrency != "" && rc.orderCurrency != "" && !strings.EqualFold(rc.planCurrency, rc.orderCurrency))
	}
	return rc, nil
}

// auditRenewalPriceDrift reports (log + audit) that the current catalog price
// or currency drifted from the order snapshot the subscription was created at.
// The renewal is not blocked — money was already charged — but an operator
// must sync the channel price (ProductRegistrar.SyncPrice).
func (s *BillingService) auditRenewalPriceDrift(ctx context.Context, event domain.PaymentEvent, rc renewalCheck) {
	if !rc.priceDrift {
		return
	}
	s.log.Warn("renewal price differs from current catalog price; sync the channel price",
		"order_id", event.OrderID, "order_amount_cents", rc.orderCents,
		"plan_price_cents", rc.planCents,
		"order_currency", rc.orderCurrency, "plan_currency", rc.planCurrency,
		"event_amount_cents", event.AmountCents, "event_currency", event.Currency,
		"channel", event.Channel, "event_id", event.ChannelEventID)
	s.audit(ctx, &rc.workspaceID, nil, "billing.plan_price_drift", event.OrderID, map[string]any{
		"order_amount_cents": rc.orderCents, "plan_price_cents": rc.planCents,
		"order_currency": rc.orderCurrency, "plan_currency": rc.planCurrency,
		"event_amount_cents": event.AmountCents, "event_currency": event.Currency,
		"channel": event.Channel,
	})
}

func (s *BillingService) handleCanceled(ctx context.Context, event domain.PaymentEvent) error {
	wsID, fromPlan, ok, err := s.repo.FindWorkspaceBySubscription(ctx, event.SubscriptionRef)
	if err != nil {
		return s.failEvent(ctx, event, err)
	}
	if !ok {
		s.log.Info("cancellation for unknown subscription, ignored", "subscription_ref", event.SubscriptionRef)
		return s.repo.MarkEventProcessed(ctx, event.Channel, event.ChannelEventID)
	}

	now := s.now()
	var res SubscriptionTxResult
	isTx := false
	if txr, ok := s.repo.(SubscriptionTxRepo); ok {
		isTx = true
		res, err = txr.ApplySubscriptionTx(ctx, wsID, now, SubscriptionTxOpts{
			Event:                &event,
			SubscriptionRef:      "",
			TargetPlan:           "free",
			Actor:                "webhook:" + event.Channel,
			Reason:               "subscription:" + event.SubscriptionRef,
			ClearCancelRequested: true,
		}, func(tx pgx.Tx, fromPlan, toPlan string) error {
			if s.hooks.OnPlanChangedTx == nil {
				return nil
			}
			return s.hooks.OnPlanChangedTx(ctx, tx, wsID, fromPlan, toPlan)
		})
		if err != nil {
			return s.failEvent(ctx, event, err)
		}
	} else {
		if err := s.repo.ChangeWorkspacePlan(ctx, wsID, "free", "webhook:"+event.Channel, "subscription:"+event.SubscriptionRef, now, s.planChangedTx(ctx, wsID, "free")); err != nil {
			return s.failEvent(ctx, event, err)
		}
		if err := s.repo.SetWorkspaceSubscription(ctx, wsID, "", time.Time{}, now); err != nil {
			return s.failEvent(ctx, event, err)
		}
		// LC-4: the channel confirmed the subscription ended — any recorded user
		// cancel request is resolved (out of the operator queue).
		if err := s.repo.ClearWorkspaceCancelRequested(ctx, wsID); err != nil {
			return s.failEvent(ctx, event, err)
		}
		res = SubscriptionTxResult{FromPlan: fromPlan, ToPlan: "free", Changed: true}
	}

	if res.Changed && s.hooks.OnPlanChanged != nil {
		if err := s.hooks.OnPlanChanged(ctx, wsID, res.FromPlan, res.ToPlan); err != nil {
			s.log.Error("OnPlanChanged hook failed", "err", err)
		}
	}
	s.auditWS(ctx, wsID, "billing.subscription_canceled", map[string]any{"subscription_ref": event.SubscriptionRef})
	if isTx {
		return nil
	}
	if err := s.repo.MarkEventProcessed(ctx, event.Channel, event.ChannelEventID); err != nil {
		return s.failEvent(ctx, event, err)
	}
	return nil
}

func (s *BillingService) subscriptionExpiry(ctx context.Context, order domain.Order, now time.Time) time.Time {
	if order.Purpose != domain.OrderPurposeSubscription {
		return time.Time{}
	}
	if !isSubscriptionInterval(order.Interval) {
		return time.Time{}
	}
	trialDays := 0
	if plan, ok, err := s.repo.GetPlan(ctx, order.PlanCode); err == nil && ok {
		trialDays = plan.Limits["trial_days"]
	}
	return addInterval(now, order.Interval, trialDays)
}

func addInterval(now time.Time, interval domain.BillingInterval, trialDays int) time.Time {
	switch interval {
	case domain.IntervalYearly:
		if trialDays > 0 {
			return now.AddDate(0, 0, trialDays)
		}
		return now.AddDate(1, 0, 0)
	case domain.IntervalMonthly:
		if trialDays > 0 {
			return now.AddDate(0, 0, trialDays)
		}
		return now.AddDate(0, 1, 0)
	default:
		// one_time (credit packs / metered overage) is not a subscription
		// period and must never be treated as one month.
		return time.Time{}
	}
}

func (s *BillingService) auditWS(ctx context.Context, wsID, action string, meta map[string]any) {
	if s.auditor != nil {
		s.auditor.Record(ctx, &wsID, nil, action, "workspace", wsID, meta)
	}
}

func (s *BillingService) planChangedTx(ctx context.Context, workspaceID, to string) func(pgx.Tx, string) error {
	if s.hooks.OnPlanChangedTx == nil {
		return nil
	}
	h := s.hooks.OnPlanChangedTx
	return func(tx pgx.Tx, from string) error {
		return h(ctx, tx, workspaceID, from, to)
	}
}

type expiryHookRepo interface {
	ExpireDueWorkspacesWithHook(ctx context.Context, now time.Time, limit int, inTx func(tx pgx.Tx, workspaceID, from string) error) ([]ExpiredWorkspace, error)
}

func (s *BillingService) ExpireDueWorkspaces(ctx context.Context, now time.Time, limit int) ([]ExpiredWorkspace, error) {
	var expired []ExpiredWorkspace
	var err error
	if hr, ok := s.repo.(expiryHookRepo); ok && s.hooks.OnPlanChangedTx != nil {
		h := s.hooks.OnPlanChangedTx
		expired, err = hr.ExpireDueWorkspacesWithHook(ctx, now, limit, func(tx pgx.Tx, workspaceID, from string) error {
			return h(ctx, tx, workspaceID, from, "free")
		})
	} else {
		expired, err = s.repo.ExpireDueWorkspaces(ctx, now, limit)
	}
	if err != nil {
		return nil, err
	}
	for _, e := range expired {
		if s.hooks.OnPlanChanged != nil {
			if err := s.hooks.OnPlanChanged(ctx, e.WorkspaceID, e.FromPlan, "free"); err != nil {
				s.log.Error("OnPlanChanged hook failed", "err", err)
			}
		}
		s.auditWS(ctx, e.WorkspaceID, "billing.plan_expired", nil)
	}
	return expired, nil
}

// ExpireStaleOrders sweeps pending orders whose checkout session expired
// (F15: waffo drops abandoned sessions with zero callbacks). No hooks fire —
// a pending order never granted rights, so canceling it changes nothing but
// the order row.
func (s *BillingService) ExpireStaleOrders(ctx context.Context, now time.Time, limit int) ([]string, error) {
	expired, err := s.repo.ExpireStaleOrders(ctx, now, limit)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(expired))
	for _, e := range expired {
		ids = append(ids, e.ID)
		s.log.Info("stale pending order expired", "order_id", e.ID, "workspace_id", e.WorkspaceID)
		s.audit(ctx, &e.WorkspaceID, nil, "billing.order_expired", e.ID, nil)
	}
	return ids, nil
}

type meteredDim struct {
	Dim       string
	UnitCents int
	Included  int
}

const (
	meteredKeyPrefix = "metered_"
	meteredKeyUnit   = "_unit_cents"
	meteredKeyIncl   = "_included"
	// maxMeteredBatches caps the per-call workspace page walk so a large
	// metered population is drained across ticks instead of one unbounded
	// loop.
	maxMeteredBatches = 10
)

func meteredDims(limits map[string]int) []meteredDim {
	byDim := map[string]*meteredDim{}
	for k, v := range limits {
		rest, ok := strings.CutPrefix(k, meteredKeyPrefix)
		if !ok {
			continue
		}
		var dim string
		switch {
		case strings.HasSuffix(rest, meteredKeyUnit):
			dim = strings.TrimSuffix(rest, meteredKeyUnit)
			m := byDim[dim]
			if m == nil {
				m = &meteredDim{Dim: dim}
				byDim[dim] = m
			}
			m.UnitCents = v
		case strings.HasSuffix(rest, meteredKeyIncl):
			dim = strings.TrimSuffix(rest, meteredKeyIncl)
			m := byDim[dim]
			if m == nil {
				m = &meteredDim{Dim: dim}
				byDim[dim] = m
			}
			m.Included = v
		}
	}
	dims := make([]meteredDim, 0, len(byDim))
	for _, m := range byDim {
		if m.UnitCents > 0 {
			dims = append(dims, *m)
		}
	}
	if len(dims) == 0 {
		return nil
	}
	sort.Slice(dims, func(i, j int) bool { return dims[i].Dim < dims[j].Dim })
	return dims
}

func previousMonthPeriod(now time.Time) string {
	first := time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	return first.AddDate(0, -1, 0).Format("2006-01")
}

type OverageItem struct {
	Dim         string
	Used        int64
	Included    int64
	UnitCents   int64
	DisplayName string
	AggType     string
	Unit        string
}

type overageMetaItem struct {
	Dim          string `json:"dim"`
	Used         int64  `json:"used"`
	Included     int64  `json:"included"`
	UnitCents    int64  `json:"unit_cents"`
	OverageUnits int64  `json:"overage_units"`
	OverageCents int64  `json:"overage_cents"`
	DisplayName  string `json:"display_name,omitempty"`
	AggType      string `json:"agg_type,omitempty"`
	Unit         string `json:"unit,omitempty"`
}

func (s *BillingService) CreateOverageOrder(ctx context.Context, workspaceID, period string, items []OverageItem, now time.Time) (domain.Order, bool, error) {
	var amount int64
	meta := []overageMetaItem{}
	for _, it := range items {
		units := it.Used - it.Included
		if units <= 0 || it.UnitCents <= 0 {
			continue
		}
		if units > int64(math.MaxInt32)/it.UnitCents {
			return domain.Order{}, false, fmt.Errorf("billing: overage amount overflow for %s", it.Dim)
		}
		line := units * it.UnitCents
		if line > int64(math.MaxInt32)-amount {
			return domain.Order{}, false, fmt.Errorf("billing: overage total overflow at %s", it.Dim)
		}
		amount += line
		meta = append(meta, overageMetaItem{
			Dim: it.Dim, Used: it.Used, Included: it.Included, UnitCents: it.UnitCents,
			OverageUnits: units, OverageCents: line,
			DisplayName: it.DisplayName, AggType: it.AggType, Unit: it.Unit,
		})
	}
	if amount <= 0 {
		return domain.Order{}, false, nil
	}
	order, created, err := s.repo.InsertOverageOrder(ctx, domain.Order{
		WorkspaceID: workspaceID,
		Interval:    domain.IntervalOneTime,
		Purpose:     domain.OrderPurposeMeteredOverage,
		AmountCents: int(amount),
		Currency:    s.overageCurrency(ctx, workspaceID),
		Channel:     "manual",
		Status:      domain.OrderPending,
		Metadata:    map[string]any{"overage_period": period, "items": meta},
	})
	if err != nil || !created {
		return order, created, err
	}
	if s.hooks.OnMeteredOverage != nil {
		if err := s.hooks.OnMeteredOverage(ctx, workspaceID, order.ID, period, len(meta), amount); err != nil {
			s.log.Error("OnMeteredOverage hook failed", "err", err)
		}
	}
	s.audit(ctx, &workspaceID, nil, "billing.metered_overage", order.ID, map[string]any{
		"period": period, "item_count": len(meta), "amount_cents": amount,
	})
	return order, created, nil
}

func (s *BillingService) MeterDueOverages(ctx context.Context, now time.Time, usage func(ctx context.Context, workspaceID, key, period string) (used, granted int64, err error), limit int) ([]domain.Order, error) {
	if limit <= 0 {
		limit = 50
	}

	meters := map[string]Meter{}
	if s.meters != nil {
		if ms, err := s.meters.ListMeters(ctx); err != nil {
			s.log.Warn("meter registry unavailable, billing without meter metadata", "err", err)
		} else {
			for _, m := range ms {
				meters[m.Slug] = m
			}
		}
	}
	period := previousMonthPeriod(now)
	created := []domain.Order{}
	after := ""
	for batch := 0; batch < maxMeteredBatches; batch++ {
		candidates, err := s.repo.ListMeteredWorkspaces(ctx, period, after, limit)
		if err != nil {
			return created, err
		}
		if len(candidates) == 0 {
			break
		}
		for _, c := range candidates {
			if c.PlanExpiresAt == nil || !c.PlanExpiresAt.After(now) {
				continue
			}
			items := []OverageItem{}
			usageFailed := false
			for _, m := range meteredDims(c.Limits) {
				used, _, err := usage(ctx, c.WorkspaceID, m.Dim, period)
				if err != nil {
					// A partial dimension set must never be billed: the unique
					// (workspace, period) overage order would occupy the period
					// and the missing dimension could never be added later. Skip
					// the whole workspace this round and retry on the next tick.
					s.log.Error("metered usage read failed; skipping workspace this round",
						"workspace", c.WorkspaceID, "dim", m.Dim, "period", period, "err", err)
					usageFailed = true
					break
				}
				item := OverageItem{Dim: m.Dim, Used: used, Included: int64(m.Included), UnitCents: int64(m.UnitCents)}
				if mt, ok := meters[m.Dim]; ok {
					item.DisplayName, item.AggType, item.Unit = mt.DisplayName, mt.AggType, mt.Unit
				}
				items = append(items, item)
			}
			if usageFailed || len(items) == 0 {
				continue
			}
			order, ok, err := s.CreateOverageOrder(ctx, c.WorkspaceID, period, items, now)
			if err != nil {
				s.log.Error("create overage order failed", "workspace", c.WorkspaceID, "period", period, "err", err)
				continue
			}
			if ok {
				created = append(created, order)
			}
		}
		if len(candidates) < limit {
			break
		}
		after = candidates[len(candidates)-1].WorkspaceID
	}
	return created, nil
}

type UsagePreviewItem struct {
	Dim                   string `json:"dim"`
	Used                  int64  `json:"used"`
	Included              int64  `json:"included"`
	UnitCents             int64  `json:"unit_cents"`
	ProjectedOverageCents int64  `json:"projected_overage_cents"`
}

type UsagePreview struct {
	Period              string             `json:"period"`
	Items               []UsagePreviewItem `json:"items"`
	ProjectedTotalCents int64              `json:"projected_total_cents"`
}

func (s *BillingService) UsagePreview(ctx context.Context, workspaceID string, usage func(ctx context.Context, workspaceID, key, period string) (used, granted int64, err error)) (UsagePreview, error) {
	pv := UsagePreview{Period: s.now().UTC().Format("2006-01"), Items: []UsagePreviewItem{}}
	planCode, err := s.repo.GetWorkspacePlan(ctx, workspaceID)
	if err != nil {
		return pv, err
	}
	plan, ok, err := s.repo.GetPlan(ctx, planCode)
	if err != nil {
		return pv, err
	}
	if !ok {
		return pv, nil
	}
	for _, m := range meteredDims(plan.Limits) {
		used, _, err := usage(ctx, workspaceID, m.Dim, pv.Period)
		if err != nil {
			return UsagePreview{}, err
		}
		item := UsagePreviewItem{Dim: m.Dim, Used: used, Included: int64(m.Included), UnitCents: int64(m.UnitCents)}
		if over := used - int64(m.Included); over > 0 {
			item.ProjectedOverageCents = over * int64(m.UnitCents)
		}
		pv.ProjectedTotalCents += item.ProjectedOverageCents
		pv.Items = append(pv.Items, item)
	}
	return pv, nil
}

func (s *BillingService) ListPlans(ctx context.Context) ([]domain.Plan, error) {
	return s.repo.ListPlans(ctx)
}

func (s *BillingService) GetSubscription(ctx context.Context, workspaceID string) (currentPlan string, orders []domain.Order, err error) {
	currentPlan, err = s.repo.GetWorkspacePlan(ctx, workspaceID)
	if err != nil {
		return "", nil, err
	}
	orders, err = s.repo.ListOrdersByWorkspace(ctx, workspaceID, 20)
	return currentPlan, orders, err
}

type CheckoutCanceller interface {
	CancelCheckout(ctx context.Context, sessionRef string) error
}

func (s *BillingService) CancelPendingOrder(ctx context.Context, p *webx.Principal, orderID string) error {
	if p.WorkspaceID == "" {
		return webx.NewValidation("workspace context required")
	}
	order, ok, err := s.repo.GetOrder(ctx, orderID)
	if err != nil || !ok {
		return webx.NewNotFound("order not found")
	}
	if order.WorkspaceID != p.WorkspaceID {
		return webx.NewNotFound("order not found")
	}
	if order.Status != domain.OrderPending {
		return webx.NewConflict("order is not pending")
	}
	if err := s.cancelPendingOrder(ctx, order, "user"); err != nil {
		return err
	}
	s.audit(ctx, &order.WorkspaceID, p, "billing.order_canceled", orderID, nil)
	return nil
}

// cancelPendingOrder revokes the channel-side checkout FIRST (best-effort:
// a channel cancel failure is logged and the local cancel still proceeds) and
// only then flips the local row pending -> canceled. Revoking before the local
// CAS closes the race where a buyer completes payment on a still-open channel
// session right after the local cancel — the money would then arrive on a
// terminal canceled row and be ignored. Admin cancel reuses the same path.
func (s *BillingService) cancelPendingOrder(ctx context.Context, order domain.Order, canceledBy string) error {
	if order.ChannelRef != "" {
		if ch, ok := s.channels.Get(order.Channel); ok {
			if cc, ok := ch.(CheckoutCanceller); ok {
				if cerr := cc.CancelCheckout(ctx, order.ChannelRef); cerr != nil {
					s.log.Warn("channel checkout cancel failed (session will expire)",
						"order_id", order.ID, "channel", order.Channel, "err", cerr)
				}
			}
		}
	}
	return s.repo.CancelOrder(ctx, order.ID, domain.OrderPending, canceledBy, s.now())
}

func slicesContains(items []string, want string) bool {
	for _, it := range items {
		if it == want {
			return true
		}
	}
	return false
}

func planAmountCents(plan domain.Plan, interval domain.BillingInterval) int {
	var key string
	switch interval {
	case domain.IntervalYearly:
		key = "price_yearly_cents"
	case domain.IntervalOneTime:
		key = "price_one_time_cents"
	default:
		key = "price_monthly_cents"
	}
	if v, ok := plan.Limits[key]; ok {
		return v
	}
	return 0
}

// PlanPriceCents is the exported planPriceCents lookup (BC-7): checkout, the
// admin catalog view and channel ProductRegistrar implementations all price a
// plan+interval from the same DB limits keys.
func PlanPriceCents(plan domain.Plan, interval domain.BillingInterval) int {
	return planAmountCents(plan, interval)
}

// channelCurrencyAllowed reports whether the channel's declared Currencies
// (ChannelCaps, empty = no restriction) accept the given currency
// (case-insensitive). Non-capability channels are unrestricted.
func channelCurrencyAllowed(ch PaymentChannel, currency string) bool {
	viewer, ok := ch.(ChannelCapabilityViewer)
	if !ok || len(viewer.Capabilities().Currencies) == 0 {
		return true
	}
	for _, c := range viewer.Capabilities().Currencies {
		if strings.EqualFold(c, currency) {
			return true
		}
	}
	return false
}

// errChannelCurrencyUnsupported is the register-product currency gate's 400
// (billing fix #7): failing BEFORE the channel REST call keeps a CNY plan from
// registering successfully on a USD-only channel and then hard-failing every
// checkout at the cashier.
func errChannelCurrencyUnsupported(channelName, currency, planCode string) error {
	return webx.NewValidation(fmt.Sprintf(
		"渠道 %s 不支持币种 %s（套餐 %s）：请先调整套餐币种或在渠道侧开通该币种，再注册渠道商品",
		channelName, currency, planCode))
}

// resolveChannelProduct fills the CheckoutRequest.ChannelProductID for
// catalog-based channels (BC-7): mapping hit → use it; miss + AutoRegister
// + ProductRegistrar → register and persist; anything else → validation
// error naming the channel and pointing at the admin registration page
// (F4: the one-off create-products script becomes a button).
func (s *BillingService) resolveChannelProduct(ctx context.Context, channel PaymentChannel, channelName string, plan domain.Plan, interval domain.BillingInterval, amount int) (string, error) {
	viewer, ok := channel.(ChannelCapabilityViewer)
	if !ok || !viewer.Capabilities().CatalogBased {
		return "", nil // ad-hoc priced channel (stripe/manual): no catalog to resolve
	}
	if currency := planCurrency(plan, s.cfg.Currency); !channelCurrencyAllowed(channel, currency) {
		return "", errChannelCurrencyUnsupported(channelName, currency, plan.Code)
	}
	if p, ok, err := s.repo.GetChannelProduct(ctx, channelName, plan.Code, interval); err != nil {
		return "", err
	} else if ok {
		return p.ChannelProductID, nil
	} else if res, isStatic := channel.(StaticProductResolver); isStatic {
		// BC-7 fallback order fix: DB mapping > ADAPTER STATIC product >
		// auto-register > error. The static tier honors env-only wiring
		// without forcing AutoRegisterCatalog (which would duplicate
		// manually curated channel-side products); before this seam the
		// service 400'd here while the adapter's identical fallback sat
		// unreachable behind the error (shuijing prod incident 2026-10-26).
		if id := res.StaticProductID(plan.Code, interval); id != "" {
			return id, nil
		}
	}
	reg, ok := channel.(ProductRegistrar)
	if ok && s.cfg.AutoRegisterCatalog {
		// check+register+upsert 原子化（billing fix #12）：渠道 REST 在 per-mapping
		// advisory lock 内串行，并发双击只有一次真正注册。
		id, existed, err := s.repo.RegisterChannelProductAtomic(ctx, channelName, plan.Code, interval,
			func(ctx context.Context) (string, error) { return reg.RegisterProduct(ctx, plan, interval) },
			amount, s.now())
		if err != nil {
			return "", fmt.Errorf("register channel product: %w", err)
		}
		if existed {
			return id, nil // 并发赢家已落映射：直接复用
		}
		s.audit(ctx, nil, nil, "billing.channel_product_auto_registered", plan.Code, map[string]any{
			"channel": channelName, "interval": string(interval), "channel_product_id": id,
		})
		return id, nil
	}
	return "", webx.NewValidation(fmt.Sprintf(
		"渠道 %s 尚未注册套餐 %s（%s）的渠道商品，请管理员在后台计费 → 渠道页完成商品注册后再发起支付",
		channelName, plan.Code, string(interval)))
}

func planCurrency(plan domain.Plan, fallback string) string {
	if plan.Currency != "" {
		return plan.Currency
	}
	return fallback
}

func (s *BillingService) overageCurrency(ctx context.Context, workspaceID string) string {
	planCode, err := s.repo.GetWorkspacePlan(ctx, workspaceID)
	if err != nil {
		s.log.Warn("overage currency: read workspace plan failed, fallback to config currency",
			"workspace", workspaceID, "err", err)
		return s.cfg.Currency
	}
	plan, ok, err := s.repo.GetPlan(ctx, planCode)
	if err != nil || !ok {
		return s.cfg.Currency
	}
	return planCurrency(plan, s.cfg.Currency)
}
