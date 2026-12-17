package video

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/haozing/ploykit/app"
	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/platform/wswire"
	"github.com/haozing/ploykit/platform/wsx"
	"github.com/haozing/ploykit/quota"
	workspaceapp "github.com/haozing/ploykit/workspace/app"

	videohttp "myproduct/internal/video/adapters/http"
	videomcp "myproduct/internal/video/adapters/mcp"
	videoapp "myproduct/internal/video/app"
	"myproduct/internal/video/app/scriptgen"
	"myproduct/internal/video/app/template"
	videorender "myproduct/internal/video/render"
)

// Feature installs the video studio (REST + MCP + render worker + WS scope)
// through app.SaaSRuntime: the reference product's second vertical slice
// proving the SaaSFeature contract. Everything video-specific — capx runtime,
// scriptgen/template injection, render queue lifecycle, HTTP/MCP adapters —
// lives here; main.go only supplies the runtime seams and the asset store.
type Feature struct {
	// Test/embedding overrides; zero values read the reference env defaults
	// (VIDEO_TMP_DIR, CAPX_CHROME_PATH, CAPX_FFMPEG_PATH, CAPX_RENDER_WORKERS,
	// CAPX_RENDER_JOB_TIMEOUT).
	TmpDir     string
	ChromePath string
	FFMpegPath string
	MaxWorkers int
	JobTimeout time.Duration
	StopWait   time.Duration
	// Admission overrides the product-side DB lease + rolling 24h budget
	// policy (VIDEO_MAX_CONCURRENT_FREE/PAID, VIDEO_BUDGET_24H_FREE/PAID,
	// VIDEO_LEASE_TTL, VIDEO_PAID_PLAN_CODES). nil = env/defaults.
	Admission *videoapp.AdmissionPolicy
}

// NewFeature returns the video Feature with env-resolved defaults.
func NewFeature() *Feature { return &Feature{} }

// Name satisfies app.SaaSFeature.
func (*Feature) Name() string { return "video" }

// NewLocalStore builds the video asset store with the reference product's
// directory semantics: <dataDir>/assets (VIDEO_DATA_DIR, default
// "data/video"). The product profile passes it to App.SetStorage so Features
// receive it through SaaSRuntime.Storagex().
func NewLocalStore(dataDir string) (storagex.Store, error) {
	if dataDir == "" {
		dataDir = "data/video"
	}
	return storagex.NewLocal(filepath.Join(dataDir, "assets"))
}

type featureConfig struct {
	tmpDir     string
	chromePath string
	ffmpegPath string
	maxWorkers int
	jobTimeout time.Duration
	stopWait   time.Duration
	admission  videoapp.AdmissionPolicy
}

func (f *Feature) resolveConfig() featureConfig {
	var cfg featureConfig
	var admissionOverride *videoapp.AdmissionPolicy
	if f != nil {
		cfg = featureConfig{
			tmpDir:     f.TmpDir,
			chromePath: f.ChromePath,
			ffmpegPath: f.FFMpegPath,
			maxWorkers: f.MaxWorkers,
			jobTimeout: f.JobTimeout,
			stopWait:   f.StopWait,
		}
		admissionOverride = f.Admission
	}
	dataDir := envOr("VIDEO_DATA_DIR", "data/video")
	if cfg.tmpDir == "" {
		cfg.tmpDir = envOr("VIDEO_TMP_DIR", filepath.Join(dataDir, "tmp"))
	}
	if cfg.chromePath == "" {
		cfg.chromePath = envOr("CAPX_CHROME_PATH", "")
	}
	if cfg.ffmpegPath == "" {
		cfg.ffmpegPath = envOr("CAPX_FFMPEG_PATH", "")
	}
	if cfg.maxWorkers <= 0 {
		cfg.maxWorkers = envInt("CAPX_RENDER_WORKERS", 1)
	}
	if cfg.jobTimeout <= 0 {
		cfg.jobTimeout = envDuration("CAPX_RENDER_JOB_TIMEOUT", 95*time.Minute)
	}
	if cfg.stopWait <= 0 {
		cfg.stopWait = envDuration("CAPX_RENDER_JOB_TIMEOUT", 15*time.Minute) + time.Minute
	}
	cfg.admission = resolveAdmissionPolicy(admissionOverride)
	return cfg
}

