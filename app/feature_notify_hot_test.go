package app

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	notifysmtp "github.com/haozing/ploykit/notify/adapters/email/smtp"
	"github.com/haozing/ploykit/settings"
	settingshttp "github.com/haozing/ploykit/settings/adapters/http"
)

type fakeHotMailSettings struct {
	resendKey  string
	resendFrom string
	smtpHost   string
}

func (f *fakeHotMailSettings) Effective(context.Context) (map[string]string, error) {
	return map[string]string{"resend_api_key": f.resendKey, "resend_from": f.resendFrom}, nil
}
func (f *fakeHotMailSettings) EffectiveValues(_ context.Context, keys ...string) (map[string]string, error) {
	out := map[string]string{}
	for _, k := range keys {
		switch k {
		case "resend_api_key":
			out[k] = f.resendKey
		case "resend_from":
			out[k] = f.resendFrom
		}
	}
	return out, nil
}
func (f *fakeHotMailSettings) EffectiveMasked(_ context.Context) (map[string]string, error) {
	return map[string]string{
		"resend_api_key":     f.resendKey,
		"resend_from":        f.resendFrom,
		settings.KeySMTPHost: f.smtpHost,
	}, nil
}
func (f *fakeHotMailSettings) SMTPConfig(context.Context) (string, int, string, string, string, error) {
	if f.smtpHost == "" {
		return "", 0, "", "", "", nil
	}
	return f.smtpHost, 587, "user", "pass", "no-reply@example.com", nil
}

func TestHotFullMailer(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := &fakeHotMailSettings{}

	t.Run("production with no channel still fails closed at boot", func(t *testing.T) {
		_, _, err := assembleFullMailer(Config{Production: true}, log, store, notifysmtp.Templates{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "production mail channel")
	})

	t.Run("settings changes are read live (smtp then resend), Mode reflects them", func(t *testing.T) {
		store := &fakeHotMailSettings{}
		m, mode, err := assembleFullMailer(Config{}, log, store, notifysmtp.Templates{})
		require.NoError(t, err)
		assert.Equal(t, settingshttp.MailModeDev, mode)
		hot, ok := m.(*hotFullMailer)
		require.True(t, ok, "real settings store must yield the hot mailer")
		assert.Equal(t, settingshttp.MailModeDev, hot.Mode())

		store.smtpHost = "smtp.example.test"
		assert.Equal(t, settingshttp.MailModeSMTP, hot.Mode())
		_, mode, err = hot.resolve(context.Background())
		require.NoError(t, err)
		assert.Equal(t, settingshttp.MailModeSMTP, mode)

		store.resendKey, store.resendFrom = "re_test", "no-reply@example.com"
		assert.Equal(t, settingshttp.MailModeResend, hot.Mode())
		_, mode, err = hot.resolve(context.Background())
		require.NoError(t, err)
		assert.Equal(t, settingshttp.MailModeResend, mode)
	})
}
