// Package app is the top-level composition library for ploykit products: the
// runtime shell extracted from the reference product (example/cmd/app) so
// generated sites and the full example share one bootstrap path. As a
// composition layer it may import business domains and platform/*; the
// reverse is forbidden (internal/arch rule A7).
//
// App.New installs components in a fixed, documented order (mirroring the
// reference main.go; do not reorder):
//
//  1. logging (logx + logring) -> config validation (production gate) ->
//     DB connect -> framework migrations (migrations.FS) -> product
//     migrations (Config.Migrations) -> events.Migrate ->
//     audit.EnsurePartitions
//  2. settings.Bootstrap (+ sealer from secrets) -> workers + events emitter
//     + recording mux
//  3. profile install (domain wiring / Features — product code stays outside
//     this package)
//  4. HTTP shell: middleware chain built by newMiddlewareChain (metrics ->
//     auth rate limit -> PrincipalHolder -> RequestID -> ClientMetadata ->
//     AccessLog -> SecurityHeaders -> body limit -> Timeouts -> CORS -> CSRF
//     -> Recover -> API gzip -> Authenticate -> API/MCP rate limits -> mux)
//     -> devx/MCP -> /healthz /readyz -> /config -> /debug/pool
//  5. renderx/frontend: embed FS -> AssetCacheManifest/Precompressed/
//     HTMLNoCache -> renderx.Handler -> robots/sitemap/IndexNow/props ->
//     traffic counting
//  6. Run: workers start -> listen -> signal -> srv.Shutdown -> wk.Drain(45s)
package app

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	analyticsapp "github.com/haozing/ploykit/analytics/app"
	auditrec "github.com/haozing/ploykit/audit"
	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/migrations"
	notifyapp "github.com/haozing/ploykit/notify/app"
	"github.com/haozing/ploykit/platform/devx"
	"github.com/haozing/ploykit/platform/events"
	logring "github.com/haozing/ploykit/platform/logring"
	logx "github.com/haozing/ploykit/platform/logx"
	"github.com/haozing/ploykit/platform/metrics"
	"github.com/haozing/ploykit/platform/pg"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/pgpart"
	"github.com/haozing/ploykit/platform/redactx"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/sealx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/platform/workers"
	"github.com/haozing/ploykit/platform/wsx"
	"github.com/haozing/ploykit/quota"
	"github.com/haozing/ploykit/settings"
	webhooksapp "github.com/haozing/ploykit/webhooks/app"
	workspaceapp "github.com/haozing/ploykit/workspace/app"
)

// Shared lifecycle windows: workerDrainWindow covers the events soft-stop
// window (30s) plus a 15s margin so in-flight event handlers are never
// force-killed mid-work; httpShutdownTimeout bounds the HTTP grace period
// before lingering connections are closed.
const (
	httpShutdownTimeout   = 5 * time.Second
	workerDrainWindow     = 45 * time.Second
	backgroundDrainWindow = 10 * time.Second
	eventsSoftStopWindow  = 30 * time.Second // platform/events default SoftStopTimeout
)

func auditRetentionMonths(cfg Config) int {
	return envIntLookup(cfg, "AUDIT_RETENTION_MONTHS", pgpart.DefaultRetentionMonths)
}

func analyticsRetentionMonths(cfg Config) int {
	return envIntLookup(cfg, "ANALYTICS_RETENTION_MONTHS", pgpart.DefaultRetentionMonths)
}

// Option configures App.New.
type Option func(*options)

type options struct {
	allowInsecure      bool
	timeoutOverrides   map[string]time.Duration
	bodyLimit          int64
	bodyLimitSet       bool
	bodyLimitExempt    []string
	csrfExemptPrefixes []string
}

// AllowInsecure disables the production configuration gate. Tests only —
// never ship this in production wiring.
func AllowInsecure() Option {
	return func(o *options) { o.allowInsecure = true }
}

