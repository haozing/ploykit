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
	"github.com/haozing/ploykit/platform/events"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/platform/wswire"
	"github.com/haozing/ploykit/platform/wsx"
	"github.com/haozing/ploykit/quota"
	workspaceapp "github.com/haozing/ploykit/workspace/app"

	"myproduct/cmd/app/componentlibrary"
	videobeat "myproduct/internal/video/adapters/beat"
	videocomponents "myproduct/internal/video/adapters/components"
	videohttp "myproduct/internal/video/adapters/http"
	videomcp "myproduct/internal/video/adapters/mcp"
	videoreview "myproduct/internal/video/adapters/review"
	videotovideo "myproduct/internal/video/adapters/tovideo"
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

// videoCapxConfig is the tag-free construction input passed to
// newVideoCapxRuntime (capx_runtime.go under the capx tag, a no-op stub
// otherwise).
type videoCapxConfig struct {
	Enabled    bool
	ChromePath string
	FFMpegPath string
	PoolSize   int
}

const (
	defaultRenderJobTimeout = 95 * time.Minute
	// stopWaitMargin is the persistence margin added above the client
	// SoftStopTimeout when no explicit StopWait is configured.
	stopWaitMargin = time.Minute
)

func (f *Feature) resolveConfig() (featureConfig, error) {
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
		cfg.jobTimeout = envDurationPositive("CAPX_RENDER_JOB_TIMEOUT", defaultRenderJobTimeout)
	}
	if cfg.stopWait < 0 {
		return cfg, fmt.Errorf("video: StopWait %s must not be negative", cfg.stopWait)
	}
	if cfg.stopWait == 0 {
		// Default: derive from the RESOLVED job timeout + margin. The old
		// fallback read a different env default (15m) than jobTimeout (95m),
		// so the drain window was 16m against a 95m SoftStopTimeout and cut
		// in-flight renders off mid-capture.
		cfg.stopWait = cfg.jobTimeout + stopWaitMargin
	}
	if cfg.stopWait <= cfg.jobTimeout {
		return cfg, fmt.Errorf(
			"video: StopWait %s must exceed JobTimeout %s (the drain window has to cover the client SoftStopTimeout)",
			cfg.stopWait, cfg.jobTimeout)
	}
	cfg.admission = resolveAdmissionPolicy(admissionOverride)
	return cfg, nil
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

	cfg, cerr := f.resolveConfig()
	if cerr != nil {
		return cerr
	}
	if err := os.MkdirAll(cfg.tmpDir, 0o755); err != nil {
		return fmt.Errorf("video tmp dir: %w", err)
	}

	// capx runtime: env-gated, inert when Chrome/ffmpeg are missing — every
	// consumer degrades to structured E_NOT_CONFIGURED, boot stays green.
	// PoolSize reserves one browser beyond the render worker count so an
	// interactive snapshot/preview never starves against a full render queue
	// (and vice versa); the pool size must scale with MaxWorkers because a
	// render job occupies one browser instance for its whole run.
	//
	// VIDEO_RENDER_ENABLED (Task 17, plan §23.1): the render gate defaults to
	// the mcpOn compatibility value (old deployments keep rendering exactly
	// when the MCP surface is on) but can be flipped independently — turning
	// MCP off no longer silently stops REST renders.
	videoRenderOn := rt.Config().MCPEnabled
	if v := os.Getenv("VIDEO_RENDER_ENABLED"); v != "" {
		videoRenderOn = v == "1" || strings.EqualFold(v, "true")
	}
	// Static-subtree cache flag (plan §23.1, P1-08 wiring): the cache is ON
	// by default; VIDEO_NODE_STATIC_CACHE=0/false restores the full per-frame
	// redraw for every projected document. NewWiring → pipeline →
	// Projector.WithStaticCache.
	videoNodeStaticCache := true
	if v := os.Getenv("VIDEO_NODE_STATIC_CACHE"); v != "" {
		videoNodeStaticCache = v == "1" || strings.EqualFold(v, "true")
	}
	// Components v2 rollout gate (plan §23.1, P1-08 wiring): instance state on
	// ProjectService (WithComponentsV2).
	componentsV2On := false
	if v := os.Getenv("VIDEO_COMPONENTS_V2"); v != "" {
		componentsV2On = v == "1" || strings.EqualFold(v, "true")
	}
	capxRT, capxErr := newVideoCapxRuntime(videoCapxConfig{
		Enabled:    videoRenderOn,
		ChromePath: cfg.chromePath,
		FFMpegPath: cfg.ffmpegPath,
		PoolSize:   cfg.maxWorkers + 1,
	})
	if capxErr != nil {
		log.Warn("capx runtime degraded", "err", capxErr)
	}
	// Task 17 injection (no setters, no package-level slots): the runtime is
	// narrowed ONCE and the three constructors (pipeline / snapshotter /
	// frame extractor) build their instances from it. RenderRuntimeOf is
	// tag-gated — on the default build it always returns nil, so the worker
	// keeps the stub pipeline and the MCP Deps keep nil bridges.
	videoRenderRT := videorender.RenderRuntimeOf(capxRT.RenderRuntime())
	videoWiring := videorender.NewWiring(videoRenderRT, videoNodeStaticCache)
	if shutdown != nil && capxRT != nil {
		shutdown.OnShutdown(func(ctx context.Context) error {
			return capxRT.Close()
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
		Cap:        capProbe{rt: capxRT},
		// MCP role enforcement: the tool face builds its own principal from a
		// PAT (no role), so it resolves the role and asks the same authorizer
		// the REST face uses.
		Authz: authorizeAdapter{a: authorizer},
	}, log).WithComponentsV2(func() bool { return componentsV2On })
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

	// Component authoring (remediation plan Task 5): the SourceRepository
	// (1012 schema), the tovideo CLI adapter (env-gated: TOVIDEO_COMPILER_PATH
	// + TOVIDEO_COMPILER_SCRIPT; unset = dynamic variant creation degrades to
	// 503 E_COMPONENT_COMPILER_UNAVAILABLE while prebuilt NodePackage import
	// keeps working) and the ComponentService that runs the compile →
	// double-hash → persist → register → audit pipeline.
	componentRepo := videocomponents.NewPGStore(pool)
	componentCompiler := videotovideo.NewCompiler(store, videotovideo.Config{
		Path:   os.Getenv("TOVIDEO_COMPILER_PATH"),
		Script: os.Getenv("TOVIDEO_COMPILER_SCRIPT"),
	})
	componentSvc := videoapp.NewComponentService(componentRepo, componentCompiler, store, aud).
		// Remediation Task 6: Replace/RestoreVariant mutate project IRs
		// through the same ProjectService.Mutate the other write paths use.
		WithProjectMutator(videoSvc)
	// Visual publication gate (delivery audit R-02): the evidence reviewer
	// photographs every compiled variant from its standalone preview (the
	// same capture bridge and frame extractor the snapshot/render tools
	// use) and a variant publishes only through a human/Agent conclusion
	// bound to that evidence. ONE instance serves every workspace — each
	// call names its tenant (R-15). On a build without the capx runtime the
	// bridges are nil: compiles say so on the report (the variant stays
	// draft) and nothing publishes without evidence — that is the gate.
	componentReviewer := &videoreview.GoReviewer{
		Snapshots: videoWiring.Snapshot,
		Store:     store,
		Frames:    videoWiring.Extractor,
	}
	componentSvc.WithReviewer(componentReviewer)
	// Advisory scene/render reviews (delivery audit r3, T3-13): the SAME
	// reviewer instance answers the on-request scene (lowered IR) and render
	// (encoded MP4) reviews through real HTTP/MCP service calls. Advisory by
	// design — recompose and the render worker never consult these reports.
	videoSvc.UseReviewService(videoapp.NewReviewService(videoSvc, componentReviewer))
	// SceneSpec lowering resolves ComponentInstance variant ids through the
	// component service's repository (Task 10 wiring point).
	videoSvc.UseComponents(componentSvc)

	// Remediation Task 11: the sealed scene registries — builtin card
	// layouts (template package; app cannot import it) + the extension
	// examples. Registration happens ONLY here; both registries seal right
	// after, so runtime code cannot grow the sets implicitly.
	sceneElements := videoapp.NewElementRegistry()
	sceneLayouts := videoapp.NewLayoutRegistry()
	for _, def := range template.BuiltinLayoutDefinitions() {
		if err := sceneLayouts.Register(def); err != nil {
			return fmt.Errorf("register builtin layout %q: %w", def.Ref(), err)
		}
	}
	if err := sceneLayouts.Register(videoapp.TwoColumnLayoutDefinition{}); err != nil {
		return fmt.Errorf("register two-column layout: %w", err)
	}
	if err := sceneElements.Register(videoapp.TwoLineBadgeDefinition{}); err != nil {
		return fmt.Errorf("register two-line-badge element: %w", err)
	}
	sceneLayouts.Seal()
	sceneElements.Seal()
	videoSvc.WithSceneRegistries(sceneElements, sceneLayouts)
	// Delivery audit R-08: SceneSpec style motion expands through the trusted
	// effects registry (popIn is a scaleIn + fadeIn), never a silent fade.
	videoSvc.WithMotionRecipes(scriptgen.MotionRecipes{})
	// Optional beat analysis (delivery audit R-11): the local energy-v1
	// estimator when ffmpeg is configured, a remote provider when
	// VIDEO_BEAT_ANALYSIS_URL names one (the remote wins when both are set —
	// it is the explicit opt-in). With neither, POST /api/video/tempo/analyze
	// and video_analyze_tempo answer E_BEAT_ANALYSIS_UNAVAILABLE and the
	// manual beat map is unaffected.
	switch beatURL := os.Getenv("VIDEO_BEAT_ANALYSIS_URL"); {
	case beatURL != "":
		videoSvc.UseTempoAnalyzer(&videobeat.RemoteAnalyzer{BaseURL: beatURL})
	case cfg.ffmpegPath != "":
		videoSvc.UseTempoAnalyzer(&videobeat.EnergyV1Analyzer{FFMpegPath: cfg.ffmpegPath})
	}

	// Remediation Task 12: the unified catalog + single-package surfaces
	// share the component service's repository and storage. Delivery audit
	// P2-02: the catalog's DECLARATION source (native six-pack + tovideo node
	// pack + free-scene) is assembled here and injected through
	// NewCataloger's definitions func.
	// The declaration list is built eagerly so declaration/table drift fails
	// at boot, not at first listing.
	componentDefinitions := componentlibrary.Catalog()
	componentCatalog := componentSvc.NewCataloger(func() []videoapp.ComponentDefinition {
		return componentDefinitions
	})
	componentExport := componentSvc.NewExporter()
	componentImport := componentSvc.NewImporter()

	// Video studio WS scope: register BEFORE hub.Capabilities is snapshotted
	// by the profile. The scope authorizer (fail-closed when absent) verifies
	// project membership for video:<projectID> subscriptions. Existing
	// workspace/user scope behavior is untouched.
	// wswire's scope registry is process-wide; installing a second video App
	// in the same process must not fail because the first one already
	// registered the name (delivery audit 50-14).
	if err := wswire.RegisterScope("video"); err != nil && !wswire.IsRegisteredScope("video") {
		return fmt.Errorf("register video ws scope: %w", err)
	}
	if err := hub.RegisterScopeAuthorizer("video", func(ctx context.Context, p *webx.Principal, connWorkspace, scopePrefix, id string) bool {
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
	}); err != nil {
		return fmt.Errorf("register video ws scope authorizer: %w", err)
	}

	// wsMW fills principal.WorkspaceID from the X-Workspace-Id header; authz
	// gates the registered video:* role keys per route.
	videohttp.Mount(mux, videohttp.Deps{Svc: videoSvc, Store: store, Authz: authorizer,
		Components: componentSvc, ComponentCatalog: componentCatalog,
		ComponentExport: componentExport, ComponentImport: componentImport}, wsMW)

	// video render worker: dedicated river client on the "video" queue
	// (MaxWorkers env-tunable, default 1). The client starts/drains inside a
	// workers.Runner wrapper.
	videoWorkers := river.NewWorkers()
	videoCancels := videoapp.NewCancelRegistry()
	videoWorkerDeps := videorender.WorkerDeps{
		Pool:         pool,
		Store:        store,
		Publish:      pub,
		Audit:        aud,
		QuotaRelease: videoQuota,
		Log:          log,
		TmpDir:       cfg.tmpDir,
		JobTimeout:   cfg.jobTimeout,
	}
	// capx build with a usable runtime: videoWiring.Pipeline injects the real
	// capture/encode pipeline (Task 17). nil option = the compiled-in stub
	// (default build / inert runtime), which fails renders E_NOT_CONFIGURED.
	var videoWorkerOpts []videorender.WorkerOption
	if videoWiring.Pipeline != nil {
		videoWorkerOpts = append(videoWorkerOpts, videoWiring.Pipeline)
	}
	videoWorker := videorender.NewWorker(videoWorkerDeps, videoWorkerOpts...)
	videoWorker.UseCancelRegistry(videoCancels)
	river.AddWorker(videoWorkers, videoWorker)
	// The events client is the single river leader for the schema; register
	// a render worker there too so the leader's rescuer recognizes
	// video_render jobs (and uses Worker.Timeout) instead of discarding stuck
	// video jobs as an unhandled kind.
	if ev := rt.Events(); ev != nil {
		evWorker := videorender.NewWorker(videoWorkerDeps, videoWorkerOpts...)
		evWorker.UseCancelRegistry(videoCancels)
		events.AddWorker(ev, evWorker)
	}
	// Lifecycle knobs: JobTimeout sits above the worker's frame-scaled budget
	// so the WORKER's budget fires first; SoftStopTimeout = JobTimeout lets
	// in-flight captures finish; RescueStuckJobsAfter recovers jobs whose
	// process died mid-render.
	jobTimeout := cfg.jobTimeout
	videoClient, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			videorender.QueueName: {MaxWorkers: cfg.maxWorkers},
		},
		Workers: videoWorkers,
		// Partial worker registry (only video_render) on an isolated queue:
		// never participate in leader election (the events client is the one
		// leader) and never fetch unknown kinds (another producer targeting
		// the queue would otherwise be fetched and fail UnknownJobKindError).
		LeaderElectionDisabled: true,
		FetchOnlyKnownKinds:    true,
		JobTimeout:             jobTimeout,
		MaxAttempts:            2,
		SoftStopTimeout:        jobTimeout,
		RescueStuckJobsAfter:   jobTimeout + 15*time.Minute,
	})
	if err != nil {
		return fmt.Errorf("video river client: %w", err)
	}
	enq.client = videoClient
	// User-facing cancel surface (freefilm P1-12, Task 17 shape): an explicit
	// Canceler instance sharing the worker's wiring (pool/quota/audit/publish)
	// AND the same in-flight registry, so the row CAS and the context cancel
	// see the same values. Handed to the service below (Svc.Cancel →
	// RenderCanceler); no package-level env.
	videoCanceler := videorender.NewCanceler(videorender.CancelerDeps{
		Pool:    pool,
		Client:  videoClient,
		Quota:   videoQuota,
		Audit:   aud,
		Publish: pub,
		Log:     log,
		Cancels: videoCancels,
	})
	videoSvc.UseRenderService(videoapp.NewRenderService(videoSvc, videoCanceler))
	// Render drain window = SoftStopTimeout (job-timeout sized) + margin — NOT
	// the shared 45s events window.
	stopWait := cfg.stopWait
	workersReg.Add(&videoRunner{client: videoClient, StopWait: stopWait, JobTimeout: jobTimeout})
	workersReg.SetDrainBudget("video_render_queue", stopWait)
	videoWorker.SweepOrphans(ctx)
	// Reconciler: closes queued/running renders whose river job already
	// reached discarded/cancelled (or stale-running zombies past the job
	// timeout rescue window) — releases quota, audits, pushes.
	workersReg.Add(videorender.NewReconciler(videorender.ReconcilerDeps{
		Pool:         pool,
		QuotaRelease: videoQuota,
		Publish:      pub,
		Audit:        aud,
		Log:          log,
		// Stale window derives from the resolved job timeout / rescue
		// horizon (JobTimeout + 15m), not a hardcoded 30m that fired long
		// before a legal 95m-attempt render (with heartbeat refreshing
		// updated_at, only a dead worker crosses this line).
		StaleAfter: jobTimeout + 15*time.Minute,
	}, 0))

	// video MCP tools: registered on the same server as devx (the registration
	// callback is queued until the MCP mount is built). No-op when
	// PLOYKIT_MCP_ENABLED=0 because the App registrar drops callbacks then.
	if mcpReg := rt.MCP(); mcpReg != nil {
		mcpReg.OnMCP(func(s *mcp.Server) {
			videomcp.RegisterTools(s, videomcp.Deps{
				Svc:              videoSvc,
				Cap:              capProbe{rt: capxRT},
				Components:       componentSvc,
				ComponentCatalog: componentCatalog,
				Store:            store,
				Snapshot:         videoWiring.Snapshot,
				FrameExtract:     videoWiring.Extractor,
				TmpDir:           cfg.tmpDir,
			})
		})
	}
	return nil
}

