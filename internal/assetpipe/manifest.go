package assetpipe

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// B0 盘点清单：看 A3 满摆场景，逐件判定怎么处理。
//
// 判定本身由 agent 或人**看图**完成（规划文档 §4 B0），本包不替它做判断；
// 这里只负责格式、校验，以及后续步骤要用的派生信息（分组、is_flat）。
//
// 每件的 action：
//
//	reuse         通用库已有，直接复用 → 不提取
//	variant       通用原型 + 主题结构变体 → 进 B1 宫格、走 3D
//	extract       非通用立体件 → 进 B1 宫格、走 3D
//	extract_flat  非通用平面件 → 进 B1 宫格，切出即成品，不走 3D
//	ignore        背景/纯装饰 → 丢弃

// Action 是 B0 对一件的处理判定。
type Action string

// B0 动作。
const (
	ActionReuse       Action = "reuse"
	ActionVariant     Action = "variant"
	ActionExtract     Action = "extract"
	ActionExtractFlat Action = "extract_flat"
	ActionIgnore      Action = "ignore"
)

// SizeClass 是尺寸档（相对房间宽度）：L ≥0.35 / M 0.15–0.35 / S 0.05–0.15 / XS <0.05。
type SizeClass string

// 尺寸档。
const (
	SizeL  SizeClass = "L"
	SizeM  SizeClass = "M"
	SizeS  SizeClass = "S"
	SizeXS SizeClass = "XS"
)

// SceneItem 是场景里的一件——**B0 看图认出来的**，不是事先写好的。
type SceneItem struct {
	// ID 是 B0 给这件起的短标识（如 "gumball_machine"），后续步骤用它指代。
	// ignore 的件可为空。同一次盘点内唯一。
	ID string `json:"id"`
	// Desc 是看图认出的这件是什么（英文，一句话），B1 提取时据此告诉 AI 取哪件。
	Desc string `json:"desc"`
	// BBox 是在 A3 里的外接矩形 [x, y, w, h]（像素），供裁片参考与尺寸估计。
	BBox [4]int `json:"bbox"`
	// IsUniversal 报告是否命中通用库。
	IsUniversal bool `json:"is_universal"`
	// MatchedUID 是命中的通用库模型 id；未命中为空。
	MatchedUID string `json:"matched_uid,omitempty"`
	// IsFlat 报告是否平面件（地毯/挂画/花环/挂钟等，厚度可忽略）。
	IsFlat bool `json:"is_flat"`
	// Plane 仅平面件有：floor（贴地）/ wall（贴墙）。B1 据此给贴合约束——
	// 平面件不走 3D，切出来就是成品，角度必须对。
	Plane string `json:"plane,omitempty"`
	// Face 是装配面归属（G 步拼 pack 用）：wall_left / wall_right / center /
	// flat_top。B0 看图时按件挂在哪面墙/落在哪就地给出；空 = 地面立体件
	// 缺省 center。它是编辑器摆位语义（进哪张图纸/哪个面），不是渲染约束。
	Face string `json:"face,omitempty"`
	// Label 是上架后在编辑器/货架里显示的**短名**（英文，2–4 词 Title Case，
	// 如 "Candy Counter"）。与 Desc 是两回事：Desc 是给 AI 的提示词描述
	//（"a long wooden display counter with a glass case…"），Label 是给人看的
	// UI 文案。线上 13 套的 label 全是人工短名，不能从描述程序化推导。
	// 可选：空 = G 步回退用 id。
	Label string `json:"label,omitempty"`
	// Action 是处理判定。
	Action Action `json:"action"`
	// SizeClass 是尺寸档；空 = 由 bbox 自动推。
	SizeClass SizeClass `json:"size_class,omitempty"`
}

// SceneManifest 是 B0 的完整产出。
type SceneManifest struct {
	Theme       string      `json:"theme"`
	SourceScene string      `json:"source_scene"`
	Items       []SceneItem `json:"items"`
}

// RoomWidthRef 是 A3 里房间地面的参考宽度占比（左墙脚 wL + 右墙脚 wR ÷ 画布宽）。
// 用于由 bbox 推尺寸档：与白模参数一致（430+590)/1448。
const RoomWidthRef = (430.0 + 590.0) / 1448.0

// LoadSceneManifest 读盘点清单并校验。
func LoadSceneManifest(path string) (*SceneManifest, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("assetpipe: 读盘点清单失败: %w", err)
	}
	var m SceneManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("assetpipe: 盘点清单 JSON 无效 %s: %w", path, err)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// Save 写盘点清单（缩进 JSON）。
func (m *SceneManifest) Save(path string) error {
	if err := m.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return fmt.Errorf("assetpipe: 写盘点清单失败: %w", err)
	}
	return nil
}

