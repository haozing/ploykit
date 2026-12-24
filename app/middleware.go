package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/haozing/ploykit/platform/metrics"
	"github.com/haozing/ploykit/platform/redisx"
	"github.com/haozing/ploykit/platform/webx"
)

// defaultBodyLimit is the request body cap applied to /api/, /auth/, /dev/ and
// /mcp. Per-prefix overrides are applied by one MaxBytesReader (longest prefix
// wins, webx.BodyLimitByPrefix); legacy exemption entries do not bypass the
// cap (AGENTS.md mounting pitfall #2 — an unbounded multipart body was a
// temp-disk DoS).
const defaultBodyLimit = 50 << 20

const defaultRequestTimeout = 5 * time.Second

// chainConfig is the fully resolved input of the middleware chain. App
// resolves env/config/settings/Redis state into this struct so the chain
// itself is a pure construction that tests can exercise directly.
type chainConfig struct {
	log        *slog.Logger
	authCfg    *webx.AuthConfig
	authSecret string
	sessions   webx.SessionStore
	pats       webx.PATLookup

	frontendOrigin string
	production     bool

	csrfExemptPrefixes []string

	timeoutBase      time.Duration
	timeoutOverrides map[string]time.Duration

	bodyLimit               int64
	bodyLimitExemptPrefixes []string

	limiter          webx.Limiter
	perUserRateLimit int
	perIPRateLimit   int
	mcpRateLimit     int
	allowIPs         map[string]bool
	allowNets        []*net.IPNet
	trustedProxies   []*net.IPNet

	metrics *metrics.Mount
}

