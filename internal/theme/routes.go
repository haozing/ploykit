// routes.go 是统一模板域的 HTTP 面（2026-11-10 架构重构）：公开模板读三端点
// （无登录、不挂 wsMW/authz——照 sticker 公开面挂法）+ 工作区用户主题四端点
// （登录 + wsMW + authz 门 + webx.P）+ 审核面三端点（登录 + adminhttp.PlatformAdminGuard 平台管理员身份门——
// 跨工作区、不挂 wsMW——身份来自 main.go 全局 webx.Authenticate 链）。
// 错误信封统一 webx 扁平三键。
//
// 工作区四端点行为自旧 routes.go 1:1 迁移（存储调用从旧 pgxpool store 换成
// model.go 的 Store 接口）：空串预检 400、E_INVALID_INPUT 映射 InputError、
// E_THEME_LIMIT 存量上限走 Store.CountByWorkspace、lazyGrant 按 quota.Period
// 惰性授予、Reserve/Settle/Release 轨迹（同步创建：成功即结算、失败即返还）、
// AnalyzeTheme → CreateUserTheme(status=review, source=user)、详情带
// AssemblePrompts。DTO 形状不变（{"id","name","sourceText","spec",
// "createdAt","updatedAt"}）。
package theme

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	adminhttp "github.com/haozing/ploykit/admin/adapters/http" // 平台管理员门（审核面）
	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"
)

// authz 权限名（main.go 在 authzCatalog.Register + 角色 Grant 中接线）。
// 审核面不走 authz 角色：工作区角色 ≠ 全局运营权（任何个人工作区主人都是
// Owner，按角色授予则人人可晋升任意主题 = 提权）——改用身份级平台管理员门
// adminhttp.PlatformAdminGuard（与框架 admin 域/UI RequirePlatformAdmin 同源）。
const (
	PermThemesRead   = "themes:read"
	PermThemesCreate = "themes:create"
)

// 配额维度：themes_monthly（每次主题分析扣 1，形状照 generations_monthly；
// price_/metered_ 前缀是 billing 钩子位，业务维度勿起成这两类前缀）。
const QuotaKeyThemes = "themes_monthly"

// DefaultMonthlyThemeQuota 是 dev 租户每月额度（同 generations 的 5；正式
// 套餐限额走 plan.limits，create 路径按月惰性授予时引用）。
const DefaultMonthlyThemeQuota = 5

// reserveTTL 是配额预留的存活期（进程崩溃由 TTL 兜底，照 sticker.ReserveTTL）。
const reserveTTL = time.Hour

// 幂等键前缀（+ themeID，同键重放 = 幂等，照 sticker/events.go 口径）。
const (
	settleIDemKey  = "settle:"
	releaseIDemKey = "release:"
)

// 错误码（webx 扁平三键错误体信封）。
const (
	codeInvalidInput   = "E_INVALID_INPUT"
	codeThemeLimit     = "E_THEME_LIMIT"
	codeNotFound       = "THEME_NOT_FOUND"
	codeQuotaExhausted = "QUOTA_EXCEEDED"
	codeNoProjectDoc   = "E_NO_PROJECT_DOC"
)

// QuotaPort 是主题配额的最小端口（*quota.Service 满足；独立定义不 import
// sticker 域，形状照 sticker.QuotaPort——预扣 → 成功结算 / 失败返还）。
type QuotaPort interface {
	// Grant 是按月余量的惰性授予（quota.Service.Grant；(ws,key,reason,refID)
	// 唯一索引幂等）。见 create 里的 lazyGrant 注释——存量工作区没有建档期
	// grant，Free 套餐 plan.limits 也不含本维度，不补发则 Reserve 恒 402。
	Grant(ctx context.Context, workspaceID, key, reason, refID string, amount int, now time.Time) (bool, error)
	Reserve(ctx context.Context, workspaceID, key string, amount int64, idemKey string, opts ReserveOpts) (ReserveResult, error)
	Settle(ctx context.Context, reservationID string, actual int64, idemKey string) (SettleResult, error)
	ReleaseReservation(ctx context.Context, reservationID string, amount int64, idemKey string) (ReleaseResult, error)
}

