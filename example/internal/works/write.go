package works

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/pg"
	"github.com/haozing/ploykit/platform/webx"
)

// 元数据输入上限（照现有域惯例在 handler 层校验；title/tags 来自编辑器发布
// 表单，docs/12 §5.7）。
const (
	titleMaxRunes = 120
	tagMaxRunes   = 32
	tagsMaxCount  = 20
	createBodyMax = 8 << 20 // 8MB：projectDoc + manifest 的 JSON 体积上限
)

// createInput 是 POST /api/v1/works 的 JSON 请求体（multipart 变体见
// decodeCreate）。图片产物（cover/product）本期允许缺省——V2 接生成链
// （docs/12 §5.7），DB 列与响应字段已备。
type createInput struct {
	Title       string          `json:"title"`
	Tags        []string        `json:"tags"`
	DerivedFrom string          `json:"derivedFrom"`
	Visibility  string          `json:"visibility"`
	TemplateID  string          `json:"templateId"`
	ProjectDoc  json.RawMessage `json:"projectDoc"`
	Manifest    json.RawMessage `json:"manifest"`
	CoverKey    string          `json:"coverKey"`
	ProductKey  string          `json:"productKey"`
}

// createResponse 是 POST /api/v1/works 的响应体。
type createResponse struct {
	WorkID        string `json:"workId"`
	Visibility    string `json:"visibility"` // 请求 public 时回 in_review（强制送审）
	ProjectDocURL string `json:"projectDocUrl"`
	CoverURL      string `json:"coverUrl,omitempty"`
}

