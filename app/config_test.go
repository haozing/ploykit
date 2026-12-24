package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/notify/adapters/email/smtp"
	"github.com/haozing/ploykit/platform/sealx"
)

func validProductionConfig() Config {
	return Config{
		Production:     true,
		AuthSecret:     "0123456789abcdef0123456789abcdef",
		IPHashSecret:   "ip-hash-salt",
		SecureCookie:   true,
		BaseURL:        "https://example.com",
		SealKey:        base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("k"), 32)),
		Metrics:        MetricsConfig{Enabled: true, Token: "metrics-token"},
		TrustedProxies: "127.0.0.1/32",
	}
}

func TestValidateConfigProductionGates(t *testing.T) {
	t.Run("valid production config has no violations", func(t *testing.T) {
		assert.Empty(t, ValidateConfig(validProductionConfig()))
	})
	t.Run("non-production is always allowed", func(t *testing.T) {
		cfg := Config{Production: false}
		assert.Empty(t, ValidateConfig(cfg))
	})

	cases := []struct {
		name   string
		mutate func(*Config)
		key    string
	}{
		{"empty AUTH_SECRET", func(c *Config) { c.AuthSecret = "" }, "AUTH_SECRET"},
		{"default AUTH_SECRET", func(c *Config) { c.AuthSecret = DevAuthSecretDefault }, "AUTH_SECRET"},
		{"empty IP_HASH_SECRET", func(c *Config) { c.IPHashSecret = "" }, "IP_HASH_SECRET"},
		{"DEV_CODE set", func(c *Config) { c.DevCode = "000000" }, "DEV_CODE"},
		{"SECURE_COOKIE false", func(c *Config) { c.SecureCookie = false }, "SECURE_COOKIE"},
		{"empty PUBLIC_BASE_URL", func(c *Config) { c.BaseURL = "" }, "PUBLIC_BASE_URL"},
		{"invalid PUBLIC_BASE_URL", func(c *Config) { c.BaseURL = "example.com" }, "PUBLIC_BASE_URL"},
		{"missing seal key and master secret", func(c *Config) { c.SealKey = ""; c.MasterSecret = "" }, "PLOYKIT_SEAL_KEY"},
		{"metrics enabled without token", func(c *Config) { c.Metrics.Token = "" }, "PLOYKIT_METRICS_TOKEN"},
		{"empty TRUSTED_PROXIES", func(c *Config) { c.TrustedProxies = "" }, "TRUSTED_PROXIES"},
		{"invalid TRUSTED_PROXIES", func(c *Config) { c.TrustedProxies = "not-a-cidr" }, "TRUSTED_PROXIES"},
		{"all-invalid TRUSTED_PROXIES", func(c *Config) { c.TrustedProxies = "bad,also-bad" }, "TRUSTED_PROXIES"},
		{"DEV_ENABLED in production", func(c *Config) { c.DevEnabled = true }, "PLOYKIT_DEV_ENABLED"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validProductionConfig()
			tc.mutate(&cfg)
			vs := ValidateConfig(cfg)
			require.Len(t, vs, 1, "violations: %+v", vs)
			assert.Equal(t, tc.key, vs[0].Key)
			assert.NotEmpty(t, vs[0].Detail)
			assert.NotEmpty(t, vs[0].Fix)
		})
	}

	t.Run("master secret satisfies the seal key gate", func(t *testing.T) {
		cfg := validProductionConfig()
		cfg.SealKey = ""
		cfg.MasterSecret = "one-master-secret"
		assert.Empty(t, ValidateConfig(cfg))
	})
	t.Run("metrics disabled needs no token", func(t *testing.T) {
		cfg := validProductionConfig()
		cfg.Metrics = MetricsConfig{Enabled: false, Token: ""}
		assert.Empty(t, ValidateConfig(cfg))
	})
	t.Run("multiple valid trusted proxy CIDRs pass", func(t *testing.T) {
		cfg := validProductionConfig()
		cfg.TrustedProxies = "127.0.0.1/32,10.0.0.0/8"
		assert.Empty(t, ValidateConfig(cfg))
	})
	t.Run("multiple violations are all reported", func(t *testing.T) {
		cfg := validProductionConfig()
		cfg.AuthSecret = ""
		cfg.SecureCookie = false
		cfg.TrustedProxies = ""
		vs := ValidateConfig(cfg)
		assert.Len(t, vs, 3)
	})
}

