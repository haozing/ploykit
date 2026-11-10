// Package projectdoc 把生成任务 manifest 组装成编辑器可直接 applyProject 消费
// 的 ProjectDoc JSON（开发文档 §5.8 / 决策 D5：Go 任务产物 = manifest.json +
// 组装好的 ProjectDoc；编辑器核心零改码）。
//
// 契约来源：
//   - ProjectDoc 形状 = apps/editor/src/project.ts（background + assetsBase? +
//     assets? + scene），docs/08-editor-parameterization-plan.md §2「能不填就不填」：
//     label 缺省 = id（本组装器直接省略）、anchor 缺省 (0.5,1)（省略）、
//     aspectPx 契约禁填（绝不产出）、mountType 仅 decal 条目产出（billboard 不产）。
//   - scene = 引擎 Scene JSON v4（demo.json 同构）：schemaVersion 4 + 七点几何 +
//     显式画布 scene.scene.canvas + 空 items/recycleBin；深层校验由编辑器
//     loadScene 负责，本层只保证七点齐全。
//   - manifest 形状 = 开发文档 §6 GET /generations/{id}.manifest：
//     stickers[].{id,face,index,status,file,thumb,wpx,anchor,renderMode,mountType,...}。
//
// 【2026-11-10 每文档画布】画布 = 房间裁切区等比满屏（宽恒 960、高随模板）。
// Build 对七点/背景/货架 wpx 统一执行画布重标定（编辑器 normalizeProject 同式
// 仿射 X=(x−dx)·k, Y=(y−dy)·k, w'=w·k）：legacy 1280×720 模板输入被就地迁移成
// 新空间；已重标定的模板输入（k≈1、dx≈0）变换为舍入级恒等（幂等收敛）。DB 种子
// 行 ON CONFLICT DO NOTHING 不随发版重种——旧空间模板行由此在产出侧纠正。
//
// renderMode/mountType 按 face 映射（manifest 未显式给出时）：墙面件
// （left/right）→ billboard；地面件（floor）→ decal（w/h 缺省见 DefaultDecal*，
// manifest 提供 w/h 时优先）。
//
// 输入 JSON 形状（本包契约，错误一律带字段路径大声失败，仿 project.ts fail）：
//
//	templateJSON = {
//	  "id": "room_shell_B",
//	  "background": { "src": "...", "x":0, "y":0, "w":1280, "h":720,
//	                  "crop":[93.6,24,951.6,805], "keyout":{"tolerance":0.1} },
//	  "points": { "pInnerTop": {"x":537.5,"y":-8.6}, ... 七点 ... },
//	  "projectionMode": "perspective",          // 可选，缺省 perspective
//	  "assetsBase": "/uploads/gen/"             // 可选，原样透传
//	}
package projectdoc

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
)

// 七点几何的字段名（demo.json / Scene JSON v3 契约，缺一不可）。
var requiredPoints = []string{
	"pInnerTop", "pInnerBottom",
	"pOuterLeftTop", "pOuterLeftBottom",
	"pOuterRightTop", "pOuterRightBottom",
	"pNearCenter",
}

// decal 的 UV 域基准尺寸缺省（manifest 未提供 w/h 时；地板面归一化坐标，
// docs/08 §2 示例量级）。
const (
	DefaultDecalW = 0.30
	DefaultDecalH = 0.30
)

// canvasTargetW 新画布统一宽（【2026-11-10 每文档画布】房间裁切区等比放大的
// 目标宽；编辑器 project.ts CANVAS_TARGET_W 同值——两侧契约锚点）。
const canvasTargetW = 960.0

// canvasRect 是编辑器显式画布尺寸（scene.scene.canvas，normalizeProject 幂等
// 判定键：有它 = 文档已是重标定空间，缺它 = legacy 触发客户端迁移）。
type canvasRect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// ErrInvalid 输入 JSON 结构性损坏（错误信息含字段路径与原因，仿 project.ts）。
var ErrInvalid = errors.New("projectdoc: 项目文档校验失败")

func fail(path, reason string) error {
	return fmt.Errorf("%w——字段 '%s'：%s", ErrInvalid, path, reason)
}

