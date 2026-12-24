package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/app"
	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/billing"
	billingpg "github.com/haozing/ploykit/billing/adapters/pgrepo"
	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/content"
	contentmcp "github.com/haozing/ploykit/content/adapters/mcp"
	"github.com/haozing/ploykit/platform/events"
	"github.com/haozing/ploykit/platform/pg"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/provisioning"
	"github.com/haozing/ploykit/schedule"

	"myproduct/internal/authorization"
	"myproduct/internal/contentcfg"
	"myproduct/internal/devtools"
	"myproduct/internal/eventsdemo"
	"myproduct/internal/pricing"
	"myproduct/internal/task"
	"myproduct/internal/video"
)

//go:embed migrations/*.sql
var productMigrations embed.FS

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
		slog.Warn("invalid int env, using default", "key", key, "value", v, "default", def)
	}
	return def
}

// exampleBillingCurrency is the single currency knob for the example product:
// the billing service, plan seeds and pricing catalog all read it so a
// BILLING_CURRENCY override never splits plan currency from checkout currency.
func exampleBillingCurrency() string {
	return strings.ToUpper(strings.TrimSpace(env("BILLING_CURRENCY", "USD")))
}

// exampleCreditPackSalesEnabled reports whether new one-time credit-pack sales
// are enabled. BILLING_CREDIT_PACK_ENABLED defaults to enabled; setting it to
// false/0/off stops new credit-pack Checkout/catalog sales while existing paid
// orders still fulfill and refund through the billing hook wiring.
func exampleCreditPackSalesEnabled() bool {
	return pricing.CreditPackSalesEnabled()
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if isAdminCommand(os.Args) {
		os.Exit(runAdminCommand(ctx))
	}

	cfg := loadConfig()

	videoStore, err := video.NewLocalStore(env("VIDEO_DATA_DIR", "data/video"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "video store: %v\n", err)
		os.Exit(1)
	}

	a, err := app.New(ctx, cfg,
		app.Full(fullProfileOptions(cfg, videoStore), task.NewFeature(), video.NewFeature()),
		shellOptions()...)
	if err != nil {
		os.Exit(1)
	}
	if err := a.Run(ctx); err != nil {
		os.Exit(1)
	}
}

// loadConfig builds the runtime Config from env. Shared by the server path and
// the headless `admin` subcommands (`admin create`) so both read the same
// DATABASE_URL / AUTH_SECRET / product migrations.
func loadConfig() app.Config {
	production := false
	switch strings.ToLower(env("PRODUCTION", "false")) {
	case "1", "true":
		production = true
	}

	return app.Config{
		Addr:        env("ADDR", ":8030"),
		DatabaseURL: env("DATABASE_URL", "postgres://pk:pk@localhost:5437/pk?sslmode=disable"),
		BaseURL:     env("PUBLIC_BASE_URL", ""),
		SiteURL:     env("APP_URL", "http://localhost:5173"),
		Lang:        env("SITE_LANG", "zh-CN"),
		Production:  production,
		DevEnabled:  env("PLOYKIT_DEV_ENABLED", "") == "1",
		MCPEnabled:  env("PLOYKIT_MCP_ENABLED", "") == "1",
		Metrics: app.MetricsConfig{
			Enabled: env("PLOYKIT_METRICS_ENABLED", "true") != "false",
			Path:    env("PLOYKIT_METRICS_PATH", "/metrics"),
			Token:   env("PLOYKIT_METRICS_TOKEN", ""),
		},
		TrustedProxies:   env("TRUSTED_PROXIES", ""),
		AuthSecret:       os.Getenv("AUTH_SECRET"),
		IPHashSecret:     os.Getenv("IP_HASH_SECRET"),
		SealKey:          os.Getenv("PLOYKIT_SEAL_KEY"),
		MasterSecret:     os.Getenv("PLOYKIT_MASTER_SECRET"),
		SecureCookie:     env("SECURE_COOKIE", "false") == "true",
		DevCode:          os.Getenv("DEV_CODE"),
		AllowedEmails:    splitCSV(os.Getenv("ALLOWED_EMAILS")),
		Migrations:       []fs.FS{productMigrationFS()},
		Frontend:         app.FrontendSpec{FS: frontendFS, Root: "frontend"},
		LogLevel:         env("LOG_LEVEL", "info"),
		LogFormat:        env("LOG_FORMAT", ""),
		FrontendOrigin:   env("FRONTEND_ORIGIN", "http://localhost:5173"),
		IndexNowKey:      env("INDEXNOW_KEY", ""),
		CacheDir:         env("RENDERX_CACHE_DIR", "renderx-cache"),
		RedisAddr:        env("REDIS_ADDR", ""),
		MCPRatePerUser:   envInt("PLOYKIT_MCP_RATE_PER_USER", 0),
		MCPServerName:    "ploykit-example",
		MCPServerVersion: "0.0.0-dev",
		DevDebugPool:     os.Getenv("DEV_DEBUG_POOL") == "1",
		Env:              os.Getenv,
	}
}

