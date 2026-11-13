package sticker

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"myproduct/internal/pipeline/prompt"
)

// 模板数据面（2026-11-10 架构重构，契约 internal/theme/model.go）：模板 JSON
// 真源已从文件迁 DB（internal/theme 统一域）。本包只定义消费端端口
// TemplateSource（ports-and-adapters，先例 ChatJSONClient）与 Template 形状 +
// 纯校验/适配函数；数据从哪来（theme.Registry 的 DB 行、prerender CLI 的
// assets 目录、测试 fake）由装配方适配，sticker 不再知道文件系统布局。
//
// Template 原字段（faces/sheets/items/refs…）是管线/plan/orchestrator/engine
// 的消费形状，保持不动；投影自 theme.Theme.Manifest（builtin = template.json
// 原文，反序列化即得本形状）。

// Face 是三面常量：贴纸只在这三个面上生成（§5.2/§5.8）。
const (
	FaceLeft  = "left"
	FaceRight = "right"
	FaceFloor = "floor"
)

// FaceNames 是固定面序（manifest/进度事件的稳定输出顺序）。
var FaceNames = [3]string{FaceLeft, FaceRight, FaceFloor}

// ValidFace 报告 s 是否是合法面名。
func ValidFace(s string) bool {
	switch s {
	case FaceLeft, FaceRight, FaceFloor:
		return true
	}
	return false
}

// TemplateFace 是一个面的槽位定义。slots 是 54 的唯一事实源（§4.2 D4）：
// 服务端按 slots 生成与校验，代码零硬编码。
type TemplateFace struct {
	Slots int `json:"slots"`
}

// Template 是一份模板定义（template.json schema，§4.2）。
type Template struct {
	ID             string                  `json:"id"`
	Name           string                  `json:"name"`
	Status         string                  `json:"status,omitempty"` // 空=已上架；"draft" 拒收（P1-7）
	PreviewURL     string                  `json:"previewUrl"`
	ProjectDocBase string                  `json:"projectDocBase"`
	Faces          map[string]TemplateFace `json:"faces"`
	// Items 是每面的物件清单（可选）：编排器按清单拼 prompt；缺省用通用描述。
	Items map[string][]string `json:"items,omitempty"`
	// RefImages 是风格参考图（可选，i2i 参考链，§5.3）。
	RefImages []string `json:"refImages,omitempty"`
	// Sheets 是图纸化生成定义（2026-11-11 图纸化契约，与 G2 产出的
	// template.json 配套）：非空时引擎按图纸迭代（按类 5 张 × 6 件 = 30 件，
	// 主链 5 次调用），Faces.slots 退居校验/兼容事实源。
	Sheets []SheetSpec `json:"sheets,omitempty"`
}

// SheetSpec 是一张图纸的定义（一次主链生图调用 = 5 类 × 6 件宫格）。
// 五张图纸（room_shell_B）：wall_left_furniture / wall_right_furniture /
// wall_decor / free_standing / rug_floor，内容与 G2 的 template.json 钉死一致。
type SheetSpec struct {
	ID          string   `json:"id"`          // 如 wall_left_furniture
	Label       string   `json:"label"`       // 中文，如 "A面靠立家具"
	Class       string   `json:"class"`       // billboard | wall_decor | free_standing | rug_floor
	Orientation string   `json:"orientation"` // wall_left | wall_right | center | flat_top（注入 prompt 的朝向词，来自五朝向表）
	Count       int      `json:"count"`       // 每张期望件数，现均为 6
	Refs        []string `json:"refs"`        // 相对模板目录的参考图路径（白膜在前、彩图在后）
	Items       []string `json:"items"`       // 每张 6 条英文物件描述

	// Styled 是运行时注入标志（非 JSON）：本任务为风格化任务（docs/10 v2）——
	// 宫格 prompt 用 styled 变体（调色锚定风格参考图而非模板配色），补采同理。
	// 由 orchestrator 在 S0 成功后置位，buildGenPlan 拷贝时传递。
	Styled bool `json:"-"`
}

