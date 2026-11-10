// Package theme — 统一模板域模型契约（2026-11-10 架构重构，ADR：docs/adr-themes-db-2026-11-10.md）。
//
// 本文件是重构的**唯一契约**（orchestrator 钉死，五方 agent 照此实现，勿改本文件；
// 契约有缺口如实上报，不许私下扩展）。核心决策：
//
//	结构化内容（清单/规划/编辑器文档/状态）真源 = themes 表（DB）；
//	二进制资产（PNG/og）真源 = 磁盘 assets/templates/<id>/（id 键控），
//	经 build 期 sync 导出为 web/public/templates 静态伺服缓存；
//	URL 全域 id 寻址（?template=<id> / ?task=<taskId>）；?project= 退役。
//	「公共 vs 私有」= workspace_id 是否为 NULL + status，不再是两个存储系统；
//	「晋升」= UPDATE workspace_id=NULL, status='published'，不再是搬文件。
//
// 开发阶段明确不做的兼容：旧 ?project= 深链、user_themes 旧表（迁移 1017 直接
// DROP 重建为 themes）、sticker 文件版 TemplateRegistry（删除，换 DB Registry）。
package theme

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// ---- 枚举 ----

// Source 区分内置种子模板与用户自建主题。
type Source string

const (
	SourceBuiltin Source = "builtin" // 启动期从 assets 种子导入，workspace_id=NULL
	SourceUser    Source = "user"    // 用户分析创建，workspace_id=所属工作区
)

// Status 是公共晋升生命周期；用户私有行的可见性只由 workspace_id 决定，
// status 对它们恒为 StatusReview（待晋升语义）。
type Status string

const (
	StatusDraft     Status = "draft"
	StatusReview    Status = "review"
	StatusPublished Status = "published"
)

// ---- 行模型 ----

