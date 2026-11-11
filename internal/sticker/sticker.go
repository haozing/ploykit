// Package sticker 是贴纸生成域（docs/09-tool-site-dev-plan.md §5）：
// HTTP Mount、任务生命周期、quota/events 接线、模板注册器与 workers 编排。
// 域模式仿 internal/task：类型 + Deps + Mount(mux, Deps, wsMW) + authz 门。
package sticker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/pg"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// authz 权限名（main.go 在 authzCatalog.Register + 角色 Grant 中接线）。
const (
	PermGenerationsRead   = "generations:read"
	PermGenerationsCreate = "generations:create"
)

// 配额维度（§5.7）：主维度 generations_monthly（每任务 1 次）。
// price_/metered_ 前缀是 billing 阶段的钩子位：quota.isQuotaDimKey 对这两类
// 前缀不计数（price_* 是套餐定价、metered_* 是计量出账），第一阶段 billing
// 不接，保留命名约定即可，业务维度勿起成这两类前缀。
const (
	QuotaKeyGenerations    = "generations_monthly"
	QuotaHookPricePrefix   = "price_"
	QuotaHookMeteredPrefix = "metered_"
)

// Storage 是产物存储的最小端口（*storagex.LocalBackend 满足）。
// Open 供域内鉴权路由流式返回产物（P1-1）。
type Storage interface {
	Put(ctx context.Context, key, contentType string, r io.Reader) (storagex.Object, error)
	Open(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error)
	URL(key string) string
}

// Deps 是域装配点。Pool/Quota/Hub/Store/Templates 为运行必需；
// Gen/Cutter/Docs 是生成管线端口（未接真实现时由 fake.go 占位）。
// 方法都定义在 *Deps 上；零值 Deps 可安全注册路由（契约测试挂载）。
type Deps struct {
	Pool  *pgxpool.Pool
	Authz *authz.Authorizer
	Quota QuotaPort
	Hub   HubPort
	Store Storage
	// Templates 是模板数据端口（2026-11-10 真源迁 theme 域 DB，装配侧用
	// theme.Registry 适配；先例 ChatJSONClient）。nil 安全降级为「模板不存在」。
	Templates TemplateSource
	// ThemeGuard 是 create 的 themeId 校验端口（2026-11-10 Phase 2，契约
	// model.go「generations API 增补」；cmd/app 用 theme.Store 适配）。nil +
	// 请求带非空 themeId = 装配缺口 → 500 防御（正常装配不出现）。
	ThemeGuard ThemeGuard
	// ThemeDocSink 是管线完成后的编辑器文档回写端口（Phase 2「管线回写」）。
	// nil = 回写关闭（经典任务/测试壳零值安全）。
	ThemeDocSink ThemeDocSink
	// TemplatesDir 是模板二进制资产根目录（assets/templates/<id>/，id 键控，
	// 见 theme/model.go）：参考图/风格壳回退的磁盘解析根。空 = 关闭磁盘回退。
	TemplatesDir string
	Gen          SheetGenerator
	Cutter       StickerCutter
	Docs         ProjectDocBuilder
	// StyleGen 是 S0/S2 风格化生图端口（docs/10 v2；pipeline.StyleService 满足）。
	// nil = 无风格化通道：S0/S2 跳过，styleId 任务回退模板壳与静态参考。
	StyleGen StyleImageGen
	// LLM 是 DeepSeek 文本/视觉通道（docs/10 v2 §5；*llm.Client 满足）。
	// nil = S1 规划与 D0 识图命名关闭（静态清单 + 现状 label）。
	LLM ChatJSONClient
	// StyleCards 是预设风格卡注册表（与模板注册器同目录约定，style_cards.json）。
	// nil = 无预设卡（POST styleId 预设校验全拒 400）。
	StyleCards *StyleCardSet
	Log        *slog.Logger
	// RetryBackoff 是单张重试退避基数（生产置 2s；测试置 0）。
	RetryBackoff time.Duration
	// WorkerID 是本进程 worker 身份（认领租约 claimed_by / 心跳 / 清扫共用；
	// main.go 用 STICKER_WORK_DIR 下持久化的 uuid 装配，进程重启凭同 id 立即
	// 续跑自己的崩溃任务）。空串自洽（认领与心跳同键），但多实例部署必须配。
	WorkerID string
	// ClaimLease 是认领租约时长；零值取 DefaultClaimLease（15m）。
	ClaimLease time.Duration

	jobs    chan string
	running runningSet
	taskSem chan struct{}
}

