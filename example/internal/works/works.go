// Package works 是用户作品域（docs/12-site-pages-and-api-answer.md §5.2 表结构
// + §5.3 端点草案）——gallery 数据库层的地基（wave2 新增叠加）。作品 = ProjectDoc
// + 导出 manifest + 元数据；一切展示素材以两个复用 JSONB（works.project_doc /
// works.manifest）为唯一真源，避免双写漂移（docs/12 §5.3）；storagex
// works/{id}/ 下的文件（project_doc.json / manifest.json / 图片产物）是派生
// 副本（写入 best-effort，V2 供签名 URL/CDN）。
//
// 与 cmd/internal/worksindex（静态精选目录）的关系：**共存叠加**——worksindex
// 继续服务预渲染营销页的官方精选（无后端过渡，docs/12 §5.6），本域服务用户
// 创作作品的读写 API；gallery 前端切数据源后两者并存（官方精选 vs 用户作品）。
//
// 可见性语义（docs/12 §5.5）：默认私密、公开 opt-in；**先审后发**——请求
// public 一律强制落 in_review（审核端点与审核角色本期不做，见 visibility.go）。
//
// 域模式仿 internal/sticker（其仿 internal/task）：类型 + Deps +
// Mount(mux, Deps, wsMW) + authz 门；错误统一走 webx 扁平三键错误体。
package works

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/pg"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// authz 权限名（main.go 在 authzCatalog.Register + 角色 Grant 中接线）。
// works 域只有写面需要门（创建/编辑/remix/like）；读面是公开-or-成员语义
// （gallery 匿名可达、private 经成员资格判定），不设 read 权限。
const PermWorksWrite = "works:write"

// gallery 排序与分页常量（docs/12 §5.3：limit/offset 分页，默认 20，cap 50）。
const (
	SortNew = "new" // published_at DESC
	SortHot = "hot" // remix_count + like_count 加权（1:1 等权，后续可调）
)

const (
	galleryDefaultLimit = 20
	galleryMaxLimit     = 50
	// remixWindowDefault：同 workspace 同源 60s 内拒绝重复 remix（幂等限频）。
	remixWindowDefault = 60 * time.Second
	// reportWindowDefault：举报限频 1/min/IP。
	reportWindowDefault = time.Minute
)

// Storage 是作品产物存储的最小端口（*storagex.LocalBackend 满足），与
// sticker.Storage 同形状。key 布局 works/{id}/（docs/12 §5.3，与 gen/{taskId}/
// 并列）：project_doc.json / manifest.json 本期落盘；cover.webp / product.png /
// thumbs/ V2 接生成链后落盘（DB 列已备）。
type Storage interface {
	Put(ctx context.Context, key, contentType string, r io.Reader) (storagex.Object, error)
	Open(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error)
	URL(key string) string
}

// Deps 是域装配点。Pool 为运行必需；Store 缺失时产物不落盘（DB JSONB 仍是
// 真源，读取端点不受影响）；零值 Deps 可安全注册路由（契约测试挂载——
// 请求到达前不会解引用 Pool/Store）。
type Deps struct {
	Pool  *pgxpool.Pool
	Authz *authz.Authorizer
	Store Storage
	Log   *slog.Logger
	// Now 注入时钟（限频窗口判断；nil = time.Now）。测试拨钟驱动窗口推进。
	Now func() time.Time
	// RemixWindow 是「同 workspace 同源拒绝重复 remix」窗口（0 = 默认 60s）；
	// ReportWindow 是举报限频窗口（0 = 默认 1min）。测试可缩短。
	RemixWindow  time.Duration
	ReportWindow time.Duration

	limiter *rateLimiter
}

