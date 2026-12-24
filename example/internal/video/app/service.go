package videoapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/webx"
)

// Domain error codes (§4.6): HTTP maps them via *webx.Error; MCP tools pass
// the code through as error text.
var (
	ErrProjectNotFound = webx.NewError(404, "E_VIDEO_PROJECT_NOT_FOUND", "video project not found")
	ErrRenderNotFound  = webx.NewError(404, "E_VIDEO_RENDER_NOT_FOUND", "video render not found")
	ErrVersionConflict = webx.NewError(409, "E_VIDEO_VERSION_CONFLICT", "ir version conflict")
	ErrAnchorNotFound  = webx.NewError(400, "E_VIDEO_ANCHOR_NOT_FOUND", "anchor text not found in words")
	// ErrRenderActive blocks project deletion while a render is queued/running:
	// the render row cascades away with the project, which would strand the
	// river job, lose the terminal state and silently keep the quota spent
	// (delivery audit P1). Reserved in the contract since v1.
	ErrRenderActive     = webx.NewError(409, "E_VIDEO_RENDER_ACTIVE", "a render is queued or running for this project; wait for it to finish or fail before deleting")
	ErrNotConfigured    = webx.NewError(503, "E_NOT_CONFIGURED", "render capability not configured")
	ErrForbidden        = webx.NewError(403, "E_FORBIDDEN", "not a member of this workspace")
	ErrInternalPreview  = webx.NewError(500, "E_VIDEO_PREVIEW_INTERNAL", "preview CSP hash unavailable")
	ErrAssetTooLarge    = webx.NewError(400, "E_VIDEO_ASSET_TOO_LARGE", "asset exceeds the size limit")
	ErrAssetUnsupported = webx.NewError(400, "E_VIDEO_ASSET_UNSUPPORTED", "asset content type not allowed")
	// ErrAssetMismatch carries the SAME contract code as ErrAssetUnsupported
	// (400 E_VIDEO_ASSET_UNSUPPORTED — the declared type is not servable)
	// with a distinct message: the magic-byte check found the declared
	// content type does not match the file header (agent2 P2-5, 防伪装文件).
	ErrAssetMismatch = webx.NewError(400, "E_VIDEO_ASSET_UNSUPPORTED",
		"file content does not match the declared content type (magic-byte check)")
	// ErrAssetUndecodable carries the same contract code for an image whose
	// magic prefix matched but whose header does not decode as that format.
	ErrAssetUndecodable = webx.NewError(400, "E_VIDEO_ASSET_UNSUPPORTED",
		"image file is not decodable as the declared content type (header validation failed)")
)

// QuotaKey is the monthly render quota key (declared in migration 1008).
const QuotaKey = "video_renders_monthly"

// WS event names (§4.8).
const (
	EventIRUpdated     = "video.ir.updated"
	EventRenderUpdated = "video.render.updated"
)

// Audit actions (§4.9.3).
const (
	AuditProjectCreated  = "video.project.created"
	AuditIRUpdated       = "video.ir.updated"
	AuditRenderCreated   = "video.render.created"
	AuditRenderCompleted = "video.render.completed"
	AuditRenderFailed    = "video.render.failed"
	AuditAssetUploaded   = "video.asset.uploaded"
	AuditProjectDeleted  = "video.project.deleted"
	AuditRenderInterrupt = "video.render.interrupted"
	AuditMutationFailed  = "video.project.mutation_failed"
)

// UploadLimit is the asset size cap for the MCP base64 upload path (~700KB
// inside the /mcp 1MiB body limit — base64 inflates 4/3, so 700KB raw ≈ 933KB
// on the wire). Large assets go through the REST multipart endpoint, which
// main.go gates at 50MiB (BodyLimitExcept + 120s timeout) and whose service
// cap is UploadLimitLarge below. The two-channel split (e2e agent2 P2-3):
// one shared ~1MiB cap made the REST channel's 50MB body-limit exemption
// dead code and rejected ~2MB PNGs the documented escape hatch promised to
// accept.
const UploadLimit = 700 << 10

// UploadLimitLarge is the REST multipart asset cap — matched to main.go's
// webx.BodyLimitExcept(50<<20, "/api/video/assets") so the route's body-limit
// exemption is real end to end (parse gate and service gate agree).
const UploadLimitLarge = 50 << 20

// RenderParams are the render-time overrides persisted with ir_snapshot
// (§4.9.5): params + snapshot jointly reproduce output_key.
type RenderParams struct {
	FPS   int `json:"fps,omitempty"`
	Width int `json:"width,omitempty"`
	// Height pairs with Width (must be given together; 0 = inherit).
	Height int `json:"height,omitempty"`
	// OutputMode selects how Width/Height relate to the IR canvas
	// (render_geometry.go, remediation plan Task 2 / F-02). The zero value —
	// and any legacy payload without the key — is inherit: the canvas itself,
	// exactly the pre-remediation behavior. Only an explicit scale resamples
	// the output; an aspect change is refused here and must go through
	// SceneSpec recompilation instead of shrinking the Chrome viewport.
	OutputMode    OutputMode `json:"output_mode,omitempty"`
	BurnSubtitles bool       `json:"burn_subtitles"`
	SubtitleMode  string     `json:"subtitle_mode,omitempty"` // burn|soft|none
	// BGMVolume is a pointer so "absent" (nil, use the IR/theme default) is
	// distinct from an explicit 0 (mute the BGM track). A plain float64 with
	// omitempty collapsed both in the persisted params JSON, so bgm_volume=0
	// silently fell back to the default volume (delivery audit 51-09).
	BGMVolume *float64 `json:"bgm_volume,omitempty"`
}

// normalize fills defaults per §4.9.5 (fps/size default to IR meta).
func (p *RenderParams) normalize(ir *IR) {
	if p.FPS == 0 {
		p.FPS = ir.Meta.FPS
	}
	if p.Width == 0 {
		p.Width = ir.Meta.Width
	}
	if p.Height == 0 {
		p.Height = ir.Meta.Height
	}
	if p.SubtitleMode == "" {
		if p.BurnSubtitles {
			p.SubtitleMode = "burn"
		} else {
			p.SubtitleMode = "none"
		}
	}
	switch p.SubtitleMode {
	case "burn", "soft", "none":
	default:
		p.SubtitleMode = "none"
	}
}

// renderParamInvalid maps a render-parameter range violation to the 400 the
// REST/MCP surfaces share (same fieldMsg shape as the E_VIDEO_IR_INVALID
// family; the code is distinct because these are render-time overrides, not
// IR shape errors).
func renderParamInvalid(field, msg string) error {
	return webx.NewError(400, "E_VIDEO_RENDER_PARAMS_INVALID", fieldMsg(field, msg))
}

