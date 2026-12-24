package paypal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/billing/money"
	"github.com/haozing/ploykit/platform/webx"
)

// Channel 实现 app.PaymentChannel。不实现 CheckoutCanceller —— PayPal
// 没有作废 APPROVAL_PENDING 订阅的公开端点,放任过期即可(ploykit 的
// CancelPendingOrder 对未实现该接口的渠道直接跳过,弃单由
// OrderExpiryWorker 按 CheckoutSession.ExpiresAt 清扫)。
type Channel struct {
	client    *Client
	webhookID string // 开发者后台 App 的 Webhook ID;空=验签必败(半残态,ChannelConfig 可见)
	mode      string // test/prod;记入事件 Payload 供审计(五律 5;PayPal 载荷自身不带 mode)
}

func (c *Channel) Name() string { return "paypal" }

// paypalCapabilities 能力声明(BC-2):目录型渠道(product+plan 预注册,
// checkout 只带 plan_id)、支持取消 URL(application_context.cancel_url
// 必填,买家在 PayPal 页可取消回跳)、DisplayOrder 300(waffo 100 <
// stripe 200 < paypal 300 < manual 900)、订阅币种白名单(PayPal
// Subscriptions 官方支持的币种集,来源:developer.paypal.com/reference/
// currency-codes 的 recurring payments 适用集;不含三位小数币 KWD/BHD/
// JOD 等 —— billing/money 的分↔展示串换算只支持 0/2 位小数)。白名单外的
// plan.currency 在结账(CreateCheckout)与注册(SyncPrice/RegisterProduct
// 共用的 planPrice)出网前快速失败,不让用户走到收银台才炸(与 waffo 同款
// 纪律;具体币种可用性仍随商户账户所在国变化,那层由 PayPal 侧报错兜底)。
var paypalCapabilities = app.ChannelCaps{
	CatalogBased:      true,
	SupportsCancelURL: true,
	DisplayOrder:      300,
	// LC-4: POST /v1/billing/subscriptions/{id}/cancel moves the subscription
	// to CANCELLED right away — the subscription stops and no further billing
	// cycles run (unlike a waffo active-order cancel, which stops at period
	// end), so the local plan may flip to free immediately. TODO(lc4): this is
	// declared from the PayPal REST documentation reading, not a live test —
	// live-verify when LC-4 ships (source unconfirmed; PayPal notes about
	// already-owed amounts do not change the access-revocation timing).
	CancelTiming: app.CancelTimingImmediate,
	Currencies: []string{
		"USD", "EUR", "GBP", "AUD", "CAD", "JPY", "SGD", "HKD", "NZD", "CHF",
		"SEK", "NOK", "DKK", "PLN", "CZK", "HUF", "ILS", "MXN", "BRL", "MYR",
		"PHP", "TWD", "THB",
	},
}

// Caps 是包级能力声明单一真源:实例方法与 DisabledChannel 桩共用(未配置
// paypal 的后台卡片排序/币种声明与真渠道一致)。
func Caps() app.ChannelCaps { return paypalCapabilities }

func (c *Channel) Capabilities() app.ChannelCaps { return Caps() }

// ---- CreateCheckout(BC-2 签名;BC-7 目录映射) ----

// createSubscriptionReq POST /v1/billing/subscriptions. plan_id is the
// channel product ID registered via BC-7 (the PayPal plan id P-xxx returned
// by RegisterProduct); custom_id = ploykit order id, echoed verbatim on
// BILLING.SUBSCRIPTION.* events (order lookup key);
// subscriber.email_address pre-fills the buyer email (empty = no prefill,
// the buyer fills it in on the PayPal page); both
// application_context.return_url/cancel_url are **required** (PayPal docs:
// return URLs after approval/cancellation).
//
// Note: the payload carries **no price field at all** — PayPal subscriptions
// have no session-level price change, the charged price is the plan's
// pricing_scheme.fixed_price; after a DB price change SyncPrice must push it
// down, otherwise buyers pay the old price. billing_info.last_payment in the
// ACTIVATED payload (when present) is used to reconcile the first-period
// amount; the SALE event amount reconciles renewals (against the order
// snapshot).
type createSubscriptionReq struct {
	PlanID             string                 `json:"plan_id"`
	CustomID           string                 `json:"custom_id,omitempty"`
	Subscriber         *subscriberReq         `json:"subscriber,omitempty"`
	ApplicationContext *applicationContextReq `json:"application_context"`
}

type subscriberReq struct {
	EmailAddress string `json:"email_address,omitempty"`
}

type applicationContextReq struct {
	Locale     string `json:"locale,omitempty"`      // BCP-47("zh-CN" 等);空=PayPal 按买家偏好
	ReturnURL  string `json:"return_url"`            // 必填:买家批准后回跳(req.SuccessURL)
	CancelURL  string `json:"cancel_url"`            // 必填:买家取消回跳(req.CancelURL)
	UserAction string `json:"user_action,omitempty"` // 空=SUBSCRIBE_NOW(收银台直接显示订阅按钮)
}

type hateoasLink struct {
	Href string `json:"href"`
	Rel  string `json:"rel"`
}

type createSubscriptionResp struct {
	ID     string        `json:"id"` // SUB-xxx = 稳定订阅引用(SessionRef)
	Status string        `json:"status"`
	Links  []hateoasLink `json:"links"`
}

// approveSessionTTL:PayPal 未返回 APPROVAL_PENDING 会话的过期时刻,这里给
// 清扫工一个保守兜底窗口(24h,同 waffo 缺省);真实过期由 PayPal 侧
// approve 链接失效决定,清扫是幂等兜底不是时钟真源。
const approveSessionTTL = 24 * time.Hour

