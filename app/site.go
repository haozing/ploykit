package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/haozing/ploykit/admin"
	"github.com/haozing/ploykit/admin/adapters/bridge"
	adminhttp "github.com/haozing/ploykit/admin/adapters/http"
	adminpg "github.com/haozing/ploykit/admin/adapters/pgrepo"
	adminapp "github.com/haozing/ploykit/admin/app"
	auditworkers "github.com/haozing/ploykit/audit/adapters/workers"
	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/content"
	identityhttp "github.com/haozing/ploykit/identity/adapters/http"
	identitypg "github.com/haozing/ploykit/identity/adapters/pgrepo"
	identityapp "github.com/haozing/ploykit/identity/app"
	notifysmtp "github.com/haozing/ploykit/notify/adapters/email/smtp"
	"github.com/haozing/ploykit/platform/pgpart"
	"github.com/haozing/ploykit/settings"
	settingshttp "github.com/haozing/ploykit/settings/adapters/http"
)

// NotifyOptions configures the optional outbound email channel of a Site.
// Only SMTP is modeled here: a Site is a single-tenant site with an
// administrator-provisioned password door, so the mail surface it needs is
// identity password-reset/verification messages plus the admin settings
// test-email button. Empty SMTPHost falls back to the store's SMTP_* settings
// (DB row > SMTP_* env > defaults) so an administrator can configure the
// channel from the generic settings API after boot; when both are empty the
// profile fails fast instead of silently dropping mail. nil = no email channel.
type NotifyOptions struct {
	SMTPHost     string
	SMTPPort     int
	SMTPUsername string
	SMTPPassword string
	SMTPFrom     string
	// Templates overrides the built-in mail copy (optional).
	Templates notifysmtp.Templates
}

// SiteOptions is the explicit, minimal input surface of the Site profile:
// only the generated site declaration and the optional mail channel — no
// Billing/Schedule toggles (see docs/superpowers/plans/
// 2026-12-16-site-factory-implementation.md §4.1 boundary note).
type SiteOptions struct {
	Site   SiteConfig
	Notify *NotifyOptions
}

// Site returns the thin content/tool-site profile: settings keys (GA4 +
// builtin site_verification_meta), PasswordOnly identity, admin core
// (users/user-ops/audit/analytics — no workspaces/billing/SSO/webhooks),
// generic admin settings, audit retention, content domain (render hooks,
// ingest/admin HTTP, feeds, uploads, MCP tools), optional SMTP mail, then the
// caller-supplied Runtime Features. The shell and render pipeline are mounted
// by App.New afterwards.
func Site(opts SiteOptions, extra ...Feature) Profile {
	return &siteProfile{opts: opts, extra: extra}
}

type siteProfile struct {
	opts  SiteOptions
	extra []Feature
}