// resolveAdmissionPolicy builds the product-side free/paid lease + rolling
// 24h budget policy. Explicit fixture overrides win; otherwise defaults come
// from env (non-positive int values mean unlimited for that dimension).
func resolveAdmissionPolicy(override *videoapp.AdmissionPolicy) videoapp.AdmissionPolicy {
	if override != nil {
		return *override
	}
	p := videoapp.DefaultAdmissionPolicy()
	if n, ok := envInt64("VIDEO_MAX_CONCURRENT_FREE"); ok {
		p.Free.MaxConcurrent = int(n)
	}
	if n, ok := envInt64("VIDEO_MAX_CONCURRENT_PAID"); ok {
		p.Paid.MaxConcurrent = int(n)
	}
	if n, ok := envInt64("VIDEO_BUDGET_24H_FREE"); ok {
		p.Free.Budget24h = n
	}
	if n, ok := envInt64("VIDEO_BUDGET_24H_PAID"); ok {
		p.Paid.Budget24h = n
	}
	if v := os.Getenv("VIDEO_LEASE_TTL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			p.LeaseTTL = d
		} else {
			slog.Warn("invalid duration env, using default", "key", "VIDEO_LEASE_TTL", "value", v)
		}
	}
	if v := strings.TrimSpace(os.Getenv("VIDEO_PAID_PLAN_CODES")); v != "" {
		codes := map[string]bool{}
		for _, code := range strings.Split(v, ",") {
			if code = strings.TrimSpace(code); code != "" {
				codes[code] = true
			}
		}
		if len(codes) > 0 {
			p.PaidPlanCodes = codes
		}
	}
	return p
}

func envInt64(key string) (int64, bool) {
	v := os.Getenv(key)
	if v == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		slog.Warn("invalid int env, using default", "key", key, "value", v)
		return 0, false
	}
	return n, true
}