// create 处理 POST /api/v1/works（登录 + workspace 头）：
//   - visibility 缺省 private；请求 public **强制落 in_review**（先审后发，
//     docs/12 §5.5）——落库 in_review + 202 Accepted 语义（201 = 私密直存）；
//   - project_doc/manifest 以两个 JSONB 落库为唯一真源（docs/12 §5.3），
//     storagex works/{id}/project_doc.json + manifest.json 为 best-effort
//     派生副本（落盘失败不回滚，读取走 DB）；
//   - derivedFrom 指向的作品须对调用方可读（public 或本工作区成员），否则 404。
func (d *Deps) create(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	in, ok := d.decodeCreate(r, w)
	if !ok {
		return
	}
	if !validateTitle(w, &in.Title) || !validateTagList(w, &in.Tags) {
		return
	}
	if !validJSONBody(w, in.ProjectDoc, true, "projectDoc") ||
		!validJSONBody(w, in.Manifest, false, "manifest") {
		return
	}
	visibility := VisibilityPrivate
	if in.Visibility != "" {
		landed, err := resolveVisibility(VisibilityPrivate, in.Visibility)
		if err != nil {
			webx.ErrValidation(w, "visibility must be private or public (public lands in_review)")
			return
		}
		visibility = landed
	}

	var derivedFrom *uuid.UUID
	if df := strings.TrimSpace(in.DerivedFrom); df != "" {
		srcID, err := uuid.Parse(df)
		if err != nil {
			// 格式坏的引用=客户端错误（400）；格式对但不可读=404（下一分支）——
			// 两档分开：不因格式问题伪装成"资源不存在"。
			webx.WriteError(w, http.StatusBadRequest, "WORK_NOT_FOUND", "work not found", nil)
			return
		}
		// 谱系入口与 remix 同门槛：源作品须可读（public 或本工作区成员），
		// 否则 404 不泄露存在性。
		if d.loadReadableWork(r, w, srcID, p) == nil {
			return
		}
		derivedFrom = &srcID
	}

	id := ids.NewV7()
	idn, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	ctx := r.Context()
	err = pg.WithTenant(ctx, d.Pool, idn, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO works (id, workspace_id, template_id, title, author_display,
				visibility, project_doc, manifest, cover_key, product_key,
				tags, asset_ids, derived_from)
			VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, $8, NULLIF($9, ''), NULLIF($10, ''),
				$11::jsonb, $12::jsonb, $13)`,
			id, idn.WorkspaceID, strings.TrimSpace(in.TemplateID), in.Title,
			authorDisplayFor(p.UserID), visibility,
			jsonOrNull(in.ProjectDoc), jsonOrNull(in.Manifest),
			strings.TrimSpace(in.CoverKey), strings.TrimSpace(in.ProductKey),
			tagsJSON(in.Tags), assetIDsFromManifest(in.Manifest), derivedFrom)
		return err
	})
	if err != nil {
		webx.ErrInternal(w)
		return
	}

	// 派生副本 best-effort（DB JSONB 是唯一真源；落盘失败只告警）。
	d.putArtifact(ctx, projectDocKey(id), in.ProjectDoc, "application/json")
	d.putArtifact(ctx, manifestKey(id), in.Manifest, "application/json")

	resp := createResponse{
		WorkID:        id.String(),
		Visibility:    visibility,
		ProjectDocURL: projectDocURL(id),
	}
	if ck := strings.TrimSpace(in.CoverKey); ck != "" && d.Store != nil {
		resp.CoverURL = d.Store.URL(ck)
	}
	webx.WriteJSON(w, createStatus(visibility), resp)
}

// createStatus 落库 in_review（请求 public 被强制送审）→ 202 Accepted；
// 私密直存 → 201 Created。
func createStatus(visibility string) int {
	if visibility == VisibilityInReview {
		return http.StatusAccepted
	}
	return http.StatusCreated
}

// decodeCreate 兼容两种请求形态（照现有上传端点先例）：
//   - application/json → DecodeJSON 到 createInput；
//   - multipart/form-data → 表单字段 project_doc（必填）/ manifest（可选）为
//     JSON 块，meta（可选）为 {title,tags,derivedFrom,visibility,templateId,
//     coverKey,productKey} JSON——给编辑器/V2 二进制产物直传留同一入口。
func (d *Deps) decodeCreate(r *http.Request, w http.ResponseWriter) (createInput, bool) {
	var in createInput
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media == "multipart/form-data" {
		if err := r.ParseMultipartForm(createBodyMax); err != nil {
			webx.ErrValidation(w, "invalid multipart body: "+err.Error())
			return in, false
		}
		if meta := formJSON(r, "meta"); meta != nil {
			dec := json.NewDecoder(bytes.NewReader(meta))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&in); err != nil {
				webx.ErrValidation(w, "invalid meta JSON: "+err.Error())
				return in, false
			}
		}
		in.ProjectDoc = formJSON(r, "project_doc")
		in.Manifest = formJSON(r, "manifest")
		return in, true
	}
	if !webx.DecodeJSON(w, r, &in) {
		return in, false
	}
	return in, true
}

// formJSON 取 multipart 字段原文（兼容普通字段与文件字段）。
func formJSON(r *http.Request, field string) json.RawMessage {
	if r.MultipartForm == nil {
		return nil
	}
	if vs := r.MultipartForm.Value[field]; len(vs) > 0 && vs[0] != "" {
		return json.RawMessage(vs[0])
	}
	if fhs := r.MultipartForm.File[field]; len(fhs) > 0 {
		f, err := fhs[0].Open()
		if err != nil {
			return nil
		}
		defer f.Close()
		buf := make([]byte, createBodyMax)
		n, _ := f.Read(buf)
		return json.RawMessage(buf[:n])
	}
	return nil
}

// validateTitle 校验 title 并就地 trim（1..120 字符）；不合法写 400。
func validateTitle(w http.ResponseWriter, title *string) bool {
	*title = strings.TrimSpace(*title)
	if *title == "" || utf8.RuneCountInString(*title) > titleMaxRunes {
		webx.ErrValidation(w, "title must be 1..120 characters")
		return false
	}
	return true
}

// validateTagList 校验 tags（≤20 个、每个 1..32 字符、去空）并就地规整；
// 不合法写 400。
func validateTagList(w http.ResponseWriter, tags *[]string) bool {
	clean := make([]string, 0, len(*tags))
	for _, t := range *tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if utf8.RuneCountInString(t) > tagMaxRunes {
			webx.ErrValidation(w, "tag must be 1..32 characters")
			return false
		}
		clean = append(clean, t)
	}
	if len(clean) > tagsMaxCount {
		webx.ErrValidation(w, "at most 20 tags")
		return false
	}
	*tags = clean
	return true
}

// validJSONBody 校验请求里的 JSON 块（projectDoc 必填且须为 JSON 对象；
// manifest 可选）。坏值写 400 返回 false。
func validJSONBody(w http.ResponseWriter, raw json.RawMessage, required bool, name string) bool {
	if len(raw) == 0 {
		if required {
			webx.ErrValidation(w, name+" is required")
			return false
		}
		return true
	}
	if !json.Valid(raw) {
		webx.ErrValidation(w, name+" must be valid JSON")
		return false
	}
	if required {
		var v map[string]any
		if err := json.Unmarshal(raw, &v); err != nil {
			webx.ErrValidation(w, name+" must be a JSON object")
			return false
		}
	}
	return true
}

// tagsJSON 把 tags 序列化为 jsonb（nil → '[]'，列表契约 tags 永远是数组）。
func tagsJSON(tags []string) []byte {
	if tags == nil {
		tags = []string{}
	}
	b, _ := json.Marshal(tags)
	return b
}

// jsonOrNull 空 RawMessage → NULL（jsonb 列保持 NULL 而非空串）。
func jsonOrNull(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return []byte(raw)
}

// manifestStickerRef 只取 manifest.stickers[].id（asset_ids 派生自 manifest，
// docs/12 §5.2）。
type manifestStickerRef struct {
	ID string `json:"id"`
}

// assetIDsFromManifest 从导出 manifest 抽 asset_ids（空 manifest → '[]'）。
func assetIDsFromManifest(manifest json.RawMessage) []byte {
	ids := []string{}
	if len(manifest) > 0 {
		var m struct {
			Stickers []manifestStickerRef `json:"stickers"`
		}
		if err := json.Unmarshal(manifest, &m); err == nil {
			for _, s := range m.Stickers {
				if s.ID != "" {
					ids = append(ids, s.ID)
				}
			}
		}
	}
	b, _ := json.Marshal(ids)
	return b
}

// ---- PATCH /api/v1/works/{id} ----

// patchInput 是 PATCH 请求体：指针区分「未传」与「空值」；visibility 为空串
// 表示不改可见性。
type patchInput struct {
	Title      *string   `json:"title"`
	Tags       *[]string `json:"tags"`
	Visibility string    `json:"visibility"`
}

// patch 处理 PATCH /api/v1/works/{id}（仅作者工作区——UPDATE 显式携带
// workspace_id 谓词，跨工作区影响 0 行 → 404 同口径）：title/tags/visibility
// 三字段；可见性迁移经 resolveVisibility 状态机——private→public 请求强制落
// in_review（先审后发）；removed 对作者同样不可见（运营下架不泄露）。
func (d *Deps) patch(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	id, ok := parseWorkID(w, r)
	if !ok {
		return
	}
	var in patchInput
	if !webx.DecodeJSON(w, r, &in) {
		return
	}
	if in.Title != nil && !validateTitle(w, in.Title) {
		return
	}
	if in.Tags != nil && !validateTagList(w, in.Tags) {
		return
	}
	if in.Visibility != "" && !visibilityValues[in.Visibility] {
		webx.ErrValidation(w, "unknown visibility value")
		return
	}

	idn, err := identityFor(p.WorkspaceID, p.UserID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	ctx := r.Context()
	var landed string
	err = pg.WithTenant(ctx, d.Pool, idn, func(ctx context.Context, tx pgx.Tx) error {
		var current string
		err := tx.QueryRow(ctx, `
			SELECT visibility FROM works
			WHERE id = $1 AND workspace_id = $2 AND visibility <> $3
			FOR UPDATE`,
			id, idn.WorkspaceID, VisibilityRemoved).Scan(&current)
		if err != nil {
			return err
		}
		landed, err = resolveVisibility(current, in.Visibility)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE works SET
				title      = COALESCE(NULLIF($3, ''), title),
				tags       = COALESCE($4::jsonb, tags),
				visibility = $5,
				updated_at = $6
			WHERE id = $1 AND workspace_id = $2`,
			id, idn.WorkspaceID, titleOrNil(in.Title), tagsJSONPtr(in.Tags), landed, d.now())
		return err
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		webx.WriteError(w, http.StatusNotFound, "WORK_NOT_FOUND", "work not found", nil)
		return
	case errors.Is(err, ErrInvalidTransition):
		webx.ErrValidation(w, "visibility transition not allowed for this role/state (public lands in_review; review endpoints are V2)")
		return
	case err != nil:
		webx.ErrInternal(w)
		return
	}

	wk, err := d.loadWorkByID(ctx, id)
	if err != nil || wk == nil {
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, d.workDTOFrom(wk))
}

// titleOrNil nil → NULL（COALESCE 保持原 title）。
func titleOrNil(title *string) any {
	if title == nil {
		return nil
	}
	return *title
}

// tagsJSONPtr nil → NULL（保持原 tags）。
func tagsJSONPtr(tags *[]string) any {
	if tags == nil {
		return nil
	}
	return tagsJSON(*tags)
}
