package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/haozing/ploykit/billing/domain"
)

// PlanReader is the narrow plan-table read surface the public catalog needs
// (satisfied by Repo, and by lighter product-side readers used by SSR loaders).
type PlanReader interface {
	ListPlans(ctx context.Context) ([]domain.Plan, error)
	GetPlan(ctx context.Context, code string) (domain.Plan, bool, error)
}

// PlanFeature is one product-owned feature bullet. LimitKey, when set, names
// the plan.limits key the bullet talks about; catalog validation rejects a
// bullet whose referenced limit key is absent from the plan row.
type PlanFeature struct {
	Text     string `json:"text"`
	LimitKey string `json:"limit_key,omitempty"`
}

// PlanCopy is product-owned public display copy for one plan code. The numeric
// truth (prices/currency/limits) stays in the plan table; copy is validated
// against it at first use (and by Validate).
type PlanCopy struct {
	Features   []PlanFeature `json:"features,omitempty"`
	RefundNote string        `json:"refund_note,omitempty"`
}

// OfferPurpose is the product-declared purpose of a one-time plan offer.
// Only credit_pack offers may be sold publicly; metered_overage rows are
// billing internals and are never exposed as purchasable offers.
type OfferPurpose string

const (
	OfferPurposeCreditPack     OfferPurpose = "credit_pack"
	OfferPurposeMeteredOverage OfferPurpose = "metered_overage"
)

// OfferSpec is the product's one-time offer mapping for a plan code. It must
// match the order purpose the product writes when fulfilling that offer.
type OfferSpec struct {
	Purpose  OfferPurpose `json:"purpose"`
	QuotaKey string       `json:"quota_key"`
	Amount   int          `json:"amount"`
}

// CatalogOptions carries product-owned copy and one-time offer mappings into
// the read-only public catalog projection.
type CatalogOptions struct {
	Copy   map[string]PlanCopy  `json:"copy,omitempty"`
	Offers map[string]OfferSpec `json:"offers,omitempty"`

	// CreditPackSalesEnabled gates whether one-time credit_pack offers are
	// sellable. nil or true = enabled (the default); false marks every
	// credit_pack offer unsellable in the catalog projection and makes
	// CreateCheckout reject new credit-pack purchases. Existing paid orders
	// still fulfill and refund normally.
	CreditPackSalesEnabled *bool `json:"credit_pack_sales_enabled,omitempty"`
}

// PublicPlan is the canonical public projection of one plan row (ADR 0020).
// Monthly/Yearly/OneTime are minor units; -1 means the plan is not priced for
// that interval (or the interval is unsupported). SellableIntervals lists the
// intervals a buyer may actually check out: a payable interval requires a
// positive price, and one_time additionally requires a declared credit_pack
// offer mapping.
type PublicPlan struct {
	Code              string         `json:"code"`
	Name              string         `json:"name"`
	Currency          string         `json:"currency"`
	Monthly           int            `json:"monthly"`
	Yearly            int            `json:"yearly"`
	OneTime           int            `json:"one_time"`
	TrialDays         int            `json:"trial_days"`
	Limits            map[string]int `json:"limits"`
	Features          []string       `json:"features"`
	RefundNote        string         `json:"refund_note"`
	SellableIntervals []string       `json:"sellable_intervals"`
}

// IsSubscriptionPlan reports whether the plan is a subscription candidate
// (monthly/yearly sellable, or a free tier with no one-time price). One-time
// offers are excluded from plan-change/renewal surfaces.
func (p PublicPlan) IsSubscriptionPlan() bool {
	for _, iv := range p.SellableIntervals {
		if iv == string(domain.IntervalMonthly) || iv == string(domain.IntervalYearly) {
			return true
		}
	}
	return len(p.SellableIntervals) == 0 && p.OneTime <= 0
}

// PublicPlanCatalog is the read-only public plan surface shared by the HTTP
// API, the pricing-page loader and future MCP quote tools.
type PublicPlanCatalog interface {
	List(ctx context.Context) ([]PublicPlan, error)
	Get(ctx context.Context, code string) (PublicPlan, bool, error)
}

// CatalogService is the default PublicPlanCatalog implementation over the plan
// table. It holds no cache: reads hit the repository per call so admin price
// edits are visible immediately (renderx invalidation is a separate concern).
type CatalogService struct {
	repo            PlanReader
	defaultCurrency string
	opts            CatalogOptions
}