// WithTimeoutOverrides adds per-prefix timeout tiers to the shared 5s base.
// The /ws and /mcp exemptions (0) are always present; longer prefixes win
// (webx.Timeouts semantics). A large-body prefix almost always needs both a
// timeout override and a WithBodyLimit exemption.
func WithTimeoutOverrides(overrides map[string]time.Duration) Option {
	return func(o *options) {
		if o.timeoutOverrides == nil {
			o.timeoutOverrides = map[string]time.Duration{}
		}
		for p, d := range overrides {
			o.timeoutOverrides[p] = d
		}
	}
}

// WithBodyLimit sets the request body cap applied to /api/, /auth/, /dev/ and
// /mcp. The legacy exemptPrefixes list is retained for source compatibility
// but is deliberately ignored: exemptions removed the only transport-level
// byte cap. Use WithBodyLimitPrefixLimits for per-prefix raised/lowered limits
// (one MaxBytesReader per request, longest prefix wins).
func WithBodyLimit(limit int64, exemptPrefixes ...string) Option {
	return func(o *options) {
		o.bodyLimit = limit
		o.bodyLimitSet = true
		o.bodyLimitExempt = append([]string{}, exemptPrefixes...)
	}
}

// WithCSRFExemptPrefixes adds CSRF-exempt path prefixes (e.g. webhook
// receivers). /mcp is always exempt.
func WithCSRFExemptPrefixes(prefixes ...string) Option {
	return func(o *options) {
		o.csrfExemptPrefixes = append(o.csrfExemptPrefixes, prefixes...)
	}
}

// ConfigHooks are the product-provided pieces of the public /config payload
// (OAuth providers, active billing channels, and extra effective settings).
type ConfigHooks struct {
	OAuthProviders  func() []string
	BillingChannels func() []string
	Extra           func() map[string]any
}

// App is the assembled runtime: core infrastructure, profile-installed domain
// routes, the HTTP middleware shell and the render pipeline. Construct with
// New; Run serves until ctx is cancelled.
type App struct {
	ctx      context.Context
	cfg      Config
	opts     options
	db       *pg.DB
	pool     *pgxpool.Pool
	log      *slog.Logger
	logRing  *logring.Ring
	mux      *webx.Mux
	settings *settings.Store
	auditor  *auditrec.Recorder
	secrets  *sealx.Secrets
	authCfg  webx.AuthConfig

	trustedProxies []*net.IPNet
	workers        *workers.Workers
	emitter        *events.Emitter
	authorizer     *authz.Authorizer
	mcp            *mcpRegistrar
	metricsMount   *metrics.Mount
	engPool        *renderx.EnginePool
	handler        http.Handler
	verifyMeta     *verifyMetaProvider
	doctor         *devx.Doctor
	doctorDB       *sql.DB
	rateLimitClose io.Closer

	authSessions webx.SessionStore
	authPATs     webx.PATLookup
	configHooks  ConfigHooks
	renderHooks  RenderHooks

	// SaaSRuntime services supplied by the active profile (Full or Site).
	workspaceRepo workspaceapp.Repo
	wsMW          func(http.Handler) http.Handler
	quotaSvc      *quota.Service
	analyticsSvc  *analyticsapp.TrackService
	webhookSvc    *webhooksapp.WebhookService
	hub           *wsx.Hub
	storage       storagex.Store
	notifySvc     *notifyapp.NotifyService

	mu            sync.Mutex
	shutdownHooks []func(context.Context) error
	bgWG          sync.WaitGroup
	closeOnce     sync.Once
}

