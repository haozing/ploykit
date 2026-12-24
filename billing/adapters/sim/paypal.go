package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/billing/money"
)

// Paypal is the simpaypal channel: mirrors billing/adapters/paypal's event
// envelope and five-laws mapping.
//
// Envelope (same shape as real PayPal): {id(WH-xxx, event-level unique),
// event_type, resource_type, resource{id, status, custom_id,
// billing_agreement_id, amount{currency,total}, sale_id,
// total_refunded_amount{...}}}. Subscription identity: custom_id = local
// order id (injected when creating the subscription, echoed verbatim on
// BILLING.SUBSCRIPTION.*); billing_agreement_id = subscription id (the
// junction for PAYMENT.SALE.*).
//
// Event mapping (same as real paypal):
//
//	BILLING.SUBSCRIPTION.ACTIVATED → checkout.completed (fills the first-period
//	  amount when the payload carries billing_info.last_payment; otherwise AmountCents=0 takes the ignore path)
//	PAYMENT.SALE.COMPLETED → subscription.renewed (OrderID=custom_id,
//	  SubscriptionRef=billing_agreement_id, amount=resource.amount,
//	  PaymentIntentRef=sale id for refund lookup)
//	BILLING.SUBSCRIPTION.CANCELLED → subscription.canceled
//	PAYMENT.SALE.REFUNDED → refund.created (amount=amount, falling back to
//	  total_refunded_amount when missing; resource.id is the refund id RE-*,
//	  sale_id is the refunded sale; order lookup prefers custom_id /
//	  billing_agreement_id, otherwise falls back to sale_id)
//	everything else → ignored
//
// See the package doc for signature verification differences: real paypal
// calls the verify-webhook-signature API, sim uses an X-Sim-Signature HMAC —
// verification semantics (over the raw body, reject on failure) are identical.
type Paypal struct {
	*core
}

// NewPaypal 构造 simpaypal 渠道。
func NewPaypal(cfg coreConfig) *Paypal { return &Paypal{core: newCore(NamePaypal, cfg)} }

func (c *Paypal) Name() string { return NamePaypal }

func (c *Paypal) Capabilities() app.ChannelCaps {
	// 951 > manual(900)：排在一切真渠道与 manual 之后,不挤占推荐位。
	return app.ChannelCaps{CatalogBased: false, SupportsCancelURL: true, DisplayOrder: 951}
}

func (c *Paypal) ChannelConfig() app.ChannelConfigInfo { return c.core.channelConfig() }

func (c *Paypal) ConfigSchema() []app.FieldSpec { return c.core.configSchema(EnvPaypalSecret) }

func (c *Paypal) EnvProvidedKeys() []string { return c.core.envProvidedKeys(EnvPaypalSecret) }

// CreateCheckout 返回本地 approve URL、SUB-SIM-* 会话引用（= 真渠道的
// 订阅 id SUB-xxx,也是 SALE 事件的 billing_agreement_id）、可配置 ExpiresAt
// （默认 1h）。
func (c *Paypal) CreateCheckout(_ context.Context, req app.CheckoutRequest) (domain.CheckoutSession, error) {
	order := req.Order
	ref := c.nextID("SUB-SIM-")
	return domain.CheckoutSession{
		OrderID:    order.ID,
		Channel:    c.Name(),
		ActionURL:  c.approveURL(order.ID),
		SessionRef: ref,
		ExpiresAt:  time.Now().UTC().Add(c.ttl),
	}, nil
}

// paypalEnvelope / paypalResource / flexMoney：真 PayPal webhook 载荷的镜像。
type paypalEnvelope struct {
	ID           string          `json:"id"`
	EventType    string          `json:"event_type"`
	ResourceType string          `json:"resource_type"`
	Resource     json.RawMessage `json:"resource"`
}

