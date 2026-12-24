package app

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io/fs"
	"regexp"
	"strings"

	"github.com/haozing/ploykit/content"
	"github.com/haozing/ploykit/platform/devx"
	"github.com/haozing/ploykit/platform/sealx"
	"github.com/haozing/ploykit/platform/webx"
)

// Runtime defaults applied by New when the matching Config field is empty.
// Products fill Config from env in their own main package (the framework never
// reads os.Getenv directly); these mirror the reference product's historic
// fallbacks so an empty field keeps the dev behavior unchanged.
const (
	DevAuthSecretDefault   = "dev-pepper-change-me"
	DevIPHashSecretDefault = "dev-ip-secret"
	// DevCodeDefault is empty on purpose: the universal dev login code is
	// opt-in (set DEV_CODE explicitly). Previously normalizeConfig injected
	// "000000" into every non-production deployment, so any staging/demo
	// instance that forgot PRODUCTION=true allowed logging into any account
	// with a publicly known code.
	DevCodeDefault        = ""
	DefaultAddr           = ":8030"
	DefaultSiteURL        = "http://localhost:5173"
	DefaultFrontendOrigin = "http://localhost:5173"
	DefaultRenderCacheDir = "renderx-cache"
	DefaultMetricsPath    = "/metrics"
)

// Config is the runtime configuration. Every value is populated by the
// product's main.go after reading the environment; framework packages never
// read os.Getenv for these values. ValidateConfig reads the security-relevant
// fields below through the shared devx production-posture rules.
type Config struct {
	Addr        string // listen address; empty defaults to ":8030"
	DatabaseURL string
	BaseURL     string // PUBLIC_BASE_URL (absolute origin; invalid = disable sitemap/og absolutization)
	SiteURL     string // APP_URL (link base)
	Lang        string // SITE_LANG
	Production  bool
	DevEnabled  bool
	MCPEnabled  bool
	Metrics     MetricsConfig // Enabled, Path, Token
	// TrustedProxies is the TRUSTED_PROXIES allowlist (comma-separated IPs/CIDRs).
	TrustedProxies string

	// Production gate inputs (ValidateConfig), all sourced from env:
	AuthSecret    string // AUTH_SECRET
	IPHashSecret  string // IP_HASH_SECRET
	SealKey       string // PLOYKIT_SEAL_KEY (base64 of 32 raw bytes)
	MasterSecret  string // PLOYKIT_MASTER_SECRET (optional derivation source for the seal key / IP hash)
	SecureCookie  bool   // SECURE_COOKIE
	DevCode       string // DEV_CODE (must be empty in production)
	AllowedEmails []string
	Migrations    []fs.FS      // product migrations (each FS rooted at its migration dir); framework migrations are built in
	Frontend      FrontendSpec // FS (embedded dist root), Root string (default ".")

	// Shell knobs extracted from the reference main.go. Zero values fall back
	// to the documented defaults (see the constants above); they live on Config
	// so the shell remains env-free.
	LogLevel         string              // LOG_LEVEL (default "info")
	LogFormat        string              // LOG_FORMAT (default "" = auto)
	FrontendOrigin   string              // FRONTEND_ORIGIN (CORS + CSRF trusted origin)
	IndexNowKey      string              // INDEXNOW_KEY (ownership file + /dev/indexnow)
	CacheDir         string              // RENDERX_CACHE_DIR
	RedisAddr        string              // REDIS_ADDR (rate-limit + ws relay backend)
	MCPRatePerUser   int                 // per-principal /mcp rate limit; 0 = half of the per-user limit
	MCPServerName    string              // MCP server name (default "ploykit")
	MCPServerVersion string              // MCP server version (default "0.0.0-dev")
	DevDebugPool     bool                // DEV_DEBUG_POOL=1: allow non-admin /debug/pool
	Env              func(string) string // optional env lookup for settings.Bootstrap fallbacks (nil = no env)
}

// MetricsConfig configures the Prometheus metrics mount.
type MetricsConfig struct {
	Enabled bool
	Path    string // default "/metrics"
	Token   string // empty = open endpoint (production gate rejects)
}

// FrontendSpec points the shell at the embedded frontend build output.
type FrontendSpec struct {
	FS   fs.FS
	Root string // path inside FS holding the Vite dist; empty or "." = FS root
}

// Integrations holds the site-level third-party defaults (still overridable
// from admin settings after boot).
type Integrations struct {
	GA4             string
	IndexNow        bool
	GSCVerification string
}

// SiteConfig is the site declaration generated code (internal/site/site.go)
// references. It is rendered from site.yaml at generation time; the runtime
// never parses yaml (one source of truth).
//
// Integrations declares site-level third-party defaults: GA4 feeds the
// ga4_measurement_id settings key's Default (still overridable from admin
// settings / GA4_MEASUREMENT_ID), while IndexNow and GSCVerification are
// carried for the generator contract — runtime IndexNow push enablement is
// driven by Config.IndexNowKey and verification meta by the built-in
// site_verification_meta setting (env SITE_VERIFICATION_META or admin UI).
type SiteConfig struct {
	Name         string
	Domain       string
	Lang         string // SITE_LANG
	DefaultLang  string // CONTENT_DEFAULT_LANG (defaults to Lang)
	MultiLang    bool   // whether the /lang/:lang/... route family is registered
	Collections  []content.Collection
	Integrations Integrations
}

