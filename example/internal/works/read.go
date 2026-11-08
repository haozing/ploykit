package works

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/haozing/ploykit/platform/webx"
)

// workDetail 是 GET /api/v1/works/{id} 的响应体（详情元数据 + manifest 原文；
// projectDoc 以 projectDocUrl 引用，不内联——文档可能数百 KB）。
type workDetail struct {
	ID            string          `json:"id"`
	Title         string          `json:"title"`
	AuthorDisplay string          `json:"authorDisplay"`
	Visibility    string          `json:"visibility"`
	TemplateID    string          `json:"templateId,omitempty"`
	Tags          []string        `json:"tags"`
	DerivedFrom   *string         `json:"derivedFrom"`
	RemixCount    int             `json:"remixCount"`
	LikeCount     int             `json:"likeCount"`
	PublishedAt   *time.Time      `json:"publishedAt"` // NULL = 未过审（审核端点 V2）
	CreatedAt     time.Time       `json:"createdAt"`
	UpdatedAt     time.Time       `json:"updatedAt"`
	ProjectDocURL string          `json:"projectDocUrl"`
	CoverURL      string          `json:"coverUrl,omitempty"`
	Manifest      json.RawMessage `json:"manifest"` // NULL 列出 null
}

// workDTOFrom 把行视图转成详情响应体（coverUrl 走 storagex 直连路径——cover
// 是公开展示物，与头像 /uploads/ 同级风险面；projectDocUrl 走域内路由，
// storagex 302/签名 URL 为 V2 预留）。
func (d *Deps) workDTOFrom(wk *Work) workDetail {
	dto := workDetail{
		ID:            wk.ID.String(),
		Title:         wk.Title,
		AuthorDisplay: wk.AuthorDisplay,
		Visibility:    wk.Visibility,
		Tags:          decodeTags(wk.Tags),
		RemixCount:    wk.RemixCount,
		LikeCount:     wk.LikeCount,
		PublishedAt:   wk.PublishedAt,
		CreatedAt:     wk.CreatedAt,
		UpdatedAt:     wk.UpdatedAt,
		ProjectDocURL: projectDocURL(wk.ID),
		Manifest:      json.RawMessage(wk.Manifest),
	}
	if wk.TemplateID != nil {
		dto.TemplateID = *wk.TemplateID
	}
	if wk.DerivedFrom != nil {
		s := wk.DerivedFrom.String()
		dto.DerivedFrom = &s
	}
	if wk.CoverKey != nil && d.Store != nil {
		dto.CoverURL = d.Store.URL(*wk.CoverKey)
	}
	return dto
}

// getWork 处理 GET /api/v1/works/{id}：public 游客可读；private/in_review/
// rejected 仅所属工作区成员（loadReadableWork 统一判定，跨工作区一律 404
// 同口径）；removed 对所有人 404。
func (d *Deps) getWork(w http.ResponseWriter, r *http.Request) {
	id, ok := parseWorkID(w, r)
	if !ok {
		return
	}
	wk := d.loadReadableWork(r, w, id, webx.PrincipalFromRequest(r))
	if wk == nil {
		return
	}
	// 元数据可短缓存：public 公开缓存；私有面（成员可见的 in_review/rejected
	// 元数据）防共享缓存串户。
	if wk.Visibility == VisibilityPublic {
		w.Header().Set("Cache-Control", "public, max-age=30")
	} else {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	webx.WriteJSON(w, http.StatusOK, d.workDTOFrom(wk))
}

// projectDocJSON 处理 GET /api/v1/works/{id}/project_doc.json：编辑器裸 fetch
// 的加载端点（?project=<本URL> 直开链路，docs/12 §5.4 remix 分叉）。
//
// 已知边界（V2 项）：私有文档的**签名 URL** 尚未实现——编辑器裸 fetch 带不了
// 鉴权头，本期 private 作品经本端点加载要求携带会话（同源请求自动带 session
// cookie 时可通；跨源裸 fetch 不行）。签名 URL 落地后本端点保持不变，editor
// 侧只换 URL 取值（docs/12 §6.2 Q1 契约：文件只是 URL 的当前取值）。
//
// 文档从 DB JSONB（唯一真源，docs/12 §5.3）原样返回：Content-Type
// application/json；public 加公开缓存（创建后 project_doc 不可变，PATCH 只动
// title/tags/visibility），private 加私有缓存。
func (d *Deps) projectDocJSON(w http.ResponseWriter, r *http.Request) {
	id, ok := parseWorkID(w, r)
	if !ok {
		return
	}
	wk := d.loadReadableWork(r, w, id, webx.PrincipalFromRequest(r))
	if wk == nil {
		return
	}
	if len(wk.ProjectDoc) == 0 {
		webx.WriteError(w, http.StatusNotFound, "WORK_DOC_NOT_FOUND", "work has no project doc", nil)
		return
	}
	if wk.Visibility == VisibilityPublic {
		w.Header().Set("Cache-Control", "public, max-age=300")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=60")
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(wk.ProjectDoc)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(wk.ProjectDoc)
}
