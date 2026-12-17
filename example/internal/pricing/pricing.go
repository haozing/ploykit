// Package pricing is the example product's public pricing-page source: the
// product-owned plan copy/offer mappings and the renderx Loader shared by
// cmd/app (runtime SSR) and cmd/render (warm/audit registration).
package pricing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strconv"
	"strings"

	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/money"
	"github.com/haozing/ploykit/platform/renderx"
)

// Path is the public pricing route pattern registered in the renderx
// registry; it must match the route table declaration in example/web.
const Path = "/pricing"

// LoaderRegistrar is satisfied by *renderx.Registry and renderx's package
// registration helpers (globalRenderRegistrar / app.RenderControl).
type LoaderRegistrar interface {
	RegisterLoader(pattern string, fn renderx.LoaderFn)
}

// ReaderProvider lazily resolves the plan table reader. Lazy resolution keeps
// cmd/render usable without a database: the DB is only touched when a warm or
// runtime-audit render asks for /pricing props.
type ReaderProvider func(ctx context.Context) (billingapp.PlanReader, error)

// Copy is the product-owned display copy for the example plan codes. Numeric
// truth stays in the plan table; features that name a quota dimension carry
// LimitKey so catalog validation fails loudly if the plan row loses that key.
func Copy() map[string]billingapp.PlanCopy {
	return map[string]billingapp.PlanCopy{
		"free": {
			Features: []billingapp.PlanFeature{
				{Text: "1 个工作区", LimitKey: "workspaces"},
				{Text: "每月 50 个任务", LimitKey: "tasks_monthly"},
				{Text: "社区支持"},
			},
			RefundNote: "免费版不产生费用，无需退款。",
		},
		"pro": {
			Features: []billingapp.PlanFeature{
				{Text: "无限工作区", LimitKey: "workspaces"},
				{Text: "无限任务", LimitKey: "tasks_monthly"},
				{Text: "优先支持"},
			},
			RefundNote: "订阅期内可随时取消；取消后当前计费周期结束自动降级到免费版，未使用部分按支付渠道政策退款。",
		},
		CreditPackCode: {
			Features: []billingapp.PlanFeature{
				{Text: "450 次任务额度，跨月有效", LimitKey: "tasks_monthly"},
				{Text: "一次性购买，不改变当前套餐"},
			},
			RefundNote: "未使用的积分可在退款后回收；已使用部分不追回。",
		},
	}
}

// CreditPackCode is the example product's one-time credit pack plan code. The
// plan row is seeded by example/cmd/app/creditpack_wiring.go with
// price_one_time_cents = CreditPackPriceCents and tasks_monthly =
// CreditPackAmount; Orders dispatch credit_pack fulfillment through the
// matching billing offer mapping below.
const (
	CreditPackCode       = "pack_450"
	CreditPackName       = "450 任务积分包"
	CreditPackAmount     = 450
	CreditPackPriceCents = 1900
)

// Offers is the product's one-time offer mapping (ADR 0020 §4.2: one-time
// offers reuse the plan table with a product-side code -> {purpose,
// quota_key, amount} mapping validated against the seeded plan row).
func Offers() map[string]billingapp.OfferSpec {
	return map[string]billingapp.OfferSpec{
		CreditPackCode: {
			Purpose:  billingapp.OfferPurposeCreditPack,
			QuotaKey: "tasks_monthly",
			Amount:   CreditPackAmount,
		},
	}
}