// Theme 是 themes 表一行的内存形状。三个 jsonb 文档各服务一个消费者：
// Manifest（生成管线/列表 DTO：faces+sheets+refs，builtin=template.json 原文）、
// Spec（规划产物 ThemeSpec，用户主题必填、builtin 可空）、
// ProjectDoc（编辑器 ProjectDoc，project.template.json 原文，builtin 必填）。
type Theme struct {
	ID          string
	WorkspaceID *uuid.UUID // nil = 内置/全局（晋升后同样置 nil）
	Source      Source
	Status      Status
	Name        string
	SourceText  string // 用户原始输入；builtin 为空
	Manifest    json.RawMessage
	Spec        json.RawMessage // 可空
	ProjectDoc  json.RawMessage // 可空（builtin 必填）
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// SeedTheme 是启动期种子输入（从 assets/templates/<id>/ 读出）。
type SeedTheme struct {
	ID         string
	Name       string
	Manifest   json.RawMessage // template.json 字节
	ProjectDoc json.RawMessage // project.template.json 字节
}

// ---- 错误语义 ----

// ErrNotFound：Get/GetForWorkspace 未命中（跨工作区同形，路由层统一 404）。
var ErrNotFound = errors.New("theme: not found")

// ---- Store 契约（Agent A 实现 store.go；迁移 DDL 见文件尾） ----

// Store 是统一主题存储。可见性规则（唯一，路由层不再各写各的）：
//
//	行可见 ⇔ (workspace_id IS NULL AND status='published') OR workspace_id = 当期工作区
//
// 匿名公开读走前一支（无 GUC）；工作区读写走租户 GUC 通道（pg.TenantExec，
// 1010 双保险纪律）且 SQL 显式带 workspace_id 谓词。
type Store interface {
	// SeedBuiltin 幂等种入内置模板（ON CONFLICT (id) DO NOTHING——DB 即真源，
	// 重启不改写已存在行；要重种子手动删行）。source=builtin, status=published。
	SeedBuiltin(ctx context.Context, seeds []SeedTheme) error

	// Get 裸取一行（registry/管理面用，不做可见性过滤）。
	Get(ctx context.Context, id string) (Theme, error)

	// ListPublished 列出全局已发布且 manifest≠'{}' 的行（货架语义：无清单的
	// 晋升主题可按 id 寻址但不占货架），created_at ASC。
	ListPublished(ctx context.Context) ([]Theme, error)

	// GetPublic 取一行当且仅当（workspace_id IS NULL AND status='published'）。
	// 公开详情/project_doc 端点数据源；未命中返回 ErrNotFound。
	GetPublic(ctx context.Context, id string) (Theme, error)

	// 工作区四件套（1010 双保险：GUC 通道 + 显式 workspace_id 谓词）。
	ListByWorkspace(ctx context.Context, ws uuid.UUID) ([]Theme, error)
	GetForWorkspace(ctx context.Context, ws uuid.UUID, id string) (Theme, error)
	CreateUserTheme(ctx context.Context, ws uuid.UUID, t *Theme) error
	DeleteForWorkspace(ctx context.Context, ws uuid.UUID, id string) error
	CountByWorkspace(ctx context.Context, ws uuid.UUID) (int, error)

	// ---- Phase 2 增补（见文件尾「Phase 2/3 契约增补」） ----

	// SetProjectDoc 回写编辑器文档（管线完成回写，服务通道跨租户；
	// UPDATE project_doc, updated_at WHERE id —— 行不存在返回 ErrNotFound）。
	SetProjectDoc(ctx context.Context, id string, doc json.RawMessage) error

	// ListByStatus 管理面列表（服务通道跨租户，updated_at DESC）。
	ListByStatus(ctx context.Context, status Status) ([]Theme, error)

	// Promote 晋升：UPDATE status='published', workspace_id=NULL WHERE id 且
	// project_doc IS NOT NULL（无文档拒绝 → ErrNoProjectDoc）；幂等（已发布再
	// promote = no-op 成功）。
	Promote(ctx context.Context, id string) (Theme, error)
}

// ErrNoProjectDoc：Promote 目标行还没有可发布的编辑器文档。
var ErrNoProjectDoc = errors.New("theme: project doc missing")

// ---- Registry 契约（Agent B 实现 registry.go） ----

// Template 是 registry 输出的模板投影视图（faces 从 Manifest 解析）。
// TemplateFace 与旧 sticker.templateListDTO 的 faces 元素同形 {slots int}。
type TemplateFace struct {
	Slots int `json:"slots"`
}

type Template struct {
	ID         string                  `json:"id"`
	Name       string                  `json:"name"`
	PreviewURL string                  `json:"previewUrl"`
	Faces      map[string]TemplateFace `json:"faces"`
	Manifest   json.RawMessage         // 原始清单（管线消费；DTO 不输出）
}

// Registry 是 DB 背书的模板注册表（替代原 sticker 文件版 TemplateRegistry）。
// 方法名钉死：main.go 装配处与 sticker.TemplateSource 消费方直接满足/适配。
// 实现落位 registry.go（Agent B）：Registry 类型与 NewRegistry/Get/List/
// ProjectDocRaw 的签名逐字钉死不变；此处原桩实现已搬移（同包禁止重复
// 声明，搬移不改任何契约语义）。

// ---- HTTP 端点契约（Agent B 实现 routes.go 重构） ----

// Deps 重新装配（Mount 签名不变：Mount(mux, d, wsMW)）。
// 	Llm 可 nil（分析器词表兜底）；Registry 为运行必需；Quota/权限常量沿用现值。
// 端点面（错误信封沿用 webx 扁平三键）：
//
//	公开（无登录，走公开读，不挂 wsMW）：
//	  GET  /api/v1/templates                      → {"templates":[Template JSON]}（List）
//	  GET  /api/v1/templates/{id}                 → {"template":Template JSON}｜404 THEME_NOT_FOUND
//	  GET  /api/v1/templates/{id}/project_doc     → ProjectDoc 原文 JSON｜404
//	工作区（登录 + wsMW + 权限 themes:read/create，配额/上限/分析流行为 1:1 保留）：
//	  POST   /api/v1/themes {"sourceText"}        → 201 {"theme":DTO}（分析→建行 status=review）
//	  GET    /api/v1/themes                       → {"themes":[DTO]}
//	  GET    /api/v1/themes/{id}                  → {"theme":DTO,"prompts":Prompts}
//	  DELETE /api/v1/themes/{id}                  → 204
//	DTO：{"id","name","sourceText","spec","createdAt","updatedAt"}（camelCase，同今日）。
//	错误码沿用：E_INVALID_INPUT / E_THEME_LIMIT / THEME_NOT_FOUND / QUOTA_EXCEEDED。
//
// 注意：原 sticker.Mount 里的 GET /api/v1/templates 由本域接管（Agent C 拆除旧处理器）。

// ---- 迁移 DDL 契约（Agent A 誊写为 cmd/app/migrations/1017_themes_unified.{up,down}.sql） ----
//
//	up：
//	  CREATE TABLE IF NOT EXISTS themes (
//	    id           text PRIMARY KEY,
//	    workspace_id uuid REFERENCES workspace(id) ON DELETE CASCADE,
//	    source       text NOT NULL CHECK (source IN ('builtin','user')),
//	    status       text NOT NULL DEFAULT 'published' CHECK (status IN ('draft','review','published')),
//	    name         text NOT NULL,
//	    source_text  text NOT NULL DEFAULT '',
//	    manifest     jsonb NOT NULL DEFAULT '{}'::jsonb,
//	    spec         jsonb,
//	    project_doc  jsonb,
//	    created_at   timestamptz NOT NULL DEFAULT now(),
//	    updated_at   timestamptz NOT NULL DEFAULT now()
//	  );
//	  CREATE INDEX IF NOT EXISTS idx_themes_ws_created
//	    ON themes(workspace_id, created_at DESC) WHERE workspace_id IS NOT NULL;
//	  CREATE INDEX IF NOT EXISTS idx_themes_published
//	    ON themes(status) WHERE workspace_id IS NULL;
//	  -- RLS 照 1008 口径：ENABLE + FORCE + 单条 USING 策略
//	  --   USING/FOR CHECK: workspace_id IS NULL AND status='published'
//	  --                    OR workspace_id = app.workspace_id()
//	  -- 注意先核验 app.workspace_id() 在 GUC 未设时的行为（应为 NULL 不报错，
//	  -- current_setting(...,true) 语义）；若其缺失时报错则拆两条策略并在注释说明。
//	  DROP TABLE IF EXISTS user_themes;  -- 开发期弃兼容（1016 退役，down 不恢复）
//	down：DROP TABLE IF EXISTS themes;（不重建 user_themes——开发期无回滚义务，注释说明）

// ---- Phase 2/3 契约增补（2026-11-10 第二轮；实现方见各小节标注） ----
//
// 目标：管线产物回写 themes 行（用户主题闭环到「可晋升」），审核面 API+UI，
// 导出链（DB→文件快照供构建）。旧版兼容仍不背。

// ---- 迁移 1018（Agent 1 誊写为 cmd/app/migrations/1018_generation_theme_id.{up,down}.sql） ----
//
//	up：
//	  ALTER TABLE generations ADD COLUMN IF NOT EXISTS theme_id text;
//	  -- 认领函数补返回 theme_id（worker 回写时需要知道写入哪一行）：
//	  CREATE OR REPLACE FUNCTION app.sticker_claim_generation(...) RETURNS TABLE
//	    (..., theme_id text) —— 照 1010 原函数体逐字扩展 RETURNING g.theme_id；
//	  GRANT EXECUTE ... TO PUBLIC;（照 1010 口径）
//	down：ALTER TABLE generations DROP COLUMN IF EXISTS theme_id;
//	  （函数不回滚——down 注释说明开发期无回滚义务）

// ---- generations API 增补（Agent 1，internal/sticker/sticker.go create） ----
//
//	POST /api/v1/generations body 增可选字段 themeId string：
//	  非空时校验（→ 400 E_INVALID_THEME "theme not available for generation"）：
//	    Store.Get(themeId) 命中 且 行.workspace_id==当期工作区 且 行.source=='user'；
//	  插入 generations 行带 theme_id；EvTaskCreated payload 增 themeId。
//	守卫端口（consumer-side，照 TemplateSource 先例）：
//	  type ThemeGuard interface {
//	    ValidateForGeneration(ctx context.Context, wsID uuid.UUID, themeID string) error
//	  }
//	（internal/sticker/ports.go 定义；cmd/app/theme_sticker.go 适配 theme.Store）
//	worker 侧：claim 返回的 theme_id 进 RunInput.ThemeID。

// ---- 管线回写（Agent 1，internal/sticker/orchestrator.go + ports.go） ----
//
//	写回端口（consumer-side，避免 sticker import theme）：
//	  type ThemeDocSink interface {
//	    SetProjectDoc(ctx context.Context, themeID string, doc []byte) error
//	  }
//	时点：execute() 内 BuildProjectDoc 成功后，若 RunInput.ThemeID != "" →
//	sink.SetProjectDoc（best-effort：失败 log.Warn + theme_doc_written 失败事件，
//	不影响任务终态）；成功发 theme_doc_written 事件（payload 含 themeId）。
//	main.go 适配 theme.Store → sticker.ThemeDocSink；Deps 增 ThemeDocSink 字段。

// ---- 审核面端点（Agent 2，internal/theme/routes.go Mount 内追加） ----
//
//	权限：新常量 PermThemesAdmin = "themes:admin"（routes.go 定义；main.go 在
//	authzCatalog.Register + Owner/Admin 角色组接线，Member 不授——Agent 1 main.go）。
//	管理端点（登录 + 权限门，跨工作区，不挂 wsMW——照现有 admin 路由挂法）：
//	  GET  /api/v1/admin/themes?status=review|draft|published
//	     → {"themes":[AdminDTO]}（Store.ListByStatus）
//	  GET  /api/v1/admin/themes/{id}
//	     → {"theme":AdminDTO,"spec":...,"prompts":Prompts|null}（Store.Get 裸取）
//	  POST /api/v1/admin/themes/{id}/promote
//	     → 200 {"theme":AdminDTO}｜400 E_NO_PROJECT_DOC｜404 THEME_NOT_FOUND
//	AdminDTO：{"id","name","source","status","workspaceId"(string|null),
//	           "sourceText","hasProjectDoc"(bool),"createdAt","updatedAt"}。

// ---- Phase 3 导出链（Agent 4） ----
//
//	cmd/themeexport：读 Store（ListPublished + Get 补 manifest 空的 published 行）
//	把 published 行的 manifest→template.json、project_doc→project.template.json
//	写出到 -out 目录（默认 data/theme-export/，data/ 已 gitignore）；每行一目录
//	<out>/<id>/；缺 doc 缺 manifest 的行 warn 跳过。构建链：Makefile prerender
//	前插 themeexport 步骤；cmd/render dirTemplateSource 改多根查找
//	（快照目录优先、assets 回退），同批文件双源一致。