// Install wires the video studio onto the runtime: WS scope + authorizer,
// 16 REST routes, 29 MCP tools, the render river queue worker/reconciler and
// the capx browser-pool shutdown hook.
func (f *Feature) Install(ctx context.Context, rt app.SaaSRuntime) error {
	if rt == nil {
		return errors.New("video: nil runtime")
	}
	log := rt.Logger()
	if log == nil {
		log = slog.Default()
	}
	mux := rt.Mux()
	if mux == nil {
		return errors.New("video: runtime mux is nil")
	}
	pool := rt.Pool()
	if pool == nil {
		return errors.New("video: runtime pool is nil")
	}
	store := rt.Storagex()
	if store == nil {
		return errors.New("video: runtime storage is nil")
	}
	quotaSvc := rt.Quota()
	if quotaSvc == nil {
		return errors.New("video: runtime quota is nil")
	}
	authorizer := rt.Authz()
	if authorizer == nil {
		return errors.New("video: runtime authz is nil")
	}
	hub := rt.Hub()
	if hub == nil {
		return errors.New("video: runtime hub is nil")
	}
	ws := rt.Workspace()
	if ws == nil || ws.Repo() == nil {
		return errors.New("video: runtime workspace repo is nil")
	}
	auditRec := rt.Audit()
	if auditRec == nil {
		return errors.New("video: runtime audit is nil")
	}
	workersReg := rt.Workers()
	if workersReg == nil {
		return errors.New("video: runtime workers is nil")
	}
	shutdown := rt.Shutdown()
	wsMW := rt.WsMW()
	if wsMW == nil {
		wsMW = func(next http.Handler) http.Handler { return next }
	}

	cfg := f.resolveConfig()
	if err := os.MkdirAll(cfg.tmpDir, 0o755); err != nil {
		return fmt.Errorf("video tmp dir: %w", err)
	}

	// capx runtime: env-gated, inert when Chrome/ffmpeg are missing — every
	// consumer degrades to structured E_NOT_CONFIGURED, boot stays green.
	mcpOn := rt.Config().MCPEnabled
	capxRuntime, capxErr := capx.New(capx.Config{
		Enabled:    &mcpOn, // reuse the agent-facing gate: video studio is an agent-driven surface
		ChromePath: cfg.chromePath,
		FFMpegPath: cfg.ffmpegPath,
	})
	if capxErr != nil {
		log.Warn("capx runtime degraded", "err", capxErr)
	}
	// Inject the runtime into the capx-tagged render pipeline and the
	// single-frame snapshot bridge. Both setters are tag-portable (the default
	// build's stubs discard the value).
	videorender.SetCapxRuntime(capxRuntime)
	videorender.SetSnapshotter(capxRuntime)
	if shutdown != nil && capxRuntime != nil {
		shutdown.OnShutdown(func(ctx context.Context) error {
			return capxRuntime.Close()
		})
	}

	member := membershipAdapter{repo: ws.Repo()}
	aud := auditAdapter{rec: auditRec}
	pub := publishAdapter{hub: hub}
	videoQuota := quotaAdapter{svc: quotaSvc}
	enq := &enqueuer{}

	videoSvc := videoapp.NewProjectService(pool, videoapp.Ports{
		Enqueue:    enq,
		Publish:    pub,
		Audit:      aud,
		Quota:      videoQuota,
		Membership: member,
		Store:      store,
		Cap:        capProbe{rt: capxRuntime},
		// MCP role enforcement: the tool face builds its own principal from a
		// PAT (no role), so it resolves the role and asks the same authorizer
		// the REST face uses.
		Authz: authorizeAdapter{a: authorizer},
	}, log)
	videoSvc.SetAdmissionPolicy(cfg.admission)

	// 剧本→视频生成器（2026-11 批次）：scriptgen/template 注入（app 不能
	// import scriptgen/template——包环，函数注入是官方对接点）。未注入时
	// POST compose 返回 503 E_NOT_CONFIGURED、模板目录返回空目录。
	videoSvc.WithEffectsCatalog(scriptgen.EffectsCatalog)
	videoSvc.WithScriptComposer(scriptgen.Prepare, func(script, templateKey string) ([]videoapp.CardInfo, error) {
		cis, err := scriptgen.SplitCardInfos(script, templateKey)
		if err != nil {
			return nil, err
		}
		out := make([]videoapp.CardInfo, 0, len(cis))
		for _, ci := range cis {
			out = append(out, videoapp.CardInfo{Role: ci.Role, Title: ci.Title})
		}
		return out, nil
	})
	videoSvc.WithTemplateCatalog(
		func() []videoapp.TemplateCatalogEntry {
			var out []videoapp.TemplateCatalogEntry
			for _, tp := range template.Catalog() {
				out = append(out, videoapp.TemplateCatalogEntry{
					Key: tp.Key, Name: tp.Name, Description: tp.Description,
					CanvasW: tp.CanvasW, CanvasH: tp.CanvasH, FPS: tp.FPS, SafeMargin: tp.SafeMargin,
					Layout: tp.Layout,
				})
			}
			return out
		},
		func() []videoapp.ThemeCatalogEntry {
			var out []videoapp.ThemeCatalogEntry
			for _, th := range template.ThemeCatalog() {
				out = append(out, videoapp.ThemeCatalogEntry{
					Key: th.Key, Name: th.Name, BG: th.BG, FG: th.FG,
					Accent: th.Accent, Muted: th.Muted, FontScale: th.FontScale,
				})
			}
			return out
		})

	// Video studio WS scope: register BEFORE hub.Capabilities is snapshotted
	// by the profile. The custom scope's subscribe gate is hub.Authorize
	// (fail-closed when nil), so video:<projectID> subscriptions verify
	// project membership here. Existing workspace/user scope behavior is
	// untouched.
	if err := wswire.RegisterScope("video"); err != nil {
		return fmt.Errorf("register video ws scope: %w", err)
	}
	hub.Authorize = func(ctx context.Context, p *webx.Principal, connWorkspace, scopePrefix, id string) bool {
		if scopePrefix != "video" {
			return true
		}
		if p == nil {
			return false
		}
		// id is the SCOPE ID, i.e. the project id ("video:<projectID>"), not a
		// workspace id: resolve project → workspace and apply membership +
		// video:read.
		ok, err := videoSvc.CanAccessProject(ctx, p, id)
		if err != nil {
			log.Warn("video ws authorize", "err", err)
			return false
		}
		return ok
	}

	// wsMW fills principal.WorkspaceID from the X-Workspace-Id header; authz
	// gates the registered video:* role keys per route.
	videohttp.Mount(mux, videohttp.Deps{Svc: videoSvc, Store: store, Authz: authorizer}, wsMW)

	// video render worker: dedicated river client on the "video" queue
	// (MaxWorkers env-tunable, default 1). The client starts/drains inside a
	// workers.Runner wrapper.
	videoWorkers := river.NewWorkers()
	videoWorker := videorender.NewWorker(videorender.WorkerDeps{
		Pool:         pool,
		Store:        store,
		Publish:      pub,
		Audit:        aud,
		QuotaRelease: videoQuota,
		Log:          log,
		TmpDir:       cfg.tmpDir,
	})
	river.AddWorker(videoWorkers, videoWorker)
	// User-facing cancel surface: the HTTP/MCP cancel endpoint shares the
	// worker's wiring (pool/quota/audit/publish).
	videorender.SetCancelEnv(pool, videoQuota, aud, pub, log)
	// Lifecycle knobs: JobTimeout sits above the worker's frame-scaled budget
	// so the WORKER's budget fires first; SoftStopTimeout = JobTimeout lets
	// in-flight captures finish; RescueStuckJobsAfter recovers jobs whose
	// process died mid-render.
	jobTimeout := cfg.jobTimeout
	videoClient, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			videorender.QueueName: {MaxWorkers: cfg.maxWorkers},
		},
		Workers:              videoWorkers,
		JobTimeout:           jobTimeout,
		MaxAttempts:          2,
		SoftStopTimeout:      jobTimeout,
		RescueStuckJobsAfter: jobTimeout + 15*time.Minute,
	})
	if err != nil {
		return fmt.Errorf("video river client: %w", err)
	}
	enq.client = videoClient
	// Render drain window = SoftStopTimeout (job-timeout sized) + margin — NOT
	// the shared 45s events window.
	stopWait := cfg.stopWait
	workersReg.Add(&videoRunner{client: videoClient, StopWait: stopWait})
	workersReg.SetDrainBudget("video_render_queue", stopWait)
	videoWorker.SweepOrphans(ctx)
	// Reconciler: closes queued/running renders whose river job already
	// reached discarded/cancelled (releases quota, audits, pushes).
	workersReg.Add(videorender.NewReconciler(videorender.ReconcilerDeps{
		Pool:         pool,
		QuotaRelease: videoQuota,
		Publish:      pub,
		Audit:        aud,
		Log:          log,
	}, 0))

	// video MCP tools: registered on the same server as devx (the registration
	// callback is queued until the MCP mount is built). No-op when
	// PLOYKIT_MCP_ENABLED=0 because the App registrar drops callbacks then.
	if mcpReg := rt.MCP(); mcpReg != nil {
		mcpReg.OnMCP(func(s *mcp.Server) {
			videomcp.RegisterTools(s, videomcp.Deps{
				Svc:          videoSvc,
				Cap:          capProbe{rt: capxRuntime},
				Store:        store,
				Snapshot:     videorender.SnapshotterFor,
				FrameExtract: videorender.FrameExtractorFor,
			})
		})
	}
	return nil
}

