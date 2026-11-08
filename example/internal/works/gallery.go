package works

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/haozing/ploykit/platform/webx"
)

// galleryItem 是 gallery 列表条目（docs/12 §5.3：只含展示元数据 + 两个产物
// URL；projectDoc/manifest 原始 JSONB 不进列表，详情/编辑器再取）。
type galleryItem struct {
	ID            string     `json:"id"`
	Title         string     `json:"title"`
	AuthorDisplay string     `json:"authorDisplay"`
	TemplateID    string     `json:"templateId,omitempty"`
	Tags          []string   `json:"tags"`
	DerivedFrom   *string    `json:"derivedFrom"`
	RemixCount    int        `json:"remixCount"`
	LikeCount     int        `json:"likeCount"`
	PublishedAt   *time.Time `json:"publishedAt"` // NULL = 未过审（审核端点 V2）
	CoverURL      string     `json:"coverUrl,omitempty"`
	ProjectDocURL string     `json:"projectDocUrl"`
}

// galleryResponse 是 GET /api/v1/gallery 的响应体。
type galleryResponse struct {
	Works []galleryItem `json:"works"`
	Page  int           `json:"page"`
	Limit int           `json:"limit"`
	Total int           `json:"total"`
}

// gallery 处理 GET /api/v1/gallery?sort=hot|new&tag=&page=（公开，无会话；
// docs/12 §5.3）。只返回 visibility='public'：private/in_review/rejected/
// removed 永不进列表（docs/12 §5.5 默认私密 opt-in）。sort=new 按
// published_at DESC；hot 按 remix_count+like_count 等权加权和（1:1，权重后续
// 可调）。Pool 为空（契约测试/降级装配）返回空列表——gallery 页有自己的空态
// （与 worksindex 降级契约同构）。
func (d *Deps) gallery(w http.ResponseWriter, r *http.Request) {
	sort := r.URL.Query().Get("sort")
	if sort == "" {
		sort = SortNew
	}
	if sort != SortNew && sort != SortHot {
		webx.ErrValidation(w, "sort must be hot or new")
		return
	}
	tag := r.URL.Query().Get("tag")
	page, limit, ok := galleryPageQuery(r)
	if !ok {
		webx.ErrValidation(w, "page/limit must be positive integers")
		return
	}
	if d.Pool == nil {
		webx.WriteJSON(w, http.StatusOK, galleryResponse{Works: []galleryItem{}, Page: page, Limit: limit})
		return
	}
	ctx := r.Context()

	where := `WHERE visibility = 'public'`
	args := []any{}
	if tag != "" {
		args = append(args, tag)
		// jsonb 数组 ? 运算符：顶层字符串元素存在性（tags=["a","b"] 时 ? 'a' 为真）。
		where += ` AND tags ? $1`
	}

	orderBy := ` ORDER BY published_at DESC NULLS LAST, id DESC` // new
	if sort == SortHot {
		orderBy = ` ORDER BY (remix_count + like_count) DESC, published_at DESC NULLS LAST, id DESC`
	}

	var total int
	if err := d.Pool.QueryRow(ctx,
		`SELECT count(*) FROM works `+where, args...).Scan(&total); err != nil {
		webx.ErrInternal(w)
		return
	}

	offset := (page - 1) * limit
	args = append(args, limit, offset)
	limPh, offPh := "$"+strconv.Itoa(len(args)-1), "$"+strconv.Itoa(len(args))
	rows, err := d.Pool.Query(ctx, `
		SELECT id::text, title, author_display, COALESCE(template_id, ''), tags,
		       derived_from::text, remix_count, like_count, published_at, cover_key
		FROM works `+where+orderBy+`
		LIMIT `+limPh+` OFFSET `+offPh, args...)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	defer rows.Close()
	items := []galleryItem{}
	for rows.Next() {
		var it galleryItem
		var id string
		var tags []byte
		var derived *string
		var coverKey *string
		if err := rows.Scan(&id, &it.Title, &it.AuthorDisplay, &it.TemplateID, &tags, &derived,
			&it.RemixCount, &it.LikeCount, &it.PublishedAt, &coverKey); err != nil {
			webx.ErrInternal(w)
			return
		}
		it.ID = id
		it.Tags = decodeTags(tags)
		it.DerivedFrom = derived
		if coverKey != nil && d.Store != nil {
			it.CoverURL = d.Store.URL(*coverKey)
		}
		if wid, werr := uuid.Parse(id); werr == nil {
			it.ProjectDocURL = projectDocURL(wid)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, galleryResponse{Works: items, Page: page, Limit: limit, Total: total})
}

// decodeTags 解 jsonb tags 列；空/坏值回退空数组（列表契约：tags 永远是数组）。
func decodeTags(raw []byte) []string {
	var tags []string
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &tags)
	}
	if tags == nil {
		tags = []string{}
	}
	return tags
}