// validate enforces the render-parameter ranges SubmitRender accepts (e2e
// agent3 Bug-3: bgm_volume=1.5 and fps=23 were silently persisted and
// rendered — params must fail closed instead of being coerced).
//
// Runs BEFORE the project snapshot / normalize: it is a pure check (no IR,
// no pool) so a bad submission is rejected before any quota/tx side effect,
// and fps=0 stays the documented "inherit the project fps" sentinel here.
// Width/height are validated here too (range + even); the effective output
// aspect/scale against the project canvas is checked after normalize.
func (p *RenderParams) validate() error {
	if p.BGMVolume != nil && (*p.BGMVolume < 0 || *p.BGMVolume > 1) {
		return renderParamInvalid("params.bgm_volume", "must be between 0 and 1")
	}
	switch p.OutputMode {
	case "", OutputInherit, OutputScale, OutputReflow:
	default:
		return renderParamInvalid("params.output_mode",
			"unsupported (valid: inherit, scale, reflow, or unset)")
	}
	if p.FPS != 0 && !validFPS[p.FPS] {
		return renderParamInvalid("params.fps",
			"unsupported (valid: 18, 20, 24, 25, 30, 50, 60, or 0 to inherit the project's fps)")
	}
	// Size override bounds. The viewport is driven straight into Chrome and
	// the frame size into ffmpeg, so an unbounded request (width=100000) is a
	// cheap way to exhaust host memory/tmp for the whole pool (delivery audit
	// P2). Odd values are rejected up front (libx264/yuv420p requires even
	// dimensions; an odd override otherwise passed every write gate and only
	// failed after quota spend inside FrameSpec.Validate).
	for _, d := range []struct {
		field string
		v     int
	}{{"params.width", p.Width}, {"params.height", p.Height}} {
		if d.v == 0 {
			continue // 0 = inherit the project's canvas
		}
		if d.v < MinCanvasDim || d.v > MaxCanvasDim {
			return renderParamInvalid(d.field,
				fmt.Sprintf("must be 0 (inherit) or between %d and %d", MinCanvasDim, MaxCanvasDim))
		}
		if d.v%2 != 0 {
			return renderParamInvalid(d.field, fmt.Sprintf("must be even (got %d; yuv420p requires even dimensions)", d.v))
		}
	}
	if p.Width != 0 && p.Height != 0 && p.Width*p.Height > MaxCanvasPixels {
		return renderParamInvalid("params.width",
			fmt.Sprintf("canvas area must not exceed %d pixels", MaxCanvasPixels))
	}
	return nil
}

// validateEffectiveRenderGeometry checks the normalized output size against
// the project canvas: the projection lays out the IR's canvas and the render
// scales that whole canvas uniformly (capx FrameSpec.Scale). A non-proportional
// override would silently crop instead of scaling, so reject it before quota.
func validateEffectiveRenderGeometry(ir *IR, p RenderParams) error {
	if p.Width <= 0 || p.Height <= 0 {
		return nil
	}
	if p.Width%2 != 0 || p.Height%2 != 0 {
		return renderParamInvalid("params.width",
			fmt.Sprintf("effective output %dx%d must be even (yuv420p)", p.Width, p.Height))
	}
	if ir == nil || ir.Meta.Width <= 0 || ir.Meta.Height <= 0 {
		return nil
	}
	sx := float64(p.Width) / float64(ir.Meta.Width)
	sy := float64(p.Height) / float64(ir.Meta.Height)
	if d := (sx - sy) / sx; d < -0.005 || d > 0.005 {
		return renderParamInvalid("params.width",
			fmt.Sprintf("output %dx%d must preserve the canvas aspect ratio %dx%d", p.Width, p.Height, ir.Meta.Width, ir.Meta.Height))
	}
	if sx < 0.01 || sx > 4 {
		return renderParamInvalid("params.width",
			fmt.Sprintf("output scale %.3fx is outside 0.01x-4x (canvas %dx%d)", sx, ir.Meta.Width, ir.Meta.Height))
	}
	return nil
}

// Canvas bounds shared by the IR validator and the render-parameter gate.
const (
	MinCanvasDim = 64
	MaxCanvasDim = 4096
	// MaxCanvasPixels caps the total raster area (4096x4096 = 16.7M px keeps
	// 4K portrait 2160x3840 comfortable while refusing absurd combinations).
	MaxCanvasPixels = 4096 * 4096
	// MaxRenderDurationSec bounds the film length: the snapshot walk and the
	// render both scale with it, so an unbounded meta.duration_sec let a
	// single write pin the pool for a very long time (delivery audit P2).
	MaxRenderDurationSec = 600
)

