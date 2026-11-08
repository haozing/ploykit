package works

import (
	"context"
	"net/http"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/pg"
	"github.com/haozing/ploykit/platform/webx"
)

// remixPrefix 是 remix 复制作品的标题前缀（docs/12 §5.4 remix 谱系：署名惯例
// 「Remixed from」同源）。
const remixPrefix = "改自 "

// remixResponse 是 POST /api/v1/works/{id}/remix 的响应体（编辑器拿到
// projectDocUrl 直接 ?project=<url> 进编辑器，docs/12 §5.4）。
type remixResponse struct {
	WorkID        string `json:"workId"`
	ProjectDocURL string `json:"projectDocUrl"`
}

// remix 处理 POST /api/v1/works/{id}/remix（登录 + workspace 头）：服务端复制
// project_doc 为新行——visibility='private'、derived_from=原 id、title=
// '改自 '+原标题（截到 120 字），原作 remix_count+1（同事务）。源作品须对
// 调用方可读（public 或本工作区成员），removed 一律 404。
//
// 幂等限频：同 workspace 同源 60s 内拒绝重复（429）——窗口在入口记录，防
// 连点/重放建出重复副本（多实例各自计数，单二进制起步语义同 rateLimiter 注释）。
func (d *Deps) remix(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	srcID, ok := parseWorkID(w, r)
	if !ok {
		return
	}
	if !d.limiter.allow("remix:"+p.WorkspaceID+":"+srcID.String(), d.remixWindow()) {
		webx.WriteError(w, http.StatusTooManyRequests, "REMIX_RATE_LIMITED",
			"duplicate remix of the same work within 60s is rejected", nil)
		return
	}
	if d.Pool == nil {
		webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
		return
	}
	src, err := d.loadWorkByID(r.Context(), srcID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if src == nil || src.Visibility == VisibilityRemoved {
		webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
		return
	}
	// 源可读性：public 直通；私有态仅所属工作区成员（与 GET /works/{id} 同口径）。
	if src.Visibility != VisibilityPublic {
		userID, uerr := uuid.Parse(p.UserID)
		if uerr != nil || d.memberWorkspace(r.Context(), srcID, userID) != src.WorkspaceID {
			webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
			return
		}
	}

	newID := ids.NewV7()
	idn, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	ctx := r.Context()
	err = pg.WithTenant(ctx, d.Pool, idn, func(ctx context.Context, tx pgx.Tx) error {
		// 复制新行：私密 + 谱系回链；project_doc/manifest/素材元数据整体继承。
		if _, err := tx.Exec(ctx, `
			INSERT INTO works (id, workspace_id, template_id, title, author_display,
				visibility, project_doc, manifest, cover_key, product_key,
				tags, asset_ids, derived_from)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
			newID, idn.WorkspaceID, src.TemplateID, remixTitle(src.Title),
			authorDisplayFor(p.UserID), VisibilityPrivate,
			src.ProjectDoc, src.Manifest, src.CoverKey, src.ProductKey,
			src.Tags, src.AssetIDs, src.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx,
			`UPDATE works SET remix_count = remix_count + 1 WHERE id = $1`, src.ID)
		return err
	})
	if err != nil {
		webx.ErrInternal(w)
		return
	}

	// 派生副本 best-effort（与 create 同约定）。
	d.putArtifact(ctx, projectDocKey(newID), src.ProjectDoc, "application/json")
	d.putArtifact(ctx, manifestKey(newID), src.Manifest, "application/json")

	webx.WriteJSON(w, http.StatusCreated, remixResponse{
		WorkID:        newID.String(),
		ProjectDocURL: projectDocURL(newID),
	})
}

// remixTitle 拼接 remix 标题并截到 120 字（title 列上限，见 titleMaxRunes）。
func remixTitle(src string) string {
	t := remixPrefix + src
	if utf8.RuneCountInString(t) > titleMaxRunes {
		r := []rune(t)
		t = string(r[:titleMaxRunes])
	}
	return t
}
