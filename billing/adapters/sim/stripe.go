package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
)

// Stripe is the simstripe channel: mirrors billing/adapters/stripe's event
// envelope and five-laws mapping.
//
// Envelope (same shape as real Stripe): {id(evt_xxx), type,
// data{object{...}}}, the object varies by event family: checkout.session /
// invoice / charge / subscription. Order lookup relies on the checkout session
// metadata.order_id (local order UUID); invoice renewals prefer
// parent.subscription_details.metadata.order_id and also accept lines
// metadata.
//
// Event mapping (same as real stripe):
//
//	checkout.session.completed → checkout.completed (amount_total,
//	  metadata.order_id,payment_intent,subscription; payment_status other than
//	  paid/no_payment_required → ignored)
//	invoice.paid               → subscription.renewed (subscription_cycle only;
//	  amount_paid, subscription ref, lines order_id; other billing_reason → ignored)
//	invoice.payment_failed     → subscription.payment_failed (amount_due,
//	  subscription ref, order_id metadata)
//	checkout.session.async_payment_failed → payment.failed
//	charge.refunded            → refund.created (refunded=true full refund only;
//	  stable payment_intent lookup anchor shared with checkout, metadata
//	  order_id, amount_refunded; partial refund → ignored)
//	customer.subscription.deleted → subscription.canceled (subscription id)
//	payment_intent.payment_failed / everything else → ignored
//
// Idempotency key: ChannelEventID = evt.id (real stripe event ids are
// globally unique on their own, so no type prefix).
type Stripe struct {
	*core
}

// NewStripe 构造 simstripe 渠道。
func NewStripe(cfg coreConfig) *Stripe { return &Stripe{core: newCore(NameStripe, cfg)} }

func (c *Stripe) Name() string { return NameStripe }

func (c *Stripe) Capabilities() app.ChannelCaps {
	// 952 > manual(900)：排在一切真渠道之后,不挤占推荐位。
	return app.ChannelCaps{CatalogBased: false, SupportsCancelURL: true, DisplayOrder: 952}
}

func (c *Stripe) ChannelConfig() app.ChannelConfigInfo { return c.core.channelConfig() }

func (c *Stripe) ConfigSchema() []app.FieldSpec { return c.core.configSchema(EnvStripeSecret) }

func (c *Stripe) EnvProvidedKeys() []string { return c.core.envProvidedKeys(EnvStripeSecret) }

// CreateCheckout 返回本地 approve URL、cs_sim_* 会话引用、可配置 ExpiresAt
// （默认 1h）。订阅引用按会话确定性派生（sub_sim_* 同序号）——真 stripe 的
// subscription 由会话创建,sim 用同源序号保持「会话→订阅」可对应。
func (c *Stripe) CreateCheckout(_ context.Context, req app.CheckoutRequest) (domain.CheckoutSession, error) {
	order := req.Order
	ref := c.nextID("cs_sim_")
	return domain.CheckoutSession{
		OrderID:    order.ID,
		Channel:    c.Name(),
		ActionURL:  c.approveURL(order.ID),
		SessionRef: ref,
		ExpiresAt:  time.Now().UTC().Add(c.ttl),
	}, nil
}

// stripeEnvelope：真 Stripe webhook 顶层信封。
type stripeEnvelope struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Data struct {
		Object json.RawMessage `json:"object"`
	} `json:"data"`
}

// 各事件族的 object 形态（镜像 stripe-go 类型里映射用到的字段）。
type stripeSessionObject struct {
	ID            string            `json:"id"`
	Object        string            `json:"object"`
	PaymentStatus string            `json:"payment_status"`
	AmountTotal   int64             `json:"amount_total"`
	Currency      string            `json:"currency"`
	Metadata      map[string]string `json:"metadata"`
	PaymentIntent string            `json:"payment_intent"`
	Subscription  string            `json:"subscription"`
}

type stripeInvoiceObject struct {
	ID            string               `json:"id"`
	Object        string               `json:"object"`
	Subscription  string               `json:"subscription"`
	BillingReason string               `json:"billing_reason"`
	AmountPaid    int64                `json:"amount_paid"`
	AmountDue     int64                `json:"amount_due"`
	Currency      string               `json:"currency"`
	Parent        *stripeInvoiceParent `json:"parent"`
	Lines         struct {
		Data []struct {
			Metadata map[string]string `json:"metadata"`
		} `json:"data"`
	} `json:"lines"`
}

type stripeInvoiceParent struct {
	SubscriptionDetails *stripeInvoiceParentDetails `json:"subscription_details"`
}

type stripeInvoiceParentDetails struct {
	// Subscription is either a bare id string or an expanded subscription
	// object (stripe-go unmarshals both; mirror that tolerance).
	Subscription json.RawMessage   `json:"subscription"`
	Metadata     map[string]string `json:"metadata"`
}

func parseStripeSubscriptionRef(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && s != "" {
		return s
	}
	var sub struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &sub) == nil {
		return sub.ID
	}
	return ""
}