// ReserveOpts / ReserveResult / SettleResult / ReleaseResult 复用 quota 包的
// 类型定义（类型别名，避免端口签名与 quota.Service 结构漂移）。
type (
	ReserveOpts   = quota.ReserveOpts
	ReserveResult = quota.ReserveResult
	SettleResult  = quota.SettleResult
	ReleaseResult = quota.ReleaseResult
)

// Deps 是域装配点。Store/Registry 为运行必需（nil 时公开/工作区读面降级
// 空态或 404、写面显式 500——校验面在触达之前全部完成，零值 Deps 可安全
// 注册路由）；LLM 可为 nil（DeepSeek 未配置 → 分析走词表兜底，不 500）；
// Quota 为运行必需。
//
// Authz 契约缺口说明（上报）：任务书的 Deps 字段清单未列 Authz，但端点面
// 契约钉死「工作区四端点 = 登录 + wsMW + 权限 themes:read/create」（model.go
// 端点表），且 Mount 签名钉死（无法在 main.go 按路由补挂权限中间件）——
// 故保留旧 Deps.Authz 字段承载权限门，值语义与旧 routes.go 完全一致。
type Deps struct {
	Store    Store
	Registry *Registry
	Authz    *authz.Authorizer
	// LLM 是 DeepSeek 文本通道（*llm.Client 满足 ChatJSONer）。nil = 分析走
	// 词表兜底（spec.Fallback = true），主题创建仍可用。
	LLM   ChatJSONer
	Quota QuotaPort
	Log   *slog.Logger
}

// Mount 挂载路由。公开三端点不挂 wsMW/authz（匿名可读，模板选择页/落地页
// 消费；sticker.Mount 的 GET /api/v1/templates 公开面同款，旧处理器由该域
// 拆除后本域接管同一 URL）；工作区四端点统一 wsMW + authz + webx.P（照
// projects 的登录面挂法）。nil Authz 时退化为直通（契约测试用零值 Deps
// 挂载：路由集必须完整登记，校验留给真实装配）。
func Mount(mux *webx.Mux, d *Deps, wsMW func(http.Handler) http.Handler) {
	// ---- 公开三端点（无登录；可见性 = workspace_id IS NULL AND published，
	// 由 Store.GetPublic / Registry.ProjectDocRaw 在数据面钉死）----
	mux.HandleFunc("GET /api/v1/templates", d.listTemplates)
	mux.HandleFunc("GET /api/v1/templates/{id}", d.getTemplate)
	mux.HandleFunc("GET /api/v1/templates/{id}/project_doc", d.templateProjectDoc)

	// ---- 工作区四端点 ----
	read := func(h http.HandlerFunc) http.HandlerFunc { return h }
	create := read
	if d.Authz != nil {
		read = authz.Require(d.Authz, PermThemesRead)
		create = authz.Require(d.Authz, PermThemesCreate)
	}
	mux.Handle("POST /api/v1/themes", wsMW(create(webx.P(d.create))))
	mux.Handle("GET /api/v1/themes", wsMW(read(webx.P(d.list))))
	mux.Handle("GET /api/v1/themes/{id}", wsMW(read(webx.P(d.get))))
	mux.Handle("DELETE /api/v1/themes/{id}", wsMW(read(webx.P(d.remove))))

	// ---- 审核面三端点（平台管理员门，跨工作区，不挂 wsMW）----
	// 门 = adminhttp.PlatformAdminGuard（身份级平台管理员：认证 + 非模拟会话
	// + 拒 PAT——与框架 billing/legal admin mount 及 UI RequirePlatformAdmin
	// 同源）。不挂 wsMW：管理面跨工作区，workspace 角色在此既不可用（无 role
	// 投影→403 E_ROLE_UNRESOLVED，e2e 实证）也不该用（个人 Owner ≠ 运营权）。
	// 身份来自全局 webx.Authenticate 中间件（main.go mux 外层链）。
	admin := adminhttp.PlatformAdminGuard()
	mux.Handle("GET /api/v1/admin/themes", admin(webx.P(d.adminList)))
	mux.Handle("GET /api/v1/admin/themes/{id}", admin(webx.P(d.adminGet)))
	mux.Handle("POST /api/v1/admin/themes/{id}/promote", admin(webx.P(d.adminPromote)))
}

