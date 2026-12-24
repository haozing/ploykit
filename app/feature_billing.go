package app

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	adminhttp "github.com/haozing/ploykit/admin/adapters/http"
	billinghttp "github.com/haozing/ploykit/billing/adapters/http"
	paypal "github.com/haozing/ploykit/billing/adapters/paypal"
	billingpg "github.com/haozing/ploykit/billing/adapters/pgrepo"
	sim "github.com/haozing/ploykit/billing/adapters/sim"
	simhttp "github.com/haozing/ploykit/billing/adapters/sim/simhttp"
	stripe "github.com/haozing/ploykit/billing/adapters/stripe"
	waffo "github.com/haozing/ploykit/billing/adapters/waffo"
	billingworkers "github.com/haozing/ploykit/billing/adapters/workers"
	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/egressx"
	"github.com/haozing/ploykit/platform/events"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/webx"
)

// installBilling builds the hot-reloading channel registry, the billing
// service and its event emitter; registers the billing expiry/overage
// workers. simDev (if set) registers the dev-only SIM channels.
func (s *fullState) installBilling(ctx context.Context) error {
	log := s.a.log
	cfg := s.cfg
	production := cfg.Production
	getenv := func(key string) string {
		if cfg.Env != nil {
			return cfg.Env(key)
		}
		return ""
	}

	channelFactories := map[string]func(fields map[string]string) (billingapp.PaymentChannel, error){
		"stripe": func(fields map[string]string) (billingapp.PaymentChannel, error) {
			get := func(field, envName string) string {
				if v := fields[field]; v != "" {
					return v
				}
				return getenv(envName)
			}
			k := get("secret_key", "STRIPE_SECRET_KEY")
			if k == "" {
				return stripe.Disabled(), nil
			}
			wh := get("webhook_signing_key", "STRIPE_WEBHOOK_SIGNING_KEY")
			if wh == "" {
				log.Warn("stripe: secret_key configured without webhook_signing_key; webhook callbacks will fail verification until it is set")
			}
			return stripe.NewWithMode(k, wh, get("mode", "STRIPE_MODE")), nil
		},
		"waffo": func(fields map[string]string) (billingapp.PaymentChannel, error) {
			return waffo.NewFromFields(fields, getenv, log, production)
		},
		"paypal": func(fields map[string]string) (billingapp.PaymentChannel, error) {
			return paypal.NewFromFields(fields, getenv, log, production)
		},
		"manual": func(fields map[string]string) (billingapp.PaymentChannel, error) {
			infoURL := fields["info_url"]
			if infoURL == "" {
				infoURL = s.opts.Billing.ManualInfoURL
			}
			return &billingapp.ManualChannel{InfoURL: infoURL}, nil
		},
	}
	s.simDev = s.opts.DevBillingSim && cfg.DevEnabled && !production
	if s.simDev {
		for name, factory := range sim.Factories(getenv) {
			channelFactories[name] = factory
		}
		log.Info("sim payment channels registered (DEV-ONLY)", "channels", []string{sim.NameWaffo, sim.NamePaypal, sim.NameStripe})
	}
	s.channels = billingapp.NewAtomicRegistry(ctx, log, s.a.settings.BillingChannelFields, channelFactories, 30*time.Second)

	billingRepo := billingpg.New(s.a.pool)
	s.billingRepo = billingRepo
	s.billingSvc = billingapp.NewBillingService(
		billingRepo,
		s.channels,
		billingapp.Config{
			Currency:   s.opts.Billing.Currency,
			SuccessURL: s.opts.Billing.SuccessURL,
			Locale:     s.opts.Billing.Locale,
		},
		s.billingHooks(),
		s.a.Audit(), s.now, log,
	).
		WithMeterRegistry(billingRepo).
		WithPlanCatalog(s.billingCatalogOptions()).
		WithBuyerEmailResolver(func(ctx context.Context, userID string) (string, error) {
			u, err := s.idRepo.GetUser(ctx, userID)
			if err != nil {
				return "", err
			}
			return u.Email, nil
		})
	s.billingSvc.WithEventEmitter(func(ctx context.Context, tx pgx.Tx, ev events.Event) error {
		return s.a.emitter.Emit(ctx, tx, ev)
	})

	wk := s.a.Workers()
	wk.Add(&billingworkers.ExpiryWorker{Service: s.billingSvc})
	wk.Add(&billingworkers.OrderExpiryWorker{Service: s.billingSvc})
	wk.Add(&billingworkers.MeteredOverageWorker{Billing: s.billingSvc, Usage: s.quotaSvc.Usage, Every: time.Hour})
	return nil
}

