// Package projects 是云端项目保存域（2026-11-08 产品目标：用户编辑器项目
// 云端保存——登录墙在域端点，前端稍后接线）。项目 = title + 编辑器
// ProjectDoc（doc JSONB，唯一真源，可到数 MB）；全部端点登录 + workspace
// 头（wsMW + authz + webx.P，照 works 的登录写面挂法）。归属语义照 works
// 的成员模型（workspace 定租户）但收得更紧：owner 定「本人」——列表与读写
// 一律 owner = 当前用户，同工作区他人与跨工作区访问统一 404 同口径（不泄露
// 存在性；云存档是个人资产而非协作物，无公开面、无审核状态机）。
//
// 域模式仿 internal/task（AGENTS.md 点名范本）与 internal/works：Deps +
// Mount(mux, Deps, wsMW) + authz 门；错误统一走 webx 扁平三键错误体。
// doc 体积两层上限：HTTP body 在 cmd/app 装配处对 /api/v1/projects 单独
// 放到 6MB 分档（其余 /api/ 维持 1MB 通用档），域内另有 doc ≤5MB 字段级
// 校验（413）——body 放行不等于 doc 放行。
package projects

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/pg"
	"github.com/haozing/ploykit/platform/webx"
)

// authz 权限名（main.go 在 authzCatalog.Register + 角色 Grant 中接线）。
// 与 works 不同（works 读面公开、只有写面设门），projects 没有公开面——
// 列表/详情也是本人资产，读与写同权重门。
const (
	PermProjectsRead  = "projects:read"
	PermProjectsWrite = "projects:write"
)

// 输入上限（照 works 的 handler 层校验惯例）。
const (
	titleMaxRunes = 120
	// docMaxBytes 是 doc 字段的体积上限（5MB）：编辑器 ProjectDoc 实测量级
	// 在百 KB 级，5MB 是宽裕上限；超过 → 413 E_PAYLOAD_TOO_LARGE。
	docMaxBytes = 5 << 20
	// listMaxRows 是列表端点的返回条数上限（照 task 列表 LIMIT 100 惯例）。
	listMaxRows = 100
)

// Deps 是域装配点。Pool 为运行必需；零值 Deps 可安全注册路由（契约测试
// 挂载——校验面在触达 Pool 之前全部完成）。
type Deps struct {
	Pool  *pgxpool.Pool
	Authz *authz.Authorizer
	Log   *slog.Logger
}

func (d *Deps) log() *slog.Logger {
	if d.Log != nil {
		return d.Log
	}
	return slog.Default()
}

// Project 是 projects 表的行视图（列注释见迁移 1015）。
type Project struct {
	ID          uuid.UUID
	WorkspaceID uuid.UUID
	Owner       uuid.UUID
	Title       string
	Doc         []byte
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Mount 挂载路由（URL 全部 /api/v1 前缀，五个端点统一 wsMW + authz +
// webx.P——照 works.go 登录写面的挂法）。nil Authz 时退化为直通（契约测试
// 用零值 Deps 挂载：路由集必须完整登记，校验留给真实装配）。
func Mount(mux webx.Router, d *Deps, wsMW func(http.Handler) http.Handler) {
	read := func(h http.HandlerFunc) http.HandlerFunc { return h }
	write := func(h http.HandlerFunc) http.HandlerFunc { return h }
	if d.Authz != nil {
		read = authz.Require(d.Authz, PermProjectsRead)
		write = authz.Require(d.Authz, PermProjectsWrite)
	}
	mux.Handle("GET /api/v1/projects", wsMW(read(webx.P(d.list))))
	mux.Handle("POST /api/v1/projects", wsMW(write(webx.P(d.create))))
	mux.Handle("GET /api/v1/projects/{id}", wsMW(read(webx.P(d.get))))
	mux.Handle("PUT /api/v1/projects/{id}", wsMW(write(webx.P(d.update))))
	mux.Handle("DELETE /api/v1/projects/{id}", wsMW(write(webx.P(d.delete))))
}

// identityFor 把 principal 的字符串 id 转成租户通道身份（与 task/works 同款
// 口径）：解析失败意味着请求没走 workspace 中间件，按域惯例转 500。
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

// parseProjectID 解析路径参数 {id}；非 uuid 与不存在同口径 404（不泄露形状
// 信息）。
func parseProjectID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		webx.WriteError(w, http.StatusNotFound, "PROJECT_NOT_FOUND", "project not found", nil)
		return uuid.Nil, false
	}
	return id, true
}