func (c *Channel) CreateCheckout(ctx context.Context, req app.CheckoutRequest) (domain.CheckoutSession, error) {
	order := req.Order
	// 一次性结账(credit packs 场景)走 Orders v2 API,与订阅结账是完全
	// 不同的载荷族 —— 本产品现阶段只卖订阅,one_time 显式拒绝而不是静默
	// 发一个必然失败的订阅请求。Orders v2 适配留作后续扩展点。
	if order.Interval == domain.IntervalOneTime {
		return domain.CheckoutSession{}, webx.NewValidation(
			"paypal channel: one-time checkout is not supported yet (Orders v2 reserved); subscription intervals only")
	}
	// PayPal subscriptions built by RegisterProduct have no TRIAL billing
	// cycle: a plan with trial_days would charge the full first period
	// immediately while the local side would treat the workspace as a trial.
	// Reject instead of silently creating a mismatched subscription.
	if order.TrialDays > 0 {
		return domain.CheckoutSession{}, webx.NewValidation(
			"paypal channel: trial_days is not supported on PayPal subscriptions; use a plan without trial_days or another channel")
	}
	// BC-7:目录型渠道只认服务层解析出的渠道商品映射(paypal = plan id)。
	// 未注册时服务层已拦(Config.AutoRegisterCatalog),这里兜底报清晰错误,
	// 不让一个必然失败的结账出网。
	planID := strings.TrimSpace(req.ChannelProductID)
	if planID == "" {
		return domain.CheckoutSession{}, webx.NewValidation(fmt.Sprintf(
			"paypal channel: no plan registered for plan %s (%s); register it in the admin billing page",
			order.PlanCode, string(order.Interval)))
	}
	// 币种白名单(BC-2,Capabilities().Currencies,与注册侧 planPrice 同源):
	// 出网前快速失败,白名单外币种的订单不让用户走到 PayPal 页才炸。
	if !supportedCurrency(order.Currency) {
		return domain.CheckoutSession{}, webx.NewValidation("paypal channel: subscription currency not supported: " + strings.ToUpper(strings.TrimSpace(order.Currency)))
	}

	body := createSubscriptionReq{
		PlanID:             planID,
		CustomID:           order.ID,
		ApplicationContext: &applicationContextReq{ReturnURL: req.SuccessURL, CancelURL: req.CancelURL},
	}
	if req.BuyerEmail != "" {
		body.Subscriber = &subscriberReq{EmailAddress: req.BuyerEmail}
	}
	if req.Locale != "" {
		body.ApplicationContext.Locale = req.Locale
	}
	var resp createSubscriptionResp
	headers := map[string]string{}
	if strings.TrimSpace(order.ID) != "" {
		headers["PayPal-Request-Id"] = "co-" + order.ID
	}
	if err := c.client.doWithHeaders(ctx, http.MethodPost, "/v1/billing/subscriptions", body, &resp, headers); err != nil {
		return domain.CheckoutSession{}, fmt.Errorf("paypal: create subscription: %w", err)
	}
	if resp.ID == "" {
		return domain.CheckoutSession{}, errors.New("paypal: create subscription: empty subscription id in response")
	}
	approveURL := ""
	for _, l := range resp.Links {
		if l.Rel == "approve" {
			approveURL = l.Href
			break
		}
	}
	if approveURL == "" {
		return domain.CheckoutSession{}, fmt.Errorf("paypal: create subscription %s: response has no rel=approve link", resp.ID)
	}
	return domain.CheckoutSession{
		OrderID:    order.ID,
		Channel:    c.Name(),
		ActionURL:  approveURL,
		SessionRef: resp.ID, // SUB-xxx → order.channel_ref(订阅家族事件的订单反查键)
		ExpiresAt:  time.Now().UTC().Add(approveSessionTTL),
	}, nil
}

// ---- CancelSubscription ----

// cancelSubscriptionReq POST /v1/billing/subscriptions/{id}/cancel;
// reason 必填(1-128 字符,PayPal 文档)。
type cancelSubscriptionReq struct {
	Reason string `json:"reason"`
}

const cancelReason = "Canceled at the request of the merchant platform"

// CancelSubscription 实现 app.SubscriptionCanceller。providerSubID 就是我们
// 落的 SubscriptionRef = PayPal 订阅 id(SUB-xxx,billing_agreement_id 与之
// 同值)。成功 = 204 空响应。
func (c *Channel) CancelSubscription(ctx context.Context, providerSubID string) error {
	if strings.TrimSpace(providerSubID) == "" {
		return webx.NewValidation("paypal: cancel subscription: empty subscription reference")
	}
	path := "/v1/billing/subscriptions/" + urlPathEscape(providerSubID) + "/cancel"
	if err := c.client.do(ctx, http.MethodPost, path, cancelSubscriptionReq{Reason: cancelReason}, nil); err != nil {
		// PayPal answers 422 when the subscription is already in a terminal
		// state. Confirm the state before deciding: an already-CANCELLED
		// subscription means the cancel goal was reached, so retries stay
		// idempotent (a different 422 stays an error).
		var apiErr *apiError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnprocessableEntity {
			var sub struct {
				Status string `json:"status"`
			}
			if gerr := c.client.do(ctx, http.MethodGet,
				"/v1/billing/subscriptions/"+urlPathEscape(providerSubID), nil, &sub); gerr == nil &&
				strings.EqualFold(strings.TrimSpace(sub.Status), "CANCELLED") {
				return nil
			}
		}
		return fmt.Errorf("paypal: cancel subscription %s: %w", providerSubID, err)
	}
	return nil
}

// ---- TestConnection(BC-2 可选探活) ----