// pathGate applies wrap only to requests under one of the prefixes; every
// other path reaches next untouched. It is how the chain scopes a middleware
// (body limits, gzip) to the routes that need it without stacking a second
// instance of it over the whole mux.
func pathGate(wrap func(http.Handler) http.Handler, prefixes ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		gated := wrap(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, p := range prefixes {
				if strings.HasPrefix(r.URL.Path, p) {
					gated.ServeHTTP(w, r)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// bodyLimitOverrideSep encodes per-prefix body limits inside the legacy
// bodyLimitExempt list (the options struct is shared with the shell; keeping
// the transport in one slice avoids touching its field layout).
const bodyLimitOverrideSep = "\x00"

// WithBodyLimitPrefixLimits raises or lowers the request-body cap for specific
// path prefixes while keeping ONE http.MaxBytesReader per request (longest
// prefix wins; see webx.BodyLimitByPrefix). Call it after WithBodyLimit when a
// custom default is needed. A prefix that is neither listed here nor exempted
// gets the global body limit (framework default 50MiB).
func WithBodyLimitPrefixLimits(limits map[string]int64) Option {
	return func(o *options) {
		prefixes := make([]string, 0, len(limits))
		for p := range limits {
			prefixes = append(prefixes, p)
		}
		sort.Strings(prefixes)
		for _, p := range prefixes {
			n := limits[p]
			if p == "" || n <= 0 {
				continue
			}
			o.bodyLimitExempt = append(o.bodyLimitExempt, p+bodyLimitOverrideSep+strconv.FormatInt(n, 10))
		}
	}
}

// bodyLimitOverrides decodes per-prefix limits recorded by
// WithBodyLimitPrefixLimits. Plain entries from the legacy WithBodyLimit
// exemption list are deliberately ignored: they no longer bypass the limit
// reader (an unbounded body on a multipart route was a temp-disk DoS).
func bodyLimitOverrides(entries []string) map[string]int64 {
	var out map[string]int64
	for _, e := range entries {
		prefix, raw, ok := strings.Cut(e, bodyLimitOverrideSep)
		if !ok || prefix == "" {
			continue
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			continue
		}
		if out == nil {
			out = make(map[string]int64, len(entries))
		}
		out[prefix] = n
	}
	return out
}

// timeoutChain is webx.Timeouts plus wildcard-segment overrides. A key
// containing "*" matches exactly one non-empty path segment (e.g.
// "/api/video/projects/*/compose"), the longest literal prefix wins among
// prefixes, and wildcard matches take precedence over prefix tiers. Zero still
// means "no deadline" (the handler owns its budget).
func timeoutChain(base time.Duration, overrides map[string]time.Duration) func(http.Handler) http.Handler {
	prefixes := make(map[string]time.Duration, len(overrides))
	var wildcards []string
	for p, d := range overrides {
		if strings.Contains(p, "*") {
			if d < 0 {
				panic("app: timeout override for " + p + " must be >= 0 (0 = exempt)")
			}
			wildcards = append(wildcards, p)
			continue
		}
		prefixes[p] = d
	}
	if len(wildcards) == 0 {
		return webx.Timeouts(base, prefixes)
	}
	sort.Slice(wildcards, func(i, j int) bool {
		return wildcardSpecificity(wildcards[i]) > wildcardSpecificity(wildcards[j])
	})
	type matcher struct {
		segments []string
		dur      time.Duration
	}
	return func(next http.Handler) http.Handler {
		baseHandler := webx.Timeouts(base, prefixes)(next)
		matchers := make([]matcher, 0, len(wildcards))
		for _, p := range wildcards {
			segs := strings.Split(strings.TrimPrefix(p, "/"), "/")
			matchers = append(matchers, matcher{segments: segs, dur: overrides[p]})
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			pathSegs := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
			for _, m := range matchers {
				if !matchPathSegments(m.segments, pathSegs) {
					continue
				}
				if m.dur <= 0 {
					next.ServeHTTP(w, r)
					return
				}
				webx.Timeout(m.dur)(next).ServeHTTP(w, r)
				return
			}
			baseHandler.ServeHTTP(w, r)
		})
	}
}

func wildcardSpecificity(pattern string) int {
	n := 0
	for _, s := range strings.Split(strings.TrimPrefix(pattern, "/"), "/") {
		if s != "*" {
			n += len(s) + 1
		}
	}
	return n
}

func matchPathSegments(pattern, path []string) bool {
	if len(pattern) != len(path) {
		return false
	}
	for i, seg := range pattern {
		if seg == "*" {
			if path[i] == "" {
				return false
			}
			continue
		}
		if seg != path[i] {
			return false
		}
	}
	return true
}

func (c chainConfig) allowlisted(r *http.Request) bool {
	ip := net.ParseIP(webx.ClientIP(r, c.trustedProxies...))
	if ip == nil {
		return false
	}
	if c.allowIPs[ip.String()] {
		return true
	}
	for _, n := range c.allowNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func (c chainConfig) withAllowlist(wrap func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		gated := wrap(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if c.allowlisted(r) {
				next.ServeHTTP(w, r)
				return
			}
			gated.ServeHTTP(w, r)
		})
	}
}

// newMiddlewareChain assembles the reference product's exact middleware
// stack. Order (outermost first):
//
//	metrics → auth rate limit → PrincipalHolder → RequestID → ClientMetadata
//	→ AccessLog → SecurityHeaders → body limit → Timeouts → CORS → CSRF
//	→ Recover → API gzip → Authenticate → API/MCP rate limits → mux
//
// Every layer's position is load-bearing (documented in the AGENTS.md pitfall
// list): metrics middleware wraps everything; body limit sits inside security
// headers but outside timeouts; Timeouts carries the /ws and /mcp exemptions;
// API gzip is path-gated so streaming transports never get a compressor;
// Authenticate sits inside CSRF so bearer transport classification sees the
// raw request; per-principal rate limits sit inside Authenticate so the
// principal is populated.
func newMiddlewareChain(c chainConfig, mux http.Handler) http.Handler {
	if c.log == nil {
		c.log = slog.Default()
	}
	if c.authCfg == nil {
		cfg := webx.DefaultAuthConfig()
		c.authCfg = &cfg
	}
	if c.sessions == nil {
		c.sessions = unauthenticatedSessions{}
	}
	if c.pats == nil {
		c.pats = unauthenticatedPATs{}
	}
	if c.timeoutBase <= 0 {
		c.timeoutBase = defaultRequestTimeout
	}
	if c.limiter == nil {
		c.limiter = webx.FailOpenLimiter{}
	}
	if c.bodyLimit <= 0 {
		c.bodyLimit = defaultBodyLimit
	}

	frontendHost := strings.TrimPrefix(c.frontendOrigin, "http://")
	frontendHost = strings.TrimPrefix(frontendHost, "https://")

	csrfMW := webx.CSRFConditional(
		&webx.CSRFConfig{
			Key:            webx.DeriveCSRFKey([]byte(c.authSecret)),
			TrustedOrigins: []string{frontendHost},

			// Dev allows any loopback port: vite port drift (5173 -> 517x) no
			// longer turns every write into an opaque 403; production must
			// enumerate exact origins.
			TrustLocalhostAnyPort: !c.production,

			ExemptPrefixes: c.csrfExemptPrefixes,

			// ADR 0013 batch 3: the CSRF bearer exemption applies only to a
			// "clean bearer transport" — a request that also carries the
			// session cookie is mixed and falls into the CSRF check.
			SessionCookieName: c.authCfg.CookieName,
		}, c.authCfg.Secure)

	authRateLimitMW := func(next http.Handler) http.Handler { return next }
	if c.perIPRateLimit > 0 {
		authRateLimitMW = pathGate(
			c.withAllowlist(webx.RateLimit(c.limiter, "auth", c.perIPRateLimit, func(r *http.Request) string { return webx.ClientIP(r, c.trustedProxies...) })),
			"/auth/")
	}

	apiUserRateLimitMW := func(next http.Handler) http.Handler { return next }
	if c.perUserRateLimit > 0 {
		apiUserRateLimitMW = pathGate(
			c.withAllowlist(webx.RateLimit(c.limiter, "api_user", c.perUserRateLimit, func(r *http.Request) string {
				if p := webx.PrincipalFromRequest(r); p != nil && p.UserID != "" {
					return p.UserID
				}
				return "anon:" + webx.ClientIP(r, c.trustedProxies...)
			})),
			"/api/")
	}
	// /mcp gets its OWN per-principal bucket (ADR 0017 D5: "production
	// requires per-principal rate limits on /mcp"). The API bucket does not
	// cover it — a single PAT could otherwise drive snapshot/preview calls
	// back-to-back and pin the (single) browser slot for every tenant. The
	// bucket is keyed by PAT id when present so one agent's runaway loop does
	// not throttle its user's other tooling.
	mcpRateLimitMW := func(next http.Handler) http.Handler { return next }
	if c.mcpRateLimit > 0 {
		mcpRateLimitMW = pathGate(
			c.withAllowlist(webx.RateLimit(c.limiter, "mcp_user", c.mcpRateLimit, func(r *http.Request) string {
				if p := webx.PrincipalFromRequest(r); p != nil {
					if p.PATID != "" {
						return "pat:" + p.PATID
					}
					if p.UserID != "" {
						return p.UserID
					}
				}
				return "anon:" + webx.ClientIP(r, c.trustedProxies...)
			})),
			"/mcp")
	}

	// API JSON goes through the runtime compression lane too. webx.Gzip's own
	// contract covers "everything dynamic (renderx HTML, API JSON)", but only
	// the render handler sits inside it by default — path-gated to /api/ on
	// purpose: /ws upgrades and the /mcp stream are long-lived transports that
	// must not grow a compressor in front of them.
	apiGzip := pathGate(webx.Gzip, "/api/")

	apiBodyLimitMW := pathGate(webx.BodyLimitByPrefix(c.bodyLimit, bodyLimitOverrides(c.bodyLimitExemptPrefixes)), "/api/", "/auth/", "/dev/", "/mcp")

	chainInner := timeoutChain(c.timeoutBase, c.timeoutOverrides)(
		webx.CORS([]string{c.frontendOrigin}, true)(
			csrfMW(
				webx.Recover(c.log)(
					apiGzip(
						webx.Authenticate(c.authCfg, c.sessions, c.pats)(apiUserRateLimitMW(mcpRateLimitMW(mux))))))))

	wrapMetrics := func(h http.Handler) http.Handler {
		if c.metrics == nil {
			return h
		}
		return c.metrics.Middleware(h)
	}
	return wrapMetrics(authRateLimitMW(webx.PrincipalHolder()(
		webx.RequestIDMiddleware(
			// LC-3: client IP + metadata into ctx — the legal acceptance rows
			// read them as evidence; same trusted-proxy semantics as AccessLog.
			webx.ClientMetadata(c.trustedProxies...)(
				webx.AccessLog(c.log, c.trustedProxies...)(
					webx.SecurityHeaders(
						apiBodyLimitMW(chainInner))))))))
}

// spaCSP sets the SPA/document Content-Security-Policy. The GA4 domains are
// statically allowed: when no GA4 measurement ID is configured no request
// touches them, so the allowance is harmless.
func spaCSP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; style-src 'self' 'unsafe-inline'; "+
				"script-src 'self' https://www.googletagmanager.com; "+
				"connect-src 'self' ws: wss: https://*.google-analytics.com https://*.analytics.google.com https://www.googletagmanager.com; "+
				"img-src 'self' data: https:; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

type unauthenticatedSessions struct{}

func (unauthenticatedSessions) CreateSession(context.Context, webx.SessionCreate) (string, time.Time, error) {
	return "", time.Time{}, errors.New("app: auth backend not configured")
}

func (unauthenticatedSessions) VerifySession(context.Context, string, time.Time) (*webx.Principal, error) {
	return nil, nil
}

func (unauthenticatedSessions) RenewSession(context.Context, string, time.Time) (time.Time, bool, error) {
	return time.Time{}, false, nil
}

func (unauthenticatedSessions) RevokeSession(context.Context, string) error { return nil }

type unauthenticatedPATs struct{}

func (unauthenticatedPATs) ResolvePAT(context.Context, string, time.Time) (*webx.Principal, error) {
	return nil, nil
}

func parseAllowlist(entries []string) (map[string]bool, []*net.IPNet) {
	ips := map[string]bool{}
	var nets []*net.IPNet
	for _, e := range entries {
		if _, cidr, err := net.ParseCIDR(e); err == nil {
			nets = append(nets, cidr)
		} else if ip := net.ParseIP(e); ip != nil {
			ips[ip.String()] = true
		}
	}
	return ips, nets
}

// buildHandler resolves runtime policy (Redis limiter, settings rate limits,
// timeout/body-limit options) and constructs the final middleware-wrapped
// handler over App's mux.
func (a *App) buildHandler(ctx context.Context, mnt *metrics.Mount) (http.Handler, error) {
	cfg := a.cfg
	log := a.log

	var limiter webx.Limiter = webx.FailOpenLimiter{}
	if addr := cfg.RedisAddr; addr != "" {
		if rclient, ok := redisx.New(ctx, addr); ok {
			limiter = redisx.NewGCRALimiter(rclient)
			a.rateLimitClose = rclient
			log.Info("rate limit backend: redis GCRA", "addr", addr)
		} else {
			log.Warn("REDIS_ADDR set but redis unreachable, rate limit fail-open", "addr", addr)
		}
	}

	rlPerUser, rlPerIP, rlAllowRaw, err := a.settings.RateLimits(ctx)
	if err != nil {
		if a.rateLimitClose != nil {
			_ = a.rateLimitClose.Close()
			a.rateLimitClose = nil
		}
		log.Error("rate limit settings", "err", err)
		return nil, err
	}
	log.Info("rate limits", "per_user_per_min", rlPerUser, "per_ip_per_min", rlPerIP, "allowlist", rlAllowRaw)

	// MCP gets its own bucket; a fraction of the API budget by default (tool
	// calls are expensive). 0 disables.
	mcpRatePerUser := cfg.MCPRatePerUser
	if mcpRatePerUser <= 0 {
		mcpRatePerUser = rlPerUser / 2
	}

	allowIPs, allowNets := parseAllowlist(rlAllowRaw)

	timeoutOverrides := map[string]time.Duration{
		"/ws":  0,
		"/mcp": 0,
	}
	for p, d := range a.opts.timeoutOverrides {
		timeoutOverrides[p] = d
	}

	csrfExempt := append(append([]string{}, a.opts.csrfExemptPrefixes...), "/mcp")

	return newMiddlewareChain(chainConfig{
		log:                     log,
		authCfg:                 &a.authCfg,
		authSecret:              cfg.AuthSecret,
		sessions:                a.authSessions,
		pats:                    a.authPATs,
		frontendOrigin:          cfg.FrontendOrigin,
		production:              cfg.Production,
		csrfExemptPrefixes:      csrfExempt,
		timeoutBase:             defaultRequestTimeout,
		timeoutOverrides:        timeoutOverrides,
		bodyLimit:               a.opts.bodyLimit,
		bodyLimitExemptPrefixes: a.opts.bodyLimitExempt,
		limiter:                 limiter,
		perUserRateLimit:        rlPerUser,
		perIPRateLimit:          rlPerIP,
		mcpRateLimit:            mcpRatePerUser,
		allowIPs:                allowIPs,
		allowNets:               allowNets,
		trustedProxies:          a.trustedProxies,
		metrics:                 mnt,
	}, AttributionRequestMiddleware(AttributionCookieConfig(a.authCfg, a.cfg.AuthSecret))(a.mux)), nil
}
