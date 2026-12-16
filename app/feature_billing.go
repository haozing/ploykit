package app

import (
	"context"
	"time"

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
	"github.com/haozing/ploykit/platform/events"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/jackc/pgx/v5"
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
			if k := get("secret_key", "STRIPE_SECRET_KEY"); k != "" {
				return stripe.New(k, get("webhook_signing_key", "STRIPE_WEBHOOK_SIGNING_KEY")), nil
			}
			return stripe.Disabled(), nil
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
	s.simDev = s.opts.DevBillingSim && !production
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
		billingapp.BillingHooks{
			OnPaymentFailed: func(_ context.Context, workspaceID, orderID, reason string) error {
				log.Info("billing payment failed", "workspace", workspaceID, "order", orderID, "reason", reason)
				return nil
			},
		},
		s.a.auditor, s.now, log,
	).
		WithMeterRegistry(billingRepo).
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