func TestNewProductionConfigGate(t *testing.T) {
	cfg := Config{
		Production:     true,
		DatabaseURL:    "postgres://user:pass@127.0.0.1:1/db?sslmode=disable&connect_timeout=1",
		Addr:           "127.0.0.1:0",
		LogLevel:       "error",
		LogFormat:      "text",
		Metrics:        MetricsConfig{Enabled: false},
		IPHashSecret:   "",
		AuthSecret:     "",
		SecureCookie:   false,
		TrustedProxies: "",
	}
	_, err := New(context.Background(), cfg, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid production config")

	// AllowInsecure bypasses the config gate: the failure is now the bad DSN
	// (never a production-gate error), and it still returns without a DB.
	cfg.DatabaseURL = "://not-a-dsn"
	_, err = New(context.Background(), cfg, nil, AllowInsecure())
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "invalid production config")
}

// TestNewProductionConfigGatesTable drives app.New through each single-gate
// failure: every missing/default production setting must refuse to start
// before any DB connection attempt (the per-issue detail and fix hint are
// emitted by New's logged config check), and AllowInsecure must let the same
// config past the gate (failing later on the intentionally bad DSN, never on
// the config gate).
func TestNewProductionConfigGatesTable(t *testing.T) {
	base := validProductionConfig()
	base.DatabaseURL = "://not-a-dsn" // gate fails first; allows the insecure run to fail fast on DSN parse
	base.LogLevel = "error"
	base.LogFormat = "text"

	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{"empty AUTH_SECRET", func(c *Config) { c.AuthSecret = "" }},
		{"default AUTH_SECRET", func(c *Config) { c.AuthSecret = DevAuthSecretDefault }},
		{"empty IP_HASH_SECRET", func(c *Config) { c.IPHashSecret = "" }},
		{"DEV_CODE set", func(c *Config) { c.DevCode = "000000" }},
		{"SECURE_COOKIE false", func(c *Config) { c.SecureCookie = false }},
		{"empty PUBLIC_BASE_URL", func(c *Config) { c.BaseURL = "" }},
		{"invalid PUBLIC_BASE_URL", func(c *Config) { c.BaseURL = "example.com" }},
		{"seal key and master secret empty", func(c *Config) { c.SealKey = ""; c.MasterSecret = "" }},
		{"metrics enabled without token", func(c *Config) { c.Metrics.Token = "" }},
		{"empty TRUSTED_PROXIES", func(c *Config) { c.TrustedProxies = "" }},
		{"invalid TRUSTED_PROXIES", func(c *Config) { c.TrustedProxies = "not-a-cidr" }},
		{"all-invalid TRUSTED_PROXIES", func(c *Config) { c.TrustedProxies = "bad,also-bad" }},
		{"DEV_ENABLED in production", func(c *Config) { c.DevEnabled = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			tc.mutate(&cfg)

			_, err := New(context.Background(), cfg, nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "invalid production config")
			assert.NotContains(t, err.Error(), "connect db", "the gate must fail before any DB connection attempt")

			_, err = New(context.Background(), cfg, nil, AllowInsecure())
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "invalid production config")
		})
	}

	t.Run("non-production passes without AllowInsecure", func(t *testing.T) {
		cfg := Config{
			Production:  false,
			DatabaseURL: "://not-a-dsn",
			LogLevel:    "error",
			LogFormat:   "text",
		}
		_, err := New(context.Background(), cfg, nil)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "invalid production config")
	})
}