// ---------- 输入形状（只取所需字段，宽松解析） ----------

type templateDoc struct {
	ID             string        `json:"id"`
	Background     *templateBG   `json:"background"`
	Points         map[string]xy `json:"points"`
	ProjectionMode string        `json:"projectionMode"`
	AssetsBase     string        `json:"assetsBase"`
}

type templateBG struct {
	Src    string          `json:"src"`
	X      float64         `json:"x"`
	Y      float64         `json:"y"`
	W      float64         `json:"w"`
	H      float64         `json:"h"`
	Crop   json.RawMessage `json:"crop"`
	Keyout json.RawMessage `json:"keyout"`
}

type xy struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type manifestDoc struct {
	TaskID     string          `json:"taskId"`
	TemplateID string          `json:"templateId"`
	Status     string          `json:"status"`
	Stickers   []manifestStick `json:"stickers"`
	Errors     json.RawMessage `json:"errors"`
}

type manifestStick struct {
	ID            string    `json:"id"`
	Face          string    `json:"face"`
	Index         int       `json:"index"`
	Status        string    `json:"status"`
	File          string    `json:"file"`
	Thumb         string    `json:"thumb"`
	Wpx           int       `json:"wpx"`
	Anchor        []float64 `json:"anchor"`
	RenderMode    string    `json:"renderMode"`
	MountType     string    `json:"mountType"`
	W             float64   `json:"w"`
	H             float64   `json:"h"`
	Label         string    `json:"label"`
	MissingReason *string   `json:"missingReason"`
}

// ---------- 输出形状（固定字段序；能不填就不填） ----------

type outDoc struct {
	Background outBG      `json:"background"`
	AssetsBase string     `json:"assetsBase,omitempty"`
	Assets     []outAsset `json:"assets"`
	Scene      outScene   `json:"scene"`
}

type outBG struct {
	Src    string          `json:"src"`
	X      float64         `json:"x"`
	Y      float64         `json:"y"`
	W      float64         `json:"w"`
	H      float64         `json:"h"`
	Crop   json.RawMessage `json:"crop,omitempty"`
	Keyout json.RawMessage `json:"keyout,omitempty"`
}

type outAsset struct {
	ID         string   `json:"id"`
	Wpx        int      `json:"wpx,omitempty"`
	AnchorX    *float64 `json:"anchorX,omitempty"` // 指针：anchor 0 是合法值，不能被 omitempty 吃掉
	AnchorY    *float64 `json:"anchorY,omitempty"`
	Src        string   `json:"src"`
	RenderMode string   `json:"renderMode,omitempty"`
	MountType  string   `json:"mountType,omitempty"`
	W          float64  `json:"w,omitempty"`
	H          float64  `json:"h,omitempty"`
	Label      string   `json:"label,omitempty"` // 图纸模式 wall_decor 资产的中文标签（缺省 = id）
}

type outScene struct {
	SchemaVersion int        `json:"schemaVersion"`
	Scene         innerScene `json:"scene"`
}

type innerScene struct {
	ID             string     `json:"id"`
	ProjectionMode string     `json:"projectionMode"`
	Canvas         canvasRect `json:"canvas"`
	Geometry       geometry   `json:"geometry"`
	Items          []any      `json:"items"`
	RecycleBin     recycleBin `json:"recycleBin"`
}

type geometry struct {
	Points map[string]xy `json:"points"`
}

type recycleBin struct {
	Entries []any `json:"entries"`
}

// ---------- 组装 ----------

