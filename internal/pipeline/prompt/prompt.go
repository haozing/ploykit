// Package prompt 是生图文案层（移植自老管线 pipeline/providers/recipe.py 与
// orientation_prompts.py，实测固化文案原样保留，勿随手改写）。
//
// 负面约束教训（orientation_prompts.py:9-11，P1 实测）：prompt 禁止
// "no touching" / "不许…" 类负面词——负面表述会被生图模型当成正向内容画出来。
// 本包新增文案（宫格排版指令等）全部只用正面描述；PROMPT_TAIL 里的
// "no background, no shadow, no text" 属实测配方原文，原样保留。
package prompt

import (
	"errors"
	"fmt"
	"strings"
)

// PromptTail i2i 通用尾巴（recipe.py:27-29 原文照搬，单件配方）。
const PromptTail = ("cozy hand-drawn storybook illustration style matching the reference image, " +
	"warm brown and cream palette, thick dark outlines, flat isometric 3/4 view from above " +
	"at 45 degrees, single object centered, no background, no shadow, no text")

// SheetTail 宫格尾巴：PROMPT_TAIL 的「单件居中」段改为多件等距宫格措辞，
// 其余原文不动（开发文档 §5.3：单件居中改多件等距宫格）。
const SheetTail = ("cozy hand-drawn storybook illustration style matching the reference image, " +
	"warm brown and cream palette, thick dark outlines, flat isometric 3/4 view from above " +
	"at 45 degrees, each object fully visible in its own cell, no background, no shadow, no text")

// SheetTailStyled 风格化任务的宫格尾巴：调色/材质短语不再写死模板配色，
// 改为锚定风格参考图（docs/10 v2 §"提示词病灶"——SheetTail 的 "warm brown
// and cream palette" 会与任务风格样本在文字层打架，实测压过参考图）。
const SheetTailStyled = ("cozy hand-drawn storybook illustration style, color palette, " +
	"materials and line quality exactly matching the style reference image, " +
	"thick dark outlines, flat isometric 3/4 view from above " +
	"at 45 degrees, each object fully visible in its own cell, no background, no shadow, no text")

// PromptTailStyled 风格化任务的单件（补采）尾巴。
const PromptTailStyled = ("cozy hand-drawn storybook illustration style, color palette, " +
	"materials and line quality exactly matching the style reference image, " +
	"thick dark outlines, flat isometric 3/4 view from above at 45 degrees, " +
	"single object centered, no background, no shadow, no text")

// TopViewBoost slim_hanging 俯视强化词（recipe.py:32）。
const TopViewBoost = "Viewed from above at 45 degrees, top surface clearly visible."

// S2SilhouetteInstr S2 剪影替换指令（recipe.py:35-37）。
const S2SilhouetteInstr = ("Use the first image as style reference only. In the second image, " +
	"replace the gray silhouette with the real object at the same position " +
	"and size, following the isometric guide lines for perspective.")

// S3GridInstr S3 透视网格指令（recipe.py:40-41）。
const S3GridInstr = ("Use the reference image for style and follow its magenta isometric " +
	"perspective grid for the object angle.")

// StrategyByClass 骨架物件分类 → 结构注入策略（recipe.py:20-24 赛马结论）：
// solid_large(柜/架/家电)→S2 剪影底图；slim_hanging(灯)→S1 纯参考；
// flat(地毯/挂画/窗)→S1（禁 S2，平面件会被带偏成正俯视投影）。
var StrategyByClass = map[string]string{
	"solid_large":  "S2",
	"slim_hanging": "S1",
	"flat":         "S1",
}

// OrientationClasses 五朝向合法集合（rules/pet-sticker.yaml orientation.classes）。
var OrientationClasses = []string{"wall_left", "wall_right", "wall_back", "center", "flat_top"}

// OrientationDesc 五朝向英文生成描述（orientation_prompts.py:42-55 原文照搬；
// 正面措辞，角度词面向等轴测平行投影）。
var OrientationDesc = map[string]string{
	"wall_left": ("Viewed from the front-right, showing its right side face and top face, " +
		"with isometric 30 degree edge angles."),
	"wall_right": ("Viewed from the front-left, showing its left side face and top face, " +
		"with isometric 30 degree edge angles."),
	"wall_back": ("Viewed straight on from the front, its front face parallel to the picture " +
		"plane with vertical sides kept vertical, and the top face slightly " +
		"visible above."),
	"center": ("Viewed in a balanced three-quarter isometric view from above, showing its " +
		"front face, one side face and the top face in equal measure, with " +
		"isometric 30 degree edge angles."),
	"flat_top": ("Seen from directly above as a flat diamond shape lying flat on the ground, " +
		"its outline following the isometric 30 degree floor grid."),
}

var (
	ErrUnknownOrientation = errors.New("prompt: 未知朝向")
	ErrUnknownClass       = errors.New("prompt: 未知物件分类")
	ErrUnknownStrategy    = errors.New("prompt: 未知策略")
)

// Route 按骨架物件分类返回策略（recipe.py route；S1 纯参考 / S2 剪影底图 /
// S3 网格）。
func Route(objectClass string) (string, error) {
	s, ok := StrategyByClass[objectClass]
	if !ok {
		return "", fmt.Errorf("%w %q，合法值: solid_large/slim_hanging/flat", ErrUnknownClass, objectClass)
	}
	return s, nil
}

