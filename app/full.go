package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	analyticsapp "github.com/haozing/ploykit/analytics/app"
	"github.com/haozing/ploykit/authz"
	billingpg "github.com/haozing/ploykit/billing/adapters/pgrepo"
	billingapp "github.com/haozing/ploykit/billing/app"
	identitypg "github.com/haozing/ploykit/identity/adapters/pgrepo"
	identityapp "github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/legal"
	bellog "github.com/haozing/ploykit/notify/adapters/bell"
	notifysmtp "github.com/haozing/ploykit/notify/adapters/email/smtp"
	notifyapp "github.com/haozing/ploykit/notify/app"
	"github.com/haozing/ploykit/platform/pg"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/platform/wsx"
	"github.com/haozing/ploykit/provisioning"
	"github.com/haozing/ploykit/quota"
	"github.com/haozing/ploykit/schedule"
	"github.com/haozing/ploykit/settings"
	webhooksapp "github.com/haozing/ploykit/webhooks/app"
	workspacepg "github.com/haozing/ploykit/workspace/adapters/pgrepo"
	workspaceapp "github.com/haozing/ploykit/workspace/app"
)

// OAuthOptions configures the optional OAuth providers wired by Full. A
// provider is registered only when both its client id and secret are set
// (matching the reference product's env behavior).
type OAuthOptions struct {
	GitHubClientID     string
	GitHubClientSecret string
	GoogleClientID     string
	GoogleClientSecret string
}

// BillingOptions are the billing domain's product-configurable knobs.
// Zero values resolve to the reference product's defaults (CNY, localhost
// success URL).
type BillingOptions struct {
	Currency      string
	SuccessURL    string
	Locale        string
	ManualInfoURL string

	// PlanCatalog carries product-owned public plan copy and one-time offer
	// mappings (billing/app.CatalogOptions). The billing catalog validates it
	// against the plan table; empty means no product copy.
	PlanCatalog billingapp.CatalogOptions

	// CreditPackSalesEnabled gates new one-time credit_pack sales. nil or true
	// = enabled (the default); false marks credit_pack offers unsellable in the
	// catalog and makes Checkout reject new purchases while existing paid
	// orders still fulfill and refund through the billing hooks.
	CreditPackSalesEnabled *bool
}

// StrongAuthorizationFunc builds the strong-profile authorization middleware
// (catalog evaluator + challenge projection) used to guard platform-grade
// operations such as PAT creation and workspace destructive actions. app
// cannot import example's product-side implementation, so the product passes
// this hook; nil leaves StrongGuard/PATCreateGuard unset.
type StrongAuthorizationFunc func(db *pg.DB, authCfg webx.AuthConfig, log *slog.Logger) (func(http.Handler) http.Handler, error)

