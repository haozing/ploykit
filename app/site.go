package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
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
	emaildev "github.com/haozing/ploykit/notify/adapters/email/emaildev"
	notifysmtp "github.com/haozing/ploykit/notify/adapters/email/smtp"
	"github.com/haozing/ploykit/platform/pgpart"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/settings"
	settingshttp "github.com/haozing/ploykit/settings/adapters/http"
)

// NotifyOptions configures the optional outbound email channel of a Site.
// Only SMTP is modeled here: a Site is a single-tenant site with an
// administrator-provisioned password door, so the mail surface it needs is
// identity password-reset/verification messages plus the admin settings
// test-email button. Empty SMTPHost falls back to the store's SMTP_* settings
// (DB row > SMTP_* env > defaults), re-read on every send so an administrator
// can configure the channel from the generic settings API after boot; when
// both are empty the mail channel degrades to the log-only dev channel instead
// of refusing to boot. nil = no email channel.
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
	identityMail, settingsMail, mailModeFn, err := siteMailer(ctx, a.settings, p.opts.Notify, log)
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

	// 4b. Shared analytics service (MCP observation + admin analytics read
	// endpoints; partitions caught up at boot and retention worker wired).
	if _, err := installAnalyticsCore(a, cfg); err != nil {
		log.Error("site analytics", "err", err)
		return fmt.Errorf("app: site profile: analytics: %w", err)
	}

	// 5. Admin core: the thin subset (stats/users/status/admin/impersonate,
	// user ops + create user, audit, analytics) — no workspaces/billing.
	mountSiteAdmin(a, idRepo, sessionsSvc, accountSvc, tokenSvc, log)

	// 6. Audit retention worker (the recorder itself was created by App.New;
	// audit reads surface through the admin core endpoints).
	a.Workers().Add(&auditworkers.RetentionWorker{Table: &pgpart.Table{
		Pool:            a.pool,
		Parent:          "audit_event",
		RetentionMonths: auditRetentionMonths(cfg),
	}})

	// 7. Generic admin settings API behind PlatformAdminGuard (site_verification_meta,
	// ga4_measurement_id, SMTP_*, rate limits, ...).
	settingshttp.MountAdmin(a.mux, settingshttp.AdminDeps{
		Store:            a.settings,
		Guard:            adminhttp.PlatformAdminGuard(),
		StepUp:           webx.RequireRecentAuth(15 * time.Minute),
		Mailer:           settingsMail,
		MailModeFn:       mailModeFn,
		Auditor:          a.auditor,
		TestEmailSubject: strings.TrimSpace(site.Name) + " 测试邮件",
		Log:              log,
	})

	// 8. Public /config: whitelisted public effective settings (GA4 rides it,
	// private settings never do) and the active mail mode. A settings read
	// failure must not wipe the unrelated mail_mode (or legal) fields.
	a.SetConfigHooks(ConfigHooks{
		Extra: func() map[string]any {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			out := make(map[string]any, 8)
			if pub, err := a.settings.PublicEffective(ctx); err != nil {
				log.Error("config extra: site settings public effective", "err", err)
			} else {
				for k, v := range pub {
					out[k] = v
				}
			}
			out["mail_mode"] = mailModeFn()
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
		raw = "google-site-verification|" + raw
	}
	// Normalize both accepted forms (bare token, name|content pair, full
	// <meta> tag) into the settings name|content storage form.
	return settings.Normalize(settings.KeySiteVerificationMeta, raw)
}

// siteSettingsKeys are the product-registered settings keys of a Site. The
// GA4 Measurement ID is a public identifier (not Sensitive, explicitly Public
// so it rides the whitelisted public /config for the frontend boot script);
// GA4_MEASUREMENT_ID backs it live until an administrator saves a row.
func siteSettingsKeys(site SiteConfig) []settings.KeySpec {
	return []settings.KeySpec{{
		Key:         "ga4_measurement_id",
		Env:         "GA4_MEASUREMENT_ID",
		Public:      true,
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

// mailModeFunc reports the site mail channel's current mode.
type mailModeFunc func() string

// siteMailer builds the optional mail surface. An explicit NotifyOptions
// SMTPHost wins and produces a static sender; otherwise the mail channel is a
// hotSiteMailer that re-reads the SMTP_* settings (DB > env > defaults) on
// every send so an administrator can configure the channel from the generic
// settings API after boot. When no host is configured at all it degrades to
// the log-only dev channel instead of refusing to boot (the administrator can
// then fill in SMTP from the settings page).
func siteMailer(ctx context.Context, store *settings.Store, opts *NotifyOptions, log *slog.Logger) (identityapp.EmailSender, settingshttp.Mailer, mailModeFunc, error) {
	if opts == nil {
		return identityapp.NoopEmailSender{}, nil, func() string { return "" }, nil
	}
	cfg := notifysmtp.Config{
		Host:     strings.TrimSpace(opts.SMTPHost),
		Port:     opts.SMTPPort,
		Username: opts.SMTPUsername,
		Password: opts.SMTPPassword,
		From:     strings.TrimSpace(opts.SMTPFrom),
	}
	if cfg.Host != "" {
		if cfg.Port <= 0 {
			cfg.Port = 587
		}
		if cfg.From == "" {
			cfg.From = "no-reply@localhost"
		}
		sender, err := notifysmtp.NewWithTemplates(cfg, opts.Templates, log)
		if err != nil {
			return nil, nil, nil, err
		}
		return sender, sender, func() string { return settingshttp.MailModeSMTP }, nil
	}
	if store == nil {
		log.Warn("site mail channel: no SMTP host configured — using log-only dev mailer")
		dev := emaildev.New()
		return dev, dev, func() string { return settingshttp.MailModeDev }, nil
	}
	hot := &hotSiteMailer{store: store, base: cfg, templates: opts.Templates, log: log}
	hot.mode = hot.modeNow(ctx)
	return hot, hot, func() string { return hot.modeNow(context.Background()) }, nil
}

// hotSiteMailer is the settings-driven SMTP mailer of a Site: every send
// resolves SMTPConfig (DB row > env > default, smtp_pass unsealed) so admin
// edits take effect without a restart, and an empty host degrades to the
// log-only dev channel. Mode reflects the currently configured channel.
type hotSiteMailer struct {
	store     *settings.Store
	base      notifysmtp.Config
	templates notifysmtp.Templates
	log       *slog.Logger

	mu   sync.Mutex
	mode string
}

// siteSender is the combined send surface of a Site mail adapter (identity's
// template sends plus the notify test-email Send).
type siteSender interface {
	identityapp.EmailSender
	settingshttp.Mailer
}

func (h *hotSiteMailer) sender(ctx context.Context) (siteSender, string, error) {
	host, port, user, pass, from, err := h.store.SMTPConfig(ctx)
	if err != nil {
		return nil, "", err
	}
	cfg := h.base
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
	if cfg.Host == "" {
		return emaildev.New(), settingshttp.MailModeDev, nil
	}
	if cfg.Port <= 0 {
		cfg.Port = 587
	}
	if cfg.From == "" {
		cfg.From = "no-reply@localhost"
	}
	sender, err := notifysmtp.NewWithTemplates(cfg, h.templates, h.log)
	if err != nil {
		return nil, "", err
	}
	return sender, settingshttp.MailModeSMTP, nil
}

func (h *hotSiteMailer) send(ctx context.Context, fn func(siteSender) error) error {
	sender, mode, err := h.sender(ctx)
	if err != nil {
		return err
	}
	h.setMode(mode)
	return fn(sender)
}

func (h *hotSiteMailer) Send(ctx context.Context, to, subject, body string) error {
	return h.send(ctx, func(s siteSender) error { return s.Send(ctx, to, subject, body) })
}

func (h *hotSiteMailer) SendLoginCode(ctx context.Context, to, code string) error {
	return h.send(ctx, func(s siteSender) error { return s.SendLoginCode(ctx, to, code) })
}

func (h *hotSiteMailer) SendInvite(ctx context.Context, to, workspaceName, invitationID string) error {
	return h.send(ctx, func(s siteSender) error { return s.SendInvite(ctx, to, workspaceName, invitationID) })
}

func (h *hotSiteMailer) SendPasswordReset(ctx context.Context, to, link string) error {
	return h.send(ctx, func(s siteSender) error { return s.SendPasswordReset(ctx, to, link) })
}

func (h *hotSiteMailer) SendEmailVerification(ctx context.Context, to, link string) error {
	return h.send(ctx, func(s siteSender) error { return s.SendEmailVerification(ctx, to, link) })
}

func (h *hotSiteMailer) setMode(mode string) {
	h.mu.Lock()
	h.mode = mode
	h.mu.Unlock()
}

func (h *hotSiteMailer) cachedMode() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.mode
}

// modeNow resolves the current channel mode from the non-sensitive smtpHOST
// key only (no credential unseal needed); on a read error it keeps the last
// known mode.
func (h *hotSiteMailer) modeNow(ctx context.Context) string {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	host, err := h.store.EffectiveKey(cctx, settings.KeySMTPHost)
	if err != nil {
		return h.cachedMode()
	}
	mode := settingshttp.MailModeDev
	if strings.TrimSpace(host) != "" {
		mode = settingshttp.MailModeSMTP
	}
	h.setMode(mode)
	return mode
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
			allowed, domains, err := a.settings.RegistrationGate(context.Background())
			if err != nil {
				a.log.Warn("registration gate read failed; registration stays closed", "err", err)
			}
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
		WithAuditor(a.Audit()).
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
			TrustedProxies:  a.trustedProxies,
			AnalyticsRecent: siteAnalyticsRecent(a),
			Hooks: &admin.Hooks{
				OnImpersonation: defaultImpersonationHook(log),
			},
		},
		Ops:         userOpsSvc,
		UserCreator: userCreator,
	})
}