// fullProfileOptions is the product-specific part of the Full profile: OAuth
// credentials, billing env, product settings keys, authz grants, mail copy,
// provisioning credits, storage and the product wiring hook.
func fullProfileOptions(cfg app.Config, videoStore storagex.Store) app.FullOptions {
	production := cfg.Production
	creditPackSalesEnabled := exampleCreditPackSalesEnabled()
	return app.FullOptions{
		SettingsKeys:         exampleSettingsKeys(),
		AuthMaxFailuresPerIP: envInt("AUTH_MAX_FAILURES_PER_IP", 0),
		OAuth: app.OAuthOptions{
			GitHubClientID:     env("GITHUB_CLIENT_ID", ""),
			GitHubClientSecret: env("GITHUB_CLIENT_SECRET", ""),
			GoogleClientID:     env("GOOGLE_CLIENT_ID", ""),
			GoogleClientSecret: env("GOOGLE_CLIENT_SECRET", ""),
		},
		OAuthCallbackBaseURL: env("SITE_BASE_URL", env("APP_URL", "http://localhost:8030")),
		MailTemplates:        exampleMailTemplates(),
		Billing: app.BillingOptions{
			Currency:               exampleBillingCurrency(),
			SuccessURL:             env("BILLING_SUCCESS_URL", "http://localhost:5173/billing/success"),
			Locale:                 env("BILLING_LOCALE", ""),
			ManualInfoURL:          env("BILLING_MANUAL_INFO_URL", ""),
			PlanCatalog:            pricing.CatalogOptionsWithCreditPackSales(creditPackSalesEnabled),
			CreditPackSalesEnabled: &creditPackSalesEnabled,
		},
		DevBillingSim: !production && env("PLOYKIT_DEV_ENABLED", "") == "1",
		ConfigureAuthz: func(catalog *authz.Catalog, roles *authz.RoleSet) {
			catalog.Register("tasks:read", "tasks:write", "tasks:write_own", "schedules:manage")
			catalog.Register("video:read", "video:write", "video:render")
			catalog.Register(content.ScopeContentRead, content.ScopeContentWrite)
			roles.Grant(authz.RoleOwner, "tasks:read", "tasks:write", "tasks:write_own", "schedules:manage",
				"video:read", "video:write", "video:render")
			roles.Grant(authz.RoleAdmin, "tasks:read", "tasks:write", "tasks:write_own", "schedules:manage",
				"video:read", "video:write", "video:render")
			roles.Grant(authz.RoleMember, "tasks:read", "tasks:write", "tasks:write_own", "video:read", "video:write")
		},
		StrongAuthorization: func(db *pg.DB, authCfg webx.AuthConfig, log *slog.Logger) (func(http.Handler) http.Handler, error) {
			strong, err := authorization.New(db, authCfg, log)
			if err != nil {
				return nil, err
			}
			return strong.Middleware(), nil
		},
		BootstrapAdminEmail: env("BOOTSTRAP_ADMIN_EMAIL", ""),
		ProvisioningCredits: []provisioning.Credit{{Key: "tasks_monthly", Amount: 5}},
		NotificationTypes: []app.NotificationType{
			{Type: "task.created", Label: "任务已创建", Description: "创建任务后即时站内通知（含任务编号与标题）"},
		},
		Storage:      videoStore,
		RedisURL:     env("REDIS_URL", ""),
		AfterInstall: installExampleProducts,
	}
}

