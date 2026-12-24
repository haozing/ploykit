package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	identityapp "github.com/haozing/ploykit/identity/app"
	bellog "github.com/haozing/ploykit/notify/adapters/bell"
	emaildev "github.com/haozing/ploykit/notify/adapters/email/emaildev"
	notifyresend "github.com/haozing/ploykit/notify/adapters/email/resend"
	notifysmtp "github.com/haozing/ploykit/notify/adapters/email/smtp"
	notifyhttp "github.com/haozing/ploykit/notify/adapters/http"
	notifyworkers "github.com/haozing/ploykit/notify/adapters/workers"
	notifyapp "github.com/haozing/ploykit/notify/app"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/settings"
	settingshttp "github.com/haozing/ploykit/settings/adapters/http"
)

// fullMailer is the combined mail surface identity and notify both consume
// (the SMTP / Resend / dev adapters implement both).
type fullMailer interface {
	identityapp.EmailSender
	notifyapp.EmailSender
}

// installNotify assembles the outbound mail channel and the notify service,
// then registers the notification retention worker.
func (s *fullState) installNotify(_ context.Context) error {
	log := s.a.log
	siteSettings := s.a.settings
	mailer, mailMode, err := assembleFullMailer(s.cfg, log, siteSettings, s.opts.MailTemplates)
	if err != nil {
		return err
	}
	s.mailer = mailer
	s.mailMode = mailMode
	s.mailModeFn = func() string {
		if hm, ok := mailer.(interface{ Mode() string }); ok {
			return hm.Mode()
		}
		return mailMode
	}

	notifyRepo := bellog.New(s.a.pool)
	s.notifyRepo = notifyRepo
	s.notifySvc = notifyapp.NewNotifyService(notifyRepo, mailer, s.now).WithPrefGate(notifyRepo)
	s.a.notifySvc = s.notifySvc

	s.a.Workers().Add(&notifyworkers.RetentionWorker{Repo: notifyRepo})
	return nil
}

// assembleFullMailer picks the outbound mail channel: Resend HTTP first
// (resend_api_key + resend_from via the settings registry, falling back to
// RESEND_API_KEY / RESEND_FROM for products that did not register the keys),
// then SMTP (env), then — outside production only — the log-only dev channel.
// In production a missing real channel is fail-closed: booting with emaildev
// would log live login codes and reset links to the production log sink while
// real users receive nothing.
func assembleFullMailer(cfg Config, log *slog.Logger, siteSettings interface {
	Effective(context.Context) (map[string]string, error)
}, tpl notifysmtp.Templates) (fullMailer, string, error) {
	if hotStore, ok := siteSettings.(fullMailHotSettings); ok {
		h := &hotFullMailer{cfg: cfg, log: log, tpl: tpl, store: hotStore}
		sender, mode, err := h.resolve(context.Background())
		if err != nil {
			log.Error("mail channel resolve", "err", err)
			return nil, "", err
		}
		h.setResolved(sender, mode)
		return h, mode, nil
	}
	eff, err := siteSettings.Effective(context.Background())
	if err != nil {
		log.Error("mail channel resolve", "err", err)
		return nil, "", fmt.Errorf("settings effective for mail channel: %w", err)
	}
	resendKey, resendFrom := eff["resend_api_key"], eff["resend_from"]
	if resendKey == "" {
		resendKey = envString(cfg, "RESEND_API_KEY", "")
	}
	if resendFrom == "" {
		resendFrom = envString(cfg, "RESEND_FROM", "")
	}
	if resendKey != "" && resendFrom != "" {
		sender, err := notifyresend.NewWithTemplates(notifyresend.Config{
			APIKey: resendKey,
			From:   resendFrom,
		}, tpl, log)
		if err != nil {
			log.Error("resend templates invalid", "err", err)
			return nil, "", fmt.Errorf("resend templates invalid: %w", err)
		}
		log.Info("mail channel: resend HTTP API")
		return sender, settingshttp.MailModeResend, nil
	}

	if host := envString(cfg, "SMTP_HOST", ""); host != "" {
		sender, err := notifysmtp.NewWithTemplates(notifysmtp.Config{
			Host:     host,
			Port:     envIntLookup(cfg, "SMTP_PORT", 587),
			Username: envString(cfg, "SMTP_USER", ""),
			Password: envString(cfg, "SMTP_PASS", ""),
			From:     envString(cfg, "SMTP_FROM", "no-reply@localhost"),
		}, tpl, log)
		if err != nil {
			log.Error("smtp templates invalid", "err", err)
			return nil, "", fmt.Errorf("smtp templates invalid: %w", err)
		}
		if resendKey != "" || resendFrom != "" {
			log.Warn("Resend channel partially configured (needs BOTH resend_api_key and resend_from); falling through to SMTP until both are set")
		}
		return sender, settingshttp.MailModeSMTP, nil
	}
	if resendKey != "" {
		log.Warn("resend_api_key set but resend_from (or SMTP_HOST) missing — no real mail channel; set resend_from to activate Resend")
	}
	if cfg.Production {
		log.Error("production mail channel is not configured: refusing to boot with the log-only dev channel")
		return nil, "", fmt.Errorf("production mail channel is not configured: set resend_api_key+resend_from (or RESEND_API_KEY+RESEND_FROM) or SMTP_HOST/PORT/USER/PASS/FROM")
	}
	log.Warn("SMTP_HOST not set; mail channel degraded to emaildev (log-only) — set RESEND_API_KEY/RESEND_FROM or SMTP_HOST/PORT/USER/PASS/FROM to enable real email")
	reveal := envString(cfg, "EMAILDEV_REVEAL", "") == "1"
	if reveal {
		log.Warn("EMAILDEV_REVEAL=1: emaildev is logging login codes and reset links in plaintext — local development only")
	}
	return emaildev.NewWithOptions(emaildev.Options{RevealSecrets: reveal}), settingshttp.MailModeDev, nil
}

