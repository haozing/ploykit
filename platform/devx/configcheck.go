package devx

import (
	"fmt"
	"net/url"
	"strings"
)

// ConfigInput is the resolved configuration surface the shared production
// posture rules judge. The devx doctor check constructors and
// app.ValidateConfig each map their own configuration shape onto this struct,
// so the predicates, thresholds and operator-facing text live in one place.
type ConfigInput struct {
	Production bool

	// AuthSecret is the session pepper; DevSecretDefault is the documented
	// development default to compare against ("" disables the exact check).
	AuthSecret       string
	DevSecretDefault string

	// DevCode is the universal development login code (must be empty in
	// production).
	DevCode string

	// SecureCookie is the auth cookie Secure flag.
	SecureCookie bool

	// IPHashSalt keys the IP fingerprint used by login throttling and step-up
	// re-authentication.
	IPHashSalt string

	// SealKey / MasterSecret seal tenant credentials: either one satisfies the
	// credential-sealing rule.
	SealKey      string
	MasterSecret string

	// BaseURL is PUBLIC_BASE_URL (the absolute http(s) origin used by
	// sitemap/canonical/og absolutization).
	BaseURL string

	// MetricsEnabled / MetricsToken configure the Prometheus metrics mount.
	MetricsEnabled bool
	MetricsToken   string

	// TrustedProxyCount is the number of trusted reverse-proxy CIDRs (0 =
	// none).
	TrustedProxyCount int

	// DevEnabled mounts the unauthenticated-looking dev surface (/dev/* +
	// devx MCP tools). It is a development-only switch and must never be on
	// in production.
	DevEnabled bool
}

// ConfigIssue is one failed configuration rule: Key names the setting, Detail
// states the symptom and Fix is the operator action.
type ConfigIssue struct {
	Key    string
	Detail string
	Fix    string
}

// Doctor check summaries shared with the check constructors in checks.go.
const (
	authSecretCheckSummary      = "session pepper is not the development default in production"
	ipHashSaltCheckSummary      = "IP fingerprint salt is configured for production"
	devCodeCheckSummary         = "universal dev login code is absent (or explicitly acknowledged outside production)"
	cookieSecureCheckSummary    = "auth cookie Secure flag matches the deployment shape"
	trustedProxyCheckSummary    = "reverse proxies are trusted for client addresses in production"
	metricsExposureCheckSummary = "the metrics endpoint is token-gated (or disabled) in production"
	sealKeyCheckSummaryFmt      = "credential encryption key (%s) is configured"
)

// AuthSecretIsDevDefault reports whether secret is unset or holds the
// documented development default. An empty devDefault disables the exact
// comparison so an arbitrary secret is never mistaken for the default.
func AuthSecretIsDevDefault(secret, devDefault string) bool {
	if strings.TrimSpace(secret) == "" {
		return true
	}
	return devDefault != "" && secret == devDefault
}

// CheckAuthSecret flags an empty session pepper or the documented development
// default in production.
func CheckAuthSecret(in ConfigInput) *ConfigIssue {
	if !in.Production || !AuthSecretIsDevDefault(in.AuthSecret, in.DevSecretDefault) {
		return nil
	}
	if strings.TrimSpace(in.AuthSecret) == "" {
		return &ConfigIssue{
			Key:    "AUTH_SECRET",
			Detail: "production deployment with an empty session pepper",
			Fix:    "set AUTH_SECRET to 32+ random bytes; sessions and the CSRF key both derive from it",
		}
	}
	return &ConfigIssue{
		Key:    "AUTH_SECRET",
		Detail: "production deployment is running with the documented development pepper",
		Fix:    "set AUTH_SECRET to a unique random value (e.g. `openssl rand -base64 32`); the public default lets leaked tokens be forged offline",
	}
}

func authSecretCheckResult(in ConfigInput) Result {
	if !in.Production {
		if AuthSecretIsDevDefault(in.AuthSecret, in.DevSecretDefault) {
			return Result{Pass: true, Detail: "development default in use (expected outside production)"}
		}
		return Result{Pass: true, Detail: "set"}
	}
	if issue := CheckAuthSecret(in); issue != nil {
		return Result{Pass: false, Detail: issue.Detail, FixHint: issue.Fix}
	}
	return Result{Pass: true, Detail: "set (non-default)"}
}