// TestConnection 取一次 OAuth token 即探活:2xx = client id/secret 正确、
// 网络通、API 主机选对(mode);401 = 凭据错(INVALID_CLIENT)。没有更便宜的
// 无副作用读 —— PayPal 的 hello 端点也要 Bearer。
func (c *Channel) TestConnection(ctx context.Context) error {
	if _, err := c.client.token(ctx); err != nil {
		return fmt.Errorf("paypal: test connection: %w", err)
	}
	return nil
}

// ---- ParseWebhook:验签 + 事件映射 ----

// verifyWebhookReq POST /v1/notifications/verify-webhook-signature 请求体
// (https://developer.paypal.com/api/webhooks/v1/):前五项逐头取自
// PAYPAL-AUTH-ALGO / PAYPAL-CERT-URL / PAYPAL-TRANSMISSION-ID /
// PAYPAL-TRANSMISSION-SIG / PAYPAL-TRANSMISSION-TIME,webhook_id 来自
// 开发者后台配置(必配,缺它验签必败),webhook_event = 收到的**原始**
// 事件 JSON(RawMessage 原样透传,再序列化必须逐字节等价)。
type verifyWebhookReq struct {
	AuthAlgo         string          `json:"auth_algo"`
	CertURL          string          `json:"cert_url"`
	TransmissionID   string          `json:"transmission_id"`
	TransmissionSig  string          `json:"transmission_sig"`
	TransmissionTime string          `json:"transmission_time"`
	WebhookID        string          `json:"webhook_id"`
	WebhookEvent     json.RawMessage `json:"webhook_event"`
}

type verifyWebhookResp struct {
	VerificationStatus string `json:"verification_status"` // SUCCESS / FAILURE
}

// webhookEnvelope PayPal webhook 顶层:id(WH-xxx,事件级唯一)、
// event_type、resource_type、resource(随事件族异构)。
type webhookEnvelope struct {
	ID           string          `json:"id"`
	EventType    string          `json:"event_type"`
	ResourceType string          `json:"resource_type"`
	Resource     json.RawMessage `json:"resource"`
}

// webhookBillingInfo carries the subscription's billing summary when PayPal
// includes it (billing_info.last_payment is the amount actually charged for
// the first period).
type webhookBillingInfo struct {
	LastPayment *webhookPayment `json:"last_payment"`
}

type webhookPayment struct {
	Amount *flexMoney `json:"amount"`
	Time   string     `json:"time"`
}

// webhookResource 把三类 resource 形态叠进一个结构(BILLING.SUBSCRIPTION.*
// = subscription 对象、PAYMENT.SALE.COMPLETED = v1 sale 对象、
// PAYMENT.SALE.REFUNDED = refund 对象),未用字段留零值。
type webhookResource struct {
	// subscription object: id=SUB-xxx, status=ACTIVE/CANCELLED/…,
	// custom_id=the ploykit order id injected when creating the subscription;
	// billing_info.last_payment (when present) carries the first payment amount.
	ID          string              `json:"id"`
	Status      string              `json:"status"`
	CustomID    string              `json:"custom_id"`
	BillingInfo *webhookBillingInfo `json:"billing_info"`
	// sale 对象:billing_agreement_id = 订阅 id(SUB-xxx,销售家族与订阅
	// 家族事件的汇合点);amount = v1 金额对象 {currency,total}。
	BillingAgreementID string     `json:"billing_agreement_id"`
	Amount             *flexMoney `json:"amount"`
	// refund 对象:sale_id = 被退的那笔 sale(若在载荷);
	// total_refunded_amount = 该 sale 累计退款额(部分退款多次时,
	// amount 是本次、total_refunded_amount 是累计);state is the refund
	// state (completed/pending/failed/...); non-completed refunds are ignored.
	SaleID              string     `json:"sale_id"`
	State               string     `json:"state"`
	TotalRefundedAmount *flexMoney `json:"total_refunded_amount"`
}