// fullMailHotSettings is the settings-store surface the hot Full mailer
// hot-reads on every send: resend_* (EffectiveValues), smtp_* (SMTPConfig:
// DB row > env fallback > defaults, smtp_pass unsealed) and the masked view
// (Mode without unsealing credentials). *settings.Store satisfies it.
type fullMailHotSettings interface {
	Effective(context.Context) (map[string]string, error)
	EffectiveValues(ctx context.Context, keys ...string) (map[string]string, error)
	EffectiveMasked(ctx context.Context) (map[string]string, error)
	SMTPConfig(ctx context.Context) (host string, port int, user, pass, from string, err error)
}

// hotFullMailer re-resolves the outbound channel settings on each send so an
// administrator's SMTP/Resend changes take effect without a restart, and the
// settings test-email sends through the current configuration. The built
// sender is cached until the effective settings tuple changes.
type hotFullMailer struct {
	cfg   Config
	log   *slog.Logger
	tpl   notifysmtp.Templates
	store fullMailHotSettings

	mu         sync.Mutex
	cacheKey   string
	cached     fullMailer
	cachedMode string
}

func (h *hotFullMailer) setResolved(sender fullMailer, mode string) {
	h.mu.Lock()
	h.cached = sender
	h.cachedMode = mode
	h.mu.Unlock()
}

func (h *hotFullMailer) setCacheKey(key string) {
	h.mu.Lock()
	h.cacheKey = key
	h.mu.Unlock()
}

func (h *hotFullMailer) cachedModeValue() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cachedMode
}

// Mode reports the currently configured channel without unsealing
// credentials (EffectiveMasked): Resend when both resend keys are present,
// else SMTP when a host is configured, else the dev log channel.
func (h *hotFullMailer) Mode() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	masked, err := h.store.EffectiveMasked(ctx)
	if err != nil {
		return h.cachedModeValue()
	}
	resendKey, resendFrom := masked["resend_api_key"], masked["resend_from"]
	if resendKey == "" {
		resendKey = envString(h.cfg, "RESEND_API_KEY", "")
	}
	if resendFrom == "" {
		resendFrom = envString(h.cfg, "RESEND_FROM", "")
	}
	switch {
	case resendKey != "" && resendFrom != "":
		return settingshttp.MailModeResend
	case strings.TrimSpace(masked[settings.KeySMTPHost]) != "":
		return settingshttp.MailModeSMTP
	default:
		return settingshttp.MailModeDev
	}
}