// CheckIPHashSalt flags an empty IP fingerprint salt in production.
func CheckIPHashSalt(in ConfigInput) *ConfigIssue {
	if !in.Production || strings.TrimSpace(in.IPHashSalt) != "" {
		return nil
	}
	return &ConfigIssue{
		Key:    "IP_HASH_SECRET",
		Detail: "production deployment with an empty AuthConfig.IPHashSecret: IP fingerprints are unkeyed and enumerable",
		Fix:    "set authCfg.IPHashSecret (wire it to an env var generated with `openssl rand -base64 32`)",
	}
}

func ipHashSaltCheckResult(in ConfigInput) Result {
	if issue := CheckIPHashSalt(in); issue != nil {
		return Result{Pass: false, Detail: issue.Detail, FixHint: issue.Fix}
	}
	return Result{Pass: true, Detail: "set"}
}

// CheckDevCode flags a configured universal login code while Production=true.
func CheckDevCode(in ConfigInput) *ConfigIssue {
	if !in.Production || in.DevCode == "" {
		return nil
	}
	return &ConfigIssue{
		Key:    "DEV_CODE",
		Detail: "Production=true with a dev code configured",
		Fix:    "remove DEV_CODE; production must never have a universal login code",
	}
}

func devCodeCheckResult(in ConfigInput) Result {
	if issue := CheckDevCode(in); issue != nil {
		return Result{Pass: false, Detail: issue.Detail, FixHint: issue.Fix}
	}
	if !in.Production && in.DevCode != "" {
		return Result{
			Pass:    true,
			Detail:  "dev code is ENABLED — any email can log in with it; fine for local development only (value intentionally omitted from diagnostics)",
			FixHint: "if this is a shared/staging deployment, set PRODUCTION=true and drop DEV_CODE",
		}
	}
	return Result{Pass: true, Detail: "not configured"}
}

// CheckDevEnabled flags the development surface switch in production. The
// dev endpoints expose logs, job payloads and retry/cancel controls and the
// devx MCP tools share the same service layer; production must never mount
// them. (The endpoints also require an authenticated platform admin, but a
// production boot must not carry the flag at all.)
func CheckDevEnabled(in ConfigInput) *ConfigIssue {
	if !in.Production || !in.DevEnabled {
		return nil
	}
	return &ConfigIssue{
		Key:    "PLOYKIT_DEV_ENABLED",
		Detail: "Production=true with the development surface enabled",
		Fix:    "unset PLOYKIT_DEV_ENABLED (cfg.DevEnabled=false) in production; the /dev/* endpoints and devx MCP tools are development-only",
	}
}

// CheckSecureCookie flags both cookie-flag traps: Secure=false in production
// (cookies leak over plain HTTP) and Secure=true outside production (logins
// fail with an opaque CSRF error on plain HTTP).
func CheckSecureCookie(in ConfigInput) *ConfigIssue {
	switch {
	case in.Production && !in.SecureCookie:
		return &ConfigIssue{
			Key:    "SECURE_COOKIE",
			Detail: "production deployment with Secure=false auth cookies",
			Fix:    "set cfg.Secure = true (wire SECURE_COOKIE) — sessions must not go over plain HTTP in production",
		}
	case !in.Production && in.SecureCookie:
		return &ConfigIssue{
			Key:    "SECURE_COOKIE",
			Detail: "local/insecure deployment with Secure=true cookies",
			Fix:    "leave SECURE_COOKIE unset locally; Secure cookies on plain HTTP make login fail with an opaque CSRF error",
		}
	}
	return nil
}

func cookieSecureCheckResult(in ConfigInput) Result {
	if issue := CheckSecureCookie(in); issue != nil {
		return Result{Pass: false, Detail: issue.Detail, FixHint: issue.Fix}
	}
	return Result{Pass: true, Detail: "consistent"}
}

// CheckBaseURL flags an empty or malformed PUBLIC_BASE_URL in production.
func CheckBaseURL(in ConfigInput) *ConfigIssue {
	if !in.Production || validAbsoluteOrigin(in.BaseURL) {
		return nil
	}
	return &ConfigIssue{
		Key:    "PUBLIC_BASE_URL",
		Detail: "PUBLIC_BASE_URL is empty or not an absolute http(s) origin",
		Fix:    "set PUBLIC_BASE_URL to the public origin (e.g. https://example.com); sitemap/canonical/og URLs depend on it",
	}
}