// --- video studio adapters: thin bridges from the domain/render ports to the
// runtime services. All wiring lives in the feature package; the domain only
// sees interfaces.

// capProbe adapts capx.Runtime to the domain's CapProbe port (the domain must
// not import capx).
type capProbe struct{ rt *capx.Runtime }

func (p capProbe) CapAvailable() bool { return p.rt != nil && p.rt.Available() }

type membershipAdapter struct{ repo workspaceapp.Repo }

func (a membershipAdapter) IsMember(ctx context.Context, workspaceID, userID string) (bool, error) {
	_, ok, err := a.repo.GetMember(ctx, workspaceID, userID)
	return ok, err
}

// RoleOf resolves the caller's workspace role for the MCP face: a PAT
// principal carries no role, so the tool layer fills p.Role from here and
// then asks the shared authorizer (authz.CanIn) instead of trusting the
// PAT's declared scope alone.
func (a membershipAdapter) RoleOf(ctx context.Context, workspaceID, userID string) (string, bool, error) {
	m, ok, err := a.repo.GetMember(ctx, workspaceID, userID)
	if err != nil || !ok {
		return "", false, err
	}
	return m.Role, true, nil
}

// authorizeAdapter exposes authz.CanIn to the video domain (MCP role
// enforcement). Permission strings stay plain strings at the port boundary so
// internal/video/app does not import authz.
type authorizeAdapter struct{ a *authz.Authorizer }