func NewCatalogService(repo PlanReader, defaultCurrency string, opts CatalogOptions) *CatalogService {
	return &CatalogService{
		repo:            repo,
		defaultCurrency: defaultCurrency,
		opts:            cloneCatalogOptions(opts),
	}
}

func (c *CatalogService) Validate(ctx context.Context) error {
	_, err := c.List(ctx)
	return err
}

func (c *CatalogService) List(ctx context.Context) ([]PublicPlan, error) {
	if c == nil || c.repo == nil {
		return nil, errors.New("billing: plan catalog repository is not configured")
	}
	plans, err := c.repo.ListPlans(ctx)
	if err != nil {
		return nil, err
	}
	if err := validateCatalog(plans, c.opts); err != nil {
		return nil, err
	}
	out := make([]PublicPlan, 0, len(plans))
	for _, p := range plans {
		pp, err := c.publicPlan(p)
		if err != nil {
			return nil, err
		}
		out = append(out, pp)
	}
	return out, nil
}

func (c *CatalogService) Get(ctx context.Context, code string) (PublicPlan, bool, error) {
	if c == nil || c.repo == nil {
		return PublicPlan{}, false, errors.New("billing: plan catalog repository is not configured")
	}
	p, ok, err := c.repo.GetPlan(ctx, code)
	if err != nil || !ok {
		return PublicPlan{}, ok, err
	}
	if err := validatePlan(p, c.opts); err != nil {
		return PublicPlan{}, false, err
	}
	pp, err := c.publicPlan(p)
	if err != nil {
		return PublicPlan{}, false, err
	}
	return pp, true, nil
}

// ListViews returns the legacy PlanView shape with the derived public fields
// added (GET /api/billing/plans compatibility surface).
func (c *CatalogService) ListViews(ctx context.Context) ([]PlanView, error) {
	if c == nil || c.repo == nil {
		return nil, errors.New("billing: plan catalog repository is not configured")
	}
	plans, err := c.repo.ListPlans(ctx)
	if err != nil {
		return nil, err
	}
	if err := validateCatalog(plans, c.opts); err != nil {
		return nil, err
	}
	views := make([]PlanView, 0, len(plans))
	for _, p := range plans {
		pp, err := c.publicPlan(p)
		if err != nil {
			return nil, err
		}
		views = append(views, planViewFromPublic(p, pp))
	}
	return views, nil
}

// ViewFor projects one plan row after an admin edit without a full catalog
// read. Copy validation for that plan still applies.
func (c *CatalogService) ViewFor(p domain.Plan) (PlanView, error) {
	if err := validatePlan(p, c.opts); err != nil {
		return PlanView{}, err
	}
	pp, err := c.publicPlan(p)
	if err != nil {
		return PlanView{}, err
	}
	return planViewFromPublic(p, pp), nil
}

func (c *CatalogService) publicPlan(p domain.Plan) (PublicPlan, error) {
	limits := make(map[string]int, len(p.Limits))
	for k, v := range p.Limits {
		limits[k] = v
	}
	features := make([]string, 0)
	refundNote := ""
	if cp, ok := c.opts.Copy[p.Code]; ok {
		for _, f := range cp.Features {
			features = append(features, f.Text)
		}
		refundNote = cp.RefundNote
	}
	sellable := c.sellableIntervals(p)
	return PublicPlan{
		Code:              p.Code,
		Name:              p.Name,
		Currency:          planCurrency(p, c.defaultCurrency),
		Monthly:           publicPrice(p, domain.IntervalMonthly),
		Yearly:            publicPrice(p, domain.IntervalYearly),
		OneTime:           publicPrice(p, domain.IntervalOneTime),
		TrialDays:         p.Limits["trial_days"],
		Limits:            limits,
		Features:          features,
		RefundNote:        refundNote,
		SellableIntervals: sellable,
	}, nil
}

func (c *CatalogService) creditPackSalesEnabled() bool {
	return c.opts.CreditPackSalesEnabled == nil || *c.opts.CreditPackSalesEnabled
}

