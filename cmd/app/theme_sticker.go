package main

// themeTemplateSource 把 theme.Registry（DB 真源，internal/theme Agent B）适配成
// sticker.TemplateSource（消费端端口，2026-11-10 模板真源迁 DB）。适配语义：
//
//   - Get：theme.Template.Manifest（builtin = template.json 原文）反序列化成
//     sticker.Template（管线消费的完整形状：faces/sheets/items/refs），展示字段
//     以 Registry 投影为准；faces 解析不出时回退投影（Registry 从 Manifest 解析
//     过）；faces 与 sheets 双缺 = 形状不可用（如用户主题的 analyze 产物），按
//     「模板不存在」降级——sticker 域只服务内置模板 id。
//   - List：已发布全局模板的投影（id/name/previewUrl/faces），公开列表与
//     renderx SEO loader 共用；顺序由 Registry 钉死（created_at ASC）。
//   - ProjectDocRaw：Registry 的 project_doc 原文经 sticker.AdaptProjectDocBase
//     适配成 ProjectDocBuilder 的平铺输入（编辑器形状七点展开到顶层）——纯函数
//     随字节适配逻辑一起留在 sticker 包，本适配器只做数据源切换。
//
// 本文件是装配侧胶水：不拥有 internal/theme（Agent A/B 的域），也不改
// sticker.Template 形状；二进制资产（参考图/壳图）不经此适配器，仍走
// Deps.TemplatesDir 的磁盘 id 键控约定（theme/model.go）。
//
// Phase 2（2026-11-10，契约 model.go「generations API 增补」/「管线回写」）：
// 同一 Store 再适配出 sticker.ThemeGuard（create 的 themeId 校验）与
// sticker.ThemeDocSink（worker 回写编辑器文档）——语义见各方法。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"myproduct/internal/sticker"
	"myproduct/internal/theme"
)

// newThemeTemplateSource 装配 sticker.TemplateSource。
func newThemeTemplateSource(reg *theme.Registry) sticker.TemplateSource {
	return &themeTemplateSource{reg: reg}
}

type themeTemplateSource struct {
	reg *theme.Registry
}

// Get 按 id 取模板（Registry.Get：任意行含未发布——管线/装配内部用）。
func (s *themeTemplateSource) Get(id string) (sticker.Template, bool) {
	t, ok := s.reg.Get(id)
	if !ok {
		return sticker.Template{}, false
	}
	return projectStickerTemplate(t)
}

// List 已发布全局模板（Registry.List：created_at ASC 稳定顺序）。
func (s *themeTemplateSource) List() []sticker.Template {
	rows := s.reg.List()
	out := make([]sticker.Template, 0, len(rows))
	for _, t := range rows {
		if tpl, ok := projectStickerTemplate(t); ok {
			out = append(out, tpl)
		}
	}
	return out
}

// ProjectDocRaw 返回模板 projectDocBase 文档适配后的 ProjectDocBuilder 输入
// 字节；不可见（非全局已发布）/形状不合法 → ok=false。
func (s *themeTemplateSource) ProjectDocRaw(id string) (json.RawMessage, bool) {
	raw, ok := s.reg.ProjectDocRaw(id)
	if !ok {
		return nil, false
	}
	adapted, ok := sticker.AdaptProjectDocBase(raw)
	if !ok {
		return nil, false
	}
	return json.RawMessage(adapted), true
}

// ProjectDocAssets 贴纸清单（营销页 SSR 静态渲染用）：走 Registry.ProjectDocRaw
// 的**原文**（不经 AdaptProjectDocBase——那一步有意丢 assets，见该函数头注）。
// 模板不存在/文档无 assets → ok=false（页面侧整节不渲染，不报错）。
func (s *themeTemplateSource) ProjectDocAssets(id string) ([]sticker.ProjectDocAsset, bool) {
	raw, ok := s.reg.ProjectDocRaw(id)
	if !ok {
		return nil, false
	}
	return sticker.ProjectDocAssets(raw)
}

// projectStickerTemplate 把 theme.Template（Registry 投影）落成
// sticker.Template：Manifest（template.json 原文）承载管线消费字段，展示字段
// 与 faces 以投影为准（Registry 是 faces 解析的唯一权威）。faces/sheets 双缺
// = 形状不可用（用户主题 analyze 产物等）→ (零值, false)——sticker 域只服务
// 内置模板 id，调用方按「模板不存在」处理。
func projectStickerTemplate(t theme.Template) (sticker.Template, bool) {
	var tpl sticker.Template
	if len(t.Manifest) > 0 {
		_ = json.Unmarshal(t.Manifest, &tpl) // builtin 原文必是本形状；坏形状走下方兜底
	}
	tpl.ID, tpl.Name, tpl.PreviewURL = t.ID, t.Name, t.PreviewURL
	if len(tpl.Faces) == 0 && len(t.Faces) > 0 {
		tpl.Faces = make(map[string]sticker.TemplateFace, len(t.Faces))
		for face, f := range t.Faces {
			tpl.Faces[face] = sticker.TemplateFace{Slots: f.Slots}
		}
	}
	if len(tpl.Faces) == 0 && len(tpl.Sheets) == 0 {
		return sticker.Template{}, false
	}
	return tpl, true
}

// ---- Phase 2 适配器：theme.Store → sticker.ThemeGuard / sticker.ThemeDocSink ----

// newThemeGuard 装配 create 的 themeId 校验端口（契约 model.go「generations
// API 增补」：ValidateForGeneration = Store.GetForWorkspace + source/user 校验）。
func newThemeGuard(st *theme.DBStore) sticker.ThemeGuard {
	return &themeGuard{st: st}
}

type themeGuard struct{ st *theme.DBStore }

// ValidateForGeneration 校验 themeId 可用于本次生成：工作区通道按 id 取行
// （1010 双保险：GUC 通道 + workspace_id 谓词——跨工作区/builtin 全局行同样
// 读不到），命中后再校验 source=='user'（契约三条件：命中 + workspace 命中 +
// 用户主题；前两条由 GetForWorkspace 的谓词承担，第三条显式比对）。
// ErrNotFound 映射成可读错误——路由层（sticker.create）把一切 guard 错误统一
// 映射 400 E_INVALID_THEME，不区分成因、不泄露存在性。
func (g *themeGuard) ValidateForGeneration(ctx context.Context, wsID uuid.UUID, themeID string) error {
	t, err := g.st.GetForWorkspace(ctx, wsID, themeID)
	if err != nil {
		if errors.Is(err, theme.ErrNotFound) {
			return fmt.Errorf("theme %s not available for generation", themeID)
		}
		return fmt.Errorf("theme guard: %w", err)
	}
	if t.Source != theme.SourceUser {
		return fmt.Errorf("theme %s is not user-owned: not available for generation", themeID)
	}
	return nil
}

// newThemeDocSink 装配 worker 回写端口（契约「管线回写」：SetProjectDoc 直通
// theme.Store——[]byte ↔ json.RawMessage 同形换算，服务通道跨租户在 store 内）。
func newThemeDocSink(st *theme.DBStore) sticker.ThemeDocSink {
	return &themeDocSink{st: st}
}

type themeDocSink struct{ st *theme.DBStore }

// SetProjectDoc 把编辑器文档直写 themes 行（store 侧行不存在 → ErrNotFound，
// 编排器按 best-effort 告警 + 失败事件处理，不影响任务终态）。
func (s *themeDocSink) SetProjectDoc(ctx context.Context, themeID string, doc []byte) error {
	return s.st.SetProjectDoc(ctx, themeID, json.RawMessage(doc))
}