// Project is the REST-facing projection of one video_project row.
type Project struct {
	ID        string    `json:"id"`
	Workspace string    `json:"workspace_id"`
	Title     string    `json:"title"`
	Script    string    `json:"script"`
	IR        *IR       `json:"ir"`
	Version   int       `json:"version"`
	CreatedBy string    `json:"created_by"`
	UpdatedBy string    `json:"updated_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// PublicRenderError sanitizes a persisted video_render.error value for API
// and MCP output. Failed/interrupted rows may carry raw pipeline causes
// (storage paths, ffmpeg stderr, driver details); only known safe prefixes
// keep their detail. Succeeded rows carry a non-fatal degradation note that
// the pipeline authored for the user, so it passes through.
func PublicRenderError(status, record string) string {
	record = strings.TrimSpace(record)
	if record == "" {
		return ""
	}
	if status == RenderSucceeded {
		return record
	}
	switch {
	case strings.HasPrefix(record, "E_VIDEO_IR_INVALID:"),
		strings.HasPrefix(record, "render budget exceeded:"),
		strings.HasPrefix(record, "interrupted:"),
		strings.HasPrefix(record, "reconciled:"),
		record == "canceled by user":
		return record
	}
	return "internal tool error"
}

// Render is the REST-facing projection of one video_render row.
type Render struct {
	ID          string       `json:"id"`
	ProjectID   string       `json:"project_id"`
	Workspace   string       `json:"workspace_id"`
	Status      string       `json:"status"`
	Params      RenderParams `json:"params"`
	FramesDone  int          `json:"frames_done"`
	FramesTotal int          `json:"frames_total"`
	OutputKey   string       `json:"output_key"`
	// OutputURL/ThumbURL are REST-derived convenience fields required by the
	// openapi VideoRender schema: direct /api/video/files/ links for the
	// finished MP4 and its first-frame thumbnail. MCP video_get_render has
	// always assembled the same prefix inline; the REST rows were missing it
	// (caught by the UI walkthrough — the download column rendered "—").
	OutputURL  string     `json:"output_url,omitempty"`
	ThumbURL   string     `json:"thumb_url,omitempty"`
	Error      string     `json:"error"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`

	// submissionKey/quotaPeriod/fingerprint serve idempotency and period-fixed
	// release (migration 1009/1018); not part of the API payload.
	submissionKey         string
	submissionFingerprint string
	quotaPeriod           string
	releasedAt            *time.Time
}

// Asset is the REST-facing projection of one video_asset registry row
// (migration 1011, F-AUTH-01/F-TRA-01): the DB ownership credential for an
// uploaded storagex object. Render outputs are NOT registered here — the
// video_render row itself is their ownership credential.
type Asset struct {
	ID          string    `json:"id"`
	Workspace   string    `json:"workspace_id"`
	ProjectID   string    `json:"project_id"`
	Key         string    `json:"key"`
	Kind        string    `json:"kind"`
	Bytes       int64     `json:"bytes"`
	SHA256      string    `json:"sha256"`
	ContentType string    `json:"content_type"`
	CreatedAt   time.Time `json:"created_at"`
}

// Asset kinds (migration 1011 kind column). The column is free text (no
// CHECK constraint), so the new font kind needs no migration — the comment
// in 1011 says image|audio but the schema never enforced it.
const (
	AssetKindImage = "image"
	AssetKindAudio = "audio"
	// AssetKindFont（2026-11-17，品牌字体进 IR）：fonts ride the same
	// video_asset registry lane as images/audio (upload registers, reference
	// validates).
	AssetKindFont = "font"
)

// Render statuses (§4.9.1).
const (
	RenderQueued      = "queued"
	RenderRunning     = "running"
	RenderSucceeded   = "succeeded"
	RenderFailed      = "failed"
	RenderInterrupted = "interrupted"
)

// ProjectService is the domain's mutation entry (§4.3) and, since remediation
// plan Task 17, the COMPAT FAÇADE over the split application services: the
// asset surface — uploads, registry rows, reference gate, key ladder — lives
// in AssetService (asset_service.go), the word surface (script→words degrade
// chain, SetScript/SetWords) in WordService (word_service.go), the read-only
// catalogs in CatalogService (catalog_service.go) and the render lifecycle —
// submission (quota/audit/river-job order), status reads and the user-facing
// cancel — in RenderService (render_service.go). HTTP handlers and MCP tools
// keep calling the same ProjectService methods; every split-surface body is
// a one-line delegate (delivery audit P1-13). Project CRUD + Mutate (the
// transactional IR write with locking/audit/WS) stay here.
type ProjectService struct {
	pool  *pgxpool.Pool
	ports Ports
	log   *slog.Logger
	now   func() time.Time

	// Split application services (Task 17): one backing state, split
	// responsibility — they share this struct's pool/ports/log and are
	// assembled in NewProjectService.
	assets  *AssetService
	words   *WordService
	catalog *CatalogService
	renders *RenderService
	reviews *ReviewService

	// 剧本→视频生成器（2026-11 批次）：合成器/分卡摘要/目录数据源由
	// scriptgen/template 包经 WithScriptComposer / WithTemplateCatalog
	// 注入（app 不能 import 它们——包环）；nil = 能力未接线。
	composer        ScriptComposer
	cardSplitter    CardSplitter
	templateCatalog func() []TemplateCatalogEntry
	themeCatalog    func() []ThemeCatalogEntry
	effectsCatalog  func() []EffectCatalogEntry

	// admission configures the example-first DB concurrency lease and rolling
	// 24h budget (ADR 0021 §4). NewProjectService installs the defaults;
	// SetAdmissionPolicy overrides them from env/tests.
	admission AdmissionPolicy

	// nodeIngestMu serializes the read-check-write of node package objects
	// so two concurrent ingests in this process cannot both observe "absent"
	// and overwrite each other's manifest (delivery audit 53-13; multi-instance
	// still needs an atomic PutIfAbsent on the store).
	nodeIngestMu sync.Mutex

	// Scene authoring (Task 10): the component surface supplies the variant
	// repository + storage the spec lowering needs; componentsV2 is the
	// rollout gate (plan §23.1) the HTTP/MCP faces check. nil = off.
	components   *ComponentService
	componentsV2 func() bool

	// Scene registries (Task 11): the sealed element/layout definitions the
	// registry-driven lowering consumes. nil = lowerSceneDefault fallback
	// (absolute-only, builtin kinds) — behaviorally identical for T10 specs.
	sceneElements *ElementRegistry
	sceneLayouts  *LayoutRegistry
	// motionRecipes is the trusted motion registry the SceneSpec lowering
	// expands Enter/Exit recipe names through (delivery audit R-08; nil =
	// only fadeIn/fadeOut lower, every other name is a capability error).
	motionRecipes MotionRecipes
	// tempoAnalyzer is the optional beat-analysis provider (energy-v1 or
	// remote; delivery audit R-11). nil = AnalyzeTempo answers
	// E_BEAT_ANALYSIS_UNAVAILABLE and the manual beat map is unaffected.
	tempoAnalyzer TempoAnalyzer
}

// WithSceneRegistries installs the sealed registries (composition-root
// wiring; both are sealed by the caller after registration).
func (s *ProjectService) WithSceneRegistries(elements *ElementRegistry, layouts *LayoutRegistry) *ProjectService {
	s.sceneElements, s.sceneLayouts = elements, layouts
	return s
}

func NewProjectService(pool *pgxpool.Pool, ports Ports, log *slog.Logger) *ProjectService {
	if log == nil {
		log = slog.Default()
	}
	s := &ProjectService{pool: pool, ports: ports, log: log, now: time.Now,
		admission: DefaultAdmissionPolicy()}
	s.assets = NewAssetService(s)
	s.words = NewWordService(s)
	s.catalog = NewCatalogService(s)
	s.renders = NewRenderService(s, nil)
	return s
}

// rendersOf resolves the render surface for a possibly zero-value facade
// (struct-literal construction in tests skips NewProjectService); nil port
// answers E_VIDEO_RENDER_NOT_CANCELLABLE (fail-closed).
func (s *ProjectService) rendersOf() *RenderService {
	if s.renders == nil {
		return &RenderService{svc: s}
	}
	return s.renders
}

// UseRenderService attaches the production render surface (composition-root
// wiring, Task 17): render.NewCanceler is built from the same pool/quota/
// audit/publish the worker uses, so it can only be assembled after those
// exist. Until attached, Cancel answers E_VIDEO_RENDER_NOT_CANCELLABLE
// (fail-closed, never a silent no-op).
func (s *ProjectService) UseRenderService(rs *RenderService) {
	if rs != nil {
		s.renders = rs
	}
}

// SetClock overrides the time source (tests).
func (s *ProjectService) SetClock(now func() time.Time) { s.now = now }

// uuidShape guards the id-typed SQL entry points (e2e agent1/2: a malformed
// id reached Postgres's uuid cast as E_INTERNAL 500). A non-UUID id parses
// to nothing here and returns the same 404 a missing row would (no existence
// leak, no enumeration oracle — the "not found" shape is identical).
func uuidShape(id string) bool {
	_, err := uuid.Parse(id)
	return err == nil
}

// canAccess implements the membership check with the platform-admin
// exemption: admins bypass Membership; everyone else must pass the port.
func (s *ProjectService) canAccess(ctx context.Context, wsID, userID string, isPlatformAdmin bool) (bool, error) {
	if isPlatformAdmin {
		return true, nil
	}
	if s.ports.Membership == nil {
		return false, fmt.Errorf("video: membership port not wired")
	}
	return s.ports.Membership.IsMember(ctx, wsID, userID)
}

// RequirePerm enforces the workspace role matrix for one permission on the
// principal's current workspace. REST handlers get this from authz.Require at
// the mount; the MCP face has no such middleware, so its tools call this
// explicitly (delivery audit P1).
//
// Semantics mirror authz.CanIn: a PAT's declared scope is necessary but NOT
// sufficient (the role matrix still decides), platform admins bypass the role
// matrix, and an unwired Authorizer port denies fail-closed in production
// wiring rather than silently allowing.
func (s *ProjectService) RequirePerm(ctx context.Context, p *webx.Principal, perm string) error {
	if p == nil {
		return ErrForbidden
	}
	if p.WorkspaceID == "" {
		return ErrForbidden
	}
	// 1. The credential's own scope must allow the workspace AND the perm.
	if !p.Scope.AllowsWorkspace(p.WorkspaceID) || !p.Scope.AllowsPermission(perm) {
		return ErrForbidden
	}
	if p.IsPlatformAdmin {
		return nil
	}
	// 2. Resolve the role (PAT principals carry none) and consult the shared
	//    role matrix. Without this a write-scoped PAT would satisfy every
	//    permission its scope names, regardless of the role.
	if s.ports.Authz != nil {
		role := p.Role
		if role == "" && s.ports.Membership != nil {
			r, ok, err := s.ports.Membership.RoleOf(ctx, p.WorkspaceID, p.UserID)
			if err != nil {
				return err
			}
			if !ok {
				return ErrForbidden
			}
			role = r
		}
		if role == "" {
			return ErrForbidden
		}
		resolved := *p
		resolved.Role = role
		if !s.ports.Authz.CanIn(ctx, &resolved, perm) {
			return ErrForbidden
		}
		return nil
	}
	// 3. No authorizer wired (pure-port tests): membership is the only gate.
	if !p.IsPlatformAdmin && s.ports.Membership != nil {
		ok, err := s.ports.Membership.IsMember(ctx, p.WorkspaceID, p.UserID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrForbidden
		}
	}
	return nil
}

// Mutate is the transactional change entry (§4.3): row lock (FOR UPDATE),
// ownership + optimistic version check, mutation fn, full Validate, anchor
// re-resolution, version bump, in-tx audit; WS publish deferred to the
// committed hook so a push never precedes its commit.
func (s *ProjectService) Mutate(ctx context.Context, p *webx.Principal, projectID string, expectedVersion *int,
	fn func(ir *IR) error) (newVersion int, resolutions []AnchorResolution, err error) {

	ok, aerr := s.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return 0, nil, aerr
	}
	if !ok {
		return 0, nil, ErrForbidden
	}
	// Malformed id → 404 semantics before any SQL (uuidShape; a raw cast would
	// surface E_INTERNAL to UpsertElement/MoveElement/AnimateElement/SetAudio/
	// AddEffectAtWord/SetWords callers). Kept AFTER the membership gate — the
	// write path's documented first gate is membership (403), unlike Get's
	// workspace-predicate-first read shape.
	if !uuidShape(projectID) {
		return 0, nil, ErrProjectNotFound
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback(ctx)

	var irJSON []byte
	var version int
	var sourceStatus string
	err = tx.QueryRow(ctx,
		`SELECT ir, version, source_status FROM video_project WHERE id=$1 AND workspace_id=$2 FOR UPDATE`,
		projectID, p.WorkspaceID).Scan(&irJSON, &version, &sourceStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, ErrProjectNotFound
	}
	if err != nil {
		return 0, nil, err
	}
	if expectedVersion != nil && *expectedVersion != version {
		// Optimistic-lock conflict is an auditable mutation failure
		// (v2.0 section 13): the row survives, so Record (no tx) is correct.
		if s.ports.Audit != nil {
			s.ports.Audit.Record(ctx, &p.WorkspaceID, p.UserID,
				AuditMutationFailed, "video_project", projectID,
				map[string]any{"reason": "version_conflict",
					"expected": *expectedVersion, "current": version})
		}
		return 0, nil, conflict(version)
	}

	ir := &IR{}
	if len(irJSON) > 0 {
		if uerr := json.Unmarshal(irJSON, ir); uerr != nil {
			return 0, nil, fmt.Errorf("stored ir unreadable: %w", uerr)
		}
	}

	if ferr := fn(ir); ferr != nil {
		return 0, nil, ferr
	}
	if verr := Validate(ir); verr != nil {
		return 0, nil, irInvalid(verr)
	}
	// Asset-reference existence check (§8.5a.2 ruling, option B): a dangling
	// image src is rejected at write time, mirroring the targetElementId
	// precedent (fail-fast at commit, no render row, no quota spend). Runs
	// AFTER the pure Validate so field-shape errors keep their precedence.
	if rerr := s.validateAssetRefs(ctx, p.WorkspaceID, projectID, ir); rerr != nil {
		return 0, nil, rerr
	}

	// Full anchor re-resolution after every change (§4.3): prev resolved
	// indexes feed drift measurement, results write back resolvedFrom.
	resolutions = ResolveAll(ir, PrevWordIndexes(ir))

	updated := irBytes(ir)
	// Source-state flip (Task 10): a successful RAW IR mutation on a synced
	// project means the stored spec no longer describes the document — the
	// row flips to custom and RecomposeScene refuses until AdoptScene
	// re-captures the truth. legacy rows stay legacy (no spec to diverge
	// from), custom rows stay custom.
	err = tx.QueryRow(ctx,
		`UPDATE video_project SET ir=$3, version=version+1, updated_by=$4, updated_at=$5,
		    source_status = CASE WHEN source_status='synced' THEN 'custom' ELSE source_status END
		 WHERE id=$1 AND workspace_id=$2 RETURNING version`,
		projectID, p.WorkspaceID, updated, p.UserID, s.now()).Scan(&newVersion)
	if err != nil {
		return 0, nil, err
	}

	if s.ports.Audit != nil {
		meta := map[string]any{"version": newVersion, "origin": originOf(ctx)}
		if aerr := s.ports.Audit.RecordTx(ctx, tx, &p.WorkspaceID, p.UserID,
			AuditIRUpdated, "video_project", projectID, meta); aerr != nil {
			return 0, nil, aerr
		}
	}

	// Committed hook: publish only after the tx survives (§4.3 note).
	payload, _ := json.Marshal(map[string]any{
		"project_id": projectID, "version": newVersion,
		"updated_by": p.UserID, "origin": originOf(ctx),
	})
	commitPublish := func(ctx context.Context) {
		if s.ports.Publish == nil {
			return
		}
		if perr := s.ports.Publish.BroadcastEvent(ctx, EventIRUpdated, payload, ids.NewV7().String()); perr != nil {
			s.log.Warn("video ir push failed", "project_id", projectID, "err", perr)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, nil, err
	}
	commitPublish(context.WithoutCancel(ctx))
	return newVersion, resolutions, nil
}

func conflict(current int) error {
	return webx.NewError(409, "E_VIDEO_VERSION_CONFLICT",
		fmt.Sprintf("expected version mismatch (current %d)", current))
}

func irInvalid(verr error) error {
	msg := verr.Error()
	field := ""
	var fv *ValidationError
	if errors.As(verr, &fv) {
		field, msg = fv.Field, fv.Msg
	}
	return webx.NewError(400, "E_VIDEO_IR_INVALID", fieldMsg(field, msg))
}

// fieldMsg embeds the offending field path in the message (the Error body's
// single message string is the surface both HTTP clients and MCP agents see).
func fieldMsg(field, msg string) string {
	if field == "" {
		return msg
	}
	return field + ": " + msg
}

type originKey struct{}

// WithOrigin tags the mutation source for audit + WS frames ("mcp"|"ui").
func WithOrigin(ctx context.Context, origin string) context.Context {
	return context.WithValue(ctx, originKey{}, origin)
}

func originOf(ctx context.Context) string {
	v, _ := ctx.Value(originKey{}).(string)
	if v == "" {
		return "ui"
	}
	return v
}

// irBytes marshals with sorted deterministic output (encoding/json map order
// is already deterministic for structs).
func irBytes(ir *IR) []byte {
	ir.normalizeSchema()
	b, _ := json.Marshal(ir)
	return b
}

// Create inserts a fresh project with an empty IR.
func (s *ProjectService) Create(ctx context.Context, p *webx.Principal, title string) (*Project, error) {
	ok, aerr := s.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return nil, aerr
	}
	if !ok {
		return nil, ErrForbidden
	}
	title = strings.TrimSpace(title)
	if n := utf8.RuneCountInString(title); n == 0 || n > 200 {
		return nil, webx.NewValidation("title must be 1-200 characters after trim")
	}
	id := ids.NewV7().String()
	ir := &IR{Meta: Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 10}}
	if verr := Validate(ir); verr != nil {
		return nil, irInvalid(verr)
	}
	now := s.now()
	var pr Project
	err := s.pool.QueryRow(ctx, `
		INSERT INTO video_project (id, workspace_id, title, ir, created_by, updated_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$5,$6,$6)
		RETURNING id, workspace_id, title, ir, version, created_by, updated_by, created_at, updated_at`,
		id, p.WorkspaceID, title, irBytes(ir), p.UserID, now).
		Scan(&pr.ID, &pr.Workspace, &pr.Title, &irDest{&pr.IR}, &pr.Version,
			&pr.CreatedBy, &pr.UpdatedBy, &pr.CreatedAt, &pr.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if s.ports.Audit != nil {
		s.ports.Audit.Record(ctx, &p.WorkspaceID, p.UserID, AuditProjectCreated, "video_project", id,
			map[string]any{"origin": originOf(ctx)})
	}
	return &pr, nil
}

// irDest adapts *IR into a sql-scannable destination.
type irDest struct{ dst **IR }

func (d irDest) Scan(src any) error {
	b, ok := src.([]byte)
	if !ok {
		return fmt.Errorf("ir column not []byte")
	}
	ir := &IR{}
	if len(b) > 0 {
		if err := json.Unmarshal(b, ir); err != nil {
			return err
		}
	}
	ir.normalizeSchema()
	*d.dst = ir
	return nil
}

// ProjectSummary is the list projection: only the columns List selects (no
// zero-valued IR/audit fields masquerading as data in the JSON payload).
type ProjectSummary struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
}

// List returns the workspace's projects, newest first.
func (s *ProjectService) List(ctx context.Context, p *webx.Principal) ([]ProjectSummary, error) {
	ok, aerr := s.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return nil, aerr
	}
	if !ok {
		return nil, ErrForbidden
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, title, version, updated_at FROM video_project
		WHERE workspace_id=$1 ORDER BY updated_at DESC LIMIT 200`, p.WorkspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProjectSummary{}
	for rows.Next() {
		var pr ProjectSummary
		if err := rows.Scan(&pr.ID, &pr.Title, &pr.Version, &pr.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, pr)
	}
	return out, rows.Err()
}