func (c *CatalogService) sellableIntervals(p domain.Plan) []string {
	out := make([]string, 0, 3)
	offer, hasOffer := c.opts.Offers[p.Code]
	// A plan declared as a one-time offer is not a subscription plan; never
	// advertise monthly/yearly checkout for it.
	if hasOffer && offer.Purpose != "" {
		if offer.Purpose == OfferPurposeCreditPack && c.creditPackSalesEnabled() &&
			publicPrice(p, domain.IntervalOneTime) > 0 &&
			offer.QuotaKey != "" && offer.Amount > 0 {
			out = append(out, string(domain.IntervalOneTime))
		}
		return out
	}
	if publicPrice(p, domain.IntervalMonthly) > 0 {
		out = append(out, string(domain.IntervalMonthly))
	}
	if publicPrice(p, domain.IntervalYearly) > 0 {
		out = append(out, string(domain.IntervalYearly))
	}
	return out
}

func publicPrice(p domain.Plan, interval domain.BillingInterval) int {
	key := priceLimitKey(interval)
	if _, ok := p.Limits[key]; !ok {
		return -1
	}
	return PlanPriceCents(p, interval)
}

func priceLimitKey(interval domain.BillingInterval) string {
	switch interval {
	case domain.IntervalYearly:
		return "price_yearly_cents"
	case domain.IntervalOneTime:
		return "price_one_time_cents"
	default:
		return "price_monthly_cents"
	}
}

func validateCatalog(plans []domain.Plan, opts CatalogOptions) error {
	byCode := make(map[string]domain.Plan, len(plans))
	for _, p := range plans {
		if err := validatePlanPrices(p); err != nil {
			return err
		}
		byCode[p.Code] = p
	}
	for code := range opts.Copy {
		if _, ok := byCode[code]; !ok {
			return fmt.Errorf("billing: plan copy references unknown plan code %q", code)
		}
	}
	for code := range opts.Offers {
		if _, ok := byCode[code]; !ok {
			return fmt.Errorf("billing: offer mapping references unknown plan code %q", code)
		}
	}
	for _, p := range plans {
		if err := validatePlanCopy(p, opts.Copy); err != nil {
			return err
		}
		if err := validateOfferMapping(p, opts.Offers); err != nil {
			return err
		}
	}
	return nil
}

func validatePlan(p domain.Plan, opts CatalogOptions) error {
	if err := validatePlanPrices(p); err != nil {
		return err
	}
	if err := validatePlanCopy(p, opts.Copy); err != nil {
		return err
	}
	return validateOfferMapping(p, opts.Offers)
}

func validatePlanPrices(p domain.Plan) error {
	for _, key := range []string{"price_monthly_cents", "price_yearly_cents", "price_one_time_cents"} {
		if v, ok := p.Limits[key]; ok && v < -1 {
			return fmt.Errorf("billing: plan %q %s must be a minor-unit integer >= -1 (got %d)", p.Code, key, v)
		}
	}
	return nil
}

func validatePlanCopy(p domain.Plan, copyMap map[string]PlanCopy) error {
	cp, ok := copyMap[p.Code]
	if !ok {
		return nil
	}
	for _, f := range cp.Features {
		if strings.TrimSpace(f.Text) == "" {
			return fmt.Errorf("billing: plan copy %q has an empty feature text", p.Code)
		}
		if f.LimitKey != "" {
			if _, exists := p.Limits[f.LimitKey]; !exists {
				return fmt.Errorf("billing: plan copy %q feature %q references missing limit key %q", p.Code, f.Text, f.LimitKey)
			}
		}
	}
	return nil
}

func validateOfferMapping(p domain.Plan, offers map[string]OfferSpec) error {
	o, ok := offers[p.Code]
	if !ok {
		return nil
	}
	return validateOfferForPlan(p, o)
}