// ConfigViolation is one failed production configuration gate.
type ConfigViolation struct {
	Key    string
	Detail string
	Fix    string
}

func (v ConfigViolation) Error() string { return v.Key + ": " + v.Detail }

// configInput maps Config's security-relevant fields onto the shared devx
// production-posture input. The rules themselves (predicates, thresholds and
// operator-facing text) live once in platform/devx/configcheck.go.
func configInput(cfg Config) devx.ConfigInput {
	// Config carries TRUSTED_PROXIES as the raw comma list; the gate counts
	// parsed CIDRs (the same parse boot uses), so a non-empty but entirely
	// invalid string cannot satisfy the gate while trusting nothing.
	trustedProxies := len(webx.ParseTrustedProxies(cfg.TrustedProxies))
	return devx.ConfigInput{
		Production:        cfg.Production,
		AuthSecret:        cfg.AuthSecret,
		DevSecretDefault:  DevAuthSecretDefault,
		DevCode:           cfg.DevCode,
		SecureCookie:      cfg.SecureCookie,
		IPHashSalt:        cfg.IPHashSecret,
		SealKey:           cfg.SealKey,
		MasterSecret:      cfg.MasterSecret,
		BaseURL:           cfg.BaseURL,
		MetricsEnabled:    cfg.Metrics.Enabled,
		MetricsToken:      cfg.Metrics.Token,
		TrustedProxyCount: trustedProxies,
		DevEnabled:        cfg.DevEnabled,
	}
}

// ValidateConfig is the pure production gate: it maps Config to the shared
// devx rule layer and returns every security violation for a Production=true
// config (nil outside production, and nil when production is fully
// configured). It performs no I/O and never mutates cfg.
func ValidateConfig(cfg Config) []ConfigViolation {
	issues := devx.CheckConfig(configInput(cfg))
	if len(issues) == 0 {
		return nil
	}
	out := make([]ConfigViolation, 0, len(issues))
	for _, issue := range issues {
		out = append(out, ConfigViolation{Key: issue.Key, Detail: issue.Detail, Fix: issue.Fix})
	}
	return out
}

// masterSecretEnv optionally holds ONE master secret for the product; when
// PLOYKIT_SEAL_KEY / IP_HASH_SECRET are unset, per-purpose keys are derived
// from it via sealx.DeriveKey instead.
const masterSecretEnv = "PLOYKIT_MASTER_SECRET"

// resolvedSecrets is the outcome of resolving the credential-seal key and the
// IP-hash salt from env (see resolveSecrets).
type resolvedSecrets struct {
	// SealKey is the credential-seal key; nil means "no seal key" (the None
	// form: sealed writes are rejected, unsealed reads fail).
	SealKey []byte
	// SealFromMaster reports that SealKey was derived from PLOYKIT_MASTER_SECRET
	// (for the boot log).
	SealFromMaster bool
	// IPHash is the resolved IP-hash salt; "" means no secret env applies and
	// the caller keeps its production-fatal / dev-default policy.
	IPHash string
}

// resolveSecrets resolves PLOYKIT_SEAL_KEY / IP_HASH_SECRET / the optional
// PLOYKIT_MASTER_SECRET into the seal key and IP-hash salt. Per concern the
// explicit env var always wins; otherwise the master secret fills in a
// domain-derived value. With none of them set the result reproduces the
// legacy behavior: no seal key, no IP-hash secret.
func resolveSecrets(getenv func(string) string) (resolvedSecrets, error) {
	var r resolvedSecrets
	master := strings.TrimSpace(getenv(masterSecretEnv))
	if v := strings.TrimSpace(getenv(sealx.EnvKey)); v != "" {
		key, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return r, fmt.Errorf("%s is not valid base64: %w", sealx.EnvKey, err)
		}
		r.SealKey = key
	} else if master != "" {
		r.SealKey = sealx.DeriveKey(master, "credential-sealing")
		r.SealFromMaster = true
	}
	if v := getenv("IP_HASH_SECRET"); v != "" {
		r.IPHash = v
	} else if master != "" {
		r.IPHash = hex.EncodeToString(sealx.DeriveKey(master, "ip-hash"))
	}
	return r, nil
}

// configEnv adapts Config's raw secret inputs to resolveSecrets' getenv
// shape, so the framework never reads os.Getenv directly.
func configEnv(cfg Config) func(string) string {
	return func(key string) string {
		switch key {
		case sealx.EnvKey:
			return cfg.SealKey
		case masterSecretEnv:
			return cfg.MasterSecret
		case "IP_HASH_SECRET":
			return cfg.IPHashSecret
		default:
			return ""
		}
	}
}

var langRE = regexp.MustCompile(`^[a-z]{2,8}(?:-[A-Z]{2,8})?$`)

// normalizeLang canonicalizes a language tag so zh-cn and zh-CN are one
// language, not two rows that each hold half the translations.
func normalizeLang(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "_", "-"))
	if s == "" {
		return ""
	}
	parts := strings.Split(s, "-")
	parts[0] = strings.ToLower(parts[0])
	for i := 1; i < len(parts); i++ {
		parts[i] = strings.ToUpper(parts[i])
	}
	return strings.Join(parts, "-")
}

func validLang(s string) bool { return langRE.MatchString(s) }
