package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/billing/money"
)

// Waffo is the simwaffo channel: mirrors billing/adapters/waffo's event
// envelope and five-laws mapping.
//
// Envelope (same shape as real waffo): {id(order-level, identical across
// periods!), eventId(period-level unique), eventType, mode, timestamp,
// data{orderId, chargedAmount, currency, periodNumber, refundedAmount,
// orderMetadata{order_id}}}. Order lookup relies on
// data.orderMetadata.order_id passed back from the checkout session
// metadata.order_id (local order UUID).
//
// Event mapping (aligned with real waffo's five-laws mapping; the only
// intentional differences are HMAC signature transport and
// CatalogBased=false, see the package doc):
//
//	subscription.activated         → checkout.completed(with amount, stores subscription ref=orderId)
//	subscription.payment_succeeded → periodNumber>1: subscription.renewed
//	                                periodNumber==1: ignored(already covered by activated)
//	subscription.canceled          → subscription.canceled
//	refund.succeeded               → refund.created(refundedAmount; subscription refunds carry the subscription ref)
//	everything else (including order.completed) → ignored (real waffo likewise keeps the reserved one_time branch ignored)
//
// Idempotency key (five-law 4, same semantics as real waffo):
// ChannelEventID = eventType + ":" + eventId (falls back to the top-level id
// when eventId is missing). All periods of the same subscription order share
// the same top-level id and differ only in eventId — falling back to the
// top-level id would swallow renewals from period 2 onward as duplicates.
type Waffo struct {
	*core
}

// NewWaffo 构造 simwaffo 渠道。
func NewWaffo(cfg coreConfig) *Waffo { return &Waffo{core: newCore(NameWaffo, cfg)} }

func (c *Waffo) Name() string { return NameWaffo }

func (c *Waffo) Capabilities() app.ChannelCaps {
	// DisplayOrder 950：排在 manual(900) 之后——sim 渠道永不挤占真渠道的
	// /config billing_channels 推荐位。CatalogBased=false（见包注释）。
	return app.ChannelCaps{CatalogBased: false, SupportsCancelURL: false, DisplayOrder: 950}
}

func (c *Waffo) ChannelConfig() app.ChannelConfigInfo { return c.core.channelConfig() }

func (c *Waffo) ConfigSchema() []app.FieldSpec { return c.core.configSchema(EnvWaffoSecret) }

func (c *Waffo) EnvProvidedKeys() []string { return c.core.envProvidedKeys(EnvWaffoSecret) }

// CreateCheckout returns the local approve URL, a sess_sim_* session
// reference (= the real channel's checkout sessionId, a distinct identifier
// space from the subscription order id ORD-SIM-*), and a configurable
// ExpiresAt (default 1h). Activation/renewal/cancel events use the stable
// subscription reference ORD-SIM-* (deterministically derived from the
// session reference) as data.orderId, faithfully reproducing real waffo's
// dual-identifier reality.
func (c *Waffo) CreateCheckout(_ context.Context, req app.CheckoutRequest) (domain.CheckoutSession, error) {
	order := req.Order
	ref := c.nextID("sess_sim_")
	expires := time.Now().UTC().Add(c.ttl)
	return domain.CheckoutSession{
		OrderID:    order.ID,
		Channel:    c.Name(),
		ActionURL:  c.approveURL(order.ID),
		SessionRef: ref,
		ExpiresAt:  expires,
	}, nil
}

// waffoEnvelope / waffoData：真 waffo webhook 载荷的镜像（仅保留映射用到的
// 字段；orderMetadata.order_id 是订单反查键）。
type waffoEnvelope struct {
	ID        string    `json:"id"`
	EventID   string    `json:"eventId"`
	EventType string    `json:"eventType"`
	Mode      string    `json:"mode"`
	Timestamp string    `json:"timestamp"`
	Data      waffoData `json:"data"`
}

type waffoData struct {
	OrderID            string         `json:"orderId"`
	Currency           string         `json:"currency"`
	ChargedAmount      string         `json:"chargedAmount"`
	Amount             string         `json:"amount"` // deprecated fallback (same as real waffo)
	PaymentID          string         `json:"paymentId"`
	RefundedAmount     string         `json:"refundedAmount"`
	PeriodNumber       int            `json:"periodNumber"`
	OrderMetadata      map[string]any `json:"orderMetadata"`
	OrderMerchantExtID string         `json:"orderMerchantExternalId"`
}