type paypalResource struct {
	ID                 string             `json:"id"`
	Status             string             `json:"status"`
	State              string             `json:"state"`
	CustomID           string             `json:"custom_id"`
	BillingAgreementID string             `json:"billing_agreement_id"`
	Amount             *flexMoney         `json:"amount"`
	SaleID             string             `json:"sale_id"`
	TotalRefundedAmt   *flexMoney         `json:"total_refunded_amount"`
	BillingInfo        *paypalBillingInfo `json:"billing_info"`
}

// paypalBillingInfo mirrors the subscription billing summary (last_payment is
// the amount actually charged for the first period, when present).
type paypalBillingInfo struct {
	LastPayment *struct {
		Amount *flexMoney `json:"amount"`
	} `json:"last_payment"`
}

// flexMoney 兼容 v1 {currency,total} / v2 {currency_code,value} 两代金额形态。
type flexMoney struct {
	CurrencyCode string `json:"currency_code,omitempty"`
	Currency     string `json:"currency,omitempty"`
	Value        string `json:"value,omitempty"`
	Total        string `json:"total,omitempty"`
}

func (m *flexMoney) amount() string {
	if m == nil {
		return ""
	}
	if strings.TrimSpace(m.Value) != "" {
		return m.Value
	}
	return m.Total
}

func (m *flexMoney) currency() string {
	if m == nil {
		return ""
	}
	if m.CurrencyCode != "" {
		return m.CurrencyCode
	}
	return m.Currency
}

// resourceTypeOf 给资源对象标上真 PayPal 载荷的 resource_type。
func resourceTypeOf(eventType string) string {
	switch {
	case eventType == "BILLING.SUBSCRIPTION.ACTIVATED", eventType == "BILLING.SUBSCRIPTION.CANCELLED":
		return "subscription"
	case eventType == "PAYMENT.SALE.COMPLETED":
		return "sale"
	case eventType == "PAYMENT.SALE.REFUNDED":
		return "refund"
	}
	return "unknown"
}

// ParseWebhook：验签 → 解码 → 五律映射。ChannelEventID = event_type + ":" + id
// （五律 4:PayPal 资源 id 在同一对象的不同事件间复用,不拼类型会吞事件）。
func (c *Paypal) ParseWebhook(_ context.Context, req app.WebhookRequest) (domain.PaymentEvent, error) {
	if err := verifySignature(c.secret, req.Header, req.Body); err != nil {
		return domain.PaymentEvent{}, err
	}
	var env paypalEnvelope
	if err := json.Unmarshal(req.Body, &env); err != nil {
		return domain.PaymentEvent{}, fmt.Errorf("simpaypal: decode webhook payload: %w", err)
	}
	var res paypalResource
	if len(env.Resource) > 0 {
		if err := json.Unmarshal(env.Resource, &res); err != nil {
			return domain.PaymentEvent{}, fmt.Errorf("simpaypal: decode webhook resource: %w", err)
		}
	}

	ev := domain.PaymentEvent{
		Channel:        c.Name(),
		ChannelEventID: env.EventType + ":" + env.ID, // 五律 4:拼类型
		Payload:        map[string]any{"mode": "test"},
	}
	switch env.EventType {
	case "BILLING.SUBSCRIPTION.ACTIVATED":
		// First payment received: grant entitlement + store the subscription
		// reference; when the payload carries billing_info.last_payment, fill
		// in the first-period amount actually paid (aligned with the real
		// paypal adapter); otherwise AmountCents=0.
		ev.Type = domain.EventCheckoutCompleted
		ev.OrderID = res.CustomID
		ev.SubscriptionRef = res.ID
		ev.ChannelRef = res.ID
		if res.BillingInfo != nil && res.BillingInfo.LastPayment != nil && res.BillingInfo.LastPayment.Amount != nil {
			ev.AmountCents = money.ParseAmountForCurrency(res.BillingInfo.LastPayment.Amount.amount(), res.BillingInfo.LastPayment.Amount.currency())
			ev.Currency = res.BillingInfo.LastPayment.Amount.currency()
		}
	case "PAYMENT.SALE.COMPLETED":
		ev.Type = domain.EventSubscriptionRenewed
		ev.OrderID = res.CustomID
		ev.SubscriptionRef = res.BillingAgreementID
		ev.ChannelRef = res.BillingAgreementID
		ev.AmountCents = money.ParseAmountForCurrency(res.Amount.amount(), res.Amount.currency())
		ev.Currency = res.Amount.currency()
		ev.PaymentIntentRef = res.ID // sale id:退款反查锚
	case "BILLING.SUBSCRIPTION.CANCELLED":
		ev.Type = domain.EventSubscriptionCanceled
		ev.OrderID = res.CustomID
		ev.SubscriptionRef = res.ID
		ev.ChannelRef = res.ID
	case "PAYMENT.SALE.REFUNDED":
		// Mirror the real adapter: only completed refunds are processed; the
		// refund id (RE-*) is never used as a channel ref; custom_id (when
		// present) is the order lookup key, otherwise sale_id + agreement id.
		if state := strings.ToLower(strings.TrimSpace(res.State)); state != "" && state != "completed" {
			ev.Type = "ignored"
			return ev, nil
		}
		ev.Type = domain.EventRefundCreated
		amount, cur := res.Amount.amount(), res.Amount.currency()
		if amount == "" {
			amount, cur = res.TotalRefundedAmt.amount(), res.TotalRefundedAmt.currency()
		}
		ev.AmountCents = money.ParseAmountForCurrency(amount, cur)
		ev.Currency = cur
		ev.OrderID = res.CustomID
		if res.BillingAgreementID != "" {
			ev.ChannelRef = res.BillingAgreementID
			ev.SubscriptionRef = res.BillingAgreementID
		}
		if res.SaleID != "" {
			ev.PaymentIntentRef = res.SaleID
		}
	default:
		ev.Type = "ignored" // SUSPENDED/EXPIRED/PAYMENT.FAILED/DISPUTE.*/…
	}
	return ev, nil
}