// flexMoney 兼容 PayPal 两代金额形态:v1 {currency,total}(sale/refund
// webhook)与 v2 {currency_code,value}(个别载荷/新形态)。取值 total 兜底
// value(或反之),换算统一走 billing/money(BC-3)。
type flexMoney struct {
	CurrencyCode string `json:"currency_code"`
	Currency     string `json:"currency"`
	Value        string `json:"value"`
	Total        string `json:"total"`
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

// ParseWebhook first calls the PayPal verification API (five headers, one ID,
// one raw event) and only enters event mapping on SUCCESS.
// verification_status != SUCCESS is a verification failure (the upper layer
// returns 401); an unavailable verification API (network/5xx/auth) returns 503
// so the upper layer retries, instead of masquerading as a signature failure.
// Five-law 4: ChannelEventID = event_type + ":" + id — the idempotency key
// (channel, channel_event_id) has no event-type dimension, while PayPal
// resource ids (SUB-xxx/sale id) are reused across different events of the
// same object; omitting the type would swallow a later legitimate event as a
// duplicate.
func (c *Channel) ParseWebhook(ctx context.Context, req app.WebhookRequest) (domain.PaymentEvent, error) {
	if c.webhookID == "" {
		return domain.PaymentEvent{}, errors.New("paypal: webhook id not configured (PAYPAL_WEBHOOK_ID) — signature verification would always fail")
	}
	authAlgo := headerGet(req.Header, "PAYPAL-AUTH-ALGO")
	certURL := headerGet(req.Header, "PAYPAL-CERT-URL")
	transmissionID := headerGet(req.Header, "PAYPAL-TRANSMISSION-ID")
	transmissionSig := headerGet(req.Header, "PAYPAL-TRANSMISSION-SIG")
	transmissionTime := headerGet(req.Header, "PAYPAL-TRANSMISSION-TIME")
	for name, v := range map[string]string{
		"PAYPAL-AUTH-ALGO":         authAlgo,
		"PAYPAL-CERT-URL":          certURL,
		"PAYPAL-TRANSMISSION-ID":   transmissionID,
		"PAYPAL-TRANSMISSION-SIG":  transmissionSig,
		"PAYPAL-TRANSMISSION-TIME": transmissionTime,
	} {
		if v == "" {
			return domain.PaymentEvent{}, webx.NewValidation("missing " + name + " header")
		}
	}
	if len(req.Body) == 0 {
		return domain.PaymentEvent{}, webx.NewValidation("empty webhook body")
	}

	var verify verifyWebhookResp
	err := c.client.do(ctx, http.MethodPost, "/v1/notifications/verify-webhook-signature", verifyWebhookReq{
		AuthAlgo:         authAlgo,
		CertURL:          certURL,
		TransmissionID:   transmissionID,
		TransmissionSig:  transmissionSig,
		TransmissionTime: transmissionTime,
		WebhookID:        c.webhookID,
		WebhookEvent:     json.RawMessage(req.Body), // 原始 JSON 逐字节透传
	}, &verify)
	if err != nil {
		// Verification dependency unavailable (network/timeout/5xx/auth): a
		// retryable 503, not a signature failure (401). Wrap the real cause so
		// HandleWebhook's log shows whether it was a timeout, a 5xx, or auth;
		// the HTTP response body stays generic.
		return domain.PaymentEvent{}, fmt.Errorf("%w: %v",
			webx.NewError(http.StatusServiceUnavailable, webx.CodeUnavailable,
				"paypal webhook verification temporarily unavailable"), err)
	}
	if !strings.EqualFold(verify.VerificationStatus, "SUCCESS") {
		return domain.PaymentEvent{}, webx.NewValidation("paypal webhook signature verification failed: status " + verify.VerificationStatus)
	}

	var env webhookEnvelope
	if err := json.Unmarshal(req.Body, &env); err != nil {
		return domain.PaymentEvent{}, fmt.Errorf("paypal: decode webhook payload: %w", err)
	}
	var res webhookResource
	if len(env.Resource) > 0 {
		if err := json.Unmarshal(env.Resource, &res); err != nil {
			return domain.PaymentEvent{}, fmt.Errorf("paypal: decode webhook resource: %w", err)
		}
	}

	ev := domain.PaymentEvent{
		Channel:        c.Name(),
		ChannelEventID: env.EventType + ":" + env.ID, // 五律 4:拼类型
	}
	// Keep the verified envelope in Payload for audit/troubleshooting (mode
	// marks the configured environment; raw preserves event id/type/resource).
	ev.Payload = map[string]any{}
	if len(req.Body) > 0 {
		var raw map[string]any
		if err := json.Unmarshal(req.Body, &raw); err == nil {
			ev.Payload["raw"] = raw
		}
	}
	if c.mode != "" {
		ev.Payload["mode"] = c.mode
	}
	if len(ev.Payload) == 0 {
		ev.Payload = nil
	}
	switch env.EventType {
	case "BILLING.SUBSCRIPTION.ACTIVATED":
		// First payment received (buyer approval + first-period charge completed):
		// grant entitlement + store the subscription reference.
		// The subscription object may carry billing_info.last_payment (the amount
		// actually charged for the first period) — surface it so the kernel
		// reconciles the first payment against the order snapshot instead of
		// treating it as "no amount".
		ev.Type = domain.EventCheckoutCompleted
		ev.OrderID = res.CustomID
		ev.SubscriptionRef = res.ID
		ev.ChannelRef = res.ID
		if res.BillingInfo != nil && res.BillingInfo.LastPayment != nil && res.BillingInfo.LastPayment.Amount != nil {
			ev.AmountCents = parsePayPalAmount(res.BillingInfo.LastPayment.Amount.amount(), res.BillingInfo.LastPayment.Amount.currency())
			ev.Currency = res.BillingInfo.LastPayment.Amount.currency()
		}
	case "PAYMENT.SALE.COMPLETED":
		// "Money arrived" event (five-law 1): emitted for both the first payment
		// and every renewal period.
		//   * Ordering: when the SALE arrives before ACTIVATED for a still
		//     pending order, the kernel detects the pending order and fulfills
		//     it as checkout completion (amount reconciled against the order
		//     snapshot). When it arrives after ACTIVATED the kernel runs the
		//     renewal path; the absolute `addInterval(now, interval, 0)` keeps
		//     the period from stacking.
		//   * OrderID: when creating the subscription we inject the ploykit
		//     order id into the subscription custom_id, and PayPal echoes it
		//     verbatim in the sale resource for subscription payments (the
		//     payload shape shared by community and official Subscriptions
		//     webhook docs) → stored verbatim into ev.OrderID, which gates
		//     the kernel handleRenewed anchor/reconciliation; when an
		//     individual payload lacks it, leave it empty and the kernel
		//     degrades to the SubscriptionRef path.
		//   * Amounts are parsed in the event currency: zero-decimal
		//     currencies such as JPY echo back the "4500.00" form, and
		//     ParseAmountForCurrency strips the all-zero fraction.
		ev.Type = domain.EventSubscriptionRenewed
		ev.OrderID = res.CustomID
		ev.SubscriptionRef = res.BillingAgreementID
		ev.ChannelRef = res.BillingAgreementID
		ev.AmountCents = parsePayPalAmount(res.Amount.amount(), res.Amount.currency())
		ev.Currency = res.Amount.currency()
		ev.PaymentIntentRef = res.ID // sale id:退款反查锚(SetOrderPaymentIntentRef)
	case "BILLING.SUBSCRIPTION.CANCELLED":
		ev.Type = domain.EventSubscriptionCanceled
		ev.OrderID = res.CustomID
		ev.SubscriptionRef = res.ID
		ev.ChannelRef = res.ID
	case "PAYMENT.SALE.REFUNDED":
		// 金额取本次退款额(resource.amount);载荷缺失时退化累计额
		// (total_refunded_amount)。"amount_refunded" 字段在 PayPal
		// refund 对象里不存在(实测 schema:amount + total_refunded_amount)。
		// 金额解析按其来源字段的币种走(JPY 零小数位币的 "4500.00"
		// 回显形态同样要剥)。
		//
		// Only completed refunds revoke entitlement; pending/failed refunds
		// are ignored (a later state event may redeliver).
		// PayPal refund objects use "status" in some payload versions and
		// "state" in others; accept either and only process completed refunds.
		refundState := strings.ToLower(strings.TrimSpace(res.State))
		if refundState == "" {
			refundState = strings.ToLower(strings.TrimSpace(res.Status))
		}
		if refundState != "" && refundState != "completed" {
			ev.Type = "ignored"
			return ev, nil
		}
		ev.Type = domain.EventRefundCreated
		amount := res.Amount.amount()
		amountCurrency := res.Amount.currency()
		if amount == "" {
			amount = res.TotalRefundedAmount.amount()
			amountCurrency = res.TotalRefundedAmount.currency()
		}
		ev.AmountCents = parsePayPalAmount(amount, amountCurrency)
		// Currency must come from the same money field the amount came from.
		ev.Currency = amountCurrency
		// Order lookup: custom_id (the order id embedded in the subscription)
		// maps directly; otherwise billing_agreement_id (= subscription id,
		// matching order.channel_ref / metadata.subscription_ref) and sale_id
		// (the historical payment_intents anchors) are tried. The refund's own
		// id (RE-*) is never an order identifier and is never written to
		// ChannelRef.
		if res.CustomID != "" {
			ev.OrderID = res.CustomID
		}
		if res.BillingAgreementID != "" {
			ev.ChannelRef = res.BillingAgreementID
			ev.SubscriptionRef = res.BillingAgreementID // handleRefund 顺手清 workspace_subscription
		}
		if res.SaleID != "" {
			ev.PaymentIntentRef = res.SaleID
		}
	default:
		// SUSPENDED/EXPIRED/UPDATED/CREATED/…(订阅状态中间态,权益到期
		// 末由 ExpireDueWorkspaces 清算,不在事件里抢跑)、
		// BILLING.SUBSCRIPTION.PAYMENT.FAILED(PayPal 侧自动重试催收,
		// 与 waffo past_due 同判:失败订单路线留给显式拒付)、
		// PAYMENT.SALE.DENIED/PENDING/REVERSED、DISPUTE.*(争议走人工)。
		ev.Type = "ignored"
	}
	return ev, nil
}

// ---- ChannelConfig / ConfigSchema(BC-2/BC-5/BC-6) ----

// ChannelConfig 进 billing 配置面:webhook id 未配时如实标未配置 ——
// 收银台能开但回调验签必败,运营必须看得见这个半残态。
func (c *Channel) ChannelConfig() app.ChannelConfigInfo {
	configured := c.client != nil && c.client.ClientID != "" && c.client.ClientSecret != ""
	return app.ChannelConfigInfo{
		Configured:        configured,
		KeyMasked:         maskID(c.clientID()),
		WebhookConfigured: c.webhookID != "",
	}
}

func (c *Channel) clientID() string {
	if c.client == nil {
		return ""
	}
	return c.client.ClientID
}

// Schema 是包级 ConfigSchema 单一真源(BC-6):实例方法、DisabledChannel 桩
// (FromEnv/NewFromFields 未配置分支)、后台渠道卡的表单渲染共用此描述符,
// 字段键同时是 billing_channel.paypal.<field> 设置键与 NewFromFields 的
// fields 键 —— 三处一份真源。
func Schema() []app.FieldSpec {
	return []app.FieldSpec{
		{Key: FieldClientID, Label: "Client ID", Type: app.FieldTypeText, Required: true,
			Help: "PayPal 开发者后台 App 的 Client ID(sandbox/live 两套凭据各自独立,勿混用)"},
		{Key: FieldClientSecret, Label: "Client Secret", Type: app.FieldTypeSecret, Required: true,
			Help: "与 Client ID 配对,App 详情页 Show client secret 复制"},
		// Required 保持 true(表单不填要标红);「env 已提供即豁免」由配置面
		// 经 EnvProvidedKeys 判定(见下),NewFromFields 对缺失的容忍不变。
		{Key: FieldWebhookID, Label: "Webhook ID", Type: app.FieldTypeText, Required: true,
			Help: "开发者后台 App 的 Webhook ID,验签必需(与回调 URL 配对注册;不配则回调全部拒收);亦可由环境变量 PAYPAL_WEBHOOK_ID 提供"},
		{Key: FieldMode, Label: "环境模式", Type: app.FieldTypeSelect, Required: true,
			Help: "test = api-m.sandbox.paypal.com 沙箱;prod = api-m.paypal.com 生产。注意:PayPal 订阅按 plan 价格收款(无会话级改价),改价后需同步渠道目录价,否则买家按旧价付款(首期按 ACTIVATED 的 billing_info.last_payment / 续期按订单快照对账)",
			Options: []app.FieldOption{
				{Value: ModeTest, Label: "test(沙箱)"},
				{Value: ModeProd, Label: "prod(生产)"},
			}},
	}
}

func (c *Channel) ConfigSchema() []app.FieldSpec { return Schema() }

// EnvProvidedKeys 返回进程 env 当前已提供(os.Getenv 非空)的本渠道配置键,
// 键名与 ConfigSchema 的 Key 一致(client_id/client_secret/webhook_id/
// mode;env 变量名映射见 paypal.go 的 envOfField)。billing/app 的
// ChannelEnvViewer 接口按鸭子类型断言本方法,配置面据此实现「env 已提供
// 即豁免 Required 校验」—— 环境注入过的字段不在后台表单标红。输出按
// ConfigSchema 字段序(map 遍历无序,别让下游断言抖动)。
func (c *Channel) EnvProvidedKeys() []string {
	var keys []string
	for _, field := range []string{FieldClientID, FieldClientSecret, FieldWebhookID, FieldMode} {
		if strings.TrimSpace(os.Getenv(envOfField[field])) != "" {
			keys = append(keys, field)
		}
	}
	return keys
}

// ---- ProductRegistrar(BC-7,目录型商品映射) ----

// createProductReq POST /v1/catalogs/products:type=SERVICE(订阅类服务的
// 正确类型;PHYSICAL/DIGITAL 是实物/数字商品)。name 带 (Monthly/Yearly)
// 档位后缀 —— 每个 plan+interval 建一对 product+plan,PayPal 后台可辨识。
// 幂等双保险:服务层 GetChannelProduct 先查映射;映射缺席(丢失/首注册
// 半途失败)时 RegisterProduct 建前先按 name+type 查渠道目录复用,
// 不堆孤儿 product(见 RegisterProduct 注释)。
type createProductReq struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Type        string `json:"type"`
}