// BuildSinglePrompt 单件（补采）prompt：主体描述 + 朝向描述 + 通用尾巴
// （orientation_prompts.py:66-73 build_oriented_prompt 移植）。五朝向用于
// 重 roll 后仍缺槽的单件兜底生成。
func BuildSinglePrompt(desc, orientation string) (string, error) {
	oriDesc, ok := OrientationDesc[orientation]
	if !ok {
		return "", fmt.Errorf("%w %q，合法值: %v", ErrUnknownOrientation, orientation, OrientationClasses)
	}
	return fmt.Sprintf("Create a single %s sticker element, %s, %s.", desc, oriDesc, PromptTail), nil
}

// BuildSheetPrompt 宫格（主链）prompt：物件清单 + 宫格尾巴（单件居中改多件）
// + 宫格排版指令（等距排布、件与件互不接触→正面措辞「fully separated」、
// 留白均匀、透明底；开发文档 §5.3 第 1 条）。
//
// items 为逐件英文物件描述（如 "round wall clock"）；cols×rows 为宫格行列，
// 须容纳 len(items)（不足报错）。文案只用正面措辞（orientation_prompts.py
// 负面词教训）：分离/留白/透明底全部描述「要什么」。
func BuildSheetPrompt(items []string, cols, rows int) (string, error) {
	n := len(items)
	if n == 0 {
		return "", errors.New("prompt: 物件清单为空")
	}
	if cols < 1 || rows < 1 {
		return "", fmt.Errorf("prompt: 宫格行列非法: %d x %d", cols, rows)
	}
	if cols*rows < n {
		return "", fmt.Errorf("prompt: 宫格 %d x %d 容不下 %d 件", cols, rows, n)
	}
	head := fmt.Sprintf("Create a sticker sheet containing %d separate objects, in this order: %s.",
		n, strings.Join(items, ", "))
	layout := fmt.Sprintf(
		"Arrange the objects in a %d by %d grid reading left to right and top to bottom, "+
			"evenly spaced with generous clear space around every object, "+
			"each object fully separated from its neighbors and shown from the front, "+
			"on a plain transparent background.", cols, rows)
	return head + " " + SheetTail + ". " + layout, nil
}

// BuildSheetPromptStyled 风格化任务的宫格 prompt：与 BuildSheetPrompt 相同
// 结构，但调色/材质短语锚定风格参考图（不写死模板配色）。
func BuildSheetPromptStyled(items []string, cols, rows int) (string, error) {
	n := len(items)
	if n == 0 {
		return "", errors.New("prompt: 物件清单为空")
	}
	if cols < 1 || rows < 1 {
		return "", fmt.Errorf("prompt: 宫格 %d x %d 行列非法", cols, rows)
	}
	if cols*rows < n {
		return "", fmt.Errorf("prompt: 宫格 %d x %d 容不下 %d 件", cols, rows, n)
	}
	head := fmt.Sprintf("Create a sticker sheet containing %d separate objects, in this order: %s.",
		n, strings.Join(items, ", "))
	layout := fmt.Sprintf(
		"Arrange the objects in a %d by %d grid reading left to right and top to bottom, "+
			"evenly spaced with generous clear space around every object, "+
			"each object fully separated from its neighbors and shown from the front, "+
			"on a plain transparent background.", cols, rows)
	return head + " " + SheetTailStyled + ". " + layout, nil
}

// BuildSinglePromptStyled 风格化任务的单件补采 prompt。
func BuildSinglePromptStyled(desc, orientation string) (string, error) {
	oriDesc, ok := OrientationDesc[orientation]
	if !ok {
		return "", fmt.Errorf("%w %q，合法值: %v", ErrUnknownOrientation, orientation, OrientationClasses)
	}
	return fmt.Sprintf("Create a single %s sticker element, %s, %s.", desc, oriDesc, PromptTailStyled), nil
}

// BuildPrompt 分类路由版单件 prompt（recipe.py:53-78 build_prompt 移植）：
// 主体描述 + 可选朝向描述 + 通用尾巴 + 分类/策略附加指令。strategy 缺省按
// Route(objectClass)；显式传入用于 A/B 实验（如强制 S3）。flat 类禁 S2。
func BuildPrompt(desc, objectClass, strategy, orientation string) (string, error) {
	if strategy == "" {
		var err error
		if strategy, err = Route(objectClass); err != nil {
			return "", err
		}
	}
	if objectClass == "flat" && strategy == "S2" {
		return "", errors.New("prompt: flat 类禁用形状剪影（S2 会把平面件投影带偏），路由应为 S1/S3")
	}
	var head string
	switch {
	case orientation == "":
		head = fmt.Sprintf("Create a single %s sticker element, %s.", desc, PromptTail)
	default:
		oriDesc, ok := OrientationDesc[orientation]
		if !ok {
			return "", fmt.Errorf("%w %q，合法值: %v", ErrUnknownOrientation, orientation, OrientationClasses)
		}
		head = fmt.Sprintf("Create a single %s sticker element, %s, %s.", desc, oriDesc, PromptTail)
	}
	parts := []string{head}
	if objectClass == "slim_hanging" {
		parts = append(parts, TopViewBoost)
	}
	switch strategy {
	case "S2":
		parts = append(parts, S2SilhouetteInstr)
	case "S3":
		parts = append(parts, S3GridInstr)
	case "S1":
		// 纯参考：无附加指令。
	default:
		return "", fmt.Errorf("%w %q，合法值: S1/S2/S3", ErrUnknownStrategy, strategy)
	}
	return strings.Join(parts, " "), nil
}
