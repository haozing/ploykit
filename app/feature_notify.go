package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	identityapp "github.com/haozing/ploykit/identity/app"
	bellog "github.com/haozing/ploykit/notify/adapters/bell"
	emaildev "github.com/haozing/ploykit/notify/adapters/email/emaildev"
	notifyresend "github.com/haozing/ploykit/notify/adapters/email/resend"
	notifysmtp "github.com/haozing/ploykit/notify/adapters/email/smtp"
	notifyhttp "github.com/haozing/ploykit/notify/adapters/http"
	notifyworkers "github.com/haozing/ploykit/notify/adapters/workers"
	notifyapp "github.com/haozing/ploykit/notify/app"
	"github.com/haozing/ploykit/platform/webx"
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

	notifyRepo := bellog.New(s.a.pool)
	s.notifyRepo = notifyRepo
	s.notifySvc = notifyapp.NewNotifyService(notifyRepo, mailer, s.now).WithPrefGate(notifyRepo)
	s.a.notifySvc = s.notifySvc

	s.a.Workers().Add(&notifyworkers.RetentionWorker{Repo: notifyRepo})
	return nil
}

// assembleFullMailer picks the outbound mail channel: Resend HTTP first
// (resend_api_key + resend_from via the settings registry), then SMTP (env),
// then the log-only dev channel.
func assembleFullMailer(cfg Config, log *slog.Logger, siteSettings interface {
	Effective(context.Context) (map[string]string, error)
}, tpl notifysmtp.Templates) (fullMailer, string, error) {
	eff, err := siteSettings.Effective(context.Background())
	if err != nil {
		log.Error("settings effective for mail channel", "err", err)
		return nil, "", fmt.Errorf("settings effective for mail channel: %w", err)
	}
	if key, from := eff["resend_api_key"], eff["resend_from"]; key != "" && from != "" {
		sender, err := notifyresend.NewWithTemplates(notifyresend.Config{
			APIKey: key,
			From:   from,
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
		if key, from := eff["resend_api_key"], eff["resend_from"]; key != "" || from != "" {
			log.Warn("Resend channel partially configured (needs BOTH resend_api_key and resend_from); falling through to SMTP until both are set")
		}
		return sender, settingshttp.MailModeSMTP, nil
	}
	if key := eff["resend_api_key"]; key != "" {
		log.Warn("resend_api_key set but resend_from (or SMTP_HOST) missing — no real mail channel; set resend_from to activate Resend")
	}
	log.Warn("SMTP_HOST not set; mail channel degraded to emaildev (log-only) — set RESEND_API_KEY/RESEND_FROM or SMTP_HOST/PORT/USER/PASS/FROM to enable real email")
	return emaildev.New(), settingshttp.MailModeDev, nil
}

// mountNotify wires the notification inbox/preferences API plus the public
// notification-type catalogue (framework quota entries + product extras).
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
