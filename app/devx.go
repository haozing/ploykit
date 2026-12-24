package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/platform/devx"
	"github.com/haozing/ploykit/platform/egressx"
	"github.com/haozing/ploykit/platform/mcpx"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/sealx"
	"github.com/haozing/ploykit/platform/webx"
)

// mcpRegistrar queues tool-registration callbacks until the MCP mount is
// built (after the profile installs, so Feature callbacks are known), then
// runs them on the server. When MCP is disabled callbacks are dropped.
type mcpRegistrar struct {
	mu      sync.Mutex
	enabled bool
	server  *mcp.Server
	pending []func(*mcp.Server)
}

func newMCPRegistrar(enabled bool) *mcpRegistrar {
	return &mcpRegistrar{enabled: enabled}
}

func (r *mcpRegistrar) Enabled() bool { return r.enabled }

func (r *mcpRegistrar) OnMCP(fn func(*mcp.Server)) {
	if fn == nil || !r.enabled {
		return
	}
	r.mu.Lock()
	if r.server != nil {
		s := r.server
		r.mu.Unlock()
		fn(s)
		return
	}
	r.pending = append(r.pending, fn)
	r.mu.Unlock()
}

func (r *mcpRegistrar) run(s *mcp.Server) {
	r.mu.Lock()
	r.server = s
	fns := r.pending
	r.pending = nil
	r.mu.Unlock()
	for _, fn := range fns {
		fn(s)
	}
}

// mountDevx wires the dev surface (ADR 0014), the MCP control plane and the
// dev IndexNow push endpoint.
func (a *App) mountDevx(mux *webx.Mux) error {
	cfg := a.cfg
	log := a.log

	doctor := devx.NewDoctor()
	a.doctor = doctor
	if a.pool != nil {
		// One database/sql handle shared by both SQL checks (bounded to a
		// single connection so it cannot amplify the pgxpool budget) and
		// closed in App.Close.
		db := stdlibDB(a.pool)
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
		a.doctorDB = db
		doctor.Register(devx.RiverSchemaCheck(db))
		doctor.Register(devx.RLSCheck(db))
	}
	doctor.Register(devx.SealKeyCheck(sealx.EnvKey))
	doctor.Register(devx.CookieSecureCheck(a.authCfg.Secure, cfg.Production))
	// Auth-posture trio: each catches a security setting silently holding its
	// development value in a deployment that otherwise looks healthy.
	doctor.Register(devx.AuthSecretCheck(cfg.AuthSecret, DevAuthSecretDefault, cfg.Production))
	doctor.Register(devx.IPHashSaltCheck(a.authCfg.IPHashSecret, cfg.Production))
	doctor.Register(devx.DevCodeCheck(cfg.DevCode, cfg.Production))
	// Deployment-posture pair (zhanoo.com walkthrough, 2026-12-13): behind the
	// documented reverse-proxy topology an empty TRUSTED_PROXIES collapses
	// every client onto the proxy's IP fingerprint, and an untokened /metrics
	// publishes counters to anyone who finds the URL.
	doctor.Register(devx.TrustedProxyCheck(a.trustedProxies, cfg.Production))
	doctor.Register(devx.MetricsExposureCheck(cfg.Metrics.Enabled, cfg.Metrics.Token, cfg.Production))
	doctor.Register(devx.DrainWindowCheck(workerDrainWindow, eventsSoftStopWindow))
	doctor.Register(devx.HealthProbesCheck(2)) // db + workers, wired on /readyz

	devDeps := devx.Deps{
		Logs:   devx.NewLogService(a.logRing),
		Jobs:   devx.NewJobService(a.emitter.Client()),
		Doctor: doctor,
		Audit: func(ctx context.Context, action, target string) {
			if ctx == nil {
				ctx = context.Background()
			}
			p := webx.PrincipalFrom(ctx)
			auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			a.auditor.Record(auditCtx, nil, p, action, "devx", target, nil)
		},
		Log: log,
	}
	if cfg.DevEnabled {
		devx.Mount(mux, devDeps)
		// IndexNow push demo (POST /dev/indexnow, same env gate as /dev/logs
		// and /dev/jobs: PLOYKIT_DEV_ENABLED + authenticated platform admin +
		// dev:operate PAT scope). The canonical product-side landing point of
		// renderx.IndexNow outside publish hooks; outbound goes through an
		// egressx client (ADR 0007 injection seam).
		indexNowEgress, err := egressx.NewHTTPClient(egressx.Opts{Timeout: 30 * time.Second})
		if err != nil {
			log.Error("indexnow egress client", "err", err)
			return err
		}
		indexNowBase, _ := ValidatedBaseURL(cfg.BaseURL)
		mux.Handle("POST /dev/indexnow", webx.RequireAuth(devx.RequirePlatformAdmin()(
			webx.RequireScope(devx.ScopeOperate)(
				indexNowPushHandler(indexNowBase, cfg.IndexNowKey, indexNowEgress, devDeps.Audit, log)))))
	}

	if cfg.MCPEnabled {
		enabled := true
		serverName := cfg.MCPServerName
		if serverName == "" {
			serverName = "ploykit"
		}
		serverVersion := cfg.MCPServerVersion
		if serverVersion == "" {
			serverVersion = "0.0.0-dev"
		}
		mcpMount := mcpx.NewMount(mcpx.Config{
			Enabled:       &enabled,
			ServerName:    serverName,
			ServerVersion: serverVersion,
			Observer:      newMCPObserver(a.analyticsSvc, log),
		}, func(s *mcp.Server) {
			// Devx control-plane tools are development-only tooling: gate them
			// on DevEnabled so a production product that turns MCP on for its
			// business tools never exposes log/job/doctor/drain access.
			if cfg.DevEnabled {
				devx.RegisterTools(s, &devDeps)
			}
			a.mcp.run(s)
		})
		// Auth is mandatory at the mount: the HTTP middleware chain's
		// Authenticate must resolve a principal before the MCP handler runs.
		// RequireScope alone would pass anonymous requests and sessions.
		mux.Handle(mcpMount.Path(), webx.RequireAuth(mcpMount.Handler()))
	}
	return nil
}