type createProductResp struct {
	ID string `json:"id"` // PROD-xxx
}

// listProductsResp GET /v1/catalogs/products 响应(total_required=true 才
// 回 total_pages;只取查重用到的 id/name/type)。
type listProductsResp struct {
	Products []struct {
		ID   string `json:"id"` // PROD-xxx
		Name string `json:"name"`
		Type string `json:"type"` // SERVICE/…
	} `json:"products"`
	TotalPages int `json:"total_pages"`
}

// 列目录分页参数:每页 20(PayPal 缺省 10,稳妥取 20),最多翻 50 页
// (1000 个 product)防御异常 total_pages 不至于死循环 —— 超出这个量级的
// 目录本身是配置事故,宁可判未命中也不该挂死注册。
const (
	listProductsPageSize = 20
	maxListProductPages  = 50
)

// findProduct 按 name+type=SERVICE 在渠道目录里查已建 product,命中返回
// 其 id,未命中返回空串。type 收窄防误并:目录里的手工商品同名不同型
// 不算我们的注册品。
func (c *Channel) findProduct(ctx context.Context, name string) (string, error) {
	for page := 1; page <= maxListProductPages; page++ {
		var resp listProductsResp
		path := fmt.Sprintf("/v1/catalogs/products?page=%d&page_size=%d&total_required=true", page, listProductsPageSize)
		if err := c.client.do(ctx, http.MethodGet, path, nil, &resp); err != nil {
			return "", fmt.Errorf("paypal: list products (page %d): %w", page, err)
		}
		for _, p := range resp.Products {
			if p.Name == name && p.Type == "SERVICE" {
				return p.ID, nil
			}
		}
		if len(resp.Products) == 0 || page >= resp.TotalPages {
			return "", nil
		}
	}
	return "", nil
}