// installExampleProducts is the product-side hook run after the framework
// domains and Product Features (task/video) are installed: content seed and
// wiring, plan seed, uploads surface, eventsdemo subscription, product MCP
// tools and the task.cleanup schedule kind.
func installExampleProducts(ctx context.Context, a *app.App) error {
	log := a.Logger()
	pool := a.Pool()
	mux := a.Mux()
	siteLanguage := a.Config().Lang
	defaultLang := contentcfg.DefaultLang(siteLanguage)

	if err := seedContent(ctx, pool); err != nil {
		return fail(log, "content seed", err)
	}
	// 套餐种子：声明式覆盖框架 007 的中文名/CNY 基线（英文站给英文名 + USD）。
	// 币种由 BILLING_CURRENCY 统一驱动（与 billing.Config/定价目录同源）。
	// limits 故意不声明——保留 007 的 free=1/50、pro=无限 语义，后台管理员对
	// limits 的编辑也不会被每次启动回滚（种子只改它声明过的字段）。
	currency := exampleBillingCurrency()
	if err := billing.SeedPlans(ctx, pool, log, []billing.PlanSeed{
		{Code: "free", Name: "Free", Currency: currency},
		{Code: "pro", Name: "Pro", Currency: currency},
	}); err != nil {
		return fail(log, "plan seed", err)
	}
	if err := seedCreditPackPlans(ctx, pool, log, currency); err != nil {
		return fail(log, "credit pack seed", err)
	}
	// 产品侧套餐文案/一次性 offer 映射与 plan 表对账：坏 code 或缺 limit key
	// 在启动期就失败，而不是留到定价页渲染时才发现。
	planReader := billingpg.New(pool)
	if err := pricing.Validate(ctx, planReader, currency); err != nil {
		return fail(log, "pricing catalog", err)
	}
	// /pricing 运行期 SSR 的数据源（Loader）：props 来自 PublicPlanCatalog。
	pricing.Register(a.Render(), func(context.Context) (billingapp.PlanReader, error) {
		return billingpg.New(pool), nil
	}, currency, log)
	// Read-only acquisition funnel (Task 4.3): first-touch → PAT → MCP → paid.
	mountAcquisitionAdmin(mux, pool, log)

	uploadsStore, err := mountUploadsRoutes(mux)
	if err != nil {
		return fail(log, "uploads store", err)
	}

	installContentRenderHooks(a, defaultLang, siteLanguage)
	contentRT := mountContent(a, uploadsStore, defaultLang)

	events.Subscribe(task.KindTaskCreated, eventsdemo.Handlers(a.NotifyService(), nil))

	a.MCP().OnMCP(func(s *mcp.Server) {
		// provision_dev_tenant creates credential-less, email-verified users
		// directly against the database, bypassing signup gates. It is a
		// development-only tool: only register it when the dev surface is on
		// AND the process is not production.
		if cfg := a.Config(); cfg.DevEnabled && !cfg.Production {
			devtools.RegisterProductTools(s, pool, log)
		}
		// Content MCP tool family (Task 3.3 reverse-clause witness). Doctor is
		// intentionally nil: site_doctor reports not configured; the devx
		// run_doctor tool remains the dev-surface doctor entry.
		contentmcp.RegisterTools(s, contentmcp.Deps{
			Service:      content.NewService(pool, contentRT.hooks),
			Collections:  contentcfg.Collections(),
			DefaultLang:  defaultLang,
			Auditor:      a.Auditor(),
			AllowedUsers: contentRT.allowedUsers,
			SiteURL:      contentRT.siteURL,
			IndexNow:     contentRT.indexNow,
		})
		// Read-only account/quote tools (Task 3.4a): catalog + quota projection.
		registerAccountMCPTools(s, a, currency)
	})

	// task.cleanup runs inside its own schedule plan's workspace: the UPDATE is
	// tenant-scoped both by the WHERE predicate and by the transaction-local
	// RLS GUCs (pg.TenantExec), so a tenant's cleanup plan neither touches other
	// tenants' rows on a superuser connection nor silently matches zero rows on
	// a FORCE-RLS role.
	schedule.RegisterKind("task.cleanup", func(ctx context.Context, plan schedule.SchedulePlan, scheduledFor time.Time) error {
		wsID, err := uuid.Parse(plan.WorkspaceID)
		if err != nil {
			return fmt.Errorf("task.cleanup: invalid workspace id %q: %w", plan.WorkspaceID, err)
		}
		tag, err := pg.TenantExec(ctx, pool, pg.ServiceIdentity(wsID),
			`UPDATE task SET removed_at = now(), updated_at = now()
			  WHERE workspace_id = $1 AND removed_at IS NULL AND created_at < now() - interval '30 days'`,
			wsID.String())
		if err != nil {
			return err
		}
		log.Info("schedule fire: task.cleanup", "plan_id", plan.ID,
			"workspace_id", wsID.String(), "scheduled_for", scheduledFor, "soft_deleted", tag.RowsAffected())
		return nil
	})
	return nil
}