func TestNormalizeConfigDefaults(t *testing.T) {
	cfg := normalizeConfig(Config{Lang: "zh_cn"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	assert.Equal(t, DefaultAddr, cfg.Addr)
	assert.Equal(t, "info", cfg.LogLevel)
	assert.Equal(t, "zh-CN", cfg.Lang)
	assert.Equal(t, DevAuthSecretDefault, cfg.AuthSecret)
	assert.Equal(t, DevCodeDefault, cfg.DevCode)
	assert.Equal(t, "", cfg.DevCode, "the universal dev code must be opt-in (DEV_CODE), not defaulted")
	assert.Equal(t, DefaultSiteURL, cfg.SiteURL)
	assert.Equal(t, DefaultFrontendOrigin, cfg.FrontendOrigin)
	assert.Equal(t, DefaultRenderCacheDir, cfg.CacheDir)
	assert.Equal(t, DefaultMetricsPath, cfg.Metrics.Path)

	prod := normalizeConfig(Config{Production: true}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	assert.Equal(t, "", prod.DevCode, "production must not gain the dev code")

	badLang := normalizeConfig(Config{Lang: "not a lang!"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	assert.Equal(t, "zh-CN", badLang.Lang)
}

func TestResolveSecrets(t *testing.T) {
	fakeEnv := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}

	t.Run("explicit seal key wins over master", func(t *testing.T) {
		dec := []byte("0123456789abcdef0123456789abcdef")
		r, err := resolveSecrets(fakeEnv(map[string]string{
			sealx.EnvKey:    base64.StdEncoding.EncodeToString(dec),
			masterSecretEnv: "master-secret",
		}))
		require.NoError(t, err)
		assert.Equal(t, dec, r.SealKey)
		assert.False(t, r.SealFromMaster)
	})

	t.Run("explicit ip hash wins over master", func(t *testing.T) {
		r, err := resolveSecrets(fakeEnv(map[string]string{
			"IP_HASH_SECRET": "explicit-salt",
			masterSecretEnv:  "master-secret",
		}))
		require.NoError(t, err)
		assert.Equal(t, "explicit-salt", r.IPHash)
	})

	t.Run("master fills both", func(t *testing.T) {
		r, err := resolveSecrets(fakeEnv(map[string]string{masterSecretEnv: "master-secret"}))
		require.NoError(t, err)
		assert.Equal(t, sealx.DeriveKey("master-secret", "credential-sealing"), r.SealKey)
		assert.True(t, r.SealFromMaster)
		assert.NotEmpty(t, r.IPHash)

		s, err := sealx.NewSecrets(r.SealKey)
		require.NoError(t, err)
		sealed, err := s.Seal("tenant-secret-01")
		require.NoError(t, err)
		plain, err := s.Unseal(sealed)
		require.NoError(t, err)
		assert.Equal(t, "tenant-secret-01", plain)
	})

	t.Run("master fills only missing ip hash", func(t *testing.T) {
		r, err := resolveSecrets(fakeEnv(map[string]string{
			sealx.EnvKey:     base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
			masterSecretEnv:  "master-secret",
			"IP_HASH_SECRET": "",
		}))
		require.NoError(t, err)
		assert.NotEmpty(t, r.IPHash)
		assert.False(t, r.SealFromMaster)
	})

	t.Run("none set keeps legacy semantics", func(t *testing.T) {
		r, err := resolveSecrets(fakeEnv(map[string]string{}))
		require.NoError(t, err)
		assert.Nil(t, r.SealKey)
		assert.False(t, r.SealFromMaster)
		assert.Empty(t, r.IPHash)
	})

	t.Run("blank explicit seal key treated as unset", func(t *testing.T) {
		r, err := resolveSecrets(fakeEnv(map[string]string{
			sealx.EnvKey:    "   ",
			masterSecretEnv: "master-secret",
		}))
		require.NoError(t, err)
		assert.True(t, r.SealFromMaster)
	})

	t.Run("invalid base64 fails", func(t *testing.T) {
		_, err := resolveSecrets(fakeEnv(map[string]string{sealx.EnvKey: "!!!not-base64!!!"}))
		require.Error(t, err)
		assert.True(t, strings.Contains(err.Error(), "base64"))
	})
}

type fakeMailSettings struct {
	eff map[string]string
	err error
}

func (f fakeMailSettings) Effective(context.Context) (map[string]string, error) {
	return f.eff, f.err
}

func TestAssembleFullMailer(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("production without a real channel fails closed", func(t *testing.T) {
		_, mode, err := assembleFullMailer(Config{Production: true}, log, fakeMailSettings{eff: map[string]string{}}, smtp.Templates{})
		require.Error(t, err)
		assert.Empty(t, mode)
		assert.Contains(t, err.Error(), "production mail channel")
	})

	t.Run("resend env activates without registered settings keys", func(t *testing.T) {
		cfg := Config{Production: true, Env: func(k string) string {
			switch k {
			case "RESEND_API_KEY":
				return "re_test_key"
			case "RESEND_FROM":
				return "no-reply@example.com"
			}
			return ""
		}}
		m, mode, err := assembleFullMailer(cfg, log, fakeMailSettings{eff: map[string]string{}}, smtp.Templates{})
		require.NoError(t, err)
		assert.NotNil(t, m)
		assert.Equal(t, "resend", mode)
	})

	t.Run("non-production falls back to the redacted dev channel", func(t *testing.T) {
		_, mode, err := assembleFullMailer(Config{}, log, fakeMailSettings{eff: map[string]string{}}, smtp.Templates{})
		require.NoError(t, err)
		assert.Equal(t, "dev", mode)
	})
}