// SheetClass 词表（图纸化 2026-11-11 钉版）。manifest/ProjectDoc 按类映射：
//   - billboard / wall_decor / free_standing → renderMode billboard；
//   - rug_floor → renderMode decal + mountType floor + UV w/h（decalUV）。
const (
	SheetClassBillboard    = "billboard"
	SheetClassWallDecor    = "wall_decor"
	SheetClassFreeStanding = "free_standing"
	SheetClassRugFloor     = "rug_floor"
)

// sheetClasses 是图纸 class 的合法集合。
var sheetClasses = map[string]bool{
	SheetClassBillboard:    true,
	SheetClassWallDecor:    true,
	SheetClassFreeStanding: true,
	SheetClassRugFloor:     true,
}

// ValidSheetClass 报告 s 是否是合法图纸类。
func ValidSheetClass(s string) bool { return sheetClasses[s] }

// validSheetOrientation 报告 s 是否在 prompt 包五朝向词表内。
func validSheetOrientation(s string) bool {
	for _, c := range prompt.OrientationClasses {
		if c == s {
			return true
		}
	}
	return false
}

// TemplateSource 是模板数据的消费端端口（2026-11-10 起真源 = theme 域 DB，
// 具体实现在装配侧：cmd/app 用 theme.Registry 适配；prerender CLI 用 assets
// 目录适配；测试用 fake）。nil Deps.Templates 安全（Get/List 调用方各自降级）。
type TemplateSource interface {
	// Get 按 id 取模板（含 Sheets/Items 等管线消费字段）；第二个返回值指出
	// 是否存在。
	Get(id string) (Template, bool)
	// List 返回全部已上架模板（公开列表/SEO paths 数据源，稳定顺序）。
	List() []Template
	// ProjectDocRaw 返回模板 projectDocBase 指向文档适配后的 ProjectDocBuilder
	// 输入字节（P1-6：壳图 + 顶层七点的平铺形状，见 AdaptProjectDocBase）；
	// 不存在/形状不合法 → ok=false。
	ProjectDocRaw(id string) (json.RawMessage, bool)
}

// SheetRefPaths 把模板 sheets 的相对参考图解析为绝对路径（与 Sheets 同序
// 对齐）。二进制资产（参考图 PNG）真源仍在磁盘 assets/templates/<id>/
// （theme/model.go 的 id 键控约定），相对模板自身目录解析、缺失回退模板根
// 目录——与 ValidateTemplate 的存在性校验同口径。引擎把解析结果灌回
// RunInput.Template.Sheets[i].Refs 后交给 GenerateSheet（2026-11-11 图纸化
// 契约：双参考 = 白膜在前、彩图在后，hiapi i2i 多参考图）。
// 无图纸模板返回 (nil, false)；个别参考运行期缺失只告警跳过该参考（少一张
// 参考图好过整任务中断）。
func SheetRefPaths(tpl Template, root string, log *slog.Logger) ([][]string, bool) {
	if log == nil {
		log = slog.Default()
	}
	if root == "" || len(tpl.Sheets) == 0 {
		return nil, false
	}
	dir := filepath.Join(root, tpl.ID)
	out := make([][]string, len(tpl.Sheets))
	for i, sp := range tpl.Sheets {
		for _, ref := range sp.Refs {
			if strings.Contains(ref, "://") {
				out[i] = append(out[i], ref) // 远端参考原样透传
				continue
			}
			p, ok := resolveRefPath(ref, dir, root)
			if !ok {
				log.Warn("sticker template sheet ref missing at resolve time",
					"template", tpl.ID, "sheet", sp.ID, "ref", ref)
				continue
			}
			out[i] = append(out[i], p)
		}
	}
	return out, true
}