// validAbsoluteOrigin mirrors app.ValidatedBaseURL: trailing slashes trimmed,
// an absolute http(s) origin with a host is required.
func validAbsoluteOrigin(raw string) bool {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// CheckSealKey reports whether tenant-credential encryption has a key source.
// Either SealKey or MasterSecret satisfies the rule; it is independent of the
// Production flag (the doctor reports it in every environment; CheckConfig
// only consults rules in production).
func CheckSealKey(in ConfigInput) *ConfigIssue {
	if strings.TrimSpace(in.SealKey) != "" || strings.TrimSpace(in.MasterSecret) != "" {
		return nil
	}
	return &ConfigIssue{
		Key:    "PLOYKIT_SEAL_KEY",
		Detail: "neither PLOYKIT_SEAL_KEY nor PLOYKIT_MASTER_SECRET is set: sensitive settings cannot be sealed",
		Fix:    "set PLOYKIT_SEAL_KEY to base64 of 32 random bytes (e.g. openssl rand -base64 32) or set PLOYKIT_MASTER_SECRET",
	}
}

// CheckMetricsExposure flags an enabled metrics endpoint with no access token
// in production.
func CheckMetricsExposure(in ConfigInput) *ConfigIssue {
	if !in.Production || !in.MetricsEnabled || strings.TrimSpace(in.MetricsToken) != "" {
		return nil
	}
	return &ConfigIssue{
		Key:    "PLOYKIT_METRICS_TOKEN",
		Detail: "production deployment serves the metrics endpoint without an access token: process and business counters are readable by anyone who finds the URL",
		Fix:    "set the mount token (PLOYKIT_METRICS_TOKEN) and pass it to metrics.Config.Token, or restrict the path at the reverse proxy; skip this check if the endpoint is meant to be public",
	}
}

func metricsExposureCheckResult(in ConfigInput) Result {
	switch {
	case !in.MetricsEnabled:
		return Result{Pass: true, Detail: "metrics endpoint disabled"}
	case !in.Production:
		return Result{Pass: true, Detail: "open outside production (expected)"}
	}
	if issue := CheckMetricsExposure(in); issue != nil {
		return Result{Pass: false, Detail: issue.Detail, FixHint: issue.Fix}
	}
	return Result{Pass: true, Detail: "token-gated"}
}

// CheckTrustedProxies flags a production deployment that trusts no reverse
// proxy: every client address collapses to the proxy's, sharing one IP
// fingerprint for login throttling and every per-IP rate limit.
func CheckTrustedProxies(in ConfigInput) *ConfigIssue {
	if !in.Production || in.TrustedProxyCount > 0 {
		return nil
	}
	return &ConfigIssue{
		Key:    "TRUSTED_PROXIES",
		Detail: "production deployment trusts no reverse proxy: every client address collapses to the proxy's, so the login limiter (keyed per IP + account) lets ten bad passwords from anyone lock a known account out, and every per-IP rate limit throttles all users as one",
		Fix:    "set TRUSTED_PROXIES to the proxy's CIDR (127.0.0.1/32,::1/128 for a host nginx) and pass webx.ParseTrustedProxies(...) to identity Deps.TrustedProxies and to every webx.ClientIP / webx.RateLimit call site; skip this check only when the app receives real client addresses on the socket",
	}
}

func trustedProxyCheckResult(in ConfigInput) Result {
	switch {
	case !in.Production:
		return Result{Pass: true, Detail: "not applicable outside production"}
	case in.TrustedProxyCount == 0:
		issue := CheckTrustedProxies(in)
		return Result{Pass: false, Detail: issue.Detail, FixHint: issue.Fix}
	}
	return Result{Pass: true, Detail: fmt.Sprintf("%d proxy CIDR(s) trusted", in.TrustedProxyCount)}
}

// configRules is the single ordered production gate list. Both
// app.ValidateConfig (through CheckConfig) and the doctor constructors
// evaluate these same predicates.
var configRules = []func(ConfigInput) *ConfigIssue{
	CheckAuthSecret,
	CheckIPHashSalt,
	CheckDevCode,
	CheckSecureCookie,
	CheckBaseURL,
	CheckSealKey,
	CheckMetricsExposure,
	CheckTrustedProxies,
	CheckDevEnabled,
}

// CheckConfig evaluates every production configuration rule and returns each
// violation in the stable gate order. It returns nil outside production. It is
// pure: no I/O, no mutation.
func CheckConfig(in ConfigInput) []ConfigIssue {
	if !in.Production {
		return nil
	}
	var out []ConfigIssue
	for _, rule := range configRules {
		if issue := rule(in); issue != nil {
			out = append(out, *issue)
		}
	}
	return out
}