// New builds the App without listening. The fixed install order is documented
// on the package comment; the profile callback runs between core setup
// (settings + workers + emitter + mux) and the HTTP shell so it can register
// domain routes and provide the shell seams (SetAuth, SetRenderHooks,
// SetConfigHooks, SetAuthorizer).
func New(ctx context.Context, cfg Config, profile Profile, opts ...Option) (*App, error) {
	var o options
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if o.bodyLimit == 0 && !o.bodyLimitSet {
		o.bodyLimit = defaultBodyLimit
	}

	// 1. Logging (logx + logring) before anything that can fail, so boot
	// errors use the configured logger and the dev logs endpoint has a ring.
	var ring *logring.Ring
	logLevel := cfg.LogLevel
	if logLevel == "" {
		logLevel = "info"
	}
	log := logx.New(logx.Options{
		Level:       logLevel,
		Format:      cfg.LogFormat,
		ReplaceAttr: redactAttr,
		WrapHandler: logring.Wrap(&ring, logring.Options{}),
	})
	slog.SetDefault(log)

	// 2. Production configuration gate (pure ValidateConfig rules).
	if cfg.Production && !o.allowInsecure {
		if violations := ValidateConfig(cfg); len(violations) > 0 {
			for _, v := range violations {
				log.Error("config check failed", "key", v.Key, "detail", v.Detail, "fix", v.Fix)
			}
			return nil, fmt.Errorf("app: invalid production config: %d violation(s)", len(violations))
		}
	}
	cfg = normalizeConfig(cfg, log)

	// 3. DB connect.
	db, err := pg.Connect(ctx, cfg.DatabaseURL, pg.Options{})
	if err != nil {
		log.Error("connect db", "err", err)
		return nil, fmt.Errorf("connect db: %w", err)
	}
	a := &App{
		ctx:     ctx,
		cfg:     cfg,
		opts:    o,
		db:      db,
		pool:    db.Pool(),
		log:     log,
		logRing: ring,
	}
	cleanup := func() { a.Close() }

	// 4. Framework migrations, then product migrations (each FS rooted at its
	// migration directory).
	if err := pgmigrate.Up(ctx, a.pool, migrations.FS, "."); err != nil {
		log.Error("framework migrate", "err", err)
		cleanup()
		return nil, fmt.Errorf("framework migrate: %w", err)
	}
	for _, m := range cfg.Migrations {
		if m == nil {
			continue
		}
		if err := pgmigrate.Up(ctx, a.pool, m, "."); err != nil {
			log.Error("product migrate", "err", err)
			cleanup()
			return nil, fmt.Errorf("product migrate: %w", err)
		}
	}

	// 5. River schema (must run after migrations and before events.New /
	// workers.Start).
	if err := events.Migrate(ctx, a.pool); err != nil {
		log.Error("events substrate migrate", "err", err)
		cleanup()
		return nil, fmt.Errorf("events substrate migrate: %w", err)
	}

	// 6. Audit partition catch-up (veilgateai issue 4): fills missing months
	// within the configured retention window and absorbs rows accumulated by
	// the 054 DEFAULT partition.
	if err := auditrec.EnsurePartitionsWithRetention(ctx, a.pool, auditRetentionMonths(cfg)); err != nil {
		log.Error("audit partitions", "err", err)
		cleanup()
		return nil, fmt.Errorf("audit partitions: %w", err)
	}

	// 7. Settings bootstrap (product keys registered by the profile) and the
	// credential sealer.
	envLookup := cfg.Env
	if envLookup == nil {
		envLookup = func(string) string { return "" }
	}
	siteSettings, err := settings.Bootstrap(a.pool, envLookup)
	if err != nil {
		log.Error("settings bootstrap", "err", err)
		cleanup()
		return nil, fmt.Errorf("settings bootstrap: %w", err)
	}

	resolved, err := resolveSecrets(configEnv(cfg))
	if err != nil {
		log.Error("secrets env invalid", "err", err)
		cleanup()
		return nil, fmt.Errorf("secrets env invalid: %w", err)
	}
	var secrets *sealx.Secrets
	if resolved.SealKey != nil {
		secrets, err = sealx.NewSecrets(resolved.SealKey)
		if err != nil {
			log.Error("seal key invalid", "err", err)
			cleanup()
			return nil, fmt.Errorf("seal key invalid: %w", err)
		}
		if resolved.SealFromMaster {
			log.Info("seal key derived from master secret", "env", masterSecretEnv, "domain", "credential-sealing")
		}
	} else {
		// None form: warn + nil (sensitive writes rejected, unsealed reads
		// fail). Same posture as sealx.NewSecretsFromEnv without reading env.
		log.Warn("sealx: "+sealx.EnvKey+" not set; sealed writes will be rejected and unsealed reads will fail", "prefix", sealx.SealedPrefix)
	}
	a.secrets = secrets
	a.settings = siteSettings.WithSealer(secrets)
	a.auditor = auditrec.NewRecorder(a.pool, log)
	// Site-wide verification meta snapshot: resolves the live settings.Store
	// lazily so wiring order stays intact (reads happen at request time).
	a.verifyMeta = newVerifyMetaProvider(storeVerifyMetaReader(func() *settings.Store { return a.settings }), log, 0)

	// Auth config from Config (Secure flag + resolved IP-hash salt).
	a.authCfg = webx.DefaultAuthConfig()
	a.authCfg.Secure = cfg.SecureCookie
	switch {
	case resolved.IPHash != "":
		a.authCfg.IPHashSecret = resolved.IPHash
	case cfg.Production && !o.allowInsecure:
		log.Error("IP_HASH_SECRET is required in production: IP fingerprint salt must not be a known default")
		cleanup()
		return nil, fmt.Errorf("IP_HASH_SECRET is required in production")
	default:
		log.Warn("IP_HASH_SECRET not set; using public dev default — set a random salt before production (ip_hash enumeration risk)")
		a.authCfg.IPHashSecret = DevIPHashSecretDefault
	}
	a.trustedProxies = webx.ParseTrustedProxies(cfg.TrustedProxies)

	// Workers + transactional events emitter + recording mux (the mux records
	// every pattern so Routes() powers the runtime contract test).
	a.workers = workers.NewWorkers(log)
	// Each App gets its own event registry (instance-level subscriptions such
	// as the webhook bridge stay isolated across Apps in one process); the
	// process-level events.Subscribe fallback remains available for products.
	emitter, err := events.NewWithRegistry(a.pool, a.workers, events.NewRegistry())
	if err != nil {
		log.Error("events substrate", "err", err)
		cleanup()
		return nil, fmt.Errorf("events substrate: %w", err)
	}
	a.emitter = emitter
	a.mux = webx.NewMux()
	a.mcp = newMCPRegistrar(cfg.MCPEnabled)

	// 8. Profile install (built-in Full/Site profiles, or a product
	// ProfileFunc).
	if profile != nil {
		if err := profile.install(a, a.cfg); err != nil {
			cleanup()
			return nil, err
		}
	}

	// 9. HTTP shell + render pipeline + middleware chain.
	if err := a.installShell(ctx); err != nil {
		cleanup()
		return nil, err
	}
	return a, nil
}