func (p *siteProfile) install(a *App, cfg Config) error {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	log := a.log

	site, err := resolveSiteConfig(p.opts.Site, cfg)
	if err != nil {
		return err
	}

	// 1. Product settings keys (registered after settings.Bootstrap and before
	// any settings-backed assembly).
	if err := a.settings.RegisterKeys(siteSettingsKeys(site)...); err != nil {
		log.Error("settings key registration", "err", err)
		return fmt.Errorf("app: site profile: settings keys: %w", err)
	}

	// 1b. site.yaml integrations.gsc_verification is the default verification
	// token when neither the admin setting nor SITE_VERIFICATION_META supplies
	// one (DB row > env > site.yaml default). The provider keeps its snapshot
	// cache and validation; token-only values get the standard meta name.
	if raw := siteGSCVerificationDefault(site); raw != "" {
		baseRead := storeVerifyMetaReader(func() *settings.Store { return a.settings })
		a.verifyMeta = newVerifyMetaProvider(func(ctx context.Context) (string, error) {
			v, err := baseRead(ctx)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(v) != "" {
				return v, nil
			}
			return raw, nil
		}, log, 0)
	}

	// 2. Authorization catalog: Site is single-tenant and has no workspace
	// roles, but the authorizer still carries the content scopes so PAT scope
	// enforcement and Runtime.Authz() stay coherent.
	a.SetAuthorizer(siteAuthorizer())

	// 3. Optional mail channel (nil = no email: no-op identity sender and no
	// settings test-email mailer).
	identityMail, settingsMail, mailMode, err := siteMailer(ctx, a.settings, p.opts.Notify, log)
	if err != nil {
		log.Error("site mail channel", "err", err)
		return fmt.Errorf("app: site profile: notify: %w", err)
	}

	// 4. Identity: PasswordOnly wiring (password door, sessions, PAT, profile;
	// no self-service email/third-party routes, no OAuth/Fed/MFA services).
	idRepo, sessionsSvc, accountSvc, tokenSvc, err := installSiteIdentity(ctx, a, cfg, identityMail)
	if err != nil {
		log.Error("site identity", "err", err)
		return fmt.Errorf("app: site profile: identity: %w", err)
	}
	mountSiteIdentity(a, idRepo, sessionsSvc, accountSvc, tokenSvc)

	// 5. Admin core: the thin subset (stats/users/status/admin/impersonate,
	// user ops + create user, audit, analytics) — no workspaces/billing.
	mountSiteAdmin(a, idRepo, sessionsSvc, accountSvc, tokenSvc, log)

	// 6. Audit retention worker (the recorder itself was created by App.New;
	// audit reads surface through the admin core endpoints).
	a.Workers().Add(&auditworkers.RetentionWorker{Table: &pgpart.Table{
		Pool:            a.pool,
		Parent:          "audit_event",
		RetentionMonths: envIntLookup(cfg, "AUDIT_RETENTION_MONTHS", pgpart.DefaultRetentionMonths),
	}})

	// 7. Generic admin settings API behind PlatformAdminGuard (site_verification_meta,
	// ga4_measurement_id, SMTP_*, rate limits, ...).
	settingshttp.MountAdmin(a.mux, settingshttp.AdminDeps{
		Store:      a.settings,
		Guard:      adminhttp.PlatformAdminGuard(),
		Mailer:     settingsMail,
		MailModeFn: func() string { return mailMode },
		Log:        log,
	})

	// 8. Public /config: non-sensitive effective settings (GA4 rides it) and
	// the active mail mode.
	a.SetConfigHooks(ConfigHooks{
		Extra: func() map[string]any {
			eff, err := a.settings.Effective(context.Background())
			if err != nil {
				log.Error("config extra: site settings effective", "err", err)
				return nil
			}
			out := make(map[string]any, len(eff)+1)
			for k, v := range eff {
				if a.settings.IsSensitive(k) {
					continue
				}
				out[k] = v
			}
			out["mail_mode"] = mailMode
			return out
		},
	})

	// 9. Content domain: render hooks, ingest/admin HTTP, feeds, uploads and
	// MCP tools.
	if err := installSiteContent(ctx, a, cfg, site, log); err != nil {
		log.Error("site content", "err", err)
		return fmt.Errorf("app: site profile: content: %w", err)
	}

	// 10. Caller-supplied Runtime Features run after the framework install
	// (before the HTTP shell / render pipeline mount).
	if err := a.InstallFeatures(ctx, p.extra...); err != nil {
		return err
	}
	return nil
}

// --- SiteConfig validation -------------------------------------------------

var siteGA4IDRe = regexp.MustCompile(`^G-[A-Za-z0-9]{4,32}$`)

// resolveSiteConfig validates the generated declaration and fills the
// language/collection defaults. It is a pure function so validation errors
// are testable without a database.
func resolveSiteConfig(site SiteConfig, cfg Config) (SiteConfig, error) {
	site.Name = strings.TrimSpace(site.Name)
	if site.Name == "" {
		return SiteConfig{}, errors.New("app: site profile: Site.Name is required")
	}

	rawLang := strings.TrimSpace(site.Lang)
	if rawLang == "" {
		rawLang = cfg.Lang
	}
	siteLang := normalizeLang(rawLang)
	if !validLang(siteLang) {
		return SiteConfig{}, fmt.Errorf("app: site profile: Site.Lang %q is invalid or empty", rawLang)
	}
	site.Lang = siteLang

	defaultLang := strings.TrimSpace(site.DefaultLang)
	if defaultLang == "" {
		defaultLang = siteLang
	}
	defaultLang = normalizeLang(defaultLang)
	if !validLang(defaultLang) {
		return SiteConfig{}, fmt.Errorf("app: site profile: Site.DefaultLang %q is invalid", site.DefaultLang)
	}
	site.DefaultLang = defaultLang

	if len(site.Collections) == 0 {
		return SiteConfig{}, errors.New("app: site profile: Site.Collections is required")
	}
	cols, err := content.NormalizeCollections(site.Collections)
	if err != nil {
		return SiteConfig{}, fmt.Errorf("app: site profile: Site.Collections: %w", err)
	}
	site.Collections = cols

	site.Domain = strings.TrimSpace(site.Domain)
	site.Integrations.GA4 = strings.TrimSpace(site.Integrations.GA4)
	if site.Integrations.GA4 != "" && !siteGA4IDRe.MatchString(site.Integrations.GA4) {
		return SiteConfig{}, errors.New("app: site profile: Site.Integrations.GA4 must look like G-XXXXXXXXXX")
	}
	return site, nil
}