type fixedPrice struct {
	CurrencyCode string `json:"currency_code"`
	Value        string `json:"value"` // 展示字符串("9.90"),billing/money 换算
}

type pricingScheme struct {
	FixedPrice fixedPrice `json:"fixed_price"`
}

// billingCycle 一个计费周期:REGULAR 正式期、sequence 1、total_cycles 0
// (= 无限续期,直到取消),频率 monthly=MONTH×1 / yearly=YEAR×1。
type billingCycle struct {
	Frequency struct {
		IntervalUnit  string `json:"interval_unit"` // MONTH | YEAR
		IntervalCount int    `json:"interval_count"`
	} `json:"frequency"`
	TenureType    string        `json:"tenure_type"`
	Sequence      int           `json:"sequence"`
	PricingScheme pricingScheme `json:"pricing_scheme"`
	TotalCycles   int           `json:"total_cycles"`
}

type paymentPreferences struct {
	AutoBillOutstanding     bool   `json:"auto_bill_outstanding"`
	SetupFeeFailureAction   string `json:"setup_fee_failure_action"` // CONTINUE(无 setup fee,仅为字段完备)
	PaymentFailureThreshold int    `json:"payment_failure_threshold"`
}

// createPlanReq POST /v1/billing/plans。status=ACTIVE:文档允许建后直接
// ACTIVE(缺省即 ACTIVE,显式传明确意图),省掉一次 /activate 往返。
type createPlanReq struct {
	ProductID          string             `json:"product_id"`
	Name               string             `json:"name"`
	Description        string             `json:"description,omitempty"`
	Status             string             `json:"status"`
	BillingCycles      []billingCycle     `json:"billing_cycles"`
	PaymentPreferences paymentPreferences `json:"payment_preferences"`
}

type createPlanResp struct {
	ID     string `json:"id"` // P-xxx = 渠道商品 ID(CreateCheckout 的 plan_id)
	Status string `json:"status"`
}

// updatePricingSchemesReq POST /v1/billing/plans/{id}/update-pricing-schemes
// (注意:复数 schemes,204 空响应)。billing_cycle_sequence 指向建 plan 时
// sequence=1 的 REGULAR 周期。
type updatePricingSchemesReq struct {
	PricingSchemes []struct {
		BillingCycleSequence int           `json:"billing_cycle_sequence"`
		PricingScheme        pricingScheme `json:"pricing_scheme"`
	} `json:"pricing_schemes"`
}

// intervalUnit 把 ploykit 计费档位翻成 PayPal 频率单位。
func intervalUnit(interval domain.BillingInterval) (string, string, error) {
	switch interval {
	case domain.IntervalMonthly:
		return "MONTH", "Monthly", nil
	case domain.IntervalYearly:
		return "YEAR", "Yearly", nil
	default:
		return "", "", webx.NewValidation("paypal: subscription plans support monthly/yearly only, got: " + string(interval))
	}
}