// normalizeConfig applies the reference product's empty-value fallbacks so
// Config() reports the effective runtime configuration.
func normalizeConfig(cfg Config, log *slog.Logger) Config {
	if cfg.Addr == "" {
		cfg.Addr = DefaultAddr
	}
	if cfg.LogLevel == "" {
		cfg.LogLevel = "info"
	}
	if cfg.Lang == "" {
		cfg.Lang = "zh-CN"
	}
	lang := normalizeLang(cfg.Lang)
	if !validLang(lang) {
		if log != nil {
			log.Warn("SITE_LANG 非法，回落到 zh-CN", "value", lang)
		}
		lang = "zh-CN"
	}
	cfg.Lang = lang
	if cfg.AuthSecret == "" {
		cfg.AuthSecret = DevAuthSecretDefault
	}
	if cfg.DevCode == "" && !cfg.Production {
		cfg.DevCode = DevCodeDefault
	}
	if cfg.SiteURL == "" {
		cfg.SiteURL = DefaultSiteURL
	}
	if cfg.FrontendOrigin == "" {
		cfg.FrontendOrigin = DefaultFrontendOrigin
	}
	if cfg.CacheDir == "" {
		cfg.CacheDir = DefaultRenderCacheDir
	}
	if cfg.Metrics.Path == "" {
		cfg.Metrics.Path = DefaultMetricsPath
	}
	return cfg
}