// invoiceSubRef mirrors the real adapter: new Basil parent.subscription_details
// shape first, legacy top-level subscription as fallback.
func (obj *stripeInvoiceObject) invoiceSubRef() string {
	if obj.Parent != nil && obj.Parent.SubscriptionDetails != nil {
		if ref := parseStripeSubscriptionRef(obj.Parent.SubscriptionDetails.Subscription); ref != "" {
			return ref
		}
	}
	return obj.Subscription
}

// invoiceOrderID mirrors the real adapter: line item metadata first, then the
// subscription metadata snapshot in parent.subscription_details.metadata.
func (obj *stripeInvoiceObject) invoiceOrderID() string {
	for _, li := range obj.Lines.Data {
		if li.Metadata["order_id"] != "" {
			return li.Metadata["order_id"]
		}
	}
	if obj.Parent != nil && obj.Parent.SubscriptionDetails != nil {
		return obj.Parent.SubscriptionDetails.Metadata["order_id"]
	}
	return ""
}

type stripeChargeObject struct {
	ID             string            `json:"id"`
	Object         string            `json:"object"`
	PaymentIntent  string            `json:"payment_intent"`
	Currency       string            `json:"currency"`
	AmountRefunded int64             `json:"amount_refunded"`
	Refunded       bool              `json:"refunded"`
	Metadata       map[string]string `json:"metadata,omitempty"`
}