// Get loads one project (ownership enforced).
func (s *ProjectService) Get(ctx context.Context, p *webx.Principal, projectID string) (*Project, error) {
	// Malformed id reads as the generic 404 (uuidShape; same shape as a
	// missing row — no 500, no enumeration oracle).
	if !uuidShape(projectID) {
		return nil, ErrProjectNotFound
	}
	pr := Project{IR: &IR{}}
	// Workspace predicate FIRST: a cross-workspace id yields the same 404 as
	// a missing id — no existence leak, and the membership check ordering
	// cannot turn it into a distinguishable 403.
	err := s.pool.QueryRow(ctx, `
		SELECT id, workspace_id, title, ir, version, created_by, updated_by, created_at, updated_at
		FROM video_project WHERE id=$1 AND workspace_id=$2`, projectID, p.WorkspaceID).
		Scan(&pr.ID, &pr.Workspace, &pr.Title, &irDest{&pr.IR}, &pr.Version,
			&pr.CreatedBy, &pr.UpdatedBy, &pr.CreatedAt, &pr.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrProjectNotFound
	}
	if err != nil {
		return nil, err
	}
	// Known project in this workspace: membership decides (platform admins
	// pass; non-members get 403).
	ok, aerr := s.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return nil, aerr
	}
	if !ok {
		return nil, ErrForbidden
	}
	return &pr, nil
}