// redactAttr scrubs log records before they reach stdout/JSON sinks: values
// go through redactx pattern scrubbing, and attributes whose key names a
// credential are replaced wholesale (matching logring's capture-side policy so
// the durable stdout stream cannot leak what the dev ring redacts).
func redactAttr(_ []string, a slog.Attr) slog.Attr {
	if a.Key != "" && a.Value.Kind() != slog.KindGroup && sensitiveLogKey(a.Key) {
		return slog.String(a.Key, "[REDACTED]")
	}
	if a.Value.Kind() == slog.KindString {
		a.Value = slog.StringValue(redactx.String(a.Value.String()))
	}
	return a
}

var sensitiveLogKeySuffixes = []string{
	"password", "passwd", "passphrase", "secret", "token", "api_key", "apikey",
	"authorization", "auth", "cookie", "set_cookie", "private_key", "access_key",
	"secret_key", "dsn", "credential", "credentials", "session", "session_id",
	"session_token",
}

func sensitiveLogKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if i := strings.LastIndexByte(k, '.'); i >= 0 {
		k = k[i+1:]
	}
	k = strings.ReplaceAll(k, "-", "_")
	for _, suffix := range sensitiveLogKeySuffixes {
		if k == suffix || strings.HasSuffix(k, "_"+suffix) {
			return true
		}
	}
	return strings.HasSuffix(k, "password") || strings.HasSuffix(k, "secret") || strings.HasSuffix(k, "token")
}

// installShell mounts the HTTP shell: metrics, devx/MCP, /config, health and
// debug pool, renderx/frontend, then builds the middleware-wrapped handler.
func (a *App) installShell(ctx context.Context) error {
	mux := a.mux

	metricsOn := a.cfg.Metrics.Enabled
	mnt := metrics.NewMount(metrics.Config{
		Enabled: &metricsOn,
		Path:    a.cfg.Metrics.Path,
		Token:   a.cfg.Metrics.Token,
	})
	mux.Handle(mnt.Path(), mnt.Handler())
	a.metricsMount = mnt

	if err := a.mountDevx(mux); err != nil {
		return err
	}

	// /config: product-owned pieces come from ConfigHooks; the CSRF token is
	// minted by the chain's CSRF middleware.
	configHooks := a.configHooks
	mux.HandleFunc("GET /config", webx.ConfigHandler(webx.ConfigDeps{
		OAuthProviders:  configHooks.OAuthProviders,
		BillingChannels: configHooks.BillingChannels,
		Extra:           configHooks.Extra,
	}))

	a.mountHealth(mux)

	mux.HandleFunc("GET /debug/pool", func(w http.ResponseWriter, r *http.Request) {
		p := webx.PrincipalFromRequest(r)
		if p == nil {
			webx.ErrUnauthenticated(w, "authentication required")
			return
		}
		if !p.IsPlatformAdmin && !a.cfg.DevDebugPool {
			webx.ErrForbidden(w, "platform admin required")
			return
		}
		acquired, idle, total := webx.PoolStats(a.pool)
		webx.WriteJSON(w, http.StatusOK, map[string]int32{
			"acquired": acquired, "idle": idle, "total": total,
		})
	})

	// Traffic observation: counts the public surface by bot class × serving
	// tier × status class (no PII, no per-request storage; tier comes from
	// renderx's X-Renderx-Tier response header).
	trafficMW := mnt.Traffic(metrics.TrafficConfig{Header: renderx.HeaderTier})
	if err := a.mountRender(ctx, trafficMW); err != nil {
		return err
	}

	handler, err := a.buildHandler(ctx, mnt)
	if err != nil {
		return err
	}
	a.handler = handler
	return nil
}

// extraHead is the renderx HandlerDeps.ExtraHead callback: it injects the
// site_verification_meta snapshot into every HTML response at serve time.
// A missing provider (directly constructed App in tests) yields no entries.
func (a *App) extraHead(ctx context.Context, _ string) []renderx.HeadEntry {
	if a.verifyMeta == nil {
		return nil
	}
	return a.verifyMeta.entries(ctx)
}