// siteGSCVerificationDefault normalizes the site.yaml verification token into
// the settings `name|content` form consumed by the verification meta provider.
// Empty means no site-level default.
func siteGSCVerificationDefault(site SiteConfig) string {
	raw := strings.TrimSpace(site.Integrations.GSCVerification)
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	if !strings.Contains(raw, "|") && !strings.HasPrefix(lower, "<meta") {
		return "google-site-verification|" + raw
	}
	return raw
}

// siteSettingsKeys are the product-registered settings keys of a Site. The
// GA4 Measurement ID is a public identifier (not Sensitive): it rides the
// public /config for the frontend boot script, and GA4_MEASUREMENT_ID backs it
// live until an administrator saves a row.
func siteSettingsKeys(site SiteConfig) []settings.KeySpec {
	return []settings.KeySpec{{
		Key:         "ga4_measurement_id",
		Env:         "GA4_MEASUREMENT_ID",
		Default:     site.Integrations.GA4,
		Description: "Google Analytics 4 Measurement ID (G-...): enabled site-wide gtag.js injection; empty disables analytics",
		Validate: func(v string) error {
			if v == "" {
				return nil
			}
			if !siteGA4IDRe.MatchString(strings.TrimSpace(v)) {
				return errors.New("ga4_measurement_id must look like G-XXXXXXXXXX (GA4 admin -> data stream; empty disables analytics)")
			}
			return nil
		},
	}}
}

// siteAuthorizer builds the Site permission catalog: the default framework
// permissions plus the content PAT scopes. Content read/write are granted to
// owner/admin roles for coherence even though Site does not mount the
// workspace role surface.
func siteAuthorizer() *authz.Authorizer {
	catalog := authz.NewCatalog(append(authz.DefaultPerms(),
		content.ScopeContentRead, content.ScopeContentWrite)...)
	roles := authz.DefaultRoles().Clone()
	roles.Grant(authz.RoleOwner, content.ScopeContentRead, content.ScopeContentWrite)
	roles.Grant(authz.RoleAdmin, content.ScopeContentRead, content.ScopeContentWrite)
	return authz.New(catalog, roles)
}

// --- Optional mail channel -------------------------------------------------

func siteMailer(ctx context.Context, store *settings.Store, opts *NotifyOptions, log *slog.Logger) (identityapp.EmailSender, settingshttp.Mailer, string, error) {
	if opts == nil {
		return identityapp.NoopEmailSender{}, nil, "", nil
	}
	cfg := notifysmtp.Config{
		Host:     strings.TrimSpace(opts.SMTPHost),
		Port:     opts.SMTPPort,
		Username: opts.SMTPUsername,
		Password: opts.SMTPPassword,
		From:     strings.TrimSpace(opts.SMTPFrom),
	}
	if cfg.Host == "" && store != nil {
		host, port, user, pass, from, err := store.SMTPConfig(ctx)
		if err != nil {
			return nil, nil, "", err
		}
		cfg.Host = strings.TrimSpace(host)
		if cfg.Port <= 0 {
			cfg.Port = port
		}
		if cfg.Username == "" {
			cfg.Username = user
		}
		if cfg.Password == "" {
			cfg.Password = pass
		}
		if cfg.From == "" {
			cfg.From = strings.TrimSpace(from)
		}
	}
	if cfg.Host == "" {
		return nil, nil, "", errors.New("SMTP host is required (set NotifyOptions.SMTPHost or SMTP_* settings)")
	}
	if cfg.Port <= 0 {
		cfg.Port = 587
	}
	if cfg.From == "" {
		cfg.From = "no-reply@localhost"
	}
	sender, err := notifysmtp.NewWithTemplates(cfg, opts.Templates, log)
	if err != nil {
		return nil, nil, "", err
	}
	return sender, sender, settingshttp.MailModeSMTP, nil
}