// Logger 是引擎的日志最小端口（*slog.Logger 不满足 Printf——用 events.go 的
// Slog() 适配器包一层）。
type Logger interface {
	Printf(format string, args ...any)
}

// Generation 是 generations 表的行视图。
type Generation struct {
	ID            string
	WorkspaceID   string
	TemplateID    string
	StyleID       string
	Status        string
	Manifest      []byte
	ProjectDoc    []byte
	ReservationID string
	CreatedAt     time.Time
}

// manifest 与其槽位条目（§6 manifest 契约：wpx / anchor:[0.5,1] / renderMode /
// mountType，docs/08 §2）。
type manifest struct {
	TaskID     string            `json:"taskId"`
	TemplateID string            `json:"templateId"`
	Status     string            `json:"status"`
	Stickers   []manifestSticker `json:"stickers"`
	Errors     []string          `json:"errors"`
	Capped     bool              `json:"capped,omitempty"`
}

type manifestSticker struct {
	ID            string     `json:"id"`   // "left-01"；图纸模式 "wall_left_furniture-01"
	Face          string     `json:"face"` // 旧模式 left|right|floor；图纸模式 = sheet.ID
	Index         int        `json:"index"`
	Status        string     `json:"status"` // ok|missing
	Wpx           int        `json:"wpx,omitempty"`
	Anchor        [2]float64 `json:"anchor"` // [0.5,1]
	RenderMode    string     `json:"renderMode"`
	MountType     string     `json:"mountType"`
	File          string     `json:"file,omitempty"`
	Thumb         string     `json:"thumb,omitempty"`
	MissingReason *string    `json:"missingReason"`
	// 图纸模式新增（2026-11-11，均 omitempty 可选，G3 同步适配）：
	// wall_decor 资产的中文 label（前缀「墙饰·」，用户可 flip 用于右墙）；
	// rug_floor decal 的 UV 域尺寸（decalUV 按切割件长宽比微调）。
	Label string  `json:"label,omitempty"`
	W     float64 `json:"w,omitempty"`
	H     float64 `json:"h,omitempty"`
}

// FaceProgress 是 GET /generations/{id} 的单面进度。
type FaceProgress struct {
	State       string `json:"state"` // pending|generating|done（面内宫格聚合）
	SheetsDone  int    `json:"sheetsDone"`
	SheetsTotal int    `json:"sheetsTotal"`
	OK          int    `json:"ok"`
}

// Mount 挂载路由（URL 与 docs/09 §6 逐字符一致）。注：贴纸文件路由的
// {face}-{idx}.png 因 Go ServeMux 通配符必须独占整段，注册为 {file} 并在
// handler 内解析——对外 URL 形状不变。
// GET /api/v1/templates 已移交 theme 域（2026-11-10 模板真源迁 DB，本域不再
// 拥有模板面），此处只保留生成任务面。
func Mount(mux webx.Router, d *Deps, wsMW func(http.Handler) http.Handler) {
	d.ensure()

	// authz 门（§6 POST 标注登录态 + workspace 面）。nil Authz 时退化为直通
	// （契约测试用零值 Deps 挂载：路由集必须完整登记，校验留给真实装配）。
	create := func(h http.HandlerFunc) http.HandlerFunc { return h }
	read := create
	if d.Authz != nil {
		create = authz.Require(d.Authz, PermGenerationsCreate)
		read = authz.Require(d.Authz, PermGenerationsRead)
	}
	mux.Handle("POST /api/v1/generations", wsMW(create(webx.P(d.create))))
	mux.Handle("GET /api/v1/generations/{id}", wsMW(read(webx.P(d.get))))
	// P1-1：gen/ 产物收敛为域内鉴权路由。这三条由 <img>/裸 fetch 消费（带不了
	// X-Workspace-Id 头），故不走 wsMW/authz（它们依赖头注入的 workspace 上下文）
	// ——会话认证由 webx.P 兜底（401），租户隔离由 taskOwned 的成员资格判定
	// 兜底（非成员 404），read 权限语义由成员资格蕴含（本工作区成员才可读）。
	mux.Handle("GET /api/v1/generations/{id}/stickers/{file}", webx.P(d.stickerPNG))
	mux.Handle("GET /api/v1/generations/{id}/manifest.json", webx.P(d.manifestJSON))
	mux.Handle("GET /api/v1/generations/{id}/project_doc.json", webx.P(d.projectDocJSON))
}