func (d *Deps) log() *slog.Logger {
	if d.Log != nil {
		return d.Log
	}
	return slog.Default()
}

// identityFor 把 principal 的字符串 id 转成工作区身份（task/works/projects
// 同款口径）：两个 id 都校验（user 虽不入新 Store 谓词，仍按旧行为拒绝——
// 解析失败意味着请求没走 workspace 中间件，转 500 而非静默降权）。
func identityFor(ws, user string) (uuid.UUID, error) {
	wsID, err := uuid.Parse(ws)
	if err != nil {
		return uuid.UUID{}, err
	}
	if _, err := uuid.Parse(user); err != nil {
		return uuid.UUID{}, err
	}
	return wsID, nil
}

// ---- 公开模板面 ----

// templateDTO 是公开模板端点的输出 schema，与旧 sticker templateListDTO
// 逐字段一致（id/name/previewUrl/faces）——前端零改动。Manifest 是管线内
// 消费字段（Registry.Template.Manifest），不出 HTTP 面。
type templateDTO struct {
	ID         string                  `json:"id"`
	Name       string                  `json:"name"`
	PreviewURL string                  `json:"previewUrl"`
	Faces      map[string]TemplateFace `json:"faces"`
}

func templateToDTO(t Template) templateDTO {
	return templateDTO{
		ID: t.ID, Name: t.Name, PreviewURL: t.PreviewURL, Faces: t.Faces,
	}
}

// listTemplates 处理 GET /api/v1/templates：全局已发布模板（Registry.List，
// created_at ASC）。Registry 未装配降级为空列表（前端模板选择页有自己的
// 空态；旧 sticker listTemplates 目录缺失 = 空列表同口径）。
func (d *Deps) listTemplates(w http.ResponseWriter, _ *http.Request) {
	tpls := []templateDTO{}
	if d.Registry != nil {
		for _, t := range d.Registry.List() {
			tpls = append(tpls, templateToDTO(t))
		}
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{"templates": tpls})
}

// getTemplate 处理 GET /api/v1/templates/{id}：公开详情（Store.GetPublic
// 语义：当且仅当 workspace_id IS NULL AND status='published'——model.go
// Store 契约钉死的公开详情端点数据源）。不存在/未发布 404 同形，不泄露
// 存在性。数据源不用 Registry.Get（那是无可见性过滤的管线内部取数）。
func (d *Deps) getTemplate(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeNotFound(w)
		return
	}
	th, err := d.Store.GetPublic(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		writeNotFound(w)
		return
	}
	if err != nil {
		d.log().Error("theme: get public template", "err", err)
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{"template": templateToDTO(buildTemplate(th))})
}