// mountRender roots the frontend FS, assembles the renderx pipeline and
// mounts the "/" catch-all (renderx when the SSR bundle exists, the SPA
// frontend handler in degraded mode).
func (a *App) mountRender(ctx context.Context, trafficMW func(http.Handler) http.Handler) error {
	fe, err := rootFrontend(a.cfg.Frontend)
	if err != nil {
		a.log.Error("renderx init", "err", err)
		return err
	}
	renderH, eng, renderOK, err := mountRenderx(ctx, renderDeps{
		mux:         a.mux,
		pool:        a.pool,
		frontend:    fe,
		cacheDir:    a.cfg.CacheDir,
		wrap:        trafficMW,
		baseURL:     a.cfg.BaseURL,
		indexNowKey: a.cfg.IndexNowKey,
		lang:        a.cfg.Lang,
		hooks:       a.renderHooks,
		extraHead:   a.extraHead,
		log:         a.log,
	})
	if err != nil {
		a.log.Error("renderx init", "err", err)
		if eng != nil {
			eng.Close()
		}
		return err
	}
	capture := AttributionDocumentMiddleware(AttributionCookieConfig(a.authCfg, a.cfg.AuthSecret))
	if renderOK {
		a.engPool = eng
		doc := spaCSP(webx.Gzip(renderH))
		if a.renderHooks.WrapDocument != nil {
			doc = a.renderHooks.WrapDocument(doc)
		}
		a.mux.Handle("/", trafficMW(capture(doc)))
		a.log.Info("renderx enabled", "cache_dir", a.cfg.CacheDir)
	} else {
		a.log.Warn("renderx 未启用：embed 缺 ssr-bundle.js（构建链：cd web && npx vite build && go run ./cmd/render prerender）")
		a.mux.Handle("/", trafficMW(capture(spaCSP(webx.Gzip(FrontendHandler(fe))))))
	}
	return nil
}

// --- Runtime getters -------------------------------------------------------

// Config returns the effective (normalized) configuration.
func (a *App) Config() Config { return a.cfg }

func (a *App) Pool() *pgxpool.Pool { return a.pool }

// DB exposes the primary database handle (products whose wiring needs the
// *pg.DB wrapper, e.g. the strong-profile authorization module).
func (a *App) DB() *pg.DB { return a.db }

func (a *App) Logger() *slog.Logger { return a.log }

func (a *App) Mux() *webx.Mux { return a.mux }

func (a *App) Settings() *settings.Store { return a.settings }

// Audit exposes the audit recorder through the narrow Feature-facing
// interface.
func (a *App) Audit() AuditRecorder { return auditRecorderAdapter{rec: a.auditor} }

// Auditor exposes the concrete audit recorder to the product profile.
func (a *App) Auditor() *auditrec.Recorder { return a.auditor }

// NotifyService exposes the notify domain service assembled by the Full
// profile to product wiring hooks.
func (a *App) NotifyService() *notifyapp.NotifyService { return a.notifySvc }

// auditRecorderAdapter bridges *audit.Recorder to AuditRecorder. RecordTx
// translates the Feature-facing pgx.Tx signature onto the Recorder's internal
// execer parameter (same value, narrower method signature).
type auditRecorderAdapter struct {
	rec *auditrec.Recorder
}

func (a auditRecorderAdapter) Record(ctx context.Context, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any) {
	if a.rec == nil {
		return
	}
	a.rec.Record(ctx, workspaceID, p, action, resourceType, resourceID, meta)
}

func (a auditRecorderAdapter) RecordTx(ctx context.Context, tx pgx.Tx, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any) error {
	if a.rec == nil {
		return nil
	}
	return a.rec.RecordTx(ctx, tx, workspaceID, p, action, resourceType, resourceID, meta)
}

// Secrets exposes the resolved credential sealer (nil = None form).
func (a *App) Secrets() *sealx.Secrets { return a.secrets }

// AuthConfig exposes the resolved auth configuration (cookie name/TTL,
// Secure, IP hash salt) for the product's identity mounts.
func (a *App) AuthConfig() webx.AuthConfig { return a.authCfg }

// TrustedProxies exposes the parsed TRUSTED_PROXIES list.
func (a *App) TrustedProxies() []*net.IPNet { return a.trustedProxies }

func (a *App) Authz() *authz.Authorizer { return a.authorizer }