func (a authorizeAdapter) CanIn(ctx context.Context, p *webx.Principal, perm string) bool {
	return a.a.CanIn(ctx, p, authz.Permission(perm))
}

type auditAdapter struct{ rec app.AuditRecorder }

func (a auditAdapter) RecordTx(ctx context.Context, tx pgx.Tx, workspaceID *string, userID string, action, resourceType, resourceID string, meta map[string]any) error {
	if a.rec == nil {
		return nil
	}
	return a.rec.RecordTx(ctx, tx, workspaceID, &webx.Principal{UserID: userID}, action, resourceType, resourceID, meta)
}

func (a auditAdapter) Record(ctx context.Context, workspaceID *string, userID string, action, resourceType, resourceID string, meta map[string]any) {
	if a.rec == nil {
		return
	}
	// Worker-side lifecycle events record the triggering user as a plain
	// principal (session-shaped; the recorder marks actor from source and
	// there is no worker source — the action name carries the context).
	a.rec.Record(ctx, workspaceID, &webx.Principal{UserID: userID}, action, resourceType, resourceID, meta)
}

type publishAdapter struct{ hub *wsx.Hub }

func (a publishAdapter) BroadcastEvent(ctx context.Context, event string, payload []byte, eventID string) error {
	// The domain port carries no scope; every video frame is scoped to
	// "video:<projectID>" and both payloads embed project_id.
	var pl struct {
		ProjectID string `json:"project_id"`
	}
	if err := json.Unmarshal(payload, &pl); err != nil || pl.ProjectID == "" {
		// Unscoped fallback would fan out to nobody — treat as a wiring bug.
		return fmt.Errorf("video publish: payload missing project_id for %s", event)
	}
	return a.hub.BroadcastEvent(ctx, "video:"+pl.ProjectID, event, payload, eventID)
}

type quotaAdapter struct{ svc *quota.Service }

func (a quotaAdapter) ConsumeWithTx(ctx context.Context, tx pgx.Tx, workspaceID, key string, n int64, now time.Time, idemKey string) error {
	_, err := a.svc.ConsumeWithTx(ctx, tx, workspaceID, key, n, now, quota.ConsumeOpts{IdemKey: idemKey})
	return err
}

func (a quotaAdapter) ReleaseTx(ctx context.Context, tx pgx.Tx, workspaceID, key string, n int64, period string) error {
	return a.svc.ReleaseTx(ctx, tx, workspaceID, key, n, period)
}

func (a quotaAdapter) Release(ctx context.Context, workspaceID, key string, n int64, now time.Time) error {
	return a.svc.Release(ctx, workspaceID, key, n, now)
}

// Remaining projects the current quota status for the video_validate
// preflight; it reads only and never reserves or consumes.
func (a quotaAdapter) Remaining(ctx context.Context, workspaceID, key string, now time.Time) (quota.Status, error) {
	return a.svc.Remaining(ctx, workspaceID, key, now)
}

// ConsumeWithWalletTx performs combined plan+wallet admission inside the
// caller's transaction (ADR 0020 §4.3 / ADR 0021 §3).
func (a quotaAdapter) ConsumeWithWalletTx(ctx context.Context, tx pgx.Tx, req quota.CombinedConsumeRequest) (quota.CombinedConsumeResult, error) {
	return a.svc.ConsumeWithWalletTx(ctx, tx, req)
}