// templateProjectDoc 处理 GET /api/v1/templates/{id}/project_doc：编辑器
// ProjectDoc 原文（Registry.ProjectDocRaw：只放行全局已发布行）。
func (d *Deps) templateProjectDoc(w http.ResponseWriter, r *http.Request) {
	if d.Registry == nil {
		writeNotFound(w)
		return
	}
	raw, ok := d.Registry.ProjectDocRaw(r.PathValue("id"))
	if !ok {
		writeNotFound(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

// ---- 工作区用户主题面 ----

// themeDTO 是用户主题的响应体（camelCase 对齐 sticker/works DTO 风格；spec
// 原样嵌 ThemeSpec JSON）。列表与详情共用（轻列表不含 prompts）。
type themeDTO struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	SourceText string          `json:"sourceText"`
	Spec       json.RawMessage `json:"spec"`
	CreatedAt  time.Time       `json:"createdAt"`
	UpdatedAt  time.Time       `json:"updatedAt"`
}

func themeToDTO(t Theme) themeDTO {
	spec := t.Spec
	if len(spec) == 0 {
		spec = json.RawMessage("{}")
	}
	return themeDTO{
		ID: t.ID, Name: t.Name, SourceText: t.SourceText,
		Spec: spec, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
}

// writeNotFound 是 404 统一出口（不存在/跨工作区/未发布/未装配同形，不泄露
// 存在性与装配状态）。
func writeNotFound(w http.ResponseWriter) {
	webx.WriteError(w, http.StatusNotFound, codeNotFound, "theme not found", nil)
}

// create 处理 POST /api/v1/themes：{ sourceText } → 校验 → 存量上限预检 →
// 配额预扣 → AnalyzeTheme（LLM/词表兜底）→ 落库(status=review, source=user)
// → 结算 → 201。预扣之后的所有失败路径先返还预留（快路径，TTL 之外不悬挂）。
func (d *Deps) create(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	var req struct {
		SourceText string `json:"sourceText"`
	}
	if !webx.DecodeJSON(w, r, &req) {
		return
	}
	// 输入闸门在 AnalyzeTheme 内部（空串/禁词 → *InputError）；空串这里先挡，
	// 免得为垃圾输入预扣配额（与 AnalyzeTheme 的 empty InputError 同码同形）。
	sourceText := strings.TrimSpace(req.SourceText)
	if sourceText == "" {
		webx.WriteError(w, http.StatusBadRequest, codeInvalidInput,
			"source text is required", nil)
		return
	}
	// 禁词/消毒前置（e2e T2 P2：闸门先于配额预扣——配额耗尽态下用户也该
	// 看到禁词提示而非 402，且拒绝不占配额位。AnalyzeTheme 内会再走全量
	// 闸门（含 LLM 输出复检），双保险无害。
	if _, ierr := sanitizeSource(sourceText); ierr != nil {
		var ie *InputError
		if errors.As(ierr, &ie) {
			webx.WriteError(w, http.StatusBadRequest, codeInvalidInput, ie.Message, nil)
			return
		}
		webx.WriteError(w, http.StatusBadRequest, codeInvalidInput, ierr.Error(), nil)
		return
	}
	wsID, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if d.Store == nil {
		// 校验已过但装配缺 Store（契约测试/降级装配）：写面显式 500，不裸
		// panic（projects create 同款契约）。
		webx.ErrInternal(w)
		return
	}
	ctx := r.Context()
	// 事务义务用不可取消 ctx（e2e T4 P1：客户端断开/路由超时后，release/
	// Settle/落库若用已死 ctx 会被 pgx 拒绝 → 预留泄漏（幽灵占坑最长 1h，
	// TTL+reaper 才自愈）。opCtx 让配额轨迹与落库无论如何完成；响应写回
	// 死连接由 http server 丢弃，无害。
	opCtx := context.WithoutCancel(ctx)

	// 存量上限（MaxThemesPerWS，每工作区主题 ≤50）——超限 400，不预扣配额
	// （也不发 lazyGrant：授予在预扣紧前，超限请求不该动配额台账）。
	n, err := d.Store.CountByWorkspace(ctx, wsID)
	if err != nil {
		d.log().Error("theme: count for limit", "err", err)
		webx.ErrInternal(w)
		return
	}
	if n >= MaxThemesPerWS {
		webx.WriteError(w, http.StatusBadRequest, codeThemeLimit,
			fmt.Sprintf("workspace theme limit reached (%d)", MaxThemesPerWS), nil)
		return
	}

	themeID := ids.NewV7().String()
	// 配额月度余量惰性授予（lazyGrant）：free 套餐 plan.limits 不含
	// themes_monthly（limit=0），可用量 = grant ledger 之和；而建档期 grant
	// 只覆盖建档当期（provisioning ensure 对存量工作区早退），存量工作区
	// （含 dev 租户）不补发则 Reserve 恒 402。按 (ws, key, 月度 refID) 幂等
	// 补发当期 allowance：refID 带 Period，新月首用自动续发，无需周期任务；
	// 已有（并发首用/重复创建）→ ON CONFLICT no-op。授予失败仅告警不阻断，
	// 之后的 Reserve 会如实判定可用量。
	now := time.Now().UTC()
	if _, gerr := d.Quota.Grant(opCtx, p.WorkspaceID, QuotaKeyThemes, "onboarding",
		p.WorkspaceID+":"+QuotaKeyThemes+":"+quota.Period(now), DefaultMonthlyThemeQuota, now); gerr != nil {
		d.log().Warn("theme: lazy monthly grant failed", "workspace", p.WorkspaceID, "err", gerr)
	}
	// 配额预扣：Reserve(wsID, "themes_monthly", 1, themeID, {TTL:1h})，幂等键
	// = themeID（同主题重放不重复扣）。
	res, err := d.Quota.Reserve(opCtx, p.WorkspaceID, QuotaKeyThemes, 1, themeID, ReserveOpts{TTL: reserveTTL})
	if err != nil {
		var we *webx.Error
		if errors.As(err, &we) && we.Code == quota.CodeQuotaExhausted {
			// 照 sticker create：402 QUOTA_EXCEEDED（limit_mode=soft 的 429
			// 分支留 billing 阶段）。
			webx.WriteError(w, http.StatusPaymentRequired, codeQuotaExhausted,
				"monthly theme quota exhausted", nil)
			return
		}
		webx.WriteErr(w, err)
		return
	}
	release := func() {
		if _, rerr := d.Quota.ReleaseReservation(opCtx, res.ReservationID, 1, releaseIDemKey+themeID); rerr != nil {
			d.log().Warn("theme: release reservation", "theme_id", themeID, "err", rerr)
		}
	}

	spec, err := AnalyzeTheme(opCtx, d.LLM, sourceText)
	if err != nil {
		release()
		var ie *InputError
		if errors.As(err, &ie) {
			webx.WriteError(w, http.StatusBadRequest, codeInvalidInput, ie.Message, nil)
			return
		}
		d.log().Error("theme: analyze", "err", err)
		webx.ErrInternal(w)
		return
	}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		release()
		d.log().Error("theme: encode spec", "err", err)
		webx.ErrInternal(w)
		return
	}

	// 用户主题行：status=review（待晋升语义，对用户私有行恒定）、source=user。
	th := &Theme{
		ID:          themeID,
		WorkspaceID: &wsID,
		Source:      SourceUser,
		Status:      StatusReview,
		Name:        spec.Name,
		SourceText:  sourceText,
		Spec:        json.RawMessage(specJSON),
	}
	if err := d.Store.CreateUserTheme(opCtx, wsID, th); err != nil {
		release()
		d.log().Error("theme: create", "err", err)
		webx.ErrInternal(w)
		return
	}
	// 同步创建：成功即结算（预扣转实际用量），失败路径已在上方返还。
	if _, serr := d.Quota.Settle(opCtx, res.ReservationID, 1, settleIDemKey+themeID); serr != nil {
		d.log().Warn("theme: settle reservation", "theme_id", themeID, "err", serr)
	}
	webx.WriteJSON(w, http.StatusCreated, map[string]any{"theme": themeToDTO(*th)})
}

// list 处理 GET /api/v1/themes：当前 workspace 的主题（新 Store 契约定序：
// ListByWorkspace）。Store 为空（契约测试/降级装配）返回空态而非 500——
// 前端列表页有自己的空态（projects list 降级契约同构）。
func (d *Deps) list(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	wsID, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if d.Store == nil {
		webx.WriteJSON(w, http.StatusOK, map[string]any{"themes": []themeDTO{}})
		return
	}
	themes, err := d.Store.ListByWorkspace(r.Context(), wsID)
	if err != nil {
		d.log().Error("theme: list", "err", err)
		webx.ErrInternal(w)
		return
	}
	out := make([]themeDTO, 0, len(themes))
	for _, t := range themes {
		out = append(out, themeToDTO(t))
	}
	w.Header().Set("Cache-Control", "private, no-store")
	webx.WriteJSON(w, http.StatusOK, map[string]any{"themes": out})
}

// get 处理 GET /api/v1/themes/{id}：详情 = DTO + 装配产物 prompts
// （AssemblePrompts 纯函数：固定结构段 + Styled 尾 + 五朝向 + wall_decor
// 附加句）。不存在/跨工作区 404 同口径。
func (d *Deps) get(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	wsID, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if d.Store == nil {
		writeNotFound(w)
		return
	}
	t, err := d.Store.GetForWorkspace(r.Context(), wsID, r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		writeNotFound(w)
		return
	}
	if err != nil {
		d.log().Error("theme: get", "err", err)
		webx.ErrInternal(w)
		return
	}
	var spec ThemeSpec
	if len(t.Spec) > 0 {
		if err := json.Unmarshal(t.Spec, &spec); err != nil {
			// 坏 spec 视为存储错误（旧 scanTheme 同口径：坏行即时报错，
			// 不静默零值装配）。
			d.log().Error("theme: decode spec", "err", err)
			webx.ErrInternal(w)
			return
		}
	}
	// 云私有数据：防共享缓存串户（projects get 同款）。
	w.Header().Set("Cache-Control", "private, no-store")
	webx.WriteJSON(w, http.StatusOK, map[string]any{
		"theme":   themeToDTO(t),
		"prompts": AssemblePrompts(spec),
	})
}

// remove 处理 DELETE /api/v1/themes/{id}：204 No Content；不存在/跨工作区
// 404 同口径。
func (d *Deps) remove(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	wsID, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if d.Store == nil {
		writeNotFound(w)
		return
	}
	err = d.Store.DeleteForWorkspace(r.Context(), wsID, r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		writeNotFound(w)
		return
	}
	if err != nil {
		d.log().Error("theme: delete", "err", err)
		webx.ErrInternal(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- 审核面（跨工作区管理端点） ----

// adminDTO 是审核面的行投影（Phase 2/3 契约增补，model.go 钉死形状）：
// workspaceId 为 string|null（nil = 全局/内置行——uuid.UUID 的 JSON 序列化
// 是 canonical 字符串，指针 nil 即 null）；hasProjectDoc 是管线闭环进度信号
// （可晋升 ⇔ true）。manifest/spec 原文不出列表面（体积），详情端点单取。
type adminDTO struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Source        Source     `json:"source"`
	Status        Status     `json:"status"`
	WorkspaceID   *uuid.UUID `json:"workspaceId"`
	SourceText    string     `json:"sourceText"`
	HasProjectDoc bool       `json:"hasProjectDoc"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
}

func adminToDTO(t Theme) adminDTO {
	return adminDTO{
		ID: t.ID, Name: t.Name, Source: t.Source, Status: t.Status,
		WorkspaceID: t.WorkspaceID, SourceText: t.SourceText,
		HasProjectDoc: len(t.ProjectDoc) > 0,
		CreatedAt:     t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
}

// adminList 处理 GET /api/v1/admin/themes?status=review|draft|published：
// Store.ListByStatus（updated_at DESC）。status 缺省 = review（审核队列默认
// 视图）；非枚举值 400 E_VALIDATION（webx.ErrValidation 惯例）。Store 未装配
// 降级空态（读面惯例，同工作区 list）。
func (d *Deps) adminList(w http.ResponseWriter, r *http.Request, _ *webx.Principal) {
	status := StatusReview
	if s := r.URL.Query().Get("status"); s != "" {
		switch Status(s) {
		case StatusDraft, StatusReview, StatusPublished:
			status = Status(s)
		default:
			webx.ErrValidation(w, "invalid status: want review, draft or published")
			return
		}
	}
	if d.Store == nil {
		webx.WriteJSON(w, http.StatusOK, map[string]any{"themes": []adminDTO{}})
		return
	}
	themes, err := d.Store.ListByStatus(r.Context(), status)
	if err != nil {
		d.log().Error("theme: admin list", "err", err)
		webx.ErrInternal(w)
		return
	}
	out := make([]adminDTO, 0, len(themes))
	for _, t := range themes {
		out = append(out, adminToDTO(t))
	}
	w.Header().Set("Cache-Control", "private, no-store")
	webx.WriteJSON(w, http.StatusOK, map[string]any{"themes": out})
}

// adminGet 处理 GET /api/v1/admin/themes/{id}：Store.Get 裸取（管理面跨
// 工作区，不做可见性过滤——权限门已在路由层钉死）。spec 原文（raw|null，
// 不解析回传避免形状漂移）+ spec 非空时装配 prompts（null = 无 spec 可装，
// builtin 行常态）。不存在 404 同形；Store 未装配 404（读面惯例，不泄露
// 装配状态）。坏 spec 视为存储错误（工作区 get 同口径）。
func (d *Deps) adminGet(w http.ResponseWriter, r *http.Request, _ *webx.Principal) {
	if d.Store == nil {
		writeNotFound(w)
		return
	}
	t, err := d.Store.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		writeNotFound(w)
		return
	}
	if err != nil {
		d.log().Error("theme: admin get", "err", err)
		webx.ErrInternal(w)
		return
	}
	var specRaw json.RawMessage
	var prompts *Prompts
	if len(t.Spec) > 0 {
		specRaw = t.Spec
		var spec ThemeSpec
		if err := json.Unmarshal(t.Spec, &spec); err != nil {
			d.log().Error("theme: decode spec", "err", err)
			webx.ErrInternal(w)
			return
		}
		p := AssemblePrompts(spec)
		prompts = &p
	}
	// 跨工作区私有数据：防共享缓存串户（工作区 get 同款）。
	w.Header().Set("Cache-Control", "private, no-store")
	webx.WriteJSON(w, http.StatusOK, map[string]any{
		"theme":   adminToDTO(t),
		"spec":    specRaw, // nil RawMessage → JSON null
		"prompts": prompts, // nil 指针 → JSON null
	})
}

// adminPromote 处理 POST /api/v1/admin/themes/{id}/promote：晋升（Store.
// Promote：status='published' + workspace_id=NULL，幂等）。ErrNoProjectDoc →
// 400 E_NO_PROJECT_DOC（还没到可发布状态）；ErrNotFound → 404；成功 200 带
// 晋升后的行投影。Store 未装配显式 500（写面无降级空态，同 create）。
func (d *Deps) adminPromote(w http.ResponseWriter, r *http.Request, _ *webx.Principal) {
	if d.Store == nil {
		webx.ErrInternal(w)
		return
	}
	t, err := d.Store.Promote(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrNoProjectDoc) {
		webx.WriteError(w, http.StatusBadRequest, codeNoProjectDoc,
			"theme has no project doc to publish", nil)
		return
	}
	if errors.Is(err, ErrNotFound) {
		writeNotFound(w)
		return
	}
	if err != nil {
		d.log().Error("theme: admin promote", "err", err)
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{"theme": adminToDTO(t)})
}