// SourceState is the read-only author-truth projection of one video_project
// row (delivery audit P1-10): the three-state machine value
// (legacy/synced/custom, migration 1013), the spec-generation hash the
// current IR was compiled from, and whether a stored SceneSpec exists at
// all. This is everything the UI needs to initialize the lineage hint
// WITHOUT the spec payload itself — the spec body stays behind AdoptScene /
// RecomposeScene, the two sanctioned writers.
type SourceState struct {
	Status     SourceStatus `json:"status"`
	SourceHash string       `json:"source_hash"`
	HasSpec    bool         `json:"has_spec"`
}

// GetSourceState reads the author-truth columns for one project. Ownership
// mirrors Get (uuid shape → workspace predicate → membership): the REST
// handleGet calls it right after Get succeeded, but the method is safe
// standalone (a foreign-workspace id reads as the generic 404 / 403 with the
// same shapes as Get).
func (s *ProjectService) GetSourceState(ctx context.Context, p *webx.Principal, projectID string) (*SourceState, error) {
	if !uuidShape(projectID) {
		return nil, ErrProjectNotFound
	}
	var st SourceState
	var spec []byte
	err := s.pool.QueryRow(ctx,
		`SELECT source_status, source_hash, scene_spec FROM video_project WHERE id=$1 AND workspace_id=$2`,
		projectID, p.WorkspaceID).Scan(&st.Status, &st.SourceHash, &spec)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrProjectNotFound
	}
	if err != nil {
		return nil, err
	}
	ok, aerr := s.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return nil, aerr
	}
	if !ok {
		return nil, ErrForbidden
	}
	st.HasSpec = len(spec) > 0
	return &st, nil
}