// Workspace exposes the workspace runtime (repository) to Full-profile
// Features.
func (a *App) Workspace() WorkspaceRuntime {
	return workspaceRuntime{s: a}
}

// workspaceRuntime is a live view over App so the getter reflects the seam set
// at any point during profile installation.
type workspaceRuntime struct{ s *App }

func (w workspaceRuntime) Repo() workspaceapp.Repo { return w.s.workspaceRepo }

func (a *App) Quota() *quota.Service                 { return a.quotaSvc }
func (a *App) Analytics() *analyticsapp.TrackService { return a.analyticsSvc }
func (a *App) Webhooks() *webhooksapp.WebhookService { return a.webhookSvc }
func (a *App) Storagex() storagex.Store              { return a.storage }
func (a *App) Hub() *wsx.Hub                         { return a.hub }
func (a *App) WsMW() func(http.Handler) http.Handler { return a.wsMW }

func (a *App) Events() *events.Emitter { return a.emitter }

func (a *App) Workers() WorkerRegistrar { return workerRegistrar{w: a.workers} }

func (a *App) Shutdown() ShutdownRegistrar { return a }

func (a *App) Render() RenderControl { return renderControl{} }

func (a *App) MCP() MCPRegistrar {
	if a.mcp == nil {
		return newMCPRegistrar(false)
	}
	return a.mcp
}

// Handler returns the middleware-wrapped HTTP handler built during New.
func (a *App) Handler() http.Handler {
	if a.handler != nil {
		return a.handler
	}
	if a.mux != nil {
		return a.mux
	}
	return http.NotFoundHandler()
}

// --- Profile seams (1.1: domain wiring stays in the product) ---------------

// SetAuth supplies the session store and PAT lookup used by the
// Authenticate middleware.
func (a *App) SetAuth(sessions webx.SessionStore, pats webx.PATLookup) {
	a.authSessions = sessions
	a.authPATs = pats
}

// SetAuthorizer supplies the product-authorizer for Runtime.Authz.
func (a *App) SetAuthorizer(authorizer *authz.Authorizer) {
	a.authorizer = authorizer
}

// SetConfigHooks supplies the product-owned pieces of /config.
func (a *App) SetConfigHooks(hooks ConfigHooks) {
	a.configHooks = hooks
}

// SetRenderHooks supplies the product seams into renderx (route registration,
// per-path lang, sitemap lastmod, document wrapper).
func (a *App) SetRenderHooks(hooks RenderHooks) {
	a.renderHooks = hooks
}

// SetWorkspace supplies the workspace repository exposed through SaaSRuntime.
func (a *App) SetWorkspace(repo workspaceapp.Repo) { a.workspaceRepo = repo }

// SetWsMW supplies the workspace header middleware exposed through
// SaaSRuntime.WsMW.
func (a *App) SetWsMW(wsMW func(http.Handler) http.Handler) { a.wsMW = wsMW }

// SetQuota supplies the quota service exposed through SaaSRuntime.
func (a *App) SetQuota(s *quota.Service) { a.quotaSvc = s }

// SetAnalytics supplies the analytics tracker exposed through SaaSRuntime.
func (a *App) SetAnalytics(s *analyticsapp.TrackService) { a.analyticsSvc = s }

// SetWebhooks supplies the webhook service exposed through SaaSRuntime.
func (a *App) SetWebhooks(s *webhooksapp.WebhookService) { a.webhookSvc = s }

// SetHub supplies the WebSocket hub exposed through SaaSRuntime.
func (a *App) SetHub(h *wsx.Hub) { a.hub = h }

// SetStorage supplies the object store exposed through SaaSRuntime.Storagex.
func (a *App) SetStorage(s storagex.Store) { a.storage = s }

// InstallFeatures installs Runtime-profile Features (app.Site) in order
// against the App runtime. It must be called from the profile (before the
// HTTP shell mounts) so Features can register routes, MCP tools, workers and
// shutdown hooks.
func (a *App) InstallFeatures(ctx context.Context, features ...Feature) error {
	for _, f := range features {
		if f == nil {
			continue
		}
		if err := f.Install(ctx, a); err != nil {
			return fmt.Errorf("app: feature %q: %w", f.Name(), err)
		}
	}
	return nil
}