// Validate 检查清单自洽：动作合法、id 唯一、有描述、bbox 非负、
// 平面件有 plane、平面件不能走 3D、立体件不能标 extract_flat。
func (m *SceneManifest) Validate() error {
	if len(m.Items) == 0 {
		return fmt.Errorf("assetpipe: 盘点清单没有条目")
	}
	seen := map[string]bool{}
	for i, it := range m.Items {
		if it.Action == ActionIgnore {
			continue
		}
		if it.ID == "" {
			return fmt.Errorf("assetpipe: 盘点第 %d 件缺 id", i+1)
		}
		if seen[it.ID] {
			return fmt.Errorf("assetpipe: 盘点 id 重复: %s", it.ID)
		}
		seen[it.ID] = true
		// 进宫格的件必须有描述：B1 靠它告诉 AI「取哪一件」。
		if it.GoesToGrid() && strings.TrimSpace(it.Desc) == "" {
			return fmt.Errorf("assetpipe: 物品 %s 缺 desc（B1 提取时要告诉 AI 取哪件）", it.ID)
		}
		switch it.Action {
		case ActionReuse, ActionVariant, ActionExtract, ActionExtractFlat:
		default:
			return fmt.Errorf("assetpipe: 物品 %s 的 action 无效: %q", it.ID, it.Action)
		}
		if it.BBox[2] < 0 || it.BBox[3] < 0 {
			return fmt.Errorf("assetpipe: 物品 %s 的 bbox 宽高为负", it.ID)
		}
		// 平面件与动作必须一致：平面件只能 extract_flat/reuse/ignore；立体件不能 extract_flat。
		if it.IsFlat && (it.Action == ActionExtract || it.Action == ActionVariant) {
			return fmt.Errorf("assetpipe: 平面件 %s 不应走 3D（action=%s），应为 extract_flat", it.ID, it.Action)
		}
		if !it.IsFlat && it.Action == ActionExtractFlat {
			return fmt.Errorf("assetpipe: 立体件 %s 不应标 extract_flat", it.ID)
		}
		// 要提取的平面件必须有 plane：B1 据此给贴合约束（贴地/贴墙）。
		if it.IsFlat && it.Action == ActionExtractFlat && it.Plane != "floor" && it.Plane != "wall" {
			return fmt.Errorf("assetpipe: 平面件 %s 的 plane 须为 floor 或 wall", it.ID)
		}
		if !it.IsFlat && it.Plane != "" {
			return fmt.Errorf("assetpipe: 立体件 %s 不应有 plane", it.ID)
		}
	}
	return nil
}

// Needs3D 报告该件是否要走进 3D 的路径（variant/extract 的立体件）。
func (it SceneItem) Needs3D() bool {
	return !it.IsFlat && (it.Action == ActionExtract || it.Action == ActionVariant)
}

// GoesToGrid 报告该件是否要进 B1 宫格（除 reuse/ignore 外都要）。
func (it SceneItem) GoesToGrid() bool {
	return it.Action == ActionExtract || it.Action == ActionVariant || it.Action == ActionExtractFlat
}

// ClassifySize 由 bbox 宽度（相对房间地面宽）推尺寸档。
func ClassifySize(bboxW, sceneW int) SizeClass {
	if sceneW <= 0 {
		return SizeM
	}
	frac := float64(bboxW) / (float64(sceneW) * RoomWidthRef)
	switch {
	case frac >= 0.35:
		return SizeL
	case frac >= 0.15:
		return SizeM
	case frac >= 0.05:
		return SizeS
	default:
		return SizeXS
	}
}

// ExtractGroups 把要进宫格的件按「尺寸档」分组，每组 ≤6 件。
//
// 同档分组是必要的：画布固定时每件像素只由「一行放几件」决定，大件和小件同张
// 会把小件画得很小（实测 6 件/张每件最长边 383px，2 件/张 574px）。size_class
// 为空的件先由 bbox 推出来。返回的组按 L→XS 排序。
//
// **不合并小组**，哪怕某档只有 1 件：件数少的组每件分到的像素更多（见上），
// 对小件是好事；而跨档合并等于把大家具和中件混放，正是同档分组要避免的。
// 代价是多一张 B1 调用（≈$0.1），远小于混放带来的质量损失。
func (m *SceneManifest) ExtractGroups(sceneW int) [][]SceneItem {
	bySize := map[SizeClass][]SceneItem{}
	order := []SizeClass{SizeL, SizeM, SizeS, SizeXS}
	for _, it := range m.Items {
		if !it.GoesToGrid() {
			continue
		}
		sc := it.SizeClass
		if sc == "" {
			sc = ClassifySize(it.BBox[2], sceneW)
		}
		bySize[sc] = append(bySize[sc], it)
	}
	var groups [][]SceneItem
	for _, sc := range order {
		items := bySize[sc]
		for len(items) > 0 {
			n := min(len(items), 6)
			groups = append(groups, items[:n])
			items = items[n:]
		}
	}
	return groups
}

// CountCheck 把盘点出的件数和主题期望的件数比，报告差多少。
//
// 没有预写的物品清单可以逐件对照——场景里有什么就是什么（B0 的产出就是
// 清单）。能核对的只有数量：差得多说明 A3 摆得太满/太空，或 B0 漏看/重复
// 认了，需要人回头检查，而不是「缺了某件该补提」。
//
// diff = 实际件数 − 期望件数。0 表示数量吻合。
func (m *SceneManifest) CountCheck(target int) (actual, diff int) {
	if target <= 0 {
		target = DefaultTargetCount
	}
	for _, it := range m.Items {
		if it.Action != ActionIgnore {
			actual++
		}
	}
	return actual, actual - target
}