type stripePaymentIntentObject struct {
	ID       string            `json:"id"`
	Object   string            `json:"object"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

type stripeSubscriptionObject struct {
	ID     string `json:"id"`
	Object string `json:"object"`
	Status string `json:"status"`
}

// ParseWebhook：验签 → 解码 → 五律映射。
func (c *Stripe) ParseWebhook(_ context.Context, req app.WebhookRequest) (domain.PaymentEvent, error) {
	if err := verifySignature(c.secret, req.Header, req.Body); err != nil {
		return domain.PaymentEvent{}, err
	}
	var env stripeEnvelope
	if err := json.Unmarshal(req.Body, &env); err != nil {
		return domain.PaymentEvent{}, fmt.Errorf("simstripe: decode webhook payload: %w", err)
	}
	if len(env.Data.Object) == 0 {
		return domain.PaymentEvent{}, fmt.Errorf("simstripe: webhook event missing data.object")
	}

	ev := domain.PaymentEvent{
		Channel:        c.Name(),
		ChannelEventID: env.ID, // 真 stripe 事件 id 全局唯一
	}
	var rawObj map[string]any
	_ = json.Unmarshal(env.Data.Object, &rawObj)
	ev.Payload = map[string]any{"type": env.Type, "object": rawObj}

	switch env.Type {
	case "checkout.session.completed", "checkout.session.async_payment_succeeded":
		var obj stripeSessionObject
		if err := json.Unmarshal(env.Data.Object, &obj); err != nil {
			return domain.PaymentEvent{}, fmt.Errorf("simstripe: decode checkout session: %w", err)
		}
		if obj.PaymentStatus != "" && obj.PaymentStatus != "paid" && obj.PaymentStatus != "no_payment_required" {
			ev.Type = "ignored" // unpaid/processing 等中间态
			return ev, nil
		}
		ev.Type = domain.EventCheckoutCompleted
		ev.OrderID = obj.Metadata["order_id"]
		ev.ChannelRef = obj.ID
		ev.AmountCents = int(obj.AmountTotal)
		ev.Currency = obj.Currency
		ev.PaymentIntentRef = obj.PaymentIntent
		ev.SubscriptionRef = obj.Subscription
	case "checkout.session.async_payment_failed":
		var obj stripeSessionObject
		if err := json.Unmarshal(env.Data.Object, &obj); err != nil {
			return domain.PaymentEvent{}, fmt.Errorf("simstripe: decode checkout session: %w", err)
		}
		ev.Type = domain.EventPaymentFailed
		ev.OrderID = obj.Metadata["order_id"]
		ev.ChannelRef = obj.ID
		ev.PaymentIntentRef = obj.PaymentIntent
	case "invoice.paid":
		var obj stripeInvoiceObject
		if err := json.Unmarshal(env.Data.Object, &obj); err != nil {
			return domain.PaymentEvent{}, fmt.Errorf("simstripe: decode invoice: %w", err)
		}
		// Mirror the real adapter: only subscription_cycle invoices extend the
		// subscription (subscription_create / trial-start invoices are ignored).
		if obj.BillingReason != "subscription_cycle" {
			ev.Type = "ignored"
			return ev, nil
		}
		ev.Type = domain.EventSubscriptionRenewed
		ev.SubscriptionRef = obj.invoiceSubRef()
		ev.AmountCents = int(obj.AmountPaid)
		ev.Currency = obj.Currency
		ev.OrderID = obj.invoiceOrderID()
	case "invoice.payment_failed", "invoice.payment_action_required":
		var obj stripeInvoiceObject
		if err := json.Unmarshal(env.Data.Object, &obj); err != nil {
			return domain.PaymentEvent{}, fmt.Errorf("simstripe: decode invoice: %w", err)
		}
		ev.Type = domain.EventSubscriptionPaymentFailed
		ev.SubscriptionRef = obj.invoiceSubRef()
		ev.AmountCents = int(obj.AmountDue)
		ev.Currency = obj.Currency
		ev.OrderID = obj.invoiceOrderID()
	case "charge.refunded":
		var obj stripeChargeObject
		if err := json.Unmarshal(env.Data.Object, &obj); err != nil {
			return domain.PaymentEvent{}, fmt.Errorf("simstripe: decode charge: %w", err)
		}
		// Mirror the real adapter: only a fully refunded charge triggers the
		// terminal refund (partial refunds are ignored).
		if !obj.Refunded {
			ev.Type = "ignored"
			return ev, nil
		}
		ev.Type = domain.EventRefundCreated
		ev.OrderID = obj.Metadata["order_id"]
		ev.ChannelRef = obj.PaymentIntent
		ev.PaymentIntentRef = obj.PaymentIntent
		ev.Currency = obj.Currency
		ev.AmountCents = int(obj.AmountRefunded)
	case "customer.subscription.deleted":
		var obj stripeSubscriptionObject
		if err := json.Unmarshal(env.Data.Object, &obj); err != nil {
			return domain.PaymentEvent{}, fmt.Errorf("simstripe: decode subscription: %w", err)
		}
		ev.Type = domain.EventSubscriptionCanceled
		ev.SubscriptionRef = obj.ID
	default:
		ev.Type = "ignored" // payment_intent.payment_failed is attempt-level (retryable) in the real adapter too
	}
	return ev, nil
}

// buildStripeEvent 由 Harness 的 eventInput 构造签名前信封（包内共用）。
// simstripe 的金额旋钮 Amount 是展示字符串（"45.00"/"4,500" 畸形），对象内
// amount_* 是整数分——统一经 amountCents() 解析（畸形串 → 0 → 不可对账
// 路径），复刻「信封字符串不可解析」的行为。
func buildStripeEvent(in eventInput) []byte {
	var obj any
	amountCents := int64(in.amountCents())
	payStatus := in.paymentStatus
	if payStatus == "" {
		payStatus = "paid"
	}
	switch in.eventType {
	case "checkout.session.completed", "checkout.session.async_payment_succeeded", "checkout.session.async_payment_failed":
		ps := payStatus
		if in.eventType == "checkout.session.async_payment_failed" {
			ps = "unpaid"
		}
		obj = stripeSessionObject{
			ID:            in.channelRef,
			Object:        "checkout.session",
			PaymentStatus: ps,
			AmountTotal:   amountCents,
			Currency:      in.currency,
			Metadata:      map[string]string{"order_id": in.orderID},
			PaymentIntent: in.paymentIntent(),
			Subscription:  in.subRef(),
		}
	case "invoice.paid", "invoice.payment_failed", "invoice.payment_action_required":
		br := in.billingReason
		if br == "" {
			br = "subscription_cycle"
		}
		inv := stripeInvoiceObject{
			ID:            "in_sim_" + in.eventID,
			Object:        "invoice",
			Subscription:  in.subRef(),
			BillingReason: br,
			AmountPaid:    amountCents,
			AmountDue:     amountCents,
			Currency:      in.currency,
		}
		inv.Parent = &stripeInvoiceParent{
			SubscriptionDetails: &stripeInvoiceParentDetails{Metadata: map[string]string{"order_id": in.orderID}},
		}
		subRaw, _ := json.Marshal(in.subRef())
		inv.Parent.SubscriptionDetails.Subscription = subRaw
		inv.Lines.Data = []struct {
			Metadata map[string]string `json:"metadata"`
		}{{Metadata: map[string]string{"order_id": in.orderID}}}
		obj = inv
	case "charge.refunded":
		obj = stripeChargeObject{
			ID:             "ch_sim_" + in.eventID,
			Object:         "charge",
			PaymentIntent:  in.paymentIntent(),
			Currency:       in.currency,
			AmountRefunded: amountCents,
			Refunded:       !in.partialRefund,
			Metadata:       map[string]string{"order_id": in.orderID},
		}
	case "payment_intent.payment_failed":
		obj = stripePaymentIntentObject{
			ID:       in.paymentIntent(),
			Object:   "payment_intent",
			Metadata: map[string]string{"order_id": in.orderID},
		}
	case "customer.subscription.deleted":
		obj = stripeSubscriptionObject{ID: in.subRef(), Object: "subscription", Status: "canceled"}
	default:
		obj = map[string]any{"id": in.channelRef, "object": "sim.unknown"}
	}
	env := stripeEnvelope{ID: in.eventID, Type: in.eventType}
	env.Data.Object, _ = json.Marshal(obj)
	body, _ := json.Marshal(env)
	return body
}

var (
	_ app.PaymentChannel          = (*Stripe)(nil)
	_ app.ChannelCapabilityViewer = (*Stripe)(nil)
	_ app.ChannelConfigViewer     = (*Stripe)(nil)
	_ app.ChannelSchemaViewer     = (*Stripe)(nil)
	_ app.ChannelEnvViewer        = (*Stripe)(nil)
	_ Signer                      = (*Stripe)(nil)
)
