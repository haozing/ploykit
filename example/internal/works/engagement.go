package works

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/haozing/ploykit/platform/pg"
	"github.com/haozing/ploykit/platform/webx"
)

// detailMaxRunes 是举报补充说明的长度上限。
const detailMaxRunes = 1000

// likeResponse 是 PUT/DELETE /api/v1/works/{id}/like 的响应体。
type likeResponse struct {
	Liked     bool `json:"liked"`
	LikeCount int  `json:"likeCount"`
}

// putLike 处理 PUT /api/v1/works/{id}/like：幂等收藏——work_likes 复合 PK
// ON CONFLICT DO NOTHING，未冲突才在**同一事务**内 like_count+1（重复 PUT
// 不重复计数，返回当前状态 200）。仅 public 作品可收藏：其余可见性一律 404
// 同口径（不泄露 in_review/rejected 的存在性）。
func (d *Deps) putLike(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	d.toggleLike(w, r, p, true)
}

// deleteLike 处理 DELETE /api/v1/works/{id}/like：幂等取消——删到 0 行不重复
// 减计数；like_count 以 GREATEST(...,0) 兜底不为负。
func (d *Deps) deleteLike(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	d.toggleLike(w, r, p, false)
}

func (d *Deps) toggleLike(w http.ResponseWriter, r *http.Request, p *webx.Principal, wantLiked bool) {
	id, ok := parseWorkID(w, r)
	if !ok {
		return
	}
	if d.Pool == nil {
		webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
		return
	}
	var vis string
	if err := d.Pool.QueryRow(r.Context(),
		`SELECT visibility FROM works WHERE id = $1`, id).Scan(&vis); err != nil {
		webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
		return
	}
	if vis != VisibilityPublic {
		webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
		return
	}
	idn, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	ctx := r.Context()
	var likeCount int
	err = pg.WithTenant(ctx, d.Pool, idn, func(ctx context.Context, tx pgx.Tx) error {
		if wantLiked {
			// RETURNING 只在真正插入时返回行：冲突（已收藏）→ ErrNoRows → 不动计数。
			var inserted string
			err := tx.QueryRow(ctx, `
				INSERT INTO work_likes (work_id, workspace_id) VALUES ($1, $2)
				ON CONFLICT (work_id, workspace_id) DO NOTHING
				RETURNING work_id::text`, id, idn.WorkspaceID).Scan(&inserted)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil {
				if _, err := tx.Exec(ctx,
					`UPDATE works SET like_count = like_count + 1 WHERE id = $1`, id); err != nil {
					return err
				}
			}
		} else {
			var deleted string
			err := tx.QueryRow(ctx, `
				DELETE FROM work_likes WHERE work_id = $1 AND workspace_id = $2
				RETURNING work_id::text`, id, idn.WorkspaceID).Scan(&deleted)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil {
				if _, err := tx.Exec(ctx,
					`UPDATE works SET like_count = GREATEST(like_count - 1, 0) WHERE id = $1`, id); err != nil {
					return err
				}
			}
		}
		return tx.QueryRow(ctx,
			`SELECT like_count FROM works WHERE id = $1`, id).Scan(&likeCount)
	})
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, likeResponse{Liked: wantLiked, LikeCount: likeCount})
}

// ---- POST /api/v1/works/{id}/reports ----

// reportReasons 是 reason 枚举（docs/12 §5.5 举报兜底；Scratch 社区自律同款
// 粗分类，文案映射归前端）。
var reportReasons = map[string]bool{
	"inappropriate": true,
	"copyright":     true,
	"spam":          true,
	"other":         true,
}

// reportInput 是 POST /api/v1/works/{id}/reports 的请求体。
type reportInput struct {
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

// reportResponse 是举报成功响应体。
type reportResponse struct {
	WorkID string `json:"workId"`
	Reason string `json:"reason"`
}

// report 处理 POST /api/v1/works/{id}/reports（公开可报，无 workspace 头允许）：
// 限频 1/min/IP（先于鉴权/解析——滥用面是请求量本身），reason 枚举校验。
// 仅 public 作品可报：其余可见性 404 同口径（举报入口不泄露作品存在性）。
func (d *Deps) report(w http.ResponseWriter, r *http.Request) {
	id, ok := parseWorkID(w, r)
	if !ok {
		return
	}
	if !d.limiter.allow("report:"+reportIP(r), d.reportWindow()) {
		webx.WriteError(w, http.StatusTooManyRequests, "REPORT_RATE_LIMITED",
			"at most one report per minute per IP", nil)
		return
	}
	var in reportInput
	if !webx.DecodeJSON(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if !reportReasons[in.Reason] {
		webx.ErrValidation(w, "reason must be one of inappropriate|copyright|spam|other")
		return
	}
	detail := strings.TrimSpace(in.Detail)
	if utf8.RuneCountInString(detail) > detailMaxRunes {
		webx.ErrValidation(w, "detail must be at most 1000 characters")
		return
	}
	if d.Pool == nil {
		webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
		return
	}
	var vis string
	if err := d.Pool.QueryRow(r.Context(),
		`SELECT visibility FROM works WHERE id = $1`, id).Scan(&vis); err != nil {
		webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
		return
	}
	if vis != VisibilityPublic {
		webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
		return
	}
	if _, err := d.Pool.Exec(r.Context(),
		`INSERT INTO work_reports (work_id, reason, detail, reporter_ip) VALUES ($1, $2, NULLIF($3, ''), $4)`,
		id, in.Reason, detail, reportIP(r)); err != nil {
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusCreated, reportResponse{WorkID: id.String(), Reason: in.Reason})
}

// reportIP 取调用方 IP：优先 X-Forwarded-For 首段（反代部署），回退
// RemoteAddr host（本地直连）。仅用于限频与审计列，不做信任校验——伪造只
// 影响自己的限频窗口。
func reportIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.IndexByte(xff, ','); i > 0 {
			return strings.TrimSpace(xff[:i])
		}
		return strings.TrimSpace(xff)
	}
	host := r.RemoteAddr
	if i := strings.LastIndexByte(host, ':'); i > 0 {
		host = host[:i]
	}
	return host
}