// --- video studio adapters: thin bridges from the domain/render ports to the
// runtime services. All wiring lives in the feature package; the domain only
// sees interfaces.

// capProbe adapts the build-tagged capx runtime to the domain's CapProbe
// port (the domain must not import capx).
type capProbe struct{ rt *videoCapxRuntime }

func (p capProbe) CapAvailable() bool { return p.rt != nil && p.rt.CapAvailable() }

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

// auditPrincipal reconstructs the acting principal for an audit record.
// The domain port passes a flat userID; the request principal (source,
// email, PAT id, role) lives on ctx. Copying those fields keeps session
// writes as actor_type=user and PAT writes as pat instead of collapsing
// every human/agent action into system/service (delivery audit 50-21).
// Worker-initiated lifecycle events have no principal on ctx and stay
// system-attributed with the triggering user id in actor_id.
func auditPrincipal(ctx context.Context, workspaceID *string, userID string) *webx.Principal {
	p := &webx.Principal{UserID: userID}
	if cp := webx.PrincipalFrom(ctx); cp != nil && cp.UserID == userID {
		p.Email = cp.Email
		p.Name = cp.Name
		p.Source = cp.Source
		p.SessionID = cp.SessionID
		p.PATID = cp.PATID
		p.Role = cp.Role
		p.AgentID = cp.AgentID
		p.IsPlatformAdmin = cp.IsPlatformAdmin
		p.ImpersonatedBy = cp.ImpersonatedBy
	}
	if workspaceID != nil {
		p.WorkspaceID = *workspaceID
	}
	return p
}