// CreditPackSalesEnabled reports whether new one-time credit-pack sales are
// enabled. It reads BILLING_CREDIT_PACK_ENABLED and defaults to enabled when
// unset; "false"/"0"/"no"/"off" disables new sales while existing paid orders
// still fulfill and refund normally.
func CreditPackSalesEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("BILLING_CREDIT_PACK_ENABLED"))) {
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

// CatalogOptionsWithCreditPackSales builds catalog options with an explicit
// credit-pack sales gate. CatalogOptions reads BILLING_CREDIT_PACK_ENABLED so
// every example surface (runtime billing, SSR loader, account MCP) shares the
// same switch.
func CatalogOptionsWithCreditPackSales(enabled bool) billingapp.CatalogOptions {
	v := enabled
	return billingapp.CatalogOptions{Copy: Copy(), Offers: Offers(), CreditPackSalesEnabled: &v}
}

// CatalogOptions is the single product-owned catalog configuration passed to
// both the runtime billing service and the SSR loader.
func CatalogOptions() billingapp.CatalogOptions {
	return CatalogOptionsWithCreditPackSales(CreditPackSalesEnabled())
}

// Service builds the public plan catalog over reader with the example copy.
func Service(reader billingapp.PlanReader, currency string) *billingapp.CatalogService {
	return billingapp.NewCatalogService(reader, currency, CatalogOptions())
}

// Validate fails when product copy drifts from the plan table (unknown code,
// feature referencing a missing limit key, invalid offer mapping). The example
// calls it once after SeedPlans so bad copy stops boot instead of serving a
// broken pricing page.
func Validate(ctx context.Context, reader billingapp.PlanReader, currency string) error {
	if reader == nil {
		return errors.New("pricing: plan reader not configured")
	}
	return Service(reader, currency).Validate(ctx)
}

// Loader returns the renderx LoaderFn rendering /pricing from the plan table.
// A missing reader or catalog error returns an error (never empty props), so
// renderx serves a stale cache copy or an observable error page instead of a
// silently price-less HTML document.
func Loader(reader billingapp.PlanReader, currency string, log *slog.Logger) renderx.LoaderFn {
	return func(ctx context.Context, _ renderx.Params) (any, error) {
		if reader == nil {
			return nil, errors.New("pricing: plan reader not configured")
		}
		plans, err := Service(reader, currency).List(ctx)
		if err != nil {
			if log != nil {
				log.Error("pricing loader: catalog read failed", "err", err)
			}
			return nil, fmt.Errorf("pricing catalog: %w", err)
		}
		return BuildProps(plans), nil
	}
}

// Register installs the /pricing loader on a renderx registry (runtime global
// registry or cmd/render's build-time registry).
func Register(reg LoaderRegistrar, provide ReaderProvider, currency string, log *slog.Logger) {
	if reg == nil {
		return
	}
	reg.RegisterLoader(Path, func(ctx context.Context, _ renderx.Params) (any, error) {
		if provide == nil {
			return nil, errors.New("pricing: plan reader provider not configured")
		}
		reader, err := provide(ctx)
		if err != nil {
			return nil, fmt.Errorf("pricing: plan catalog unavailable: %w", err)
		}
		return Loader(reader, currency, log)(ctx, nil)
	})
}

// LoadProps runs the loader pipeline once (used by consistency tests and
// callers that need the JSON-ready props without going through renderx).
func LoadProps(ctx context.Context, reader billingapp.PlanReader, currency string) (PageProps, error) {
	if reader == nil {
		return PageProps{}, errors.New("pricing: plan reader not configured")
	}
	plans, err := Service(reader, currency).List(ctx)
	if err != nil {
		return PageProps{}, fmt.Errorf("pricing catalog: %w", err)
	}
	return BuildProps(plans), nil
}

// Limit is one visible plan.limits entry. Display is loader-formatted (the
// page renders strings; numeric Value stays available for data attributes and
// cross-surface assertions).
type Limit struct {
	Key     string `json:"key"`
	Value   int    `json:"value"`
	Display string `json:"display"`
}

// PagePlan is the loader prop shape for one plan card.
type PagePlan struct {
	Code              string   `json:"code"`
	Name              string   `json:"name"`
	Currency          string   `json:"currency"`
	TrialDays         int      `json:"trial_days"`
	Monthly           int      `json:"monthly"`
	Yearly            int      `json:"yearly"`
	OneTime           int      `json:"one_time"`
	MonthlyDisplay    string   `json:"monthly_display"`
	YearlyDisplay     string   `json:"yearly_display"`
	OneTimeDisplay    string   `json:"one_time_display"`
	Features          []string `json:"features"`
	RefundNote        string   `json:"refund_note"`
	Limits            []Limit  `json:"limits"`
	SellableIntervals []string `json:"sellable_intervals"`
}

// PageProps is the exact props object the Pricing component receives.
type PageProps struct {
	Plans  []PagePlan `json:"plans"`
	Offers []PagePlan `json:"offers"`
}

// BuildProps converts the public catalog projection into the page prop shape.
// Subscription plans and sellable one-time offers are separate lists; a plan
// whose one_time interval is not sellable (for example a credit pack with
// sales disabled) is not rendered as an offer.
func BuildProps(plans []billingapp.PublicPlan) PageProps {
	props := PageProps{Plans: make([]PagePlan, 0, len(plans)), Offers: make([]PagePlan, 0)}
	for _, p := range plans {
		pp := pagePlan(p)
		if p.IsSubscriptionPlan() {
			props.Plans = append(props.Plans, pp)
		} else if hasSellableInterval(p, "one_time") {
			props.Offers = append(props.Offers, pp)
		}
	}
	return props
}

func hasSellableInterval(p billingapp.PublicPlan, interval string) bool {
	for _, iv := range p.SellableIntervals {
		if iv == interval {
			return true
		}
	}
	return false
}

func pagePlan(p billingapp.PublicPlan) PagePlan {
	features := append([]string(nil), p.Features...)
	if features == nil {
		features = []string{}
	}
	sellable := append([]string(nil), p.SellableIntervals...)
	if sellable == nil {
		sellable = []string{}
	}
	return PagePlan{
		Code:              p.Code,
		Name:              p.Name,
		Currency:          p.Currency,
		TrialDays:         p.TrialDays,
		Monthly:           p.Monthly,
		Yearly:            p.Yearly,
		OneTime:           p.OneTime,
		MonthlyDisplay:    FormatPrice(p.Monthly, p.Currency),
		YearlyDisplay:     FormatPrice(p.Yearly, p.Currency),
		OneTimeDisplay:    FormatPrice(p.OneTime, p.Currency),
		Features:          features,
		RefundNote:        p.RefundNote,
		Limits:            limitsOf(p.Limits),
		SellableIntervals: sellable,
	}
}

func limitsOf(limits map[string]int) []Limit {
	keys := make([]string, 0, len(limits))
	for k := range limits {
		if isPriceKey(k) {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Limit, 0, len(keys))
	for _, k := range keys {
		v := limits[k]
		display := strconv.Itoa(v)
		if v < 0 {
			display = "不限"
		}
		out = append(out, Limit{Key: k, Value: v, Display: display})
	}
	return out
}

func isPriceKey(k string) bool {
	switch k {
	case "price_monthly_cents", "price_yearly_cents", "price_one_time_cents":
		return true
	}
	return false
}

// FormatPrice formats minor units for display using the same currency list as
// billing/money. Negative values (-1 = not sold) render as empty string.
// RequiredTexts derives the dynamic build-time page-audit facts from the
// /pricing Loader props. Every returned string must be visible in the rendered
// body (plan names, currency labels, formatted prices, feature/refund copy) —
// values present only in the props JSON or JSON-LD are intentionally not
// accepted as proof by renderx.PageChecks.
func RequiredTexts(props json.RawMessage) []string {
	var pp PageProps
	if len(props) == 0 || json.Unmarshal(props, &pp) != nil {
		return nil
	}
	var out []string
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	seen := map[string]bool{}
	for _, plan := range append(append([]PagePlan(nil), pp.Plans...), pp.Offers...) {
		for _, s := range []string{
			plan.Name, plan.Currency,
			plan.MonthlyDisplay, plan.YearlyDisplay, plan.OneTimeDisplay,
			plan.RefundNote,
		} {
			if key := strings.ToLower(strings.TrimSpace(s)); key != "" && !seen[key] {
				seen[key] = true
				add(s)
			}
		}
		for _, f := range plan.Features {
			if key := strings.ToLower(strings.TrimSpace(f)); key != "" && !seen[key] {
				seen[key] = true
				add(f)
			}
		}
		for _, lim := range plan.Limits {
			for _, s := range []string{lim.Key, lim.Display} {
				if key := strings.ToLower(strings.TrimSpace(s)); key != "" && !seen[key] {
					seen[key] = true
					add(s)
				}
			}
		}
	}
	return out
}

func FormatPrice(cents int, currency string) string {
	if cents < 0 {
		return ""
	}
	amount := money.FormatCents(cents, currency)
	switch strings.ToUpper(currency) {
	case "USD":
		return "$" + amount
	case "CNY", "JPY":
		return "¥" + amount
	case "EUR":
		return "€" + amount
	case "GBP":
		return "£" + amount
	default:
		if currency != "" {
			return currency + " " + amount
		}
		return amount
	}
}