// ensure 懒初始化内部队列（零值 Deps 注册安全）。
func (d *Deps) ensure() {
	if d.jobs == nil {
		d.jobs = make(chan string, 256)
	}
	if d.taskSem == nil {
		d.taskSem = make(chan struct{}, maxConcurrentTasks)
	}
}

// Enqueue 把任务投给常驻 worker（非阻塞；投递失败由 DB 清扫兜底——
// 任务行 status=pending 就是队列表，channel 只是加速器，与决策 D2 同构）。
func (d *Deps) Enqueue(taskID string) {
	d.ensure()
	select {
	case d.jobs <- taskID:
	default:
		d.log().Warn("sticker: job queue full, sweep will pick task", "task_id", taskID)
	}
}

// identityFor 把 principal 的字符串 id 转成租户通道身份。task/workspace id
// 端到端都是 uuid；解析失败意味着请求没走 workspace 中间件，所有查询本来
// 也匹配不到任何行——按 task 域同款口径转 500。
func identityFor(ws, user string) (pg.Identity, error) {
	wsID, err := uuid.Parse(ws)
	if err != nil {
		return pg.Identity{}, err
	}
	userID, err := uuid.Parse(user)
	if err != nil {
		return pg.Identity{}, err
	}
	return pg.Identity{WorkspaceID: wsID, UserID: userID}, nil
}

// create 处理 POST /api/v1/generations（§6 + docs/10 v2 §4/§6）：校验 →
// quota 预扣 → 事务落三表初始行 → 事件 → 入队 → 202。
// 风格输入（v2）：styleId（预设卡 id 或 "custom"）+ styleBrief（custom 必填）
// + brief（内容主题，可选）——默认全不传 = 经典模板路径（零额外调用）。
func (d *Deps) create(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	var req struct {
		TemplateID string `json:"templateId"`
		StyleID    string `json:"styleId"`
		StyleBrief string `json:"styleBrief"`
		Brief      string `json:"brief"`
		ThemeID    string `json:"themeId"`
	}
	if !webx.DecodeJSON(w, r, &req) {
		return
	}
	tpl, ok := d.template(strings.TrimSpace(req.TemplateID))
	if !ok {
		webx.WriteError(w, http.StatusBadRequest, "TEMPLATE_NOT_FOUND",
			"template not found: "+req.TemplateID, nil)
		return
	}
	// 风格输入校验（docs/10 v2 §4）：styleId=custom → styleBrief 必填；
	// 预设卡须存在（卡集与模板注册器同目录约定）；两段自由文本 ≤200 字。
	// 落库：style_id（default|卡id|custom）+ style_source（template|preset:<id>|custom）
	// + style_brief（JSON{style,brief}，见 stylecards.go encodeStyleInputs）。
	styleID, styleSource, styleText, brief, verr := validateStyleInputs(d.StyleCards, req.StyleID, req.StyleBrief, req.Brief)
	if verr != nil {
		webx.WriteError(w, http.StatusBadRequest, "E_INVALID_STYLE", verr.Error(), nil)
		return
	}
	styleBriefCol := encodeStyleInputs(styleText, brief)

	id, ierr := identityFor(p.WorkspaceID, p.UserID)
	if ierr != nil {
		webx.ErrInternal(w)
		return
	}
	ctx := r.Context()
	taskID := ids.NewV7().String()

	// themeId 校验（2026-11-10 Phase 2，契约 model.go「generations API 增补」）：
	// 非空时须指向本工作区 source=user 的 themes 行（guard 错误一律 400，不泄露
	// 存在性/成因）；不通过则不触 quota。装配缺口（nil guard + 非空 themeId）
	// 是配置错误，按 500 防御。空 themeId = 经典路径（不绑定主题，行为不变）。
	themeID := strings.TrimSpace(req.ThemeID)
	if themeID != "" {
		if d.ThemeGuard == nil {
			webx.ErrInternal(w)
			return
		}
		if terr := d.ThemeGuard.ValidateForGeneration(ctx, id.WorkspaceID, themeID); terr != nil {
			webx.WriteError(w, http.StatusBadRequest, "E_INVALID_THEME",
				"theme not available for generation", nil)
			return
		}
	}

	// quota 预扣（§5.7）：Reserve(wsID, "generations_monthly", 1, taskID, {TTL:1h})，
	// 幂等键 = taskID（同任务重放不重复扣）。
	res, err := d.Quota.Reserve(ctx, p.WorkspaceID, QuotaKeyGenerations, 1, taskID, ReserveOpts{TTL: ReserveTTL})
	if err != nil {
		var we *webx.Error
		if errors.As(err, &we) && we.Code == "E_QUOTA_EXHAUSTED" {
			// §6：402 QUOTA_EXCEEDED（limit_mode=soft 的 429 分支留 billing 阶段）。
			webx.WriteError(w, http.StatusPaymentRequired, "QUOTA_EXCEEDED",
				"monthly generation quota exhausted", nil)
			return
		}
		webx.WriteErr(w, err)
		return
	}

	if insertErr := d.insertTask(ctx, id, taskID, p.WorkspaceID, tpl, styleID, styleSource, styleBriefCol, themeID, res.ReservationID); insertErr != nil {
		// 预扣已成功但任务没建出来：立刻返还，不留悬挂预留（TTL 兜底之外的快路径）。
		if _, rerr := d.Quota.ReleaseReservation(ctx, res.ReservationID, 1, releaseIDemKey+taskID); rerr != nil {
			d.log().Warn("sticker: release reservation after insert failure",
				"task_id", taskID, "err", rerr)
		}
		webx.ErrInternal(w)
		return
	}

	d.recordEvent(ctx, p.WorkspaceID, taskID, EvTaskCreated, map[string]any{
		"templateId": tpl.ID, "styleId": styleID, "styleSource": styleSource,
		"themeId": themeID,
	})
	d.Enqueue(taskID)

	webx.WriteJSON(w, http.StatusAccepted, createResponse{
		TaskID: taskID,
		Status: StatusPending,
		Events: "ws:///ws?scope=workspace",
	})
}