// paypalZeroDecimal lists the currencies PayPal rejects fractional amounts
// for (its currency-codes table marks HUF, JPY and TWD as "does not support
// decimals"). Formatting/parsing must match PayPal's wire rule, which is not
// identical to ISO 4217's 2-decimal default for HUF/TWD.
var paypalZeroDecimal = map[string]bool{"HUF": true, "JPY": true, "TWD": true}

func formatPayPalAmount(cents int, currency string) (string, error) {
	if err := money.CheckMinorUnit(currency); err != nil {
		return "", err
	}
	cur := strings.ToUpper(strings.TrimSpace(currency))
	switch cur {
	case "JPY":
		// ploykit stores JPY in its own minor unit (1 JPY = 1 cent).
		return strconv.Itoa(cents), nil
	case "HUF", "TWD":
		// ploykit stores HUF/TWD as ISO 2-decimal minor units, but PayPal's
		// currency table marks them zero-decimal. Convert minor units to whole
		// currency units; a fractional unit cannot be represented on the wire.
		if cents%100 != 0 {
			return "", fmt.Errorf("paypal: %s amount %d has fractional minor units; PayPal does not support decimals for this currency", cur, cents)
		}
		return strconv.Itoa(cents / 100), nil
	default:
		return money.FormatCents(cents, currency), nil
	}
}

// parsePayPalAmount parses a PayPal amount string using PayPal's zero-decimal
// rule (including the "4500.00" all-zero-fraction echo form) and converts it
// back to ploykit's minor-unit representation.
func parsePayPalAmount(display, currency string) int {
	cur := strings.ToUpper(strings.TrimSpace(currency))
	switch cur {
	case "JPY":
		return parsePayPalWholeUnits(display, 1)
	case "HUF", "TWD":
		return parsePayPalWholeUnits(display, 100)
	default:
		return money.ParseAmountForCurrency(display, currency)
	}
}

// parsePayPalWholeUnits parses a zero-decimal wire amount ("4500" or the
// "4500.00" echo) into minor units by multiplying with scale. A nonzero
// fraction is not representable and yields 0 (the established
// "not reconcilable" convention).
func parsePayPalWholeUnits(display string, scale int) int {
	s := strings.TrimSpace(display)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		if frac := s[i+1:]; frac != "" && strings.Trim(frac, "0") != "" {
			return 0
		}
		s = s[:i]
	}
	return money.ParseAmount(s) * scale
}

// supportedCurrency 白名单判定(Capabilities().Currencies 单一真源,结账
// 与注册共用);空串不在名单内 —— 服务层建订单总会带 plan 币种,空币种是
// 调用方事故,宁可拒。
func supportedCurrency(currency string) bool {
	return slices.Contains(paypalCapabilities.Currencies, strings.ToUpper(strings.TrimSpace(currency)))
}

// planPrice assembles fixed_price for plan+interval: the price source of
// truth is DB plan limits (app.PlanPriceCents), currency comes from
// plan.Currency (required — the service's planCurrency fallback cannot be
// applied here because the adapter has no cfg.Currency; an empty plan
// currency is a validation error rather than a hard-coded USD guess that
// would disagree with the local order currency). The currency is checked
// against the whitelist (Capabilities().Currencies) and formatted via
// formatPayPalAmount — three-decimal currencies (KWD etc.), even if they
// make it into the whitelist later, are rejected here instead of being
// mispriced by 10x.
func planPrice(plan domain.Plan, interval domain.BillingInterval) (fixedPrice, error) {
	cents := app.PlanPriceCents(plan, interval)
	if cents <= 0 {
		return fixedPrice{}, webx.NewValidation(fmt.Sprintf("paypal: plan %s is not priced for %s", plan.Code, string(interval)))
	}
	if plan.Limits["trial_days"] > 0 {
		return fixedPrice{}, webx.NewValidation(
			"paypal channel: plans with trial_days are not supported (PayPal plan has no TRIAL billing cycle)")
	}
	currency := strings.ToUpper(strings.TrimSpace(plan.Currency))
	if currency == "" {
		return fixedPrice{}, webx.NewValidation(fmt.Sprintf(
			"paypal: plan %s has no currency configured; set plan.currency before registering a PayPal plan", plan.Code))
	}
	if !supportedCurrency(currency) {
		return fixedPrice{}, webx.NewValidation("paypal channel: subscription currency not supported: " + currency)
	}
	value, err := formatPayPalAmount(cents, currency)
	if err != nil {
		return fixedPrice{}, fmt.Errorf("paypal: plan %s %s price: %w", plan.Code, string(interval), err)
	}
	return fixedPrice{CurrencyCode: currency, Value: value}, nil
}

