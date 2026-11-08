package sticker

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"myproduct/internal/pipeline/prompt"
)

// 背景模板注册器（docs/09 §4.2 / §6）：扫盘 example/assets/templates/*/template.json，
// 校验后驻内存缓存。模板目录尚无实体文件时返回空列表（不 panic、不报错）——
// 模板入库是内容运营动作（room_shell_B 补齐七点后上架），不是部署动作。
// 1003_templates 迁移按任务要求不建：模板用文件注册器，不走 DB。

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

// cachedTemplate 缓存模板定义、template.json 原始字节与 projectDocBase 适配
// 后的 ProjectDocBuilder 输入字节（见 ProjectDocBaseRaw / adaptProjectDocBase）。
type cachedTemplate struct {
	tpl     Template
	raw     []byte
	docBase []byte
	path    string
}

// TemplateRegistry 是模板的文件注册器：目录扫描 + 内存缓存。
// 并发安全；目录不存在/为空/含坏文件都降级为「跳过 + 告警日志」。
type TemplateRegistry struct {
	dir string
	log *slog.Logger

	mu     sync.RWMutex
	cache  []cachedTemplate
	byID   map[string]cachedTemplate
	loaded bool
}

// NewTemplateRegistry 建注册器。dir 为模板根目录（约定
// example/assets/templates，可由 STICKER_TEMPLATES_DIR 覆盖）。
func NewTemplateRegistry(dir string, log *slog.Logger) *TemplateRegistry {
	if log == nil {
		log = slog.Default()
	}
	return &TemplateRegistry{dir: dir, log: log}
}

// Dir 返回模板根目录。
func (r *TemplateRegistry) Dir() string { return r.dir }

// List 返回全部合法模板（首次调用时懒加载扫描；之后走内存缓存）。
// 目录不存在时返回空切片，绝不 panic（运行时目录缺失是合法状态）。
func (r *TemplateRegistry) List() []Template {
	r.ensure()
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Template, len(r.cache))
	for i, c := range r.cache {
		out[i] = c.tpl
	}
	return out
}

// Get 按 id 取模板；第二个返回值指出是否存在。原始文件字节经 Raw 一起给出。
func (r *TemplateRegistry) Get(id string) (Template, bool) {
	r.ensure()
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.byID[id]
	return c.tpl, ok
}

// Raw 返回模板 template.json 的原始字节。
func (r *TemplateRegistry) Raw(id string) ([]byte, bool) {
	r.ensure()
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.byID[id]
	return c.raw, ok
}

// ProjectDocBaseRaw 返回模板 projectDocBase 文件适配后的 ProjectDocBuilder
// 输入字节（P1-6）：ProjectDocBuilder（pipeline/projectdoc.Build）的第二输入
// 契约是「壳图 + 顶层七点」的平铺形状；projectDocBase 文件的作者形状是编辑器
// ProjectDoc（background + scene.scene.geometry.points 七点），扫描时统一适配
// （adaptProjectDocBase），平铺形状原样透传。约定 projectDocBase 指向模板自身
// 目录内的文件（取其文件名挂到模板目录下解析，绝不越出模板目录）。
func (r *TemplateRegistry) ProjectDocBaseRaw(id string) ([]byte, bool) {
	r.ensure()
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.byID[id]
	if !ok || c.docBase == nil {
		return nil, false
	}
	return c.docBase, true
}

// SheetRefPaths 返回模板图纸的参考图绝对路径（与 Sheets 同序对齐；相对模板
// 自身目录解析、缺失回退模板根目录——与 validateTemplate 的存在性校验同口径）。
// 引擎把解析结果灌回 RunInput.Template.Sheets[i].Refs 后交给 GenerateSheet
// （2026-11-11 图纸化契约：双参考 = 白膜在前、彩图在后，hiapi i2i 多参考图）。
func (r *TemplateRegistry) SheetRefPaths(id string) ([][]string, bool) {
	r.ensure()
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.byID[id]
	if !ok || len(c.tpl.Sheets) == 0 {
		return nil, false
	}
	dir := filepath.Dir(c.path)
	out := make([][]string, len(c.tpl.Sheets))
	for i, sp := range c.tpl.Sheets {
		for _, ref := range sp.Refs {
			if strings.Contains(ref, "://") {
				out[i] = append(out[i], ref) // 远端参考原样透传
				continue
			}
			p, ok := resolveRefPath(ref, dir, r.dir)
			if !ok {
				// 注册时已校验存在；运行期被删属环境损坏，丢弃该参考并告警
				//（少一张参考图好过整任务中断）。
				r.log.Warn("sticker template sheet ref missing at resolve time",
					"template", id, "sheet", sp.ID, "ref", ref)
				continue
			}
			out[i] = append(out[i], p)
		}
	}
	return out, true
}