func (a auditAdapter) RecordTx(ctx context.Context, tx pgx.Tx, workspaceID *string, userID string, action, resourceType, resourceID string, meta map[string]any) error {
	if a.rec == nil {
		return nil
	}
	return a.rec.RecordTx(ctx, tx, workspaceID, auditPrincipal(ctx, workspaceID, userID), action, resourceType, resourceID, meta)
}

func (a auditAdapter) Record(ctx context.Context, workspaceID *string, userID string, action, resourceType, resourceID string, meta map[string]any) {
	if a.rec == nil {
		return
	}
	a.rec.Record(ctx, workspaceID, auditPrincipal(ctx, workspaceID, userID), action, resourceType, resourceID, meta)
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

func quotaReservationBriefToPort(r quota.ReservationBrief) videoapp.QuotaReservationBrief {
	return videoapp.QuotaReservationBrief{ID: r.ID, Amount: r.Amount, Status: r.Status, ExpiresAt: r.ExpiresAt}
}

func quotaStatusToPort(st quota.Status) videoapp.QuotaStatus {
	out := videoapp.QuotaStatus{
		Key:       st.Key,
		Limit:     st.Limit,
		Used:      st.Used,
		Granted:   st.Granted,
		Reserved:  st.Reserved,
		Available: st.Available,
		Unlimited: st.Unlimited,
		Mode:      st.Mode,
		OverLimit: st.OverLimit,
		Exhausted: st.Exhausted,
		ResetsAt:  st.ResetsAt,
		Period:    st.Period,
	}
	if len(st.Reservations) > 0 {
		out.Reservations = make([]videoapp.QuotaReservationBrief, 0, len(st.Reservations))
		for _, r := range st.Reservations {
			out.Reservations = append(out.Reservations, quotaReservationBriefToPort(r))
		}
	}
	return out
}

func quotaCombinedConsumeRequestFromPort(req videoapp.QuotaCombinedConsumeRequest) quota.CombinedConsumeRequest {
	return quota.CombinedConsumeRequest{
		WorkspaceID:          req.WorkspaceID,
		Key:                  req.Key,
		Amount:               req.Amount,
		Policy:               quota.WalletPolicy(req.Policy),
		AllowSoftPlanOverrun: req.AllowSoftPlanOverrun,
		IdemKey:              req.IdemKey,
		RefOrderID:           req.RefOrderID,
		Now:                  req.Now,
	}
}

func quotaCombinedConsumeResultToPort(res quota.CombinedConsumeResult) videoapp.QuotaCombinedConsumeResult {
	return videoapp.QuotaCombinedConsumeResult{
		Replay:          res.Replay,
		WorkspaceID:     res.WorkspaceID,
		Key:             res.Key,
		Period:          res.Period,
		Amount:          res.Amount,
		PlanAmount:      res.PlanAmount,
		WalletAmount:    res.WalletAmount,
		Policy:          string(res.Policy),
		Soft:            res.Soft,
		PlanUnlimited:   res.PlanUnlimited,
		PlanOverrun:     res.PlanOverrun,
		WalletBypassed:  res.WalletBypassed,
		PlanLimit:       res.PlanLimit,
		PlanUsed:        res.PlanUsed,
		PlanGranted:     res.PlanGranted,
		PlanReserved:    res.PlanReserved,
		PlanRemaining:   res.PlanRemaining,
		WalletRemaining: res.WalletRemaining,
	}
}

func quotaCombinedReleaseRequestFromPort(req videoapp.QuotaCombinedReleaseRequest) quota.CombinedReleaseRequest {
	return quota.CombinedReleaseRequest{
		WorkspaceID:        req.WorkspaceID,
		Key:                req.Key,
		IdemKey:            req.IdemKey,
		FallbackPlanAmount: req.FallbackPlanAmount,
		Period:             req.Period,
		LegacyFallback:     req.LegacyFallback,
		Now:                req.Now,
	}
}

func quotaCombinedReleaseResultToPort(res quota.CombinedReleaseResult) videoapp.QuotaCombinedReleaseResult {
	return videoapp.QuotaCombinedReleaseResult{
		Replay:         res.Replay,
		PlanReleased:   res.PlanReleased,
		WalletReleased: res.WalletReleased,
		WalletExpired:  res.WalletExpired,
	}
}

// Remaining projects the current quota status for the video_validate
// preflight; it reads only and never reserves or consumes.
func (a quotaAdapter) Remaining(ctx context.Context, workspaceID, key string, now time.Time) (videoapp.QuotaStatus, error) {
	st, err := a.svc.Remaining(ctx, workspaceID, key, now)
	if err != nil {
		return videoapp.QuotaStatus{}, err
	}
	return quotaStatusToPort(st), nil
}

// ConsumeWithWalletTx performs combined plan+wallet admission inside the
// caller's transaction (ADR 0020 §4.3 / ADR 0021 §3).
func (a quotaAdapter) ConsumeWithWalletTx(ctx context.Context, tx pgx.Tx, req videoapp.QuotaCombinedConsumeRequest) (videoapp.QuotaCombinedConsumeResult, error) {
	res, err := a.svc.ConsumeWithWalletTx(ctx, tx, quotaCombinedConsumeRequestFromPort(req))
	if err != nil {
		return videoapp.QuotaCombinedConsumeResult{}, err
	}
	return quotaCombinedConsumeResultToPort(res), nil
}

// Period satisfies the extended videoapp.QuotaPort (Task 17): the period
// format is a quota concern the adapter owns — the domain formats nothing.
func (a quotaAdapter) Period(now time.Time) string { return quota.Period(now) }

// IsIdemReplay satisfies the extended videoapp.QuotaPort (Task 17): replay
// classification rides the same port.
func (a quotaAdapter) IsIdemReplay(err error) bool { return errors.Is(err, quota.ErrIdemReplay) }

// ReleaseCombined reverses a combined admission with its original
// idempotency key (plan share to the original period, wallet to original lots).
func (a quotaAdapter) ReleaseCombined(ctx context.Context, req videoapp.QuotaCombinedReleaseRequest) (videoapp.QuotaCombinedReleaseResult, error) {
	res, err := a.svc.ReleaseCombinedConsume(ctx, quotaCombinedReleaseRequestFromPort(req))
	if err != nil {
		return videoapp.QuotaCombinedReleaseResult{}, err
	}
	return quotaCombinedReleaseResultToPort(res), nil
}

// CreditBalance is the read-only wallet balance for the admission precheck.
func (a quotaAdapter) CreditBalance(ctx context.Context, workspaceID, quotaKey string, now time.Time) (videoapp.QuotaCreditBalance, error) {
	bal, err := a.svc.CreditBalance(ctx, workspaceID, quotaKey, now)
	if err != nil {
		return videoapp.QuotaCreditBalance{}, err
	}
	return videoapp.QuotaCreditBalance{WorkspaceID: bal.WorkspaceID, QuotaKey: bal.QuotaKey, Available: bal.Available}, nil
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
		Period:             period,
		LegacyFallback:     true,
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
	client     *river.Client[pgx.Tx]
	StopWait   time.Duration
	JobTimeout time.Duration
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
	if wait <= 0 {
		// Defensive fallback for direct construction: mirror resolveConfig's
		// jobTimeout+margin derivation (never a negative/short window).
		jt := r.JobTimeout
		if jt <= 0 {
			jt = defaultRenderJobTimeout
		}
		wait = jt + stopWaitMargin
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

// envDurationPositive parses a duration env, rejecting malformed AND
// non-positive values (0s / negative would otherwise silently disable a
// timeout or produce a negative drain window). Invalid values warn and fall
// back to def.
func envDurationPositive(key string, def time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil || d <= 0 {
		slog.Warn("invalid duration env, using default", "key", key, "value", v, "default", def.String())
		return def
	}
	return d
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