func (h *hotFullMailer) resolve(ctx context.Context) (fullMailer, string, error) {
	eff, err := h.store.EffectiveValues(ctx, "resend_api_key", "resend_from")
	if err != nil {
		return nil, "", fmt.Errorf("mail settings: %w", err)
	}
	resendKey, resendFrom := eff["resend_api_key"], eff["resend_from"]
	if resendKey == "" {
		resendKey = envString(h.cfg, "RESEND_API_KEY", "")
	}
	if resendFrom == "" {
		resendFrom = envString(h.cfg, "RESEND_FROM", "")
	}
	host, port, user, pass, from, err := h.store.SMTPConfig(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("smtp settings: %w", err)
	}
	if strings.TrimSpace(host) == "" {
		if envHost := envString(h.cfg, "SMTP_HOST", ""); envHost != "" {
			host = envHost
			port = envIntLookup(h.cfg, "SMTP_PORT", 587)
			user = envString(h.cfg, "SMTP_USER", "")
			pass = envString(h.cfg, "SMTP_PASS", "")
			from = envString(h.cfg, "SMTP_FROM", "")
		}
	}
	key := strings.Join([]string{
		resendKey, resendFrom, strings.TrimSpace(host), strconv.Itoa(port), user, pass, from,
	}, "\x00")

	h.mu.Lock()
	if h.cached != nil && h.cacheKey == key {
		sender, mode := h.cached, h.cachedMode
		h.mu.Unlock()
		return sender, mode, nil
	}
	h.mu.Unlock()

	var (
		sender fullMailer
		mode   string
	)
	switch {
	case resendKey != "" && resendFrom != "":
		s, err := notifyresend.NewWithTemplates(notifyresend.Config{APIKey: resendKey, From: resendFrom}, h.tpl, h.log)
		if err != nil {
			return nil, "", fmt.Errorf("resend templates invalid: %w", err)
		}
		sender, mode = s, settingshttp.MailModeResend
	case strings.TrimSpace(host) != "":
		if port <= 0 {
			port = 587
		}
		if from == "" {
			from = "no-reply@localhost"
		}
		s, err := notifysmtp.NewWithTemplates(notifysmtp.Config{
			Host: strings.TrimSpace(host), Port: port, Username: user, Password: pass, From: from,
		}, h.tpl, h.log)
		if err != nil {
			return nil, "", fmt.Errorf("smtp templates invalid: %w", err)
		}
		sender, mode = s, settingshttp.MailModeSMTP
	case h.cfg.Production:
		return nil, "", fmt.Errorf("production mail channel is not configured: set resend_api_key+resend_from (or RESEND_API_KEY+RESEND_FROM) or SMTP_HOST/PORT/USER/PASS/FROM")
	default:
		reveal := envString(h.cfg, "EMAILDEV_REVEAL", "") == "1"
		if reveal {
			h.log.Warn("EMAILDEV_REVEAL=1: emaildev is logging login codes and reset links in plaintext — local development only")
		}
		sender, mode = emaildev.NewWithOptions(emaildev.Options{RevealSecrets: reveal}), settingshttp.MailModeDev
	}
	h.setResolved(sender, mode)
	h.setCacheKey(key)
	return sender, mode, nil
}

func (h *hotFullMailer) send(ctx context.Context, fn func(fullMailer) error) error {
	sender, mode, err := h.resolve(ctx)
	if err != nil {
		return err
	}
	h.setResolved(sender, mode)
	return fn(sender)
}

func (h *hotFullMailer) Send(ctx context.Context, to, subject, body string) error {
	return h.send(ctx, func(m fullMailer) error { return m.Send(ctx, to, subject, body) })
}

func (h *hotFullMailer) SendLoginCode(ctx context.Context, to, code string) error {
	return h.send(ctx, func(m fullMailer) error { return m.SendLoginCode(ctx, to, code) })
}

func (h *hotFullMailer) SendInvite(ctx context.Context, to, workspaceName, invitationID string) error {
	return h.send(ctx, func(m fullMailer) error { return m.SendInvite(ctx, to, workspaceName, invitationID) })
}

func (h *hotFullMailer) SendPasswordReset(ctx context.Context, to, link string) error {
	return h.send(ctx, func(m fullMailer) error { return m.SendPasswordReset(ctx, to, link) })
}

func (h *hotFullMailer) SendEmailVerification(ctx context.Context, to, link string) error {
	return h.send(ctx, func(m fullMailer) error { return m.SendEmailVerification(ctx, to, link) })
}

// mountNotify wires the notification inbox/preferences API plus the
// authenticated notification-type catalogue (framework quota entries +
// product extras; requires a signed-in principal like the rest of /api/).
func (s *fullState) mountNotify(mux *webx.Mux) {
	notifyhttp.Mount(mux, notifyhttp.Deps{Svc: s.notifySvc})
	items := []NotificationType{
		{Type: "quota_near_limit", Label: "配额即将用尽", Description: "任一配额维度达到套餐上限 80% 时站内提醒"},
		{Type: "quota_exhausted", Label: "配额已用尽", Description: "任一配额维度达到套餐上限时站内提醒"},
	}
	items = append(items, s.opts.NotificationTypes...)
	mux.HandleFunc("GET /api/notification-types", webx.P(func(w http.ResponseWriter, _ *http.Request, _ *webx.Principal) {
		webx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
	}))
}

func envString(cfg Config, key, def string) string {
	if cfg.Env != nil {
		if v := cfg.Env(key); v != "" {
			return v
		}
	}
	return def
}

func envIntLookup(cfg Config, key string, def int) int {
	if cfg.Env == nil {
		return def
	}
	if v := cfg.Env(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}