// InstallSaaSFeatures installs Full-profile Features in order against the App
// runtime. It must be called from the profile (before the HTTP shell mounts)
// so Features can register routes, MCP tools, workers and shutdown hooks.
func (a *App) InstallSaaSFeatures(ctx context.Context, features ...SaaSFeature) error {
	for _, f := range features {
		if f == nil {
			continue
		}
		if err := f.Install(ctx, a); err != nil {
			return fmt.Errorf("app: feature %q: %w", f.Name(), err)
		}
	}
	return nil
}

// Compile-time confirmation that App is the Runtime/SaaSRuntime implementation
// handed to Features.
var (
	_ Runtime     = (*App)(nil)
	_ SaaSRuntime = (*App)(nil)
)

// Run starts workers and the HTTP server, waits for ctx cancellation, then
// shuts the server down and drains workers (workerDrainWindow, covering the
// events soft-stop window of 30s + 15s margin). The order is: cancel the
// worker context, shut down HTTP (closing lingering keep-alive/WS connections
// if the grace period expires), then wait for workers in parallel.
// Workers.Start is called synchronously so a serve failure can never race
// with Drain.
//
// Run owns the listener and the shutdown hooks: call it at most once per App.
func (a *App) Run(ctx context.Context) error {
	handler := a.Handler()
	addr := a.cfg.Addr
	srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	if a.workers != nil {
		// runCtx (not the caller's parent ctx) so a ListenAndServe failure also
		// cancels workers instead of leaving them running while Drain waits.
		a.workers.Start(runCtx)
	}

	serveErrCh := make(chan error, 1)
	go func() {
		if a.log != nil {
			a.log.Info("listening", "addr", addr, "dev_code", a.cfg.DevCode)
		}
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			if a.log != nil {
				a.log.Error("serve", "err", err)
			}
			serveErrCh <- err
			cancel()
		}
	}()

	<-runCtx.Done()
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), httpShutdownTimeout)
	if err := srv.Shutdown(shutdownCtx); err != nil {
		if a.log != nil {
			a.log.Warn("http shutdown incomplete, closing connections", "err", err)
		}
		_ = srv.Close()
	}
	cancelShutdown()
	// Drain ≥ events soft-stop (30s) + margin (15s): a shorter window
	// force-kills in-flight event handlers mid-work. Workers are canceled and
	// waited in parallel so the total wait is the largest worker window rather
	// than the sum of all windows.
	if a.workers != nil {
		a.workers.Drain(workerDrainWindow)
	}
	a.runShutdownHooks()
	a.waitBackground(backgroundDrainWindow)
	if a.log != nil {
		a.log.Info("bye")
	}
	a.Close()

	select {
	case err := <-serveErrCh:
		return fmt.Errorf("serve: %w", err)
	default:
		return nil
	}
}

// goBackground runs fn on a detached goroutine tracked by the App so Run's
// shutdown can wait (bounded) for in-flight work such as IndexNow pushes.
func (a *App) goBackground(fn func()) {
	if fn == nil {
		return
	}
	a.bgWG.Add(1)
	go func() {
		defer a.bgWG.Done()
		fn()
	}()
}

func (a *App) waitBackground(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		a.bgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		if a.log != nil {
			a.log.Warn("background tasks still running at shutdown", "timeout", timeout)
		}
	}
}

// Close releases the render engine pool, the doctor's database/sql handle,
// the rate-limit Redis client and the database pool. Safe to call more than
// once.
func (a *App) Close() {
	a.closeOnce.Do(func() {
		if a.rateLimitClose != nil {
			if err := a.rateLimitClose.Close(); err != nil && a.log != nil {
				a.log.Warn("rate limit client close", "err", err)
			}
		}
		if a.doctorDB != nil {
			_ = a.doctorDB.Close()
		}
		if a.engPool != nil {
			a.engPool.Close()
		}
		if a.db != nil {
			a.db.Close()
		}
	})
}