// Work 是 works 表的行视图（列注释见迁移 1014）。
type Work struct {
	ID            uuid.UUID
	WorkspaceID   uuid.UUID
	TemplateID    *string
	Title         string
	AuthorDisplay string
	Visibility    string
	ProjectDoc    []byte
	Manifest      []byte
	CoverKey      *string
	ProductKey    *string
	Tags          []byte // jsonb raw，形如 ["a","b"]
	AssetIDs      []byte
	DerivedFrom   *uuid.UUID
	RemixCount    int
	LikeCount     int
	PublishedAt   *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Mount 挂载路由（URL 与 docs/12 §5.3 逐字符一致，全部 /api/v1 前缀）。
// 挂载分四面：
//   - 公开面（无会话）：gallery 列表、作品举报（限频兜底）；
//   - 可选会话面：作品详情与 project_doc.json——public 游客可读，private 仅
//     所属工作区成员（经 SD 函数判定，裸 fetch/<img> 带不了 workspace 头）；
//   - 登录 + workspace 头面（wsMW + authz）：创建/编辑/remix/like；
//   - CSRF 先于鉴权由 cmd/app 的全局 CSRF 中间件保证（未登录写请求在到达
//     wsMW 前已被 403，域内测试 mux 直接看到 wsMW 的 401 E_UNAUTHENTICATED）。
func Mount(mux webx.Router, d *Deps, wsMW func(http.Handler) http.Handler) {
	d.ensure()
	// 公开面：docs/12 §5.3 GET /gallery?sort=&tag=（无会话，gallery 页数据源）。
	mux.HandleFunc("GET /api/v1/gallery", d.gallery)

	// 可选会话面：public 游客可读（Canva「内容先行」，docs/12 §5.2）；private
	// 仅作者工作区。不走 wsMW/authz（游客读 public 是它们的职责反面），
	// 隔离由 loadReadableWork 的成员资格判定兜底。
	mux.HandleFunc("GET /api/v1/works/{id}", d.getWork)
	mux.HandleFunc("GET /api/v1/works/{id}/project_doc.json", d.projectDocJSON)

	// 登录 + workspace 头面。nil Authz 时退化为直通（契约测试用零值 Deps
	// 挂载：路由集必须完整登记，校验留给真实装配）。
	write := func(h http.HandlerFunc) http.HandlerFunc { return h }
	if d.Authz != nil {
		write = authz.Require(d.Authz, PermWorksWrite)
	}
	mux.Handle("POST /api/v1/works", wsMW(write(webx.P(d.create))))
	mux.Handle("PATCH /api/v1/works/{id}", wsMW(write(webx.P(d.patch))))
	mux.Handle("POST /api/v1/works/{id}/remix", wsMW(write(webx.P(d.remix))))
	mux.Handle("PUT /api/v1/works/{id}/like", wsMW(write(webx.P(d.putLike))))
	mux.Handle("DELETE /api/v1/works/{id}/like", wsMW(write(webx.P(d.deleteLike))))

	// 公开举报面：无 workspace 头允许（匿名可报），限频 1/min/IP；
	// 不走 wsMW（游客可报）也不走 authz（无权限语义，滥用由限频+reason 枚举兜底）。
	mux.HandleFunc("POST /api/v1/works/{id}/reports", d.report)
}

// ensure 懒初始化限频器（零值 Deps 注册安全；与 sticker.ensure 同款约定：
// Mount 时调用一次，测试直调 handler 前也须调用）。
func (d *Deps) ensure() {
	if d.limiter == nil {
		d.limiter = newRateLimiter(d.Now)
	}
}

func (d *Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d *Deps) log() *slog.Logger {
	if d.Log != nil {
		return d.Log
	}
	return slog.Default()
}

func (d *Deps) remixWindow() time.Duration {
	if d.RemixWindow > 0 {
		return d.RemixWindow
	}
	return remixWindowDefault
}

func (d *Deps) reportWindow() time.Duration {
	if d.ReportWindow > 0 {
		return d.ReportWindow
	}
	return reportWindowDefault
}

// identityFor 把 principal 的字符串 id 转成租户通道身份（与 sticker 同款口径）：
// work/workspace id 端到端都是 uuid；解析失败意味着请求没走 workspace 中间件，
// 按域惯例转 500。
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

// authorDisplayFor 生成默认署名（docs/12 §5.2：「小屋玩家#后4位」，不绑真实
// 身份）：userID 的 sha256 尾 4 位 hex——同一用户稳定，不可逆推身份。
func authorDisplayFor(userID string) string {
	sum := sha256.Sum256([]byte(userID))
	return fmt.Sprintf("小屋玩家#%x", sum[len(sum)-2:])
}

func projectDocKey(id uuid.UUID) string  { return "works/" + id.String() + "/project_doc.json" }
func manifestKey(id uuid.UUID) string    { return "works/" + id.String() + "/manifest.json" }

// projectDocURL 是作品文档的对外读取路径（域内路由，storagex 302/直连为 V2
// 签名 URL 预留）。
func projectDocURL(id uuid.UUID) string {
	return "/api/v1/works/" + id.String() + "/project_doc.json"
}

// putArtifact best-effort 落 storagex（works/{id}/...）。DB JSONB 是唯一真源
// （docs/12 §5.3），落盘失败只告警不回滚——文件是派生副本，V2 签名 URL/CDN
// 才开始消费它。
func (d *Deps) putArtifact(ctx context.Context, key string, data []byte, contentType string) {
	if d.Store == nil || len(data) == 0 {
		return
	}
	if _, err := d.Store.Put(ctx, key, contentType, bytes.NewReader(data)); err != nil {
		d.log().Warn("works: storagex put artifact failed (DB row is authoritative)", "key", key, "err", err)
	}
}

// scanWork 是 works 表全列扫描的公共尾段（列序与 1014 迁移一致）。
func scanWork(row pgx.Row) (*Work, error) {
	var wk Work
	err := row.Scan(&wk.ID, &wk.WorkspaceID, &wk.TemplateID, &wk.Title, &wk.AuthorDisplay,
		&wk.Visibility, &wk.ProjectDoc, &wk.Manifest, &wk.CoverKey, &wk.ProductKey,
		&wk.Tags, &wk.AssetIDs, &wk.DerivedFrom, &wk.RemixCount, &wk.LikeCount,
		&wk.PublishedAt, &wk.CreatedAt, &wk.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &wk, nil
}

const workColumns = `id, workspace_id, template_id, title, author_display, visibility,
	project_doc, manifest, cover_key, product_key, tags, asset_ids, derived_from,
	remix_count, like_count, published_at, created_at, updated_at`

// loadWorkByID 按 id 裸查一行（无租户谓词——works 表无 RLS，公开读与成员判定
// 都需要先拿到行）。不存在返回 nil。
func (d *Deps) loadWorkByID(ctx context.Context, id uuid.UUID) (*Work, error) {
	row := d.Pool.QueryRow(ctx,
		`SELECT `+workColumns+` FROM works WHERE id = $1`, id)
	wk, err := scanWork(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return wk, nil
}

// memberWorkspace 经 1014 SD 函数报告「用户 ∈ 作品所属工作区成员」时返回该
// workspace id，否则 uuid.Nil。裸 fetch/<img> 带不了 X-Workspace-Id 头，成员
// 资格只能由会话用户 id 反查（非成员/不存在一律 uuid.Nil，调用方统一 404）。
func (d *Deps) memberWorkspace(ctx context.Context, workID, userID uuid.UUID) uuid.UUID {
	var wsID uuid.UUID
	err := d.Pool.QueryRow(ctx,
		`SELECT app.work_workspace_for_user($1, $2)`, workID, userID).Scan(&wsID)
	if err != nil {
		return uuid.Nil
	}
	return wsID
}

// loadReadableWork 载入一行作品并施加可见性读门槛（docs/12 §5.5 默认私密
// opt-in）：public → 任何人；private/in_review/rejected → 仅所属工作区成员
// （p 为 nil 即游客 → 不放行）；removed → 对所有人 404（运营下架不泄露）。
// 任何不满足分支都写 404 WORK_NOT_FOUND 并返回 nil——跨工作区/不存在/已下架
// 同口径，不泄露存在性（调用约定：跨工作区 404 不泄露存在性）。
func (d *Deps) loadReadableWork(r *http.Request, w http.ResponseWriter, id uuid.UUID, p *webx.Principal) *Work {
	if d.Pool == nil {
		webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
		return nil
	}
	wk, err := d.loadWorkByID(r.Context(), id)
	if err != nil {
		webx.ErrInternal(w)
		return nil
	}
	if wk == nil || wk.Visibility == VisibilityRemoved {
		webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
		return nil
	}
	if wk.Visibility == VisibilityPublic {
		return wk
	}
	// 私有面：需要会话 + 成员资格（游客 404 同口径——不泄露 private 存在性）。
	if p == nil || p.UserID == "" {
		webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
		return nil
	}
	userID, err := uuid.Parse(p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return nil
	}
	if d.memberWorkspace(r.Context(), id, userID) != wk.WorkspaceID {
		webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
		return nil
	}
	return wk
}

// parseWorkID 解析路径参数 {id}；非 uuid 与不存在同口径 404（不泄露形状信息）。
func parseWorkID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
		return uuid.Nil, false
	}
	return id, true
}

// galleryPageQuery 解析 gallery 分页参数：page 默认 1（≥1）；limit 默认 20
// cap 50（docs/12 §5.3）。非法返回 ok=false（handler 已写 400）。
func galleryPageQuery(r *http.Request) (page, limit int, ok bool) {
	page = 1
	if v := r.URL.Query().Get("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100000 {
			return 0, 0, false
		}
		page = n
	}
	limit = galleryDefaultLimit
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return 0, 0, false
		}
		if n > galleryMaxLimit {
			n = galleryMaxLimit
		}
		limit = n
	}
	return page, limit, true
}