// NotificationType is one entry of the public /api/notification-types
// catalogue.
type NotificationType struct {
	Type        string `json:"type"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// FullOptions carries the product-configurable parameters of the Full
// profile. Every field has a sensible default matching the reference product
// (example/cmd/app) so a product only fills what differs.
type FullOptions struct {
	// SettingsKeys are product-registered settings keys (GA4, Resend, ...),
	// registered after settings.Bootstrap and before the mailer is assembled.
	SettingsKeys []settings.KeySpec

	// AuthMaxFailuresPerIP is the cross-account login failure ceiling
	// (AUTH_MAX_FAILURES_PER_IP). 0 keeps the framework default (off).
	AuthMaxFailuresPerIP int

	// OAuth providers. Empty credentials disable the provider.
	OAuth OAuthOptions

	// OAuthCallbackBaseURL is the admin-settings OAuth callback base URL
	// (SITE_BASE_URL / APP_URL). Empty defaults to Config.SiteURL.
	OAuthCallbackBaseURL string

	// MailTemplates drives the SMTP / Resend email channels (product copy).
	MailTemplates notifysmtp.Templates

	// MFAIssuer is the TOTP issuer label (default "ploykit-example").
	MFAIssuer string

	// Billing controls the billing domain.
	Billing BillingOptions

	// DevBillingSim registers the SIM payment channels and the dev-only
	// /dev/billing-sim HTTP surface. Must stay false in production.
	DevBillingSim bool

	// ConfigureAuthz lets a product add its permission keys and role grants
	// to the default catalog before the authorizer is built.
	ConfigureAuthz func(catalog *authz.Catalog, roles *authz.RoleSet)

	// StrongAuthorization supplies the product's strong-profile middleware.
	StrongAuthorization StrongAuthorizationFunc

	// BootstrapAdminEmail promotes this email to platform admin while zero
	// admins exist (admin.BootstrapPlatformAdmin).
	BootstrapAdminEmail string

	// LegalDocs overrides the registered legal documents. nil = the reference
	// product's tos/privacy pair.
	LegalDocs []legal.Doc

	// ProvisioningCredits are the onboarding quota grants applied by
	// provisioning.PersonalWorkspace.
	ProvisioningCredits []provisioning.Credit

	// NotificationTypes are extra entries appended to the framework's
	// /api/notification-types catalogue.
	NotificationTypes []NotificationType

	// WebhookCatalogEvents registers extra product event types in the webhook
	// catalogue (billing's event types are registered by Full itself).
	WebhookCatalogEvents map[string]string

	// RenderHooks are the product seams into renderx. AfterInstall may also
	// call App.SetRenderHooks with values derived from the normalized Config.
	RenderHooks RenderHooks

	// ConfigExtra merges product-owned values into the public /config payload.
	ConfigExtra func(ctx context.Context) map[string]any

	// Storage is the product object store exposed as SaaSRuntime.Storagex.
	Storage storagex.Store

	// RedisURL enables the WebSocket cross-instance relay (REDIS_URL).
	RedisURL string

	// AfterInstall runs after the framework domains and extra features are
	// installed and before the HTTP shell / render pipeline mounts. Products
	// use it for their own routes (blog, uploads), seeds and event wiring.
	AfterInstall func(ctx context.Context, a *App) error
}

type fullProfile struct {
	opts  FullOptions
	extra []SaaSFeature
}

// Full returns the full SaaS profile: all eleven framework domains plus
// legal, provisioning and authorization seams, followed by the supplied
// product features. Install order is fixed:
//
//  1. settings keys -> authz -> notify/mailer -> analytics -> workspace ->
//     identity -> quota -> billing -> webhooks -> legal -> provisioning ->
//     schedule -> audit -> admin -> hub (construct + wire SaaSRuntime seams)
//  2. framework HTTP domain mounts
//  3. extra SaaSFeatures (e.g. task, video) -> FullOptions.AfterInstall
//  4. hub capability snapshot + /ws mount
//
// The shell and render pipeline are then mounted by App.New.
func Full(opts FullOptions, extra ...SaaSFeature) Profile {
	return &fullProfile{opts: opts, extra: extra}
}

func (p *fullProfile) install(a *App, cfg Config) error {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	s := &fullState{
		a:    a,
		cfg:  cfg,
		opts: resolveFullOptions(p.opts, cfg),
		now:  func() time.Time { return time.Now().UTC() },
	}
	a.SetRenderHooks(s.opts.RenderHooks)

	steps := []struct {
		name string
		fn   func(context.Context) error
	}{
		{"settings", s.installSettings},
		{"authz", s.installAuthz},
		{"notify", s.installNotify},
		{"analytics", s.installAnalytics},
		{"workspace", s.installWorkspace},
		{"identity", s.installIdentity},
		{"quota", s.installQuota},
		{"billing", s.installBilling},
		{"webhooks", s.installWebhooks},
		{"legal", s.installLegal},
		{"provisioning", s.installProvisioning},
		{"schedule", s.installSchedule},
		{"audit", s.installAudit},
		{"admin", s.installAdmin},
		{"hub", s.installHub},
	}
	for _, step := range steps {
		if err := step.fn(ctx); err != nil {
			return fmt.Errorf("app: full profile: %s: %w", step.name, err)
		}
	}

	mounts := []struct {
		name string
		fn   func(*webx.Mux)
	}{
		{"identity", s.mountIdentity},
		{"workspace", s.mountWorkspace},
		{"billing", s.mountBilling},
		{"legal", s.mountLegal},
		{"notify", s.mountNotify},
		{"quota", s.mountQuota},
		{"audit", s.mountAudit},
		{"webhooks", s.mountWebhooks},
		{"schedule", s.mountSchedule},
		{"admin", s.mountAdmin},
		{"settings", s.mountSettingsAdmin},
	}
	for _, m := range mounts {
		m.fn(a.mux)
	}
	s.setConfigHooks()

	// Runtime seams for Full-profile Features.
	a.SetWorkspace(s.wsRepo)
	a.SetWsMW(s.wsMW)
	a.SetQuota(s.quotaSvc)
	a.SetAnalytics(s.analyticsSvc)
	a.SetWebhooks(s.whkSvc)
	a.SetHub(s.hub)
	a.SetStorage(s.opts.Storage)

	// Product features run after every framework domain, so they see the
	// complete SaaSRuntime; the product hook runs last (before the shell).
	if err := a.InstallSaaSFeatures(ctx, p.extra...); err != nil {
		return err
	}
	if s.opts.AfterInstall != nil {
		if err := s.opts.AfterInstall(ctx, a); err != nil {
			return fmt.Errorf("app: full profile: after install: %w", err)
		}
	}
	s.finalizeHub()
	return nil
}

// resolveFullOptions fills the reference-product defaults for zero-valued
// knobs. Explicit values always win (options precedence).
func resolveFullOptions(opts FullOptions, cfg Config) FullOptions {
	if opts.MFAIssuer == "" {
		opts.MFAIssuer = "ploykit-example"
	}
	if opts.Billing.Currency == "" {
		opts.Billing.Currency = "CNY"
	}
	if opts.Billing.SuccessURL == "" {
		opts.Billing.SuccessURL = "http://localhost:5173/billing/success"
	}
	if opts.OAuthCallbackBaseURL == "" {
		opts.OAuthCallbackBaseURL = cfg.SiteURL
	}
	if opts.LegalDocs == nil {
		opts.LegalDocs = defaultLegalDocs()
	}
	return opts
}

func defaultLegalDocs() []legal.Doc {
	effective := time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC)
	return []legal.Doc{
		{
			Key:           "tos",
			Version:       "1.0",
			EffectiveFrom: effective,
			BillingModel:  legal.BillingV1Subscription,
			Placeholders:  []string{"legal_entity_name", "legal_jurisdiction", "payment_processor_name"},
		},
		{
			Key:           "privacy",
			Version:       "1.0",
			EffectiveFrom: effective,
			BillingModel:  legal.BillingV1Subscription,
			Placeholders:  []string{"legal_entity_name", "payment_processor_name"},
		},
	}
}

// fullState is the assembly scratch space shared by the feature_*.go files.
type fullState struct {
	a    *App
	cfg  Config
	opts FullOptions
	now  func() time.Time

	idRepo     *identitypg.Repo
	wsRepo     *workspacepg.Repo
	authorizer *authz.Authorizer
	strongMW   func(http.Handler) http.Handler

	sessionsSvc *identityapp.SessionService
	accountSvc  *identityapp.AccountService
	tokenSvc    *identityapp.TokenService
	oauthSvc    *identityapp.OAuthService
	oauthNames  []string
	fedSvc      *identityapp.FedService
	mfaSvc      *identityapp.MFAService

	mailer   fullMailer
	mailMode string

	notifyRepo *bellog.Repo
	notifySvc  *notifyapp.NotifyService

	analyticsSvc *analyticsapp.TrackService

	quotaSvc *quota.Service

	workspaces *workspaceapp.WorkspaceService
	wsMW       func(http.Handler) http.Handler

	billingRepo *billingpg.Repo
	billingSvc  *billingapp.BillingService
	channels    *billingapp.AtomicRegistry
	simDev      bool

	whkSvc *webhooksapp.WebhookService

	legalMod *legal.Module

	scheduleSvc *schedule.Service

	hub *wsx.Hub
}