// writeProjectNotFound 是 404 同口径的统一出口（跨工作区/同工作区他人/
// 不存在/非 uuid 一个形状——不泄露存在性）。
func writeProjectNotFound(w http.ResponseWriter) {
	webx.WriteError(w, http.StatusNotFound, "PROJECT_NOT_FOUND", "project not found", nil)
}

// ---- GET /api/v1/projects（列表，摘要面）----

// projectSummary 是列表条目：id/title/updated_at 摘要，不回 doc 全量
// （doc 可达数 MB，列表页不需要；详情端点才取）。
type projectSummary struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// listResponse 是 GET /api/v1/projects 的响应体。
type listResponse struct {
	Projects []projectSummary `json:"projects"`
	Total    int              `json:"total"`
}

// list 处理 GET /api/v1/projects：当前 workspace 中本人的项目，
// updated_at DESC（近改在前）。Pool 为空（契约测试/降级装配）返回空列表
// ——前端有自己的空态（与 works gallery 的降级契约同构）。
func (d *Deps) list(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	idn, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if d.Pool == nil {
		webx.WriteJSON(w, http.StatusOK, listResponse{Projects: []projectSummary{}})
		return
	}
	out := []projectSummary{}
	total := 0
	err = pg.WithTenant(r.Context(), d.Pool, idn, func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx,
			`SELECT count(*) FROM projects WHERE workspace_id = $1 AND owner = $2`,
			idn.WorkspaceID, idn.UserID).Scan(&total); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT id, title, updated_at FROM projects
			WHERE workspace_id = $1 AND owner = $2
			ORDER BY updated_at DESC, id DESC
			LIMIT $3`, idn.WorkspaceID, idn.UserID, listMaxRows)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s projectSummary
			var id uuid.UUID
			if err := rows.Scan(&id, &s.Title, &s.UpdatedAt); err != nil {
				return err
			}
			s.ID = id.String()
			out = append(out, s)
		}
		return rows.Err()
	})
	if err != nil {
		d.log().Error("projects: list", "err", err)
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, listResponse{Projects: out, Total: total})
}

// ---- POST /api/v1/projects（创建）----

// createInput 是 POST 的请求体：doc 为编辑器 ProjectDoc（JSON 对象，必填，
// ≤5MB）。
type createInput struct {
	Title string          `json:"title"`
	Doc   json.RawMessage `json:"doc"`
}

// projectMeta 是写端点（POST/PUT）的响应体：元数据 + 时间戳，不回 doc——
// 请求方手里有原文，数 MB 回显纯浪费；详情端点可随时取回。
type projectMeta struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// create 处理 POST /api/v1/projects：{ title, doc } → 201 元数据响应。
func (d *Deps) create(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	var in createInput
	if !webx.DecodeJSON(w, r, &in) {
		return
	}
	if !validateTitle(w, &in.Title) || !validateDoc(w, in.Doc, true) {
		return
	}
	if d.Pool == nil {
		// 校验已过但装配缺 Pool（契约测试/降级装配）：写面显式 500，不裸
		// panic（读面 list 的空态降级是另一份契约，见 list 注释）。
		webx.ErrInternal(w)
		return
	}
	id := ids.NewV7()
	idn, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	var proj Project
	err = pg.WithTenant(r.Context(), d.Pool, idn, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO projects (id, workspace_id, owner, title, doc)
			VALUES ($1, $2, $3, $4, $5::jsonb)
			RETURNING id, title, created_at, updated_at`,
			id, idn.WorkspaceID, idn.UserID, in.Title, []byte(in.Doc)).
			Scan(&proj.ID, &proj.Title, &proj.CreatedAt, &proj.UpdatedAt)
	})
	if err != nil {
		d.log().Error("projects: create", "err", err)
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusCreated, projectMeta{
		ID: proj.ID.String(), Title: proj.Title,
		CreatedAt: proj.CreatedAt, UpdatedAt: proj.UpdatedAt,
	})
}