// AdaptProjectDocBase 把 projectDocBase 文档字节适配成 pipeline/projectdoc
// Build 的输入形状：{ id?, background, points, projectionMode, assetsBase }。
// 编辑器 ProjectDoc 形状（七点在 scene.scene.geometry.points）展开到顶层；
// 已是平铺形状（顶层 points）原样返回。两种形状都认不得 → (nil, false)。
//
// 纯函数（无 IO）：装配侧数据源（theme.Registry 的 project_doc 列、prerender
// 的文件、测试）读出原始字节后调用本函数完成形状适配。
func AdaptProjectDocBase(raw []byte) ([]byte, bool) {
	var doc struct {
		ID             string          `json:"id"`
		Background     json.RawMessage `json:"background"`
		Points         json.RawMessage `json:"points"`
		ProjectionMode string          `json:"projectionMode"`
		AssetsBase     string          `json:"assetsBase"`
		Scene          *struct {
			Scene struct {
				ProjectionMode string `json:"projectionMode"`
				Geometry       struct {
					Points map[string]xyPoint `json:"points"`
				} `json:"geometry"`
			} `json:"scene"`
		} `json:"scene"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, false
	}
	if len(doc.Background) > 0 && len(doc.Points) > 0 {
		return raw, true // 已是 Build 输入形状（顶层七点）
	}
	if doc.Scene == nil || len(doc.Background) == 0 || len(doc.Scene.Scene.Geometry.Points) == 0 {
		return nil, false // 七点缺一不可（编辑器形状未补齐 = 草稿）
	}
	flat := map[string]any{
		"background": json.RawMessage(doc.Background),
		"points":     doc.Scene.Scene.Geometry.Points,
	}
	if doc.Scene.Scene.ProjectionMode != "" {
		flat["projectionMode"] = doc.Scene.Scene.ProjectionMode
	}
	if doc.AssetsBase != "" {
		flat["assetsBase"] = doc.AssetsBase
	}
	if doc.ID != "" {
		flat["id"] = doc.ID
	}
	b, err := json.Marshal(flat)
	if err != nil {
		return nil, false
	}
	return b, true
}

// xyPoint 是七点几何的单点（Scene JSON v3 形状 {x,y}）。
type xyPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// ProjectDocAsset 营销页贴纸网格的一件（project_doc.assets[] 的最小投影：
// id/label/src；wpx 是编辑器排版用，营销页不需要）。
type ProjectDocAsset struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
	Src   string `json:"src"`
}

// ProjectDocAssets 从编辑器 ProjectDoc 原文提取 assets[]（纯函数，供 SSR
// loader 把贴纸清单静态塞进模板落地页 props）。
//
// 为什么不复用 AdaptProjectDocBase：后者输出的是管线 ProjectDocBuilder 输入
// 形状（background/points/…），**有意丢弃 assets**（管线自己按 template.json
// 的 sheets 产件）；营销页要的恰恰是 assets。
//
// src 缺省按 assetsBase + id + '.png' 补齐（与编辑器 project.ts joinAssetSrc
// 同式）；assetsBase 省略 → 裸文件名。assets 缺失/全无 id → (nil, false)。
func ProjectDocAssets(raw []byte) ([]ProjectDocAsset, bool) {
	var doc struct {
		AssetsBase string `json:"assetsBase"`
		Assets     []struct {
			ID    string `json:"id"`
			Label string `json:"label"`
			Src   string `json:"src"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Assets) == 0 {
		return nil, false
	}
	base := strings.TrimSpace(doc.AssetsBase)
	out := make([]ProjectDocAsset, 0, len(doc.Assets))
	for _, a := range doc.Assets {
		if a.ID == "" {
			continue
		}
		src := a.Src
		if src == "" {
			file := a.ID + ".png"
			switch {
			case base == "":
				src = file
			case strings.HasSuffix(base, "/"):
				src = base + file
			default:
				src = base + "/" + file
			}
		}
		out = append(out, ProjectDocAsset{ID: a.ID, Label: a.Label, Src: src})
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// ValidateTemplate 校验 §4.2 schema 的硬约束：id/name 非空、非 draft（P1-7：
// room_shell_A 等未补齐七点的草稿不进 List/RegisterPaths/API）、三面齐全且
// slots>0、projectDocBase 非空（缺它编辑器 ProjectDoc 组装无输入）。
// faces 只认 left|right|floor（多余面名拒绝，避免 manifest 面序漂移）。
//
// 可选 refRoots 是图纸参考图的存在性校验根目录（按序取第一个命中者；文件
// 数据源传模板自身目录在前、模板根目录兜底）。不给目录（单测直调）只做结构
// 校验。有 Sheets 时（2026-11-11 图纸化契约）逐张校验：len(Items)==Count、
// class/orientation 合法、Refs 文件存在。
func ValidateTemplate(t *Template, refRoots ...string) error {
	if strings.TrimSpace(t.ID) == "" {
		return fmt.Errorf("id is required")
	}
	if strings.TrimSpace(t.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if strings.EqualFold(strings.TrimSpace(t.Status), "draft") {
		return fmt.Errorf("status %q is a draft: not registered until seven-point geometry is complete", t.Status)
	}
	if strings.TrimSpace(t.ProjectDocBase) == "" {
		return fmt.Errorf("projectDocBase is required (editor ProjectDoc has no input without it)")
	}
	if len(t.Faces) != len(FaceNames) {
		return fmt.Errorf("faces must define exactly %d entries (left/right/floor), got %d", len(FaceNames), len(t.Faces))
	}
	for _, f := range FaceNames {
		fc, ok := t.Faces[f]
		if !ok {
			return fmt.Errorf("faces.%s missing", f)
		}
		if fc.Slots <= 0 {
			return fmt.Errorf("faces.%s.slots must be > 0, got %d", f, fc.Slots)
		}
	}
	if err := validateSheets(t.Sheets); err != nil {
		return err
	}
	if len(t.Sheets) > 0 && len(refRoots) > 0 {
		for i, sp := range t.Sheets {
			for _, ref := range sp.Refs {
				if strings.Contains(ref, "://") {
					continue // http(s)/data: 远端参考不查盘
				}
				if _, ok := resolveRefPath(ref, refRoots...); !ok {
					return fmt.Errorf("sheets[%d](%s).refs: 参考图不存在: %q", i, sp.ID, ref)
				}
			}
		}
	}
	return nil
}

// validateSheets 校验图纸定义（2026-11-11 图纸化契约）：id 非空且唯一、
// count>0、items 与 count 等长（一张图纸一次产出全部件）、class 在
// billboard|wall_decor|free_standing|rug_floor 词表内、orientation 在
// prompt 包五朝向词表内。
func validateSheets(sheets []SheetSpec) error {
	seen := map[string]bool{}
	for i, sp := range sheets {
		if strings.TrimSpace(sp.ID) == "" {
			return fmt.Errorf("sheets[%d].id is required", i)
		}
		if seen[sp.ID] {
			return fmt.Errorf("sheets[%d].id duplicate: %q", i, sp.ID)
		}
		seen[sp.ID] = true
		if sp.Count <= 0 {
			return fmt.Errorf("sheets[%d](%s).count must be > 0, got %d", i, sp.ID, sp.Count)
		}
		if len(sp.Items) != sp.Count {
			return fmt.Errorf("sheets[%d](%s).items must have exactly %d entries (count), got %d",
				i, sp.ID, sp.Count, len(sp.Items))
		}
		if !ValidSheetClass(sp.Class) {
			return fmt.Errorf("sheets[%d](%s).class %q 非法（合法值 billboard|wall_decor|free_standing|rug_floor）",
				i, sp.ID, sp.Class)
		}
		if !validSheetOrientation(sp.Orientation) {
			return fmt.Errorf("sheets[%d](%s).orientation %q 非法（合法值 %v）",
				i, sp.ID, sp.Orientation, prompt.OrientationClasses)
		}
	}
	return nil
}

// resolveRefPath 按候选根目录序解析相对参考图路径（兼容以 "/" 开头的模板内
// 绝对写法），取第一个存在的文件并返回绝对路径；全不命中返回 false。
func resolveRefPath(ref string, roots ...string) (string, bool) {
	ref = strings.TrimPrefix(filepath.ToSlash(ref), "/")
	if ref == "" {
		return "", false
	}
	for _, dir := range roots {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, filepath.FromSlash(ref))
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			if abs, err := filepath.Abs(p); err == nil {
				return abs, true
			}
			return p, true
		}
	}
	return "", false
}
