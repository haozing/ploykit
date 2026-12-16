package app

import (
	"context"

	adminhttp "github.com/haozing/ploykit/admin/adapters/http"
	"github.com/haozing/ploykit/platform/webx"
	settingshttp "github.com/haozing/ploykit/settings/adapters/http"
)

// installSettings registers the product-provided settings keys after
// settings.Bootstrap and before the mailer is assembled (registered keys
// participate in Effective / validation / sealing).
func (s *fullState) installSettings(_ context.Context) error {
	if len(s.opts.SettingsKeys) == 0 {
		return nil
	}
	if err := s.a.settings.RegisterKeys(s.opts.SettingsKeys...); err != nil {
		s.a.log.Error("settings key registration", "err", err)
		return err
	}
	return nil
}

// mountSettingsAdmin mounts the generic admin settings API behind the
// platform-admin guard: mail mode, OAuth callback hints, and the registered
// key catalogue.
func (s *fullState) mountSettingsAdmin(mux *webx.Mux) {
	log := s.a.log
	oauthNames := s.oauthNames
	oauthBase := s.opts.OAuthCallbackBaseURL
	settingshttp.MountAdmin(mux, settingshttp.AdminDeps{
		Store:      s.a.settings,
		Guard:      adminhttp.PlatformAdminGuard(),
		Mailer:     s.mailer,
		MailModeFn: func() string { return s.mailMode },
		OAuthInfo: func() []settingshttp.OAuthProviderInfo {
			out := make([]settingshttp.OAuthProviderInfo, 0, len(oauthNames))
			for _, n := range oauthNames {
				out = append(out, settingshttp.OAuthProviderInfo{
					Name:        n,
					CallbackURL: oauthBase + "/auth/oauth/" + n + "/callback",
				})
			}
			return out
		},
		Log: log,
	})
}

// setConfigHooks wires the public /config payload: OAuth providers, active
// billing channels, non-sensitive effective settings, mail mode and the legal
// public config block, plus any product-provided extras.
func (s *fullState) setConfigHooks() {
	siteSettings := s.a.settings
	log := s.a.log
	oauthNames := s.oauthNames
	channels := s.channels
	legalMod := s.legalMod
	extraFn := s.opts.ConfigExtra
	mailMode := s.mailMode

	s.a.SetConfigHooks(ConfigHooks{
		OAuthProviders:  func() []string { return oauthNames },
		BillingChannels: channels.OrderedNames,
		Extra: func() map[string]any {
			ctx := context.Background()
			eff, err := siteSettings.Effective(ctx)
			if err != nil {
				log.Error("config extra: site settings effective", "err", err)
				return nil
			}
			out := make(map[string]any, len(eff)+2)
			for k, v := range eff {
				if siteSettings.IsSensitive(k) {
					continue
				}
				out[k] = v
			}
			out["mail_mode"] = mailMode
			if legalMod != nil {
				out["legal"] = legalMod.PublicConfig(ctx)
			}
			if extraFn != nil {
				for k, v := range extraFn(ctx) {
					out[k] = v
				}
			}
			return out
		},
	})
}