// ParseWebhook：验签（X-Sim-Signature,对 raw body）→ 解码 → 五律映射。
func (c *Waffo) ParseWebhook(_ context.Context, req app.WebhookRequest) (domain.PaymentEvent, error) {
	if err := verifySignature(c.secret, req.Header, req.Body); err != nil {
		return domain.PaymentEvent{}, err
	}
	var env waffoEnvelope
	if err := json.Unmarshal(req.Body, &env); err != nil {
		return domain.PaymentEvent{}, fmt.Errorf("simwaffo: decode webhook payload: %w", err)
	}

	ev := domain.PaymentEvent{
		Channel: c.Name(),
	}
	// Five-law 4: concatenate the type; eventType and the fallback id must
	// both be non-empty, otherwise the degenerate key ("eventType:") would
	// make all malformed events of the same type swallow each other.
	fallbackID := firstNonEmpty(env.EventID, env.ID)
	if env.EventType == "" || fallbackID == "" {
		return domain.PaymentEvent{}, fmt.Errorf("simwaffo: webhook missing eventType or event id")
	}
	ev.ChannelEventID = env.EventType + ":" + fallbackID
	// 落已验签的原始信封供对账/排障（同真 waffo 的 Payload 纪律）。
	var raw map[string]any
	if err := json.Unmarshal(req.Body, &raw); err != nil {
		return domain.PaymentEvent{}, fmt.Errorf("simwaffo: decode webhook payload for storage: %w", err)
	}
	ev.Payload = map[string]any{"mode": env.Mode, "raw": raw}
	// checkout session metadata.order_id = local order id, passed back on
	// every event; when missing, fall back to orderMerchantExternalId (the
	// same double safeguard as real waffo).
	if v, ok := env.Data.OrderMetadata["order_id"].(string); ok {
		ev.OrderID = v
	}
	if ev.OrderID == "" {
		ev.OrderID = env.Data.OrderMerchantExtID
	}
	ev.ChannelRef = env.Data.OrderID
	ev.Currency = env.Data.Currency
	if env.Data.PaymentID != "" {
		ev.PaymentIntentRef = env.Data.PaymentID
	}

	amount := firstNonEmpty(env.Data.ChargedAmount, env.Data.Amount)
	switch env.EventType {
	case "subscription.activated":
		ev.Type = domain.EventCheckoutCompleted
		ev.SubscriptionRef = env.Data.OrderID // 稳定订阅引用
		ev.AmountCents = money.ParseAmountForCurrency(amount, env.Data.Currency)
	case "subscription.payment_succeeded":
		if env.Data.PeriodNumber > 1 {
			ev.Type = domain.EventSubscriptionRenewed
			ev.SubscriptionRef = env.Data.OrderID
			ev.AmountCents = money.ParseAmountForCurrency(amount, env.Data.Currency)
		} else {
			ev.Type = "ignored" // 首期:activated 已走 handlePaid
		}
	case "subscription.canceled":
		ev.Type = domain.EventSubscriptionCanceled
		ev.SubscriptionRef = env.Data.OrderID
	case "refund.succeeded":
		ev.Type = domain.EventRefundCreated
		ev.AmountCents = money.ParseAmountForCurrency(env.Data.RefundedAmount, env.Data.Currency)
		if env.Data.PeriodNumber > 0 {
			ev.SubscriptionRef = env.Data.OrderID // 订阅退款:撤权并清订阅引用
		}
	default:
		ev.Type = "ignored" // renewed/recovered(与 payment_succeeded 双发)/canceling/past_due/…
	}
	return ev, nil
}

// buildWaffoEvent 由 Harness 的 eventInput 构造签名前信封（包内共用）。
func buildWaffoEvent(in eventInput) []byte {
	orderRef := in.waffoOrderRef()
	paymentID := ""
	switch in.eventType {
	case "subscription.activated":
		paymentID = "PAY-SIM-ACT-" + orderRef
	case "subscription.payment_succeeded":
		paymentID = "PAY-SIM-" + in.eventID
	}
	env := waffoEnvelope{
		ID:        orderRef,   // 订单级:同一订阅各期相同(跨期不变)
		EventID:   in.eventID, // 期级唯一
		EventType: in.eventType,
		Mode:      "test",
		Timestamp: in.timestamp.UTC().Format(time.RFC3339),
		Data: waffoData{
			OrderID:            orderRef,
			Currency:           in.currency,
			ChargedAmount:      in.amount,
			PaymentID:          paymentID,
			RefundedAmount:     in.refundedAmount(),
			PeriodNumber:       in.periodNumber,
			OrderMetadata:      map[string]any{"order_id": in.orderID},
			OrderMerchantExtID: in.orderID,
		},
	}
	body, _ := json.Marshal(env)
	return body
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

var _ app.PaymentChannel = (*Waffo)(nil)
var _ app.ChannelCapabilityViewer = (*Waffo)(nil)
var _ app.ChannelConfigViewer = (*Waffo)(nil)
var _ app.ChannelSchemaViewer = (*Waffo)(nil)
var _ app.ChannelEnvViewer = (*Waffo)(nil)
var _ Signer = (*Waffo)(nil)

// Signer 是 Harness / simhttp 投递侧取验签密钥的口（见 core.SigningSecret）。
// The unexported sentinel method closes the interface to this package's three
// dialects: an exported method would be implementable by any external type.
type Signer interface {
	paymentChannelDialect()
	SigningSecret() string
}

// paymentChannelDialect is the unexported sentinel closing Signer to the sim
// dialects defined in this package.
func (c *core) paymentChannelDialect() {}