// indexNowPushReq is the POST /dev/indexnow request body: relative paths
// ("/blog") are absolutized against PUBLIC_BASE_URL; absolute URLs must match
// its host — outbound hygiene, the dev surface is not an arbitrary-site push
// relay.
type indexNowPushReq struct {
	URLs []string `json:"urls"`
}

// indexNowPushHandler is the dev-surface IndexNow push endpoint (canonical
// reference wiring: renderx.IndexNow + egressx-injected client, ADR 0007).
// baseURL/key are taken from PUBLIC_BASE_URL / INDEXNOW_KEY at assembly time
// (fixed for the process lifetime); when unset the request answers a clear
// 503 instead of panicking — unlike /{key}.txt, where mounting failure is a
// wiring error that explodes at boot, pushing is a runtime operation.
func indexNowPushHandler(baseURL, key string, client *http.Client, audit devx.AuditHook, log *slog.Logger) http.Handler {
	// Parsed once at assembly: baseURL already passed ValidatedBaseURL
	// ("" = unset/invalid).
	baseHost := ""
	if u, err := url.Parse(baseURL); err == nil {
		baseHost = u.Host
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if key == "" {
			webx.ErrUnavailable(w, "INDEXNOW_KEY 未设置：IndexNow 推送不可用（设置后重启生效，/{key}.txt 验证文件随之挂载）")
			return
		}
		if baseURL == "" {
			webx.ErrUnavailable(w, "PUBLIC_BASE_URL 未设置或非法：推送 URL 无法绝对化")
			return
		}
		var req indexNowPushReq
		if !webx.DecodeJSON(w, r, &req) {
			return
		}
		if len(req.URLs) == 0 {
			webx.ErrValidation(w, "urls 不能为空")
			return
		}
		absolute := make([]string, 0, len(req.URLs))
		for _, raw := range req.URLs {
			u, err := url.Parse(raw)
			if err != nil {
				webx.ErrValidation(w, fmt.Sprintf("URL %q 解析失败: %v", raw, err))
				return
			}
			switch {
			case u.Scheme == "http" || u.Scheme == "https":
				// Absolute URL: host must equal PUBLIC_BASE_URL's host
				// (case-insensitive); otherwise 400.
				if !strings.EqualFold(u.Host, baseHost) {
					webx.ErrValidation(w, fmt.Sprintf("URL %q 的 host 与 PUBLIC_BASE_URL（%s）不一致：拒绝跨站推送", raw, baseHost))
					return
				}
				absolute = append(absolute, raw)
			case u.Scheme == "" && u.Host == "" && strings.HasPrefix(raw, "/"):
				// Relative path: prepend PUBLIC_BASE_URL (trailing slash
				// already stripped). u.Host=="" also rejects "//evil.com/x"
				// scheme-relative forms.
				absolute = append(absolute, baseURL+raw)
			default:
				webx.ErrValidation(w, fmt.Sprintf("URL %q 须为 / 开头的相对路径或绝对 http(s) URL", raw))
				return
			}
		}
		// Endpoint empty = framework default https://api.indexnow.org/indexnow;
		// Host from PUBLIC_BASE_URL; Client is the assembly-time egressx client.
		if err := renderx.IndexNow(r.Context(), renderx.IndexNowDeps{
			Key:    key,
			Host:   baseHost,
			Client: client,
		}, absolute); err != nil {
			if log != nil {
				log.Warn("devx indexnow push failed", "err", err, "request_id", webx.RequestIDFromCtx(r.Context()))
			}
			// Never put transport/upstream response text in the response body
			// (AGENTS.md): the details carry only the batch count.
			webx.WriteError(w, http.StatusBadGateway, "E_INDEXNOW_PUSH", "IndexNow 推送失败",
				map[string]any{"urls": len(absolute)})
			return
		}
		if audit != nil {
			audit(r.Context(), "devx.indexnow.push", fmt.Sprintf("urls=%d", len(absolute)))
		}
		webx.WriteJSON(w, http.StatusOK, map[string]any{"pushed": len(absolute)})
	})
}