func shellOptions() []app.Option {
	// Content asset prefixes come from the configured collections (no
	// hard-coded collection key): every /api/content/<key>/assets and
	// /api/content/<key>/admin/assets route gets the same 4MiB body cap and
	// 30s budget.
	bodyLimits := map[string]int64{
		"/api/video/assets":            52 << 20,  // UploadLimitLarge (50MiB) + multipart overhead
		"/api/video/nodes":             18 << 20,  // manifest 1MiB + bundle 16MiB + overhead
		"/api/video/components/import": 128 << 20, // single-package bundle: 128MiB total cap (P1-04)
		"/api/uploads/avatar":          5 << 20,   // 4MiB avatar cap + overhead
	}
	timeouts := map[string]time.Duration{
		"/api/video/assets": 120 * time.Second,
		"/api/video/nodes":  60 * time.Second,
		// Component single-package import (P1-04 pairing rule): reading and
		// decoding a 128MiB body consumes the request-timeout budget; give it
		// its own 180s tier (longest prefix wins; the handler's per-item
		// validation is the time floor).
		"/api/video/components/import": 180 * time.Second,
		// Component compile (delivery audit R-11): the compiler has a 5-minute
		// budget and evidence capture can take up to 2 more minutes — the 5s
		// baseline would truncate every real compile. 480s tier.
		"/api/video/components/compile": 480 * time.Second,
		// Beat analysis (delivery audit R-11): decoding + estimating audio up
		// to ten minutes is seconds to tens of seconds; the 5s baseline would
		// truncate real analyses. Own prefix (project id is in the body).
		"/api/video/tempo/": 120 * time.Second,
		// Visual review routes (R-02): reading evidence/submitting a verdict
		// are second-scale; only re-collecting evidence (POST .../review/evidence)
		// runs the capture bridge (≤2 min). Prefix tier 180s.
		"/api/video/component-variants/": 180 * time.Second,
		// Streaming MP4 download/playback: a full-file GET outlives the 5s
		// baseline and gets truncated mid-body (200 + incomplete content).
		// Exempt the route; the handler/ServeContent manages its budget.
		"/api/video/files/": 0,
		// Compose may call TTS (60s) then the aligner (60s) sequentially;
		// override the exact compose route instead of widening every
		// /api/video/projects/ route.
		"/api/video/projects/*/compose": 135 * time.Second,
		// IndexNow 推送是一次出站 POST（协议按万级 URL 分批），5s 基线会截断
		// 真实推送——与装配处注入的 egressx 客户端 30s 超时对齐。
		"/dev/indexnow": 30 * time.Second,
	}
	for _, prefix := range content.AssetUploadPrefixes(contentcfg.Collections()) {
		bodyLimits[prefix] = 4 << 20 // 3MiB image cap + multipart overhead
		timeouts[prefix] = 30 * time.Second
	}
	return []app.Option{
		// Request-body caps: ONE MaxBytesReader per request via the longest
		// matching prefix (AGENTS.md mounting pitfall #2 — never nest a second
		// reader). Multipart handlers stream via storagex.ParseUpload and keep
		// their own per-file caps (video 50MiB, content 3MiB), so the outer
		// limits leave just enough headroom for multipart overhead and no
		// route is exempted from the byte ceiling.
		app.WithBodyLimit(50 << 20),
		app.WithBodyLimitPrefixLimits(bodyLimits),
		app.WithTimeoutOverrides(timeouts),
		app.WithCSRFExemptPrefixes("/webhooks/billing/"),
	}
}