// adaptProjectDocBase 把 projectDocBase 文件字节适配成 pipeline/projectdoc
// Build 的输入形状：{ id?, background, points, projectionMode, assetsBase }。
// 编辑器 ProjectDoc 形状（七点在 scene.scene.geometry.points）展开到顶层；
// 已是平铺形状（顶层 points）原样返回。两种形状都认不得 → (nil, false)。
func adaptProjectDocBase(raw []byte) ([]byte, bool) {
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

// Reload 重新扫盘（模板上架/热更后调用；测试用它注入 fixture）。
func (r *TemplateRegistry) Reload() {
	r.mu.Lock()
	r.loaded = false
	r.mu.Unlock()
	r.ensure()
}

func (r *TemplateRegistry) ensure() {
	r.mu.RLock()
	if r.loaded {
		r.mu.RUnlock()
		return
	}
	r.mu.RUnlock()

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.loaded { // 双检：并发首调只扫一次
		return
	}
	r.cache, r.byID = r.scan()
	r.loaded = true
}

// scan 扫描 dir 下一级子目录的 template.json。缺失目录 = 空模板集。
func (r *TemplateRegistry) scan() ([]cachedTemplate, map[string]cachedTemplate) {
	out := []cachedTemplate{}
	byID := map[string]cachedTemplate{}

	entries, err := os.ReadDir(r.dir)
	if err != nil {
		if !os.IsNotExist(err) {
			r.log.Warn("sticker templates dir unreadable; serving empty template list", "dir", r.dir, "err", err)
		}
		return out, byID
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(r.dir, e.Name(), "template.json")
		raw, err := os.ReadFile(path)
		if err != nil {
			r.log.Warn("sticker template skipped: template.json unreadable", "path", path, "err", err)
			continue
		}
		var tpl Template
		if err := json.Unmarshal(raw, &tpl); err != nil {
			r.log.Warn("sticker template skipped: template.json invalid", "path", path, "err", err)
			continue
		}
		if err := validateTemplate(&tpl, filepath.Join(r.dir, e.Name()), r.dir); err != nil {
			r.log.Warn("sticker template skipped: invalid definition", "path", path, "err", err)
			continue
		}
		if _, dup := byID[tpl.ID]; dup {
			r.log.Warn("sticker template skipped: duplicate id", "id", tpl.ID)
			continue
		}
		// projectDocBase 文件随模板一起缓存并适配为 ProjectDocBuilder 输入形状
		// （P1-6）：读不到/两种形状都认不得 = 编辑器 ProjectDoc 组装没有合法
		// 输入，模板不注册（带路径大声告警，绝不带病上架）。
		docBase, err := os.ReadFile(filepath.Join(r.dir, e.Name(), filepath.Base(strings.TrimPrefix(tpl.ProjectDocBase, "/"))))
		if err != nil {
			r.log.Warn("sticker template skipped: projectDocBase unreadable", "path", path, "base", tpl.ProjectDocBase, "err", err)
			continue
		}
		adapted, ok := adaptProjectDocBase(docBase)
		if !ok {
			r.log.Warn("sticker template skipped: projectDocBase shape unrecognized (needs background + seven points)", "path", path, "base", tpl.ProjectDocBase)
			continue
		}
		c := cachedTemplate{tpl: tpl, raw: raw, docBase: adapted, path: path}
		out = append(out, c)
		byID[tpl.ID] = c
	}
	return out, byID
}

// validateTemplate 校验 §4.2 schema 的硬约束：id/name 非空、非 draft（P1-7：
// room_shell_A 等未补齐七点的草稿不进 List/RegisterPaths/API）、三面齐全且
// slots>0、projectDocBase 非空（缺它编辑器 ProjectDoc 组装无输入）。
// faces 只认 left|right|floor（多余面名拒绝，避免 manifest 面序漂移）。
//
// 可选 refRoots 是图纸参考图的存在性校验根目录（按序取第一个命中者；scan 传
// 模板自身目录在前、模板根目录兜底）。不给目录（单测直调）只做结构校验。
// 有 Sheets 时（2026-11-11 图纸化契约）逐张校验：len(Items)==Count、
// class/orientation 合法、Refs 文件存在。
func validateTemplate(t *Template, refRoots ...string) error {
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

// templateListDTO 是 GET /api/v1/templates 的输出 schema（§6，逐字段一致）。
type templateListDTO struct {
	ID         string                  `json:"id"`
	Name       string                  `json:"name"`
	PreviewURL string                  `json:"previewUrl"`
	Faces      map[string]TemplateFace `json:"faces"`
}