// Delete removes a project (renders and registered assets cascade via FK).
// After the commit the registered asset objects are deleted from storagex
// (synchronous, best-effort: a failed delete only warns — storagex Local
// treats a missing object as success and the reference list is gone with the
// rows, so a missed object degrades to a storage-side orphan, not a
// readable-but-unauthorized one: the next access loses its registry row).
func (s *ProjectService) Delete(ctx context.Context, p *webx.Principal, projectID string) error {
	ok, aerr := s.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return aerr
	}
	if !ok {
		return ErrForbidden
	}
	// Malformed id → 404 semantics before any SQL (uuidShape), after the
	// documented membership-first write gate (same shape as Mutate).
	if !uuidShape(projectID) {
		return ErrProjectNotFound
	}
	// One transaction: lock the project row, re-check in-flight renders,
	// collect asset keys, then delete. The old separate SELECT-count +
	// DELETE let a concurrent SubmitRender insert a render between them; the
	// FK CASCADE then erased the row while its quota spend stayed orphaned
	// (delivery audit 53-02). SubmitRender takes FOR SHARE on the same row
	// inside its own transaction, so the two serialize.
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var lockedID string
	err = tx.QueryRow(ctx,
		`SELECT id::text FROM video_project WHERE id=$1 AND workspace_id=$2 FOR UPDATE`,
		projectID, p.WorkspaceID).Scan(&lockedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrProjectNotFound
	}
	if err != nil {
		return err
	}
	// Refuse while a render is in flight: video_render.project_id is ON DELETE
	// CASCADE, so deleting now would erase the row the worker is writing to
	// (ErrTerminalSkip), orphan the river job, and permanently keep the quota
	// spend with no row left to reconcile (delivery audit P1). Only queued/
	// running are in flight — interrupted is the terminal user-cancellation
	// state (CancelByUser releases compensation and the paired job stops), so
	// a cancelled render must not lock its project out of deletion forever.
	var active int
	if err := tx.QueryRow(ctx,
		`SELECT count(*) FROM video_render
		 WHERE project_id=$1 AND workspace_id=$2 AND status IN ('queued','running')`,
		projectID, p.WorkspaceID).Scan(&active); err != nil {
		return err
	}
	if active > 0 {
		return ErrRenderActive
	}
	// Collect the asset keys BEFORE the delete: once video_asset rows
	// cascade, the reference list is unrecoverable (render outputs keep
	// their rows' trace in the audit trail, so only asset keys are needed).
	keys, kerr := s.assetsOf().assetKeysForProject(ctx, tx, p.WorkspaceID, projectID)
	if kerr != nil {
		s.log.Warn("video delete: asset key collection failed; storage objects may orphan", "project_id", projectID, "err", kerr)
		keys = nil
	}
	tag, err := tx.Exec(ctx,
		`DELETE FROM video_project WHERE id=$1 AND workspace_id=$2`, projectID, p.WorkspaceID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrProjectNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	// Delete IS an audited lifecycle event (v2.0 §13): renders cascade via
	// FK, so this record is the only trace the project ever existed.
	if s.ports.Audit != nil {
		s.ports.Audit.Record(ctx, &p.WorkspaceID, p.UserID,
			AuditProjectDeleted, "video_project", projectID,
			map[string]any{"asset_objects": len(keys)})
	}
	// Storage sweep AFTER the DB rows are gone (same commit ordering as the
	// registry: DB first, object second — a crash between the two leaves an
	// unreachable object, never an authorized-but-missing one).
	if len(keys) > 0 && s.ports.Store != nil {
		if derr := s.ports.Store.DeleteMulti(ctx, keys...); derr != nil {
			// Soft-delete semantics acceptable: storage is eventually
			// consistent and the keys lost their registry rows, so the
			// objects can no longer be served through /api/video/files.
			s.log.Warn("video delete: storage sweep failed; objects orphaned in storage", "project_id", projectID, "err", derr)
		}
	}
	return nil
}

// --- mutation methods (one per MCP tool / REST route pair, §4.3) ---

// SetWords delegates to WordService (manual word-table replacement).
func (s *ProjectService) SetWords(ctx context.Context, p *webx.Principal, projectID string, words []Word, expectedVersion *int) (int, []AnchorResolution, error) {
	return s.wordsOf().SetWords(ctx, p, projectID, words, expectedVersion)
}

// AddEffectAtWord appends one effect anchored at anchor{text,occurrence} and
// returns the resolvedFrom the re-resolution pass wrote (tool audit view).
// targetElementID optionally binds the effect to an existing element
// (validated by IR Validate — a dangling id fails the write with
// E_VIDEO_IR_INVALID details.field=targetElementId).
func (s *ProjectService) AddEffectAtWord(ctx context.Context, p *webx.Principal, projectID string,
	anchor Anchor, typ string, params json.RawMessage, targetElementID string, expectedVersion *int) (int, *ResolvedFrom, error) {

	var rf ResolvedFrom
	newVersion, _, err := s.Mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
		// anchor resolution failure is an immediate 400 (§4.2.2)
		wordIndex, reason, ok := ResolveAnchors(anchor, ir.Words, -1)
		if !ok {
			return ErrAnchorNotFound
		}
		rf = ResolvedFrom{WordIndex: wordIndex, Reason: reason}
		ir.Effects = append(ir.Effects, Effect{
			ID: "fx_" + ids.NewV7().String(), Anchor: anchor, Type: typ,
			Params: params, TargetElementID: targetElementID, ResolvedFrom: &rf,
		})
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	// Mutate re-resolved everything; surface the final (possibly drifted) value.
	return newVersion, &rf, nil
}

// UpsertElement inserts or replaces one element by id.
func (s *ProjectService) UpsertElement(ctx context.Context, p *webx.Principal, projectID string, el Element, expectedVersion *int) (int, []AnchorResolution, error) {
	var resolutions []AnchorResolution
	newVersion, resolutions, err := s.Mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
		for i := range ir.Elements {
			if ir.Elements[i].ID == el.ID {
				ir.Elements[i] = el
				return nil
			}
		}
		ir.Elements = append(ir.Elements, el)
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return newVersion, resolutions, nil
}

// ErrElementNotFound is the precise code for "element id does not exist".
// MoveElement/AnimateElement used to reuse ErrAnchorNotFound ("anchor text not
// found in words"), which sent agents off to rewrite the script instead of
// fixing the id (delivery audit P2).
var ErrElementNotFound = webx.NewError(404, "E_VIDEO_ELEMENT_NOT_FOUND", "element not found in this project")

// RemoveElement deletes one element by id.
//
// The hand-editing path had create/update/move/animate but no delete, so an
// element added by mistake could only be removed by re-composing the whole IR
// (losing every other hand tweak) — plan G-05, P1.
func (s *ProjectService) RemoveElement(ctx context.Context, p *webx.Principal, projectID, elementID string, expectedVersion *int) (int, error) {
	if elementID == "" {
		return 0, ErrElementNotFound
	}
	newVersion, _, err := s.Mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
		for i := range ir.Elements {
			if ir.Elements[i].ID == elementID {
				ir.Elements = append(ir.Elements[:i], ir.Elements[i+1:]...)
				return nil
			}
		}
		return ErrElementNotFound
	})
	if err != nil {
		return 0, err
	}
	return newVersion, nil
}