// createResponse 是 POST /api/v1/generations 的 202 响应体（§6）。
type createResponse struct {
	TaskID string `json:"taskId"`
	Status string `json:"status"`
	Events string `json:"events"`
}

// template 按 id 取模板；nil 注册器安全降级为「不存在」。
func (d *Deps) template(id string) (Template, bool) {
	if d.Templates == nil {
		return Template{}, false
	}
	return d.Templates.Get(id)
}

// insertTask 一个事务落三表初始行：generations(pending) + 宫格行 + 全部槽位
// （missing 初始）。旧模式：3 面 × 4 宫格（expected 由 §5.3 布局固定 1×6+3×4）
// × 18 槽；图纸模式（2026-11-11）：每张图纸一行——face 列存 sheet.ID（schema
// 不动），sheet 列存 1..N，expected=Count——每张 Count 个槽位。
// docs/10 v2（迁移 1013）：style_id（default|卡id|custom）+ style_source
// （template|preset:<id>|custom）+ style_brief（JSON{style,brief}，空 = NULL）。
// Phase 2（迁移 1018）：theme_id 绑定用户主题（空 = NULL；worker 认领后凭它回写）。
func (d *Deps) insertTask(ctx context.Context, id pg.Identity, taskID, wsID string, tpl Template,
	styleID, styleSource, styleBrief, themeID string, reservationID string) error {
	return pg.WithTenant(ctx, d.Pool, id, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO generations (id, workspace_id, template_id, style_id, style_source, style_brief, theme_id, status, reservation_id)
			VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), NULLIF($7, ''), $8, $9)`,
			taskID, wsID, tpl.ID, styleID, styleSource, styleBrief, themeID, StatusPending, reservationID); err != nil {
			return err
		}
		if len(tpl.Sheets) > 0 {
			for si, sp := range tpl.Sheets {
				count := sp.Count
				if count <= 0 {
					count = DefaultSheetCount
				}
				if _, err := tx.Exec(ctx, `
					INSERT INTO generation_sheets (task_id, face, sheet, expected, state, attempt)
					VALUES ($1, $2, $3, $4, $5, 0)`,
					taskID, sp.ID, si+1, count, SheetPending); err != nil {
					return err
				}
				for idx := 1; idx <= count; idx++ {
					if _, err := tx.Exec(ctx, `
						INSERT INTO generation_stickers (task_id, face, idx, status)
						VALUES ($1, $2, $3, $4)`,
						taskID, sp.ID, idx, StickerMissing); err != nil {
						return err
					}
				}
			}
			return nil
		}
		for _, face := range FaceNames {
			for sheet := 1; sheet <= SheetsPerFace; sheet++ {
				if _, err := tx.Exec(ctx, `
					INSERT INTO generation_sheets (task_id, face, sheet, expected, state, attempt)
					VALUES ($1, $2, $3, $4, $5, 0)`,
					taskID, face, sheet, sheetExpected(sheet), SheetPending); err != nil {
					return err
				}
			}
			slots := tpl.Faces[face].Slots
			if slots <= 0 {
				slots = DefaultSlots
			}
			for idx := 1; idx <= slots; idx++ {
				if _, err := tx.Exec(ctx, `
					INSERT INTO generation_stickers (task_id, face, idx, status)
					VALUES ($1, $2, $3, $4)`,
					taskID, face, idx, StickerMissing); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// get 处理 GET /api/v1/generations/{id}（§6 全量对账端点）。
// 租户隔离双保险（审计 P0-1）：租户 GUC 通道（TenantScan）+ 显式
// workspace_id 谓词——不再单点押注 RLS（dev 库 superuser+BYPASSRLS 会令
// FORCE RLS 静默失效）。
func (d *Deps) get(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	id, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	ctx := r.Context()
	taskID := r.PathValue("id")

	var g Generation
	err = pg.TenantScan(ctx, d.Pool, id, `
		SELECT g.id, g.workspace_id::text, g.template_id, g.style_id, g.status, g.manifest, g.project_doc, COALESCE(g.reservation_id,''), g.created_at
		FROM generations g WHERE g.id = $1 AND g.workspace_id = $2`,
		[]any{taskID, p.WorkspaceID},
		&g.ID, &g.WorkspaceID, &g.TemplateID, &g.StyleID, &g.Status, &g.Manifest, &g.ProjectDoc, &g.ReservationID, &g.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		webx.WriteError(w, http.StatusNotFound, "TASK_NOT_FOUND", "generation task not found", nil)
		return
	}
	if err != nil {
		webx.ErrInternal(w)
		return
	}

	resp := getResponse{
		TaskID:   g.ID,
		Status:   g.Status,
		Manifest: json.RawMessage(g.Manifest),
		Progress: map[string]*FaceProgress{},
	}
	if g.ProjectDoc != nil {
		u := d.publicURL("gen/" + g.ID + "/project_doc.json")
		resp.ProjectDocURL = &u
	}
	// 进度按模板形状播种：图纸模式 key=sheet.ID（G3 适配），旧模式 key=三面。
	tpl, _ := d.template(g.TemplateID)
	if err := d.fillProgress(ctx, id, taskID, tpl, resp.Progress); err != nil {
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, resp)
}

// getResponse 是 GET /api/v1/generations/{id} 的响应体（§6）。
type getResponse struct {
	TaskID        string                   `json:"taskId"`
	Status        string                   `json:"status"`
	Progress      map[string]*FaceProgress `json:"progress"`
	Manifest      json.RawMessage          `json:"manifest"`
	ProjectDocURL *string                  `json:"projectDocUrl"`
}

// fillProgress 汇总宫格/贴纸进度：旧模式 key = 三面（progress.{left,right,floor}），
// 图纸模式 key = sheet.ID（progress.{wall_left_furniture,...}，G3 同步适配）。
// 仅在 get 已按 workspace 校验过任务归属后调用；查询同走租户通道（子表无
// workspace 列，经 generations 的租户作用域间接限定，与 1008 的口径一致）。
func (d *Deps) fillProgress(ctx context.Context, id pg.Identity, taskID string, tpl Template, out map[string]*FaceProgress) error {
	if len(tpl.Sheets) > 0 {
		for _, sp := range tpl.Sheets {
			out[sp.ID] = &FaceProgress{State: SheetPending, SheetsTotal: 1}
		}
	} else {
		for _, face := range FaceNames {
			out[face] = &FaceProgress{State: SheetPending, SheetsTotal: SheetsPerFace}
		}
	}
	return pg.WithTenant(ctx, d.Pool, id, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT face, state, count(*) FROM generation_sheets WHERE task_id = $1 GROUP BY face, state`,
			taskID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var face, state string
			var n int
			if err := rows.Scan(&face, &state, &n); err != nil {
				rows.Close()
				return err
			}
			if fp, ok := out[face]; ok {
				if state == SheetDone {
					fp.SheetsDone += n
				}
				if state == SheetGenerating || state == SheetCutting {
					fp.State = StatusGenerating
				}
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, fp := range out {
			if fp.State != StatusGenerating && fp.SheetsDone >= fp.SheetsTotal {
				fp.State = SheetDone
			}
		}
		okRows, err := tx.Query(ctx, `
			SELECT face, count(*) FROM generation_stickers WHERE task_id = $1 AND status = $2 GROUP BY face`,
			taskID, StickerOK)
		if err != nil {
			return err
		}
		defer okRows.Close()
		for okRows.Next() {
			var face string
			var n int
			if err := okRows.Scan(&face, &n); err != nil {
				return err
			}
			if fp, ok := out[face]; ok {
				fp.OK = n
			}
		}
		return okRows.Err()
	})
}