// billingCatalogOptions merges the product catalog copy with the explicit
// BillingOptions.CreditPackSalesEnabled switch. An explicit BillingOptions
// value wins; otherwise the gate declared on PlanCatalog (if any) is kept.
func (s *fullState) billingCatalogOptions() billingapp.CatalogOptions {
	opts := s.opts.Billing.PlanCatalog
	if s.opts.Billing.CreditPackSalesEnabled != nil {
		v := *s.opts.Billing.CreditPackSalesEnabled
		opts.CreditPackSalesEnabled = &v
	}
	return opts
}

// planUpdateEffects is the post-commit effect set for an admin plan edit:
// invalidate the rendered pricing page in-process and push its URL through
// IndexNow. Both are best-effort: errors are logged and never returned to the
// admin nor allowed to roll back the billing transaction.
type planUpdateEffects struct {
	render    RenderControl
	baseURL   string
	indexKey  string
	idxClient *http.Client
	log       *slog.Logger
}

func (s *fullState) planUpdateHook() billingapp.PlanUpdatedHook {
	baseURL, warn := ValidatedBaseURL(s.cfg.BaseURL)
	if warn != "" {
		s.a.log.Warn(warn)
	}
	effects := planUpdateEffects{
		render:   s.a.Render(),
		baseURL:  baseURL,
		indexKey: s.cfg.IndexNowKey,
		log:      s.a.log,
	}
	if baseURL != "" && s.cfg.IndexNowKey != "" {
		c, err := egressx.NewHTTPClient(egressx.Opts{Timeout: 30 * time.Second})
		if err != nil {
			s.a.log.Warn("billing plan update: IndexNow egress client", "err", err)
		} else {
			effects.idxClient = c
		}
	}
	return effects.planUpdated
}

func (e planUpdateEffects) planUpdated(ctx context.Context, _ string, _ domain.Plan, _ domain.Plan) error {
	// Invalidation must be synchronous so the next /pricing request on this
	// instance already sees the new price. Multi-instance deployments converge
	// within the renderx cache TTL (renderx.DefaultTTL = 1h unless configured).
	if e.render != nil {
		ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		err := e.render.Invalidate(ictx, "/pricing", nil)
		cancel()
		if err != nil {
			e.log.Warn("billing plan update: pricing invalidation failed", "err", err)
		}
	}
	// IndexNow silently degrades when the key or public origin is unset.
	if e.indexKey == "" || e.baseURL == "" {
		return nil
	}
	if e.idxClient == nil {
		// Never fall back to renderx's package-level client (no egress policy):
		// without the egressx client the push is skipped with a warning.
		e.log.Warn("billing plan update: IndexNow skipped (egress client unavailable)")
		return nil
	}
	u, err := url.Parse(e.baseURL)
	if err != nil || u.Host == "" {
		e.log.Warn("billing plan update: IndexNow skipped (invalid PUBLIC_BASE_URL)", "base_url", e.baseURL)
		return nil
	}
	deps := renderx.IndexNowDeps{Key: e.indexKey, Host: u.Host, Client: e.idxClient}
	ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := e.render.IndexNow(ictx, deps, []string{strings.TrimRight(e.baseURL, "/") + "/pricing"}); err != nil {
		e.log.Warn("billing plan update: IndexNow push failed", "err", err)
	}
	return nil
}

func (s *fullState) mountBilling(mux *webx.Mux) {
	billinghttp.Mount(mux, billinghttp.Deps{
		Svc: s.billingSvc, WsMW: s.wsMW, Authz: s.authorizer, Usage: s.quotaSvc.Usage,
	})
	billinghttp.MountAdmin(mux, billinghttp.AdminDeps{Svc: s.billingSvc, Guard: adminhttp.PlatformAdminGuard()})
	if s.simDev {
		simhttp.Mount(mux, simhttp.Deps{
			Svc:        s.billingSvc,
			Channels:   s.channels,
			Repo:       s.billingRepo,
			Pool:       s.a.pool,
			Now:        s.now,
			Log:        s.a.log,
			Production: s.cfg.Production,
		})
	}
}