// mountUploadsRoutes wires /uploads serving and the reference avatar upload
// endpoint (product policy for the generic storagex building blocks). Kept in
// main.go so tools/check_api.py's inline-route scan covers it.
func mountUploadsRoutes(mux *webx.Mux) (*storagex.LocalBackend, error) {
	uploadsDir := os.Getenv("UPLOADS_DIR")
	if uploadsDir == "" {
		uploadsDir = "uploads"
	}
	uploadsStore, err := storagex.NewLocal(uploadsDir)
	if err != nil {
		return nil, err
	}
	mux.Handle("GET /uploads/", storagex.ServeUploads(uploadsStore))
	// Avatars are a browser self-service write: require a human session (a
	// narrowly-scoped PAT must not gain a public file-hosting write surface),
	// sniff the bytes instead of trusting the part's Content-Type, store under
	// a collision-free key derived from the sniffed type, and never derive an
	// extension from the client filename.
	mux.HandleFunc("POST /api/uploads/avatar", webx.RequireHuman(webx.P(func(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
		up, err := storagex.ParseUpload(r, 4<<20)
		if err != nil {
			if errors.Is(err, storagex.ErrUploadTooLarge) {
				webx.WriteError(w, http.StatusRequestEntityTooLarge, "E_PAYLOAD_TOO_LARGE", "file exceeds the 4MB limit", nil)
				return
			}
			webx.ErrValidation(w, "multipart body with a 'file' part required")
			return
		}
		ct := http.DetectContentType(up.Data)
		ext, ok := avatarImageExt(ct)
		if !ok {
			webx.ErrValidation(w, "avatar must be jpeg/png/webp/gif (got "+ct+")")
			return
		}
		key := "avatars/" + p.UserID + "/" + uuid.NewString() + ext
		obj, err := uploadsStore.Put(r.Context(), key, ct, bytes.NewReader(up.Data))
		if err != nil {
			webx.ErrInternal(w)
			return
		}
		webx.WriteJSON(w, http.StatusOK, map[string]any{"key": obj.Key, "url": uploadsStore.URL(obj.Key), "size": obj.Size})
	})))
	return uploadsStore, nil
}

// avatarImageExt pins the accepted image types to the sniffed content type
// (never the client-declared one) and maps each to a fixed safe extension.
func avatarImageExt(contentType string) (string, bool) {
	switch contentType {
	case "image/jpeg":
		return ".jpg", true
	case "image/png":
		return ".png", true
	case "image/webp":
		return ".webp", true
	case "image/gif":
		return ".gif", true
	default:
		return "", false
	}
}

func productMigrationFS() fs.FS {
	sub, err := fs.Sub(productMigrations, "migrations")
	if err != nil {
		panic(err)
	}
	return sub
}

func fail(log *slog.Logger, label string, err error) error {
	log.Error(label, "err", err)
	return fmt.Errorf("%s: %w", label, err)
}

func splitCSV(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := parts[:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