// stickerFileRe 解析贴纸文件名 {face}-{idx}.png（§5.8 命名）。face 段兼容
// 旧三面（left|right|floor）与图纸模式 sheet.ID（如 wall_left_furniture，
// 小写标识符 + 下划线）；未知前缀由落库查询兜底 404（同错误码）。
var stickerFileRe = regexp.MustCompile(`^([a-z][a-z0-9_]*)-(\d{2})\.png$`)

// stickerPNG 处理 GET /api/v1/generations/{id}/stickers/{file}：
// 校验文件名 → 查行（租户 GUC + 显式 workspace 谓词双保险）→ 域内流式返回
// PNG（P1-1：不再 302 匿名 /uploads/）。
func (d *Deps) stickerPNG(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	m := stickerFileRe.FindStringSubmatch(r.PathValue("file"))
	if m == nil {
		webx.WriteError(w, http.StatusNotFound, "STICKER_NOT_FOUND",
			"sticker file must be {left|right|floor}-{2-digit-index}.png", nil)
		return
	}
	face := m[1]
	idx, _ := strconv.Atoi(m[2])

	// 租户通道：经 1012 SD 函数取「会话用户可读的任务所属 workspace」（成员
	// 资格已隐含校验），再以它设 GUC 查贴纸行（generations FORCE RLS 需要）。
	wsID, ok := d.taskWorkspaceForUser(r, w, p, r.PathValue("id"))
	if !ok {
		return
	}
	userID, err := uuid.Parse(p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	id := pg.Identity{WorkspaceID: wsID, UserID: userID}
	var file, status string
	err = pg.TenantScan(r.Context(), d.Pool, id, `
		SELECT s.file, s.status
		FROM generation_stickers s JOIN generations g ON g.id = s.task_id
		WHERE s.task_id = $1 AND s.face = $2 AND s.idx = $3 AND g.workspace_id = $4`,
		[]any{r.PathValue("id"), face, idx, wsID}, &file, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		webx.WriteError(w, http.StatusNotFound, "STICKER_NOT_FOUND", "sticker not produced yet", nil)
		return
	}
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if status != StickerOK || file == "" {
		webx.WriteError(w, http.StatusNotFound, "STICKER_NOT_FOUND", "sticker not produced yet", nil)
		return
	}
	d.serveObject(w, r, file, "image/png")
}

// manifestJSON 处理 GET /api/v1/generations/{id}/manifest.json：先按租户校验
// 任务归属，再从存储流式返回 manifest（§6：manifest 永远最后写，存在即完成）。
func (d *Deps) manifestJSON(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if !d.taskOwned(r, w, p, r.PathValue("id")) {
		return
	}
	d.serveObject(w, r, manifestKey(r.PathValue("id")), "application/json")
}

// projectDocJSON 处理 GET /api/v1/generations/{id}/project_doc.json：同上。
func (d *Deps) projectDocJSON(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if !d.taskOwned(r, w, p, r.PathValue("id")) {
		return
	}
	d.serveObject(w, r, projectDocKey(r.PathValue("id")), "application/json")
}

// taskOwned 报告「会话用户 ∈ 任务所属工作区成员」。产物 GET（manifest/
// project_doc/stickers）由浏览器 <img>/裸 fetch 消费，带不了 X-Workspace-Id
// 头，故不走 wsMW 的头判定，改经 1011 的 SECURITY DEFINER 窄口径函数做
// 成员资格判定（隔离强度不变：非成员/不存在一律 404，不泄露任务存在性）。
func (d *Deps) taskOwned(r *http.Request, w http.ResponseWriter, p *webx.Principal, taskID string) bool {
	userID, err := uuid.Parse(p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return false
	}
	if d.Pool == nil {
		webx.WriteError(w, http.StatusNotFound, "TASK_NOT_FOUND", "generation task not found", nil)
		return false
	}
	var ok bool
	if err := d.Pool.QueryRow(r.Context(),
		`SELECT app.sticker_user_can_read_task($1, $2)`, taskID, userID).Scan(&ok); err != nil {
		webx.ErrInternal(w)
		return false
	}
	if !ok {
		webx.WriteError(w, http.StatusNotFound, "TASK_NOT_FOUND", "generation task not found", nil)
		return false
	}
	return true
}

// taskWorkspaceForUser 会话用户对任务的读取授权（1012 SD 函数）：成员 → 返回
// 任务所属 workspace uuid；非成员/不存在 → 写 404 并返回 false（不泄露存在性）。
func (d *Deps) taskWorkspaceForUser(r *http.Request, w http.ResponseWriter, p *webx.Principal, taskID string) (uuid.UUID, bool) {
	userID, err := uuid.Parse(p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return uuid.Nil, false
	}
	if d.Pool == nil {
		webx.WriteError(w, http.StatusNotFound, "TASK_NOT_FOUND", "generation task not found", nil)
		return uuid.Nil, false
	}
	var wsID uuid.UUID
	if err := d.Pool.QueryRow(r.Context(),
		`SELECT app.sticker_task_workspace_for_user($1, $2)`, taskID, userID).Scan(&wsID); err != nil {
		webx.ErrInternal(w)
		return uuid.Nil, false
	}
	if wsID == uuid.Nil {
		webx.WriteError(w, http.StatusNotFound, "TASK_NOT_FOUND", "generation task not found", nil)
		return uuid.Nil, false
	}
	return wsID, true
}

// serveObject 从存储读对象并流式返回（P1-1 域内读取的公共尾段）。
func (d *Deps) serveObject(w http.ResponseWriter, r *http.Request, key, contentType string) {
	if d.Store == nil {
		webx.ErrInternal(w)
		return
	}
	rc, obj, err := d.Store.Open(r.Context(), key)
	if err != nil {
		webx.WriteError(w, http.StatusNotFound, "ARTIFACT_NOT_FOUND", "artifact not produced yet", nil)
		return
	}
	defer rc.Close()
	ct := contentType
	if obj.ContentType != "" {
		ct = obj.ContentType
	}
	w.Header().Set("Content-Type", ct)
	if obj.Size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(obj.Size, 10))
	}
	// 产物按 task 归属鉴权后内容不变（重 roll 会覆盖同 key），私有缓存即可。
	// 【2026-11-11 加载优化】60s → 24h：key 按 taskId 隔离、任务终态后不可变，
	// 60s 会让用户每次重开编辑器整量重拉 ~7MB 贴纸件；生成期内的重 roll 覆盖
	// 只发生在任务被消费之前（编辑器尚未拉过旧件），24h 窗口无可见陈旧风险。
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}