// Build manifest JSON + 模板 JSON → ProjectDoc JSON。
//
// 校验规则（结构性损坏才报错，缺省派生接管可宽容字段——project.ts 同款分工）：
//   - template：background.{src,x,y,w,h} 必填且有限；points 七点齐全且有限；
//   - manifest：stickers 可省略（= 空货架）；status=="ok" 的条目 id/file 必填；
//     id 重复报错；face 须为 left|right|floor 或图纸 ID（小写标识符，
//     2026-11-11 图纸化契约：sheet.ID）；非 ok（missing）条目跳过不产
//     资产（missingReason 留在 manifest 里，属状态机事实）。
func Build(manifestJSON, templateJSON []byte) ([]byte, error) {
	var tmpl templateDoc
	if err := json.Unmarshal(templateJSON, &tmpl); err != nil {
		return nil, fail("template", "JSON 解析失败: "+err.Error())
	}
	var man manifestDoc
	if err := json.Unmarshal(manifestJSON, &man); err != nil {
		return nil, fail("manifest", "JSON 解析失败: "+err.Error())
	}

	// --- template 校验 ---
	if tmpl.Background == nil {
		return nil, fail("template.background", "缺失（需 { src, x, y, w, h } 对象）")
	}
	bg := tmpl.Background
	if bg.Src == "" {
		return nil, fail("template.background.src", "应为非空 string")
	}
	for _, k := range []string{"x", "y", "w", "h"} {
		var v float64
		switch k {
		case "x":
			v = bg.X
		case "y":
			v = bg.Y
		case "w":
			v = bg.W
		case "h":
			v = bg.H
		}
		if !finite(v) {
			return nil, fail("template.background."+k, "应为有限数（拒绝 NaN/Infinity）")
		}
	}
	if len(tmpl.Points) == 0 {
		return nil, fail("template.points", "缺失（七点几何）")
	}
	points := make(map[string]xy, len(requiredPoints))
	for _, name := range requiredPoints {
		p, ok := tmpl.Points[name]
		if !ok {
			return nil, fail("template.points."+name, "缺失（七点几何必需点）")
		}
		if !finite(p.X) || !finite(p.Y) {
			return nil, fail("template.points."+name, "应为有限数（拒绝 NaN/Infinity）")
		}
		points[name] = p
	}

	// --- 画布重标定（【2026-11-10 每文档画布】编辑器 project.ts 同式） ---
	// 旧绘制 s_old = bg.H/crop 高（高度受限 contain），dx = bg.X + (bg.W − cw·s_old)/2，
	// dy = bg.Y；新画布 H = round(ch·960/cw)，k = (960/cw)/s_old。
	// 七点仿射 X=(x−dx)·k / Y=(y−dy)·k；货架 wpx 同乘（billboard 默认显示宽，
	// 设计 px 域）；背景重写为 {0,0,960,H}（crop/keyout/src 不变——新绘制公式
	// 天然适配，编辑器 drawShellImage 零改码）。
	var crop []float64
	if len(bg.Crop) > 0 {
		if err := json.Unmarshal(bg.Crop, &crop); err != nil || len(crop) != 4 {
			crop = nil // 坏 crop 按缺失处理（编辑器 deriveCanvasPlan 同款宽容归一）
		}
	}
	var cw, ch, dx, dy, k float64
	switch {
	case len(crop) == 4 && crop[2] > 0 && crop[3] > 0:
		cw, ch = crop[2], crop[3]
		sOld := bg.H / ch
		dx = bg.X + (bg.W-cw*sOld)/2
		dy = bg.Y
		k = canvasTargetW / cw / sOld
	case bg.W > 0:
		// 无 crop：房间区 = 背景矩形本体
		cw, ch = bg.W, bg.H
		dx, dy = bg.X, bg.Y
		k = canvasTargetW / cw
	default:
		return nil, fail("template.background.w", "应为正数（画布重标定基准）")
	}
	hNew := math.Round(ch * canvasTargetW / cw)
	for name, p := range points {
		points[name] = xy{X: (p.X - dx) * k, Y: (p.Y - dy) * k}
	}

	// --- manifest 校验 + 资产映射 ---
	seen := map[string]bool{}
	assets := make([]outAsset, 0, len(man.Stickers))
	for i, s := range man.Stickers {
		path := fmt.Sprintf("manifest.stickers[%d]", i)
		if s.Status != "ok" {
			continue // missing 件不进货架（缺槽由补采/重 roll 状态机处理）
		}
		if s.ID == "" {
			return nil, fail(path+".id", "应为非空 string")
		}
		if seen[s.ID] {
			return nil, fail(path+".id", fmt.Sprintf("重复：'%s'", s.ID))
		}
		seen[s.ID] = true
		if s.File == "" {
			return nil, fail(path+".file", "ok 件应有贴纸 URL")
		}
		if !validManifestFace(s.Face) {
			return nil, fail(path+".face", fmt.Sprintf("应为 left|right|floor 或图纸 ID（小写标识符），收到 %q", s.Face))
		}
		a := outAsset{
			ID:    s.ID,
			Src:   s.File,
			Label: s.Label, // 图纸模式 wall_decor 资产的中文标签（空则省略 = id）
		}
		if s.Wpx > 0 {
			a.Wpx = int(math.Round(float64(s.Wpx) * k)) // 画布重标定：显示宽同乘 k
		}
		if len(s.Anchor) == 2 && finite(s.Anchor[0]) && finite(s.Anchor[1]) {
			ax, ay := s.Anchor[0], s.Anchor[1]
			a.AnchorX = &ax
			a.AnchorY = &ay
		}
		// renderMode：manifest 显式给出（且合法）优先；否则按 face 映射。
		rm := s.RenderMode
		if rm != "billboard" && rm != "decal" {
			rm = mapFaceRenderMode(s.Face)
		}
		a.RenderMode = rm
		if rm == "decal" {
			// decal 契约：w/h 必填（UV 域基准尺寸）+ mountType 面白名单。
			a.W, a.H = s.W, s.H
			if a.W <= 0 || !finite(a.W) {
				a.W = DefaultDecalW
			}
			if a.H <= 0 || !finite(a.H) {
				a.H = DefaultDecalH
			}
			a.MountType = mapMountType(s.MountType, s.Face)
		}
		assets = append(assets, a)
	}

	// --- 场景七点 ---
	sceneID := man.TaskID
	if sceneID == "" {
		sceneID = tmpl.ID
	}
	projection := tmpl.ProjectionMode
	if projection == "" {
		projection = "perspective"
	}

	out := outDoc{
		Background: outBG{
			// 画布重标定后背景：房间裁切区=画布（x/y 恒 0；宽恒 960）
			Src: bg.Src, X: 0, Y: 0, W: canvasTargetW, H: hNew, Crop: bg.Crop, Keyout: bg.Keyout,
		},
		AssetsBase: tmpl.AssetsBase,
		Assets:     assets,
		Scene: outScene{
			SchemaVersion: 4,
			Scene: innerScene{
				ID:             "sc_" + sceneID,
				ProjectionMode: projection,
				Canvas:         canvasRect{X: canvasTargetW, Y: hNew},
				Geometry:       geometry{Points: points},
				Items:          []any{},
				RecycleBin:     recycleBin{Entries: []any{}},
			},
		},
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// manifestFaceRe 是合法 face 值的形状：旧三面（left|right|floor）或图纸模式
// 的 sheet.ID（小写标识符，如 wall_left_furniture——2026-11-11 图纸化契约，
// generation_sheets.face 列与 manifest stickers[].face 都存 sheet.ID）。
var manifestFaceRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// validManifestFace 报告 face 是否合法（旧三面或图纸 ID 形状）。
func validManifestFace(face string) bool {
	if face == "left" || face == "right" || face == "floor" {
		return true
	}
	return manifestFaceRe.MatchString(face)
}

// mapFaceRenderMode face → 形态映射（manifest 未显式给出 renderMode 时的
// 兜底）：地面件 decal（贴面四角随面变形），墙面件 billboard（自由立牌）。
// 图纸模式的 manifest 总是显式给出 renderMode（引擎按 sheet.Class 映射），
// 图纸 ID face 走 billboard 兜底即可。
func mapFaceRenderMode(face string) string {
	if face == "floor" {
		return "decal"
	}
	return "billboard"
}

// mapMountType mountType 归一到 ProjectDoc 契约（wall|floor|any）；
// manifest 用 wall_decor 这类富值时收敛到 wall。
func mapMountType(mt, face string) string {
	switch mt {
	case "wall", "wall_decor", "wall_art":
		return "wall"
	case "floor":
		return "floor"
	case "any":
		return "any"
	case "":
		if face == "floor" {
			return "floor"
		}
		return "wall"
	default:
		// 未知富值：按面归属兜底，不放坏枚举进编辑器。
		if face == "floor" {
			return "floor"
		}
		return "wall"
	}
}

func finite(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}