// ---- GET /api/v1/projects/{id}（详情，含 doc）----

// projectDetail 是详情响应体：doc 以原样 JSON 内联（编辑器加载即用）。
type projectDetail struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Doc       json.RawMessage `json:"doc"`
	CreatedAt time.Time       `json:"createdAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

// loadOwnedProject 按 id + workspace + owner 三谓词载入本人项目；不存在/
// 非本人/无 DB 一律返回 nil（调用方统一 404 同口径，不泄露存在性）。
func (d *Deps) loadOwnedProject(ctx context.Context, id pg.Identity, projectID uuid.UUID) (*Project, error) {
	if d.Pool == nil {
		return nil, nil
	}
	var proj Project
	err := pg.TenantScan(ctx, d.Pool, id, `
		SELECT id, workspace_id, owner, title, doc, created_at, updated_at
		FROM projects WHERE id = $1 AND workspace_id = $2 AND owner = $3`,
		[]any{projectID, id.WorkspaceID, id.UserID},
		&proj.ID, &proj.WorkspaceID, &proj.Owner, &proj.Title, &proj.Doc,
		&proj.CreatedAt, &proj.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &proj, nil
}

// get 处理 GET /api/v1/projects/{id}：仅 owner 本人；不存在/非本人/非 uuid
// 一律 404 同口径。doc 从 DB JSONB（唯一真源）原样内联返回。
func (d *Deps) get(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	id, ok := parseProjectID(w, r)
	if !ok {
		return
	}
	idn, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	proj, err := d.loadOwnedProject(r.Context(), idn, id)
	if err != nil {
		d.log().Error("projects: get", "err", err)
		webx.ErrInternal(w)
		return
	}
	if proj == nil {
		writeProjectNotFound(w)
		return
	}
	// 云存档是私有数据：防共享缓存串户。
	w.Header().Set("Cache-Control", "private, no-store")
	webx.WriteJSON(w, http.StatusOK, projectDetail{
		ID: proj.ID.String(), Title: proj.Title, Doc: json.RawMessage(proj.Doc),
		CreatedAt: proj.CreatedAt, UpdatedAt: proj.UpdatedAt,
	})
}

// ---- PUT /api/v1/projects/{id}（幂等更新）----

// updateInput 是 PUT 请求体：指针/RawMessage 长度区分「未传」与「传值」；
// title/doc 至少一个（与 task.update 同口径）。幂等语义：同一请求体重复
// 提交，落库状态收敛一致——未传字段保持原值，doc 整体替换（不做字段级
// 合并）。
type updateInput struct {
	Title *string         `json:"title"`
	Doc   json.RawMessage `json:"doc"`
}

// update 处理 PUT /api/v1/projects/{id}：{ title?, doc? }；UPDATE 显式携带
// workspace_id + owner 双谓词，他人/跨工作区影响 0 行 → 404 同口径。
func (d *Deps) update(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	id, ok := parseProjectID(w, r)
	if !ok {
		return
	}
	var in updateInput
	if !webx.DecodeJSON(w, r, &in) {
		return
	}
	if in.Title == nil && len(in.Doc) == 0 {
		webx.ErrValidation(w, "at least one of title or doc is required")
		return
	}
	if in.Title != nil && !validateTitle(w, in.Title) {
		return
	}
	if len(in.Doc) > 0 && !validateDoc(w, in.Doc, false) {
		return
	}
	if d.Pool == nil {
		// 校验已过但装配缺 Pool：与「行不存在」同口径 404（get/delete 同款；
		// create 的 500 是另一份契约——它没有存在性可查）。
		writeProjectNotFound(w)
		return
	}
	idn, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	var proj Project
	err = pg.TenantScan(r.Context(), d.Pool, idn, `
		UPDATE projects SET
			title      = COALESCE($4, title),
			doc        = COALESCE($5::jsonb, doc),
			updated_at = now()
		WHERE id = $1 AND workspace_id = $2 AND owner = $3
		RETURNING id, title, created_at, updated_at`,
		[]any{id, idn.WorkspaceID, idn.UserID, titleOrNil(in.Title), docOrNil(in.Doc)},
		&proj.ID, &proj.Title, &proj.CreatedAt, &proj.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		writeProjectNotFound(w)
		return
	}
	if err != nil {
		d.log().Error("projects: update", "err", err)
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, projectMeta{
		ID: proj.ID.String(), Title: proj.Title,
		CreatedAt: proj.CreatedAt, UpdatedAt: proj.UpdatedAt,
	})
}

// ---- DELETE /api/v1/projects/{id} ----

// delete 处理 DELETE /api/v1/projects/{id}：仅 owner；204 No Content（与
// task delete 同口径）；不存在/非本人 404 同口径。
func (d *Deps) delete(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	id, ok := parseProjectID(w, r)
	if !ok {
		return
	}
	idn, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if d.Pool == nil {
		writeProjectNotFound(w)
		return
	}
	tag, err := pg.TenantExec(r.Context(), d.Pool, idn,
		`DELETE FROM projects WHERE id = $1 AND workspace_id = $2 AND owner = $3`,
		id, idn.WorkspaceID, idn.UserID)
	if err != nil {
		d.log().Error("projects: delete", "err", err)
		webx.ErrInternal(w)
		return
	}
	if tag.RowsAffected() == 0 {
		writeProjectNotFound(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- 校验（照 works write.go 的 handler 层惯例；全部在触达 Pool 之前）----

// validateTitle 校验 title 并就地 trim（1..120 字符，与 works 同款上限）；
// 不合法写 400。
func validateTitle(w http.ResponseWriter, title *string) bool {
	*title = strings.TrimSpace(*title)
	if *title == "" || utf8.RuneCountInString(*title) > titleMaxRunes {
		webx.ErrValidation(w, "title must be 1..120 characters")
		return false
	}
	return true
}

// validateDoc 校验 doc 字段：required 时缺省 400；须为合法 JSON **对象**
// （编辑器 ProjectDoc 契约是对象，不接受数组/标量/null）；体积超
// docMaxBytes → 413。对象判定看首 token 而非整树反序列化——5MB 级 doc
// 不该为类型判定再付一次全量解析。
func validateDoc(w http.ResponseWriter, raw json.RawMessage, required bool) bool {
	if len(raw) == 0 {
		if required {
			webx.ErrValidation(w, "doc is required")
			return false
		}
		return true
	}
	if len(raw) > docMaxBytes {
		webx.ErrPayloadTooLarge(w, "doc must be at most 5MB")
		return false
	}
	if !json.Valid(raw) {
		webx.ErrValidation(w, "doc must be valid JSON")
		return false
	}
	if trimmed := bytes.TrimLeft(raw, " \t\r\n"); len(trimmed) == 0 || trimmed[0] != '{' {
		webx.ErrValidation(w, "doc must be a JSON object")
		return false
	}
	return true
}

// titleOrNil nil → NULL（COALESCE 保持原 title）。
func titleOrNil(title *string) any {
	if title == nil {
		return nil
	}
	return *title
}

// docOrNil 空 RawMessage → NULL（COALESCE 保持原 doc）。
func docOrNil(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return []byte(raw)
}