// ProtectUploads 给 GET /uploads/ 挂载加 gen/ 前缀守卫（P1-1 的纵深防御层）：
// /uploads/gen/{taskId}/... 要求已登录会话且任务属于其工作区，否则 404——
// 域内鉴权路由（stickers/manifest/project_doc）是正规读取面，这里封死直连
// 存储 key 的匿名读取（历史 manifest 里落过的 /uploads/gen/ URL 也一并兜住）。
// 非 gen/ 前缀（avatars 等公共面）原样放行。
func (d *Deps) ProtectUploads(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, "/uploads/gen/")
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		taskID, _, _ := strings.Cut(rest, "/")
		p := webx.PrincipalFromRequest(r)
		if d.Pool == nil || taskID == "" || p == nil {
			// 未登录/路径不完整一律 404（与不存在同形，不泄露目录结构）。
			webx.WriteError(w, http.StatusNotFound, "TASK_NOT_FOUND", "generation task not found", nil)
			return
		}
		// 成员资格经 1012 SD 函数判定（<img> 带不了 workspace 头）；非成员 404。
		if _, ok := d.taskWorkspaceForUser(r, w, p, taskID); !ok {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// listTemplates 处理器已随 GET /api/v1/templates 移交 theme 域
// （2026-11-10 模板真源迁 DB：theme.Mount 的公开模板面接管，DTO 契约不变）。