// SetMeta updates the canvas/timing metadata (width/height/fps/durationSec).
//
// Zero fields are left unchanged, so a caller can adjust one value without
// restating the others. Duration is bounded by Validate like every other write
// path, and fps must be one of the supported rates.
func (s *ProjectService) SetMeta(ctx context.Context, p *webx.Principal, projectID string, meta MetaPatch, expectedVersion *int) (int, error) {
	newVersion, _, err := s.Mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
		if meta.Width != nil {
			ir.Meta.Width = *meta.Width
		}
		if meta.Height != nil {
			ir.Meta.Height = *meta.Height
		}
		if meta.FPS != nil {
			ir.Meta.FPS = *meta.FPS
		}
		if meta.DurationSec != nil {
			ir.Meta.DurationSec = *meta.DurationSec
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return newVersion, nil
}

// MetaPatch is the partial update SetMeta accepts (nil = leave unchanged).
type MetaPatch struct {
	Width       *int
	Height      *int
	FPS         *int
	DurationSec *float64
}

// MoveElement repositions one element (§4.2.2). No clamping: coordinates
// render as-is; out-of-canvas parts are visually clipped by the projector's
// overflow:hidden stage.
func (s *ProjectService) MoveElement(ctx context.Context, p *webx.Principal, projectID, elementID string, x, y float64, expectedVersion *int) (int, error) {
	newVersion, _, err := s.Mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
		for i := range ir.Elements {
			if ir.Elements[i].ID == elementID {
				ir.Elements[i].X, ir.Elements[i].Y = x, y
				return nil
			}
		}
		return ErrElementNotFound
	})
	if err != nil {
		return 0, err
	}
	return newVersion, nil
}

// AnimateElement appends one start-anchored animation to an element.
func (s *ProjectService) AnimateElement(ctx context.Context, p *webx.Principal, projectID, elementID string,
	an ElementAnimation, expectedVersion *int) (int, *ResolvedFrom, error) {

	var rf *ResolvedFrom
	newVersion, _, err := s.Mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
		for i := range ir.Elements {
			if ir.Elements[i].ID != elementID {
				continue
			}
			if an.StartAnchor != nil {
				wordIndex, reason, ok := ResolveAnchors(*an.StartAnchor, ir.Words, -1)
				if !ok {
					return ErrAnchorNotFound
				}
				rf = &ResolvedFrom{WordIndex: wordIndex, Reason: reason}
				an.ResolvedFrom = rf
			}
			if an.ID == "" {
				an.ID = "an_" + ids.NewV7().String()
			}
			ir.Elements[i].Animations = append(ir.Elements[i].Animations, an)
			return nil
		}
		return ErrElementNotFound
	})
	if err != nil {
		return 0, nil, err
	}
	return newVersion, rf, nil
}

// SetAudio replaces the voice/bgm pair.
func (s *ProjectService) SetAudio(ctx context.Context, p *webx.Principal, projectID string, audio *Audio, expectedVersion *int) (int, error) {
	newVersion, _, err := s.Mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
		ir.Audio = audio
		return nil
	})
	if err != nil {
		return 0, err
	}
	return newVersion, nil
}

// AudioPatch is a partial voice/bgm update: SetVoice/SetBGM say whether that
// track was addressed at all (nil track = clear it, non-nil = set it), so a
// call that only touches one track preserves the other.
type AudioPatch struct {
	SetVoice bool
	Voice    *AudioTrack
	SetBGM   bool
	BGM      *AudioTrack
}

// PatchAudio applies a partial audio update atomically under the project row
// lock (the read-modify-write happens inside Mutate, so a concurrent edit
// cannot slip between the read and the write).
func (s *ProjectService) PatchAudio(ctx context.Context, p *webx.Principal, projectID string, patch AudioPatch, expectedVersion *int) (int, *Audio, error) {
	var result *Audio
	newVersion, _, err := s.Mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
		next := &Audio{}
		if ir.Audio != nil {
			if ir.Audio.Voice != nil {
				v := *ir.Audio.Voice
				next.Voice = &v
			}
			if ir.Audio.BGM != nil {
				b := *ir.Audio.BGM
				next.BGM = &b
			}
		}
		if patch.SetVoice {
			if patch.Voice == nil {
				next.Voice = nil
			} else {
				v := *patch.Voice
				next.Voice = &v
			}
		}
		if patch.SetBGM {
			if patch.BGM == nil {
				next.BGM = nil
			} else {
				b := *patch.BGM
				next.BGM = &b
			}
		}
		if next.Voice == nil && next.BGM == nil {
			ir.Audio = nil
			result = nil
		} else {
			ir.Audio = next
			result = next
		}
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return newVersion, result, nil
}

// DurationFrames is the SINGLE source of the frame-count formula (audit
// section 4 P8: Go truncated on meta-only, Go truncated on voice-extended, and JS
// rounded on voice-extended â—— three diverging calendars for one number):
//
//	ceil(max(meta.durationSec, voice.durationSec) * fps), at least 1
//
// The voice duration extends the timeline when it runs past meta; every
// consumer (service persistence, worker fallback, pipeline fallback, and
// timeline-builder.js â—— which must snapAndCeil the same value) derives its
// number from this definition.
//
// The product is snapped to an integer BEFORE ceiling: `125/30` is
// 4.166666666666667 in float64 (a hair above the true value), and a bare Ceil
// turns that into 126 frames â—— one blank frame appended to a clip whose
// author asked for exactly 125. The snap tolerance is relative and only
// absorbs rounding noise; a genuine fraction (e.g. 4.17) still rounds up.
func DurationFrames(ir *IR, fps int) int {
	if fps <= 0 {
		fps = ir.Meta.FPS
	}
	d := ir.Meta.DurationSec
	if ir.Audio != nil && ir.Audio.Voice != nil && ir.Audio.Voice.DurationSec > d {
		d = ir.Audio.Voice.DurationSec
	}
	n := int(snapAndCeil(d * float64(fps)))
	if n < 1 {
		n = 1
	}
	return n
}

// frameSnapTolerance is the relative distance under which a frame count is
// treated as an exact integer. It must match `FRAME_SNAP` in
// timeline-builder.js: the host and the projected timeline must agree on the
// frame count to the frame, or node windows drift by one.
const frameSnapTolerance = 1e-9