// validateOfferForPlan is the single offer-mapping rule shared by startup
// validation, public catalog reads, checkout and admin plan updates: a
// credit_pack offer must name a quota key that exists in the plan row, and its
// Amount must equal that plan limit (the catalog/HTML/MCP display and the
// wallet grant therefore always agree). metered_overage rows keep their shape
// checks but are never publicly sellable.
func validateOfferForPlan(p domain.Plan, o OfferSpec) error {
	code := p.Code
	switch o.Purpose {
	case OfferPurposeCreditPack:
		if strings.TrimSpace(o.QuotaKey) == "" {
			return fmt.Errorf("billing: offer %q must declare a quota_key", code)
		}
		if o.Amount <= 0 {
			return fmt.Errorf("billing: offer %q must declare a positive amount", code)
		}
		limit, exists := p.Limits[o.QuotaKey]
		if !exists {
			return fmt.Errorf("billing: credit_pack offer %q references missing plan limit %q", code, o.QuotaKey)
		}
		if o.Amount != limit {
			return fmt.Errorf("billing: credit_pack offer %q amount %d does not match plan limit %s=%d",
				code, o.Amount, o.QuotaKey, limit)
		}
	case OfferPurposeMeteredOverage:
		if strings.TrimSpace(o.QuotaKey) == "" {
			return fmt.Errorf("billing: offer %q must declare a quota_key", code)
		}
		if o.Amount <= 0 {
			return fmt.Errorf("billing: offer %q must declare a positive amount", code)
		}
	default:
		return fmt.Errorf("billing: offer %q has invalid purpose %q (want %s or %s)", code, o.Purpose, OfferPurposeCreditPack, OfferPurposeMeteredOverage)
	}
	return nil
}

// ValidateCreditPackOffer exposes the credit_pack consistency rule to the
// composition layer's wallet grant hook: the mapping's quota_key must exist in
// the plan row and Amount must equal the plan limit, so the granted amount is
// always the validated amount shown by every catalog surface.
func ValidateCreditPackOffer(p domain.Plan, o OfferSpec) error {
	if o.Purpose != OfferPurposeCreditPack {
		return fmt.Errorf("billing: offer %q purpose %q is not %s", p.Code, o.Purpose, OfferPurposeCreditPack)
	}
	return validateOfferForPlan(p, o)
}

func cloneCatalogOptions(in CatalogOptions) CatalogOptions {
	out := CatalogOptions{}
	if len(in.Copy) > 0 {
		out.Copy = make(map[string]PlanCopy, len(in.Copy))
		for code, cp := range in.Copy {
			features := append([]PlanFeature(nil), cp.Features...)
			out.Copy[code] = PlanCopy{Features: features, RefundNote: cp.RefundNote}
		}
	}
	if len(in.Offers) > 0 {
		out.Offers = make(map[string]OfferSpec, len(in.Offers))
		for code, o := range in.Offers {
			out.Offers[code] = o
		}
	}
	if in.CreditPackSalesEnabled != nil {
		v := *in.CreditPackSalesEnabled
		out.CreditPackSalesEnabled = &v
	}
	return out
}

// catalogOptionsByService carries product catalog copy for BillingService
// instances without widening the frozen BillingService struct (concurrent
// order-purpose work owns service.go). Writes happen once at boot through
// WithPlanCatalog; reads are per request.
var catalogOptionsByService sync.Map // map[*BillingService]CatalogOptions

// WithPlanCatalog attaches product-owned plan copy and one-time offer mappings
// to the service's public catalog projection. Invalid copy fails on first use
// (Catalog/ListPlanViews/ListPublicPlans) and via ValidatePlanCatalog.
func (s *BillingService) WithPlanCatalog(opts CatalogOptions) *BillingService {
	if s == nil {
		return s
	}
	catalogOptionsByService.Store(s, cloneCatalogOptions(opts))
	return s
}

// Catalog returns the service's public plan catalog projection.
func (s *BillingService) Catalog() *CatalogService {
	var opts CatalogOptions
	if s != nil {
		if v, ok := catalogOptionsByService.Load(s); ok {
			if o, ok := v.(CatalogOptions); ok {
				opts = o
			}
		}
	}
	var repo PlanReader
	currency := ""
	if s != nil {
		if s.repo != nil {
			repo = s.repo
		}
		currency = s.cfg.Currency
	}
	return NewCatalogService(repo, currency, opts)
}

// ListPublicPlans is the PublicPlanCatalog.List projection on the service.
func (s *BillingService) ListPublicPlans(ctx context.Context) ([]PublicPlan, error) {
	return s.Catalog().List(ctx)
}

// GetPublicPlan is the PublicPlanCatalog.Get projection on the service.
func (s *BillingService) GetPublicPlan(ctx context.Context, code string) (PublicPlan, bool, error) {
	return s.Catalog().Get(ctx, code)
}

// ValidatePlanCatalog validates product copy/offer mappings against the plan
// table (startup wiring may call it; catalog reads validate lazily too).
func (s *BillingService) ValidatePlanCatalog(ctx context.Context) error {
	return s.Catalog().Validate(ctx)
}
