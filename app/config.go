package app

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io/fs"
	"regexp"
	"strings"

	"github.com/haozing/ploykit/platform/sealx"
)

// Runtime defaults applied by New when the matching Config field is empty.
// Products fill Config from env in their own main package (the framework never
// reads os.Getenv directly); these mirror the reference product's historic
// fallbacks so an empty field keeps the dev behavior unchanged.
const (
	DevAuthSecretDefault   = "dev-pepper-change-me"
	DevIPHashSecretDefault = "dev-ip-secret"
	DevCodeDefault         = "000000"
	DefaultAddr            = ":8030"
	DefaultSiteURL         = "http://localhost:5173"
	DefaultFrontendOrigin  = "http://localhost:5173"
	DefaultRenderCacheDir  = "renderx-cache"
	DefaultMetricsPath     = "/metrics"
)

// Config is the runtime configuration. Every value is populated by the
// product's main.go after reading the environment; framework packages never
// read os.Getenv for these values. ValidateConfig reads the security-relevant
// fields below (the same predicates the devx doctor uses, refactored to a
// shared implementation in a later task).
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

// Collection is a placeholder for the content domain's Collection declaration
// until the content package lands (Phase 3 replaces this type with
// content.Collection in SiteConfig).
type Collection struct {
	Key      string
	BasePath string
	PageSize int
	Tags     bool
}

// SiteConfig is the site declaration generated code (internal/site/site.go)
// references. It is rendered from site.yaml at generation time; the runtime
// never parses yaml (one source of truth).
type SiteConfig struct {
	Name         string
	Domain       string
	Lang         string // SITE_LANG
	DefaultLang  string // CONTENT_DEFAULT_LANG (defaults to Lang)
	MultiLang    bool   // whether the /lang/:lang/... route family is registered
	Collections  []Collection
	Integrations Integrations
}

// ConfigViolation is one failed production configuration gate.
type ConfigViolation struct {
	Key    string
	Detail string
	Fix    string
}

func (v ConfigViolation) Error() string { return v.Key + ": " + v.Detail }

// configGate pairs a predicate with its operator-facing explanation. Kept as
// a first-class slice so the production fail-fast wiring and the devx doctor
// can share the same rule predicates.
type configGate struct {
	key      string
	violated func(Config) bool
	detail   string
	fix      string
}

// Isolated rule predicates (one place; table-driven tests pin each one).
func gateAuthSecret(c Config) bool {
	return strings.TrimSpace(c.AuthSecret) == "" || c.AuthSecret == DevAuthSecretDefault
}

func gateIPHashSecret(c Config) bool {
	return strings.TrimSpace(c.IPHashSecret) == ""
}

func gateDevCode(c Config) bool {
	return c.DevCode != ""
}

func gateSecureCookie(c Config) bool {
	return !c.SecureCookie
}

func gateBaseURL(c Config) bool {
	base, _ := ValidatedBaseURL(c.BaseURL)
	return base == ""
}

func gateSealKey(c Config) bool {
	return strings.TrimSpace(c.SealKey) == "" && strings.TrimSpace(c.MasterSecret) == ""
}

func gateMetricsExposure(c Config) bool {
	return c.Metrics.Enabled && strings.TrimSpace(c.Metrics.Token) == ""
}

func gateTrustedProxies(c Config) bool {
	return strings.TrimSpace(c.TrustedProxies) == ""
}

var productionGates = []configGate{
	{
		key:      "AUTH_SECRET",
		violated: gateAuthSecret,
		detail:   "AUTH_SECRET is empty or holds the documented development default",
		fix:      "set AUTH_SECRET to 32+ random bytes (e.g. openssl rand -base64 32); sessions and CSRF tokens derive from it",
	},
	{
		key:      "IP_HASH_SECRET",
		violated: gateIPHashSecret,
		detail:   "IP_HASH_SECRET is empty: IP fingerprints would be unkeyed and enumerable",
		fix:      "set IP_HASH_SECRET to a random salt (e.g. openssl rand -base64 32)",
	},
	{
		key:      "DEV_CODE",
		violated: gateDevCode,
		detail:   "DEV_CODE is set while PRODUCTION=true",
		fix:      "remove DEV_CODE; production must never accept a universal login code",
	},
	{
		key:      "SECURE_COOKIE",
		violated: gateSecureCookie,
		detail:   "SECURE_COOKIE is not true in production",
		fix:      "set SECURE_COOKIE=true so session and CSRF cookies are only sent over HTTPS",
	},
	{
		key:      "PUBLIC_BASE_URL",
		violated: gateBaseURL,
		detail:   "PUBLIC_BASE_URL is empty or not an absolute http(s) origin",
		fix:      "set PUBLIC_BASE_URL to the public origin (e.g. https://example.com); sitemap/canonical/og URLs depend on it",
	},
	{
		key:      "PLOYKIT_SEAL_KEY",
		violated: gateSealKey,
		detail:   "neither PLOYKIT_SEAL_KEY nor PLOYKIT_MASTER_SECRET is set: sensitive settings cannot be sealed",
		fix:      "set PLOYKIT_SEAL_KEY to base64 of 32 random bytes (e.g. openssl rand -base64 32) or set PLOYKIT_MASTER_SECRET",
	},
	{
		key:      "PLOYKIT_METRICS_TOKEN",
		violated: gateMetricsExposure,
		detail:   "metrics are enabled without PLOYKIT_METRICS_TOKEN: counters would be publicly readable",
		fix:      "set PLOYKIT_METRICS_TOKEN or disable metrics (PLOYKIT_METRICS_ENABLED=false)",
	},
	{
		key:      "TRUSTED_PROXIES",
		violated: gateTrustedProxies,
		detail:   "TRUSTED_PROXIES is empty: every client address collapses to the reverse proxy's address",
		fix:      "set TRUSTED_PROXIES to the proxy CIDR(s), e.g. 127.0.0.1/32,::1/128",
	},
}

// ValidateConfig is the pure production gate: it returns every security
// violation for a Production=true config (nil outside production, and nil
// when production is fully configured). It performs no I/O and never mutates
// cfg.
func ValidateConfig(cfg Config) []ConfigViolation {
	if !cfg.Production {
		return nil
	}
	var out []ConfigViolation
	for _, g := range productionGates {
		if g.violated(cfg) {
			out = append(out, ConfigViolation{Key: g.key, Detail: g.detail, Fix: g.fix})
		}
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