// snapAndCeil returns the smallest integer >= value, after snapping values
// that are within frameSnapTolerance of an integer down to that integer.
func snapAndCeil(value float64) float64 {
	nearest := math.Round(value)
	if math.Abs(value-nearest) <= frameSnapTolerance*math.Max(1, math.Abs(value)) {
		return nearest
	}
	return math.Ceil(value)
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// QuotaRemaining returns the workspace's read-only quota projection for key
// (for example QuotaKey) at the service clock. video_validate calls this so an
// agent can plan a submission against the real remaining allowance without
// spending quota; it never reserves or consumes.
func (s *ProjectService) QuotaRemaining(ctx context.Context, workspaceID, key string) (QuotaStatus, error) {
	if s.ports.Quota == nil {
		return QuotaStatus{}, webx.NewError(503, QuotaCodeUnavailable, "video: quota port not wired")
	}
	return s.ports.Quota.Remaining(ctx, workspaceID, key, s.now())
}

// CanAccess exposes the membership check for the file handler (key-derived
// workspace — the project row is not loaded).
func (s *ProjectService) CanAccess(ctx context.Context, p *webx.Principal, wsID string) (bool, error) {
	return s.canAccess(ctx, wsID, p.UserID, p.IsPlatformAdmin)
}

// CanAccessProject answers the WS-subscription question: "may this principal
// follow live events for this PROJECT".
//
// The previous wiring passed the project id straight into CanAccess, which
// treats its argument as a WORKSPACE id — so the membership query looked for a
// workspace whose id equalled the project id and rejected every non-platform
// admin (the video live feed was dead for all real users). It also never
// checked the video:read permission. This resolves project → workspace first,
// then applies the same membership + role rules as the REST surface.
func (s *ProjectService) CanAccessProject(ctx context.Context, p *webx.Principal, projectID string) (bool, error) {
	if p == nil || !uuidShape(projectID) {
		return false, nil
	}
	var wsID string
	err := s.pool.QueryRow(ctx,
		`SELECT workspace_id FROM video_project WHERE id=$1`, projectID).Scan(&wsID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// The credential must cover the workspace the project actually lives in.
	if !p.Scope.AllowsWorkspace(wsID) {
		return false, nil
	}
	ok, aerr := s.canAccess(ctx, wsID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil || !ok {
		return false, aerr
	}
	// Role layer: live IR/render frames are read-equivalent. A principal that
	// may not read the project must not watch it either.
	resolved := *p
	resolved.WorkspaceID = wsID
	if s.ports.Authz != nil {
		role := p.Role
		if role == "" && s.ports.Membership != nil {
			r, mok, rerr := s.ports.Membership.RoleOf(ctx, wsID, p.UserID)
			if rerr != nil {
				return false, rerr
			}
			if !mok {
				return false, nil
			}
			role = r
		}
		resolved.Role = role
		if !s.ports.Authz.CanIn(ctx, &resolved, "video:read") {
			return false, nil
		}
	}
	return true, nil
}

// ProjectHTML projects one project's IR to the preview document
// (PreviewResolver). The workspace is threaded to the node loader so a
// historical cross-workspace node ref is refused instead of resolving its
// keys relative to the caller's own bundle.
func (s *ProjectService) ProjectHTML(ctx context.Context, workspaceID string, ir *IR) ([]byte, error) {
	projector := NewProjector(PreviewResolver{})
	if s.ports.Store != nil {
		projector = projector.WithNodes(&NodePackageLoader{Store: s.ports.Store, Workspace: workspaceID})
	}
	return projector.HTML(ctx, ir, "")
}

// --- façade delegations (Task 17: bodies live in the split services) ---

// SetScript delegates to WordService (the two-phase script→words write).
func (s *ProjectService) SetScript(ctx context.Context, p *webx.Principal, projectID, script string, expectedVersion *int) (int, []AnchorResolution, string, error) {
	return s.wordsOf().SetScript(ctx, p, projectID, script, expectedVersion)
}

// deriveWordsUnlocked delegates to WordService (the TTS→Aligner→estimated
// degrade chain; unit tests exercise it through this façade). The trailing
// workspaceID is optional: callers that already know it pass it explicitly,
// others fall back to the principal on ctx.
func (s *ProjectService) deriveWordsUnlocked(ctx context.Context, ir *IR, script string, workspaceID ...string) (*derivedWords, string, error) {
	return s.wordsOf().deriveWordsUnlocked(ctx, ir, script, workspaceID...)
}

// validateAssetRefs delegates to AssetService (write-time reference gate).
func (s *ProjectService) validateAssetRefs(ctx context.Context, wsID, projectID string, ir *IR) error {
	return s.assetsOf().validateAssetRefs(ctx, wsID, projectID, ir)
}

// registerAsset delegates to AssetService (video_asset row insert).
func (s *ProjectService) registerAsset(ctx context.Context, tx pgx.Tx, wsID, projectID, key, kind string, size int64, sha, contentType string) error {
	return s.assetsOf().registerAsset(ctx, tx, wsID, projectID, key, kind, size, sha, contentType)
}

// ListAssets delegates to AssetService.
func (s *ProjectService) ListAssets(ctx context.Context, p *webx.Principal, projectID string) ([]Asset, error) {
	return s.assetsOf().ListAssets(ctx, p, projectID)
}

// CanAccessKey delegates to AssetService (file-handler ownership ladder).
func (s *ProjectService) CanAccessKey(ctx context.Context, p *webx.Principal, key string) (bool, error) {
	return s.assetsOf().CanAccessKey(ctx, p, key)
}

// Cancel delegates to RenderService (the user-facing render cancel; Task 17
// moved the DB CAS + in-flight registry fire behind the RenderCanceler port,
// and the adapters call it through here instead of importing the render
// package).
func (s *ProjectService) Cancel(ctx context.Context, p *webx.Principal, renderID string) (*Render, error) {
	return s.rendersOf().Cancel(ctx, p, renderID)
}

// SubmitRender delegates to RenderService (P1-13): the §4.6 gate order —
// capability → param ranges → snapshot → geometry → quota charge + render row
// + river job + audit in ONE transaction, with the idempotency replay path —
// lives there; the façade keeps the MCP/REST call surface stable.
func (s *ProjectService) SubmitRender(ctx context.Context, p *webx.Principal, projectID string, params RenderParams, expectedVersion *int, submissionKey string) (*Render, error) {
	return s.rendersOf().SubmitRender(ctx, p, projectID, params, expectedVersion, submissionKey)
}

// GetRender delegates to RenderService (status read + REST URL derivation).
func (s *ProjectService) GetRender(ctx context.Context, p *webx.Principal, renderID string) (*Render, error) {
	return s.rendersOf().GetRender(ctx, p, renderID)
}

// ListRenders delegates to RenderService (project render history).
func (s *ProjectService) ListRenders(ctx context.Context, p *webx.Principal, projectID string) ([]Render, error) {
	return s.rendersOf().ListRenders(ctx, p, projectID)
}

// UploadAsset delegates to AssetService (P1-13): the storage+registry upload
// lane — size gate, content-type whitelist, magic-byte check, content-
// addressed Put, registry row, audit — lives in asset_service.go next to the
// registry and reference gate it feeds.
func (s *ProjectService) UploadAsset(ctx context.Context, p *webx.Principal, projectID, filename, contentType string, data []byte, limit int64) (string, error) {
	return s.assetsOf().UploadAsset(ctx, p, projectID, filename, contentType, data, limit)
}

// CanAccessAudioKey is CanAccessKey narrowed to a registered audio asset:
// the write-time audio gate must reject image/font/render keys (a PNG or
// MP4 key in audio.voice.key would only fail later in ffmpeg muxing).
func (s *ProjectService) CanAccessAudioKey(ctx context.Context, p *webx.Principal, key string) (bool, error) {
	if s.pool == nil {
		return false, nil
	}
	var kind string
	err := s.pool.QueryRow(ctx,
		`SELECT kind FROM video_asset WHERE key=$1 AND workspace_id=$2`,
		key, p.WorkspaceID).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return kind == AssetKindAudio, nil
}