// --- Identity (PasswordOnly) ----------------------------------------------

func installSiteIdentity(ctx context.Context, a *App, cfg Config, mail identityapp.EmailSender) (*identitypg.Repo, *identityapp.SessionService, *identityapp.AccountService, *identityapp.TokenService, error) {
	signupAllowed, signupDomains, err := a.settings.RegistrationGate(ctx)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("registration gate: %w", err)
	}
	now := time.Now
	authCfg := a.authCfg
	idRepo := identitypg.New(a.pool, identitypg.Config{
		SessionTTL:  authCfg.SessionTTL,
		AbsoluteTTL: authCfg.AbsoluteTTL,
	})
	a.SetAuth(idRepo, idRepo)

	sessCfg := identityapp.SessionConfig{
		SecretPepper:   cfg.AuthSecret,
		AllowSignup:    signupAllowed,
		AllowedEmails:  cfg.AllowedEmails,
		AllowedDomains: signupDomains,
		DevCode:        cfg.DevCode,
		Production:     cfg.Production,
	}
	sessionsSvc := identityapp.NewSessionService(idRepo, mail, sessCfg, authCfg.SessionTTL, authCfg.AbsoluteTTL, now).
		WithSignupGate(func() (bool, []string) {
			allowed, domains, _ := a.settings.RegistrationGate(context.Background())
			return allowed, domains
		})
	accountSvc := identityapp.NewAccountService(idRepo, mail, identityapp.AccountConfig{
		SecretPepper: cfg.AuthSecret,
		LinkBaseURL:  cfg.SiteURL,
	}, now).WithAuditor(a.auditor)
	tokenSvc := identityapp.NewTokenService(idRepo, a.auditor, now)

	a.Workers().Add(&attemptsCleanupWorker{Repo: idRepo})
	return idRepo, sessionsSvc, accountSvc, tokenSvc, nil
}

func mountSiteIdentity(a *App, idRepo *identitypg.Repo, sessionsSvc *identityapp.SessionService, accountSvc *identityapp.AccountService, tokenSvc *identityapp.TokenService) {
	identityhttp.Mount(a.mux, identityhttp.Deps{
		AuthCfg:        a.authCfg,
		Sessions:       idRepo,
		PATs:           idRepo,
		Account:        accountSvc,
		SessionsSvc:    sessionsSvc,
		Tokens:         tokenSvc,
		TrustedProxies: a.trustedProxies,
		// Admin-provisioned, no-SMTP door: self-service email/third-party auth
		// routes are not registered (they answer 404).
		PasswordOnly: true,
	})
}

// --- Admin core ------------------------------------------------------------

func mountSiteAdmin(a *App, idRepo *identitypg.Repo, sessionsSvc *identityapp.SessionService, accountSvc *identityapp.AccountService, tokenSvc *identityapp.TokenService, log *slog.Logger) {
	adminRepo := adminpg.New(a.pool)
	adminSvc := adminapp.NewAdminService(adminRepo, time.Now).
		WithAuditor(a.auditor).
		WithSessionRevoker(idRepo)

	userCreator := bridge.NewUserCreator(accountSvc)
	userOpsSvc := adminapp.NewUserOpsService(adminSvc).
		WithUserOps(bridge.NewUserOps(sessionsSvc, tokenSvc, accountSvc, adminRepo)).
		WithUserCreator(userCreator)

	adminhttp.MountCore(a.mux, adminhttp.CoreDeps{
		Deps: adminhttp.Deps{
			Svc:             adminSvc,
			Rec:             a.auditor,
			Sessions:        idRepo,
			AuthCfg:         &a.authCfg,
			AnalyticsRecent: siteAnalyticsRecent(a),
			Hooks: &admin.Hooks{
				OnImpersonation: func(_ context.Context, adminUserID, targetUserID string) error {
					log.Info("admin impersonation", "admin", adminUserID, "target", targetUserID)
					return nil
				},
			},
		},
		Ops:         userOpsSvc,
		UserCreator: userCreator,
	})
}
