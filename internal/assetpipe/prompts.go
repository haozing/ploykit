package assetpipe

import (
	"fmt"
	"strings"
)

// 各 AI 步骤的提示词。原则（规划文档 §3、§4、§9.2）：
//   - 只规定「必须保住的」（房间形状、剪影、白底），其余让 AI 发挥；
//   - **不写位置、不写朝向**：A3 里件摆哪由 AI 决定；立体件角度由 E1 的固定
//     机位决定，不由 A3/B1 决定；
//   - **不给物品清单**：A3 摆哪些件由 AI 根据主题自己决定，B0 再看图认出来。
//
// 禁令沿用前代流程仍有效的纪律（template-themes-art-prompt 裁决 1）：
// 贴纸类提示词的**文字层不写调色板**，调色由参考图承载。

// PromptA2 是 A2 风格底图：白模 → 风格化空房间（1 次 i2i）。
//
// 只换材质与颜色，房间结构、机位、比例必须保持——A2 是 A3 的垫图，壳一变形
// A3 就跟着变形。调色板写在这里是允许的：A2 没有「风格参考图」，只能靠文字。
func PromptA2(t *Theme) string {
	return fmt.Sprintf(
		"Repaint this exact room interior in this style: %s. "+
			"Keep the identical structure, camera view and proportions: same wall corner, "+
			"same floor shape and edges, same baseboard lines. Change only colors, materials "+
			"and decorative finish. No furniture, no objects, no text.",
		t.ShellStyle)
}

// PromptA3 是 A3 满摆场景：A2 + 主题 → 摆满的完整场景（1 次 i2i）。
//
// **不给物品清单**——只说这是什么地方、摆多少，摆什么由 AI 自己决定。
// 场景里有哪些件是 B0 看图认出来的，不是事先写好的。
//
// 数量要给：不给的话 AI 可能摆 5 件也可能摆 80 件。只给量级，不指定是什么。
func PromptA3(t *Theme) string {
	n := t.TargetCount
	if n <= 0 {
		n = DefaultTargetCount
	}
	return fmt.Sprintf(
		"Fill this room with the objects that belong in it. "+
			"Keep the room itself exactly as it is: same walls, same floor, same camera view and proportions.\n\n"+
			"The room is: %s\n\n"+
			"Choose about %d separate objects that fit this place — a mix of large furniture standing on the floor "+
			"or against the walls, smaller pieces standing freely, and a few rugs or mats lying flat on the floor "+
			"and wall decorations hanging on the walls. You decide what the objects are; make them varied and "+
			"true to the theme.\n\n"+
			"Keep every object whole and easy to tell apart, not hidden behind others. "+
			"Paint everything in this style: %s. No text other than what is part of an object.",
		t.Subject, n, t.Style)
}

// 说明：「a mix of large furniture…, smaller pieces…, rugs lying flat on the floor,
// wall decorations hanging on the walls」不是在规定位置或清单——它没说哪件放哪、
// 也没说有哪些件，只给了「一个房间该有哪几类东西」的构成和物理常识（地毯本来
// 就在地上、挂画本来就在墙上）。没有这句，AI 可能全摆落地大件，或者把地毯贴墙上。

// PromptB1 是 B1 白底宫格：从 A3 场景里取出指定的几件，放到纯白底上（1 次 i2i）。
//
// items 是 **B0 看图认出来的件**（不是事先写的清单）：B1 靠每件的 Desc 告诉
// AI「取哪一件」。
//
// **不写「保持原角度」**：A3 里各件的角度是 AI 各画各的，保持它会把不统一带进
// 素材。走 3D 的立体件，角度由 E1 重渲决定，B1 只需画得完整、干净、是那个东西。
//
// 唯一例外是平面件：它们不走 3D，B1 切出来就是成品，所以要求贴合墙面/地面
// ——这和房间几何一致，是可以规定的。
func PromptB1(items []SceneItem) string {
	var sb strings.Builder
	n := len(items)
	cols, rows := GridFor(n)
	sb.WriteString("Image 1 is a furnished room scene.\n")
	sb.WriteString(fmt.Sprintf("From Image 1, take out exactly these %d objects and draw each of them, "+
		"whole and complete, on a plain pure white background:\n", n))
	for i, it := range items {
		sb.WriteString(fmt.Sprintf("%d. %s\n", i+1, it.Desc))
	}
	sb.WriteString(fmt.Sprintf("\nArrange them in a %d by %d grid, reading left to right, top to bottom. "+
		"Each object fully visible and clearly separated from the others, with generous white space "+
		"between them. Thick dark outlines, flat shading, same colors and style as Image 1. ",
		cols, rows))

	// 平面件追加贴合约束（只对平面件说，不给立体件规定角度）。
	var hasFloor, hasWall bool
	for _, it := range items {
		if it.IsFlat {
			if it.Plane == "floor" {
				hasFloor = true
			} else {
				hasWall = true
			}
		}
	}
	if hasFloor {
		sb.WriteString("The floor pieces (rugs and mats) lie flat as seen from this room's angle, " +
			"following the floor's isometric tilt. ")
	}
	if hasWall {
		sb.WriteString("The wall-hung pieces lie flat against a wall as seen from this room's angle, " +
			"parallel to the wall's edges. ")
	}
	sb.WriteString("No shadows, no text, no extra objects, no background, no floor.")
	return sb.String()
}

// PromptF1 是 F1 宫格风格化：3D 拼图 + 风格参考 → 风格化宫格（1 次 i2i）。
//
// 这里的「保持」是**必要的**：F2 的蒙版对齐依赖每件的位置和剪影不变。这里
// 调色由风格参考图承载，文字层不写调色板。
func PromptF1(t *Theme) string {
	return "Image 1 is a layout sheet with several separate objects on a plain white background. " +
		"Image 2 is the style reference.\n\n" +
		"Repaint every object on the sheet in the style of Image 2: " + t.Style + ".\n\n" +
		"This is a pure surface restyle. Keep the identical layout: the same number of objects, " +
		"each in exactly the same position and cell, the same size, the same silhouette, the same " +
		"angle and the same gaps between them. Do not redesign, resize, thicken, move, add or remove " +
		"any object. The background stays plain white. No shadows, no text."
}

// GridFor 给定件数返回宫格行列（≤6 件）。
//
// **哪些有实测依据**：只有 6 件 = 3×2 被 F 段实测验证过（dryrun 与 glb6 两批，
// 每件最长边 383px）。其余件数是按「一行放几件决定每件像素」推出的合理默认
// （2 件/行 → 574px，3 件/行 → 383px），尚未单独实测。
//
// 一行的件数越少，每件像素越多——这是布局唯一的决定因素（画布高度固定）。
// CLI 的 b0-groups 和 B1 提示词共用本函数，保证「计划」与「实际发给 AI 的」一致。
func GridFor(n int) (cols, rows int) {
	switch {
	case n <= 2:
		return max(n, 1), 1
	case n <= 4:
		return 2, 2
	default: // 5、6
		return 3, 2
	}
}