// ReleaseCombined reverses a combined admission with its original
// idempotency key (plan share to the original period, wallet to original lots).
func (a quotaAdapter) ReleaseCombined(ctx context.Context, req quota.CombinedReleaseRequest) (quota.CombinedReleaseResult, error) {
	return a.svc.ReleaseCombinedConsume(ctx, req)
}

// CreditBalance is the read-only wallet balance for the admission precheck.
func (a quotaAdapter) CreditBalance(ctx context.Context, workspaceID, quotaKey string, now time.Time) (quota.CreditBalance, error) {
	return a.svc.CreditBalance(ctx, workspaceID, quotaKey, now)
}

// PlanCode resolves the workspace plan code for free/paid admission limits.
func (a quotaAdapter) PlanCode(ctx context.Context, workspaceID string) (string, error) {
	_, code, _, err := a.svc.LimitsAndModeFor(ctx, workspaceID)
	return code, err
}

// ReleasePeriod satisfies the render worker's QuotaReleasePort: releases on
// the consumption-time period (period-fixed release).
func (a quotaAdapter) ReleasePeriod(ctx context.Context, workspaceID, key string, n int64, period string) error {
	return a.svc.ReleasePeriod(ctx, workspaceID, key, n, period)
}

// ReleasePeriodIdempotent reverses a legacy render's period-fixed charge
// idempotently (migration 1018 retryable release): ReleaseCombinedConsume's
// fallback branch records a credit op keyed by idemKey and targets the
// period derived from the parsed month, so a retried release cannot
// decrement the counter twice.
func (a quotaAdapter) ReleasePeriodIdempotent(ctx context.Context, workspaceID, key, idemKey, period string) error {
	t, err := time.Parse("2006-01", period)
	if err != nil {
		return fmt.Errorf("video release: invalid quota period %q: %w", period, err)
	}
	_, err = a.svc.ReleaseCombinedConsume(ctx, quota.CombinedReleaseRequest{
		WorkspaceID:        workspaceID,
		Key:                key,
		IdemKey:            idemKey,
		FallbackPlanAmount: 1,
		Now:                t.UTC(),
	})
	return err
}

// ReleaseAdmission satisfies the render worker's combined-admission
// compensation: reverses plan+wallet admission by the original idempotency
// key (wallet returns to its original lots; plan to its original period).
func (a quotaAdapter) ReleaseAdmission(ctx context.Context, workspaceID, key, admissionKey string, now time.Time) error {
	_, err := a.svc.ReleaseCombinedConsume(ctx, quota.CombinedReleaseRequest{
		WorkspaceID: workspaceID,
		Key:         key,
		IdemKey:     admissionKey,
		Now:         now,
	})
	return err
}

type enqueuer struct{ client *river.Client[pgx.Tx] }

func (e *enqueuer) InsertTx(ctx context.Context, tx pgx.Tx, args any, opts *river.InsertOpts) error {
	ra, ok := args.(videoapp.RenderArgs)
	if !ok {
		return fmt.Errorf("video enqueuer: unexpected args %T", args)
	}
	_, err := e.client.InsertTx(ctx, tx, ra, opts)
	return err
}

// videoRunner wraps the video river client in a workers.Runner (start on
// boot, drain on shutdown).
type videoRunner struct {
	client   *river.Client[pgx.Tx]
	StopWait time.Duration
}

func (r *videoRunner) Name() string { return "video_render_queue" }

func (r *videoRunner) Run(ctx context.Context) error {
	if err := r.client.Start(ctx); err != nil {
		return err
	}
	<-ctx.Done()
	// Render-specific window: the client's SoftStopTimeout + 1min persistence
	// margin. The shared 45s events window does NOT fit minute-scale captures.
	wait := r.StopWait
	if wait == 0 {
		wait = envDuration("CAPX_RENDER_JOB_TIMEOUT", 15*time.Minute) + time.Minute
	}
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), wait)
	defer cancel()
	return r.client.Stop(stopCtx)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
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