// buildPaypalEvent 由 Harness 的 eventInput 构造签名前信封（包内共用）。
// dropAgreementID / dropCustomID 复刻「个别载荷缺失」形态；totalRefundedShape
// 切换退款金额的两种真实形态（本次退款额 amount vs 累计退款额
// total_refunded_amount——真 PayPal 载荷两种都存在）。
func buildPaypalEvent(in eventInput) []byte {
	res := paypalResource{
		ID:       in.paypalResourceID(),
		CustomID: in.customID(),
	}
	switch in.eventType {
	case "BILLING.SUBSCRIPTION.ACTIVATED":
		res.Status = "ACTIVE"
	case "BILLING.SUBSCRIPTION.CANCELLED":
		res.Status = "CANCELLED"
	case "PAYMENT.SALE.COMPLETED":
		res.BillingAgreementID = in.agreementID()
		res.Amount = &flexMoney{Currency: in.currency, Total: in.amount}
	case "PAYMENT.SALE.REFUNDED":
		res.State = "completed"
		if !in.dropAgreementID {
			res.BillingAgreementID = in.agreementID()
		}
		res.SaleID = in.saleID
		if in.totalRefundedShape {
			res.TotalRefundedAmt = &flexMoney{Currency: in.currency, Total: in.amount}
		} else {
			res.Amount = &flexMoney{Currency: in.currency, Total: in.amount}
		}
	}
	env := paypalEnvelope{
		ID:           in.eventID, // WH-xxx,事件级唯一
		EventType:    in.eventType,
		ResourceType: resourceTypeOf(in.eventType),
	}
	env.Resource, _ = json.Marshal(res)
	body, _ := json.Marshal(env)
	return body
}

var (
	_ app.PaymentChannel          = (*Paypal)(nil)
	_ app.ChannelCapabilityViewer = (*Paypal)(nil)
	_ app.ChannelConfigViewer     = (*Paypal)(nil)
	_ app.ChannelSchemaViewer     = (*Paypal)(nil)
	_ app.ChannelEnvViewer        = (*Paypal)(nil)
	_ Signer                      = (*Paypal)(nil)
)