// RegisterProduct 实现 app.ProductRegistrar:两步链 —— 取 product(先列
// 目录按 name+type 查重复用,未命中才建 PROD-xxx,SERVICE)→ 建 plan
// (P-xxx,status=ACTIVE,固定价=当前 DB 价),返回 **plan id**(对 paypal
// 而言渠道商品 = plan,CreateCheckout 的 ChannelProductID 就是它)。
//
// product 层幂等:服务层 GetChannelProduct 先查映射是第一道闸,但映射行
// 丢失(库换过/手滑删)或首注册半途失败(建完 product、建 plan 报错,
// 映射未落)后重试时,无查重的 POST 会在 PayPal 目录堆孤儿 product ——
// 建前先 GET /v1/catalogs/products 按名查重,命中即复用其 id 再建 plan。
// Each plan is created fresh, but POST /v1/billing/plans carries a deterministic PayPal-Request-Id
// (derived from planCode+interval+product+price snapshot): a network timeout
// retried with the same inputs dedupes on PayPal's side instead of stacking
// duplicate plans. A price change derives a new key intentionally.
func (c *Channel) RegisterProduct(ctx context.Context, plan domain.Plan, interval domain.BillingInterval) (string, error) {
	unit, display, err := intervalUnit(interval)
	if err != nil {
		return "", err
	}
	price, err := planPrice(plan, interval)
	if err != nil {
		return "", err
	}
	name := plan.Name
	if name == "" {
		name = plan.Code
	}
	suffix := " (" + display + ")"

	productID, err := c.findProduct(ctx, name+suffix)
	if err != nil {
		return "", err
	}
	if productID == "" {
		var productResp createProductResp
		req := createProductReq{
			Name:        name + suffix,
			Description: "ploykit plan " + plan.Code + " (" + string(interval) + ")",
			Type:        "SERVICE",
		}
		headers := map[string]string{
			"PayPal-Request-Id": paypalRequestID("product", req.Name, "SERVICE"),
		}
		if err := c.client.doWithHeaders(ctx, http.MethodPost, "/v1/catalogs/products", req, &productResp, headers); err != nil {
			return "", fmt.Errorf("paypal: create product %s/%s: %w", plan.Code, string(interval), err)
		}
		if productResp.ID == "" {
			return "", fmt.Errorf("paypal: create product %s/%s: empty product id in response", plan.Code, string(interval))
		}
		productID = productResp.ID
	}

	var planReq createPlanReq
	planReq.ProductID = productID
	planReq.Name = name + suffix
	planReq.Description = "Subscription plan " + plan.Code + " (" + display + ")"
	planReq.Status = "ACTIVE"
	planReq.BillingCycles = []billingCycle{{
		Frequency: struct {
			IntervalUnit  string `json:"interval_unit"`
			IntervalCount int    `json:"interval_count"`
		}{IntervalUnit: unit, IntervalCount: 1},
		TenureType:    "REGULAR",
		Sequence:      1,
		PricingScheme: pricingScheme{FixedPrice: price},
		TotalCycles:   0, // 无限续期
	}}
	planReq.PaymentPreferences = paymentPreferences{
		AutoBillOutstanding:     true,
		SetupFeeFailureAction:   "CONTINUE",
		PaymentFailureThreshold: 1,
	}
	var planResp createPlanResp
	planHeaders := map[string]string{
		"PayPal-Request-Id": paypalRequestID("plan", planReq.ProductID, planReq.Name, string(interval), price.CurrencyCode, price.Value),
	}
	if err := c.client.doWithHeaders(ctx, http.MethodPost, "/v1/billing/plans", planReq, &planResp, planHeaders); err != nil {
		return "", fmt.Errorf("paypal: create plan %s/%s: %w", plan.Code, string(interval), err)
	}
	if planResp.ID == "" {
		return "", fmt.Errorf("paypal: create plan %s/%s: empty plan id in response", plan.Code, string(interval))
	}
	return planResp.ID, nil
}

// SyncPrice 实现 app.ProductRegistrar:把 plan 当前 DB 价推给已注册 plan
// (BC-7 改价联动)。**对 paypal 这是刚性依赖**:订阅无会话级改价,不同步
// 就是按旧价收款 → amountMismatch 拒付。
func (c *Channel) SyncPrice(ctx context.Context, channelProductID string, plan domain.Plan, interval domain.BillingInterval) error {
	if strings.TrimSpace(channelProductID) == "" {
		return webx.NewValidation("paypal: sync price: empty channel product id")
	}
	price, err := planPrice(plan, interval)
	if err != nil {
		return err
	}
	req := updatePricingSchemesReq{PricingSchemes: []struct {
		BillingCycleSequence int           `json:"billing_cycle_sequence"`
		PricingScheme        pricingScheme `json:"pricing_scheme"`
	}{{BillingCycleSequence: 1, PricingScheme: pricingScheme{FixedPrice: price}}}}
	path := "/v1/billing/plans/" + urlPathEscape(channelProductID) + "/update-pricing-schemes"
	headers := map[string]string{
		"PayPal-Request-Id": paypalRequestID("sync", channelProductID, price.CurrencyCode, price.Value),
	}
	if err := c.client.doWithHeaders(ctx, http.MethodPost, path, req, nil, headers); err != nil {
		return fmt.Errorf("paypal: update plan %s pricing: %w", channelProductID, err)
	}
	return nil
}

// ---- helpers ----

// paypalRequestID derives a deterministic idempotency key (PayPal-Request-Id
// is limited to 108 characters) from the request-defining parts. The same
// logical retry computes the same key; a materially different request gets a
// different one.
func paypalRequestID(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return "pk-" + hex.EncodeToString(h[:16])
}

// urlPathEscape 防御性转义路径段(id 全来自渠道侧响应,不放松警惕)。
func urlPathEscape(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, s)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func maskID(id string) string {
	if id == "" {
		return ""
	}
	if len(id) <= 8 {
		return id[:3] + "***"
	}
	return id[:7] + "***" + id[len(id)-3:]
}

func headerGet(h map[string][]string, name string) string {
	for k, vs := range h {
		if strings.EqualFold(k, name) && len(vs) > 0 {
			return vs[0]
		}
	}
	return ""
}

// 编译期断言:满足 ploykit 渠道接口与全部可选能力面(BC-2/BC-7)。
var (
	_ app.PaymentChannel          = (*Channel)(nil)
	_ app.ChannelCapabilityViewer = (*Channel)(nil)
	_ app.ChannelConfigViewer     = (*Channel)(nil)
	_ app.ChannelSchemaViewer     = (*Channel)(nil)
	_ app.ConnectionTester        = (*Channel)(nil)
	_ app.SubscriptionCanceller   = (*Channel)(nil)
	_ app.ProductRegistrar        = (*Channel)(nil)
)
