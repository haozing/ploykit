package theme

import (
	"strings"

	"myproduct/internal/pipeline/prompt"
)

// 提示词装配（docs/template-themes-art-prompt-2026-11-09.md §3 组装序 + 裁决 1/2）。
// 纯函数、确定性、零 LLM。生产常量全部复用 internal/pipeline/prompt 原文
// （FixedStructureSection 来自 spec.go、BuildSheetPromptStyled / OrientationDesc /
// WallDecorAppendix 来自 prompt 包），零手抄副本。
//
// 图纸 prompt 组装序（docs §3 逐字稿）= BuildSheetPromptStyled（items 清单 +
// SheetTailStyled 原文 + 3×2 排版段）+ " " + OrientationDesc[orientation]，
// class==wall_decor 再追加 " " + WallDecorAppendix。调色板只住背景 prompt
// （裁决 1：贴纸 prompt 文字层零调色板——SheetTailStyled 本身不含调色词）。

// AssembleBackground 主题背景生成 t2i prompt：固定结构段 + 主题风格段；
// PaletteText 非空时追加调色板句（调色板只允许出现在背景 prompt）。
func AssembleBackground(spec ThemeSpec) string {
	bg := FixedStructureSection + " " + spec.Style.StylePhrase
	if spec.Style.PaletteText != "" {
		bg += " Color palette: " + spec.Style.PaletteText + "."
	}
	return bg
}

// AssemblePrompts 装配一个主题的全部提示词：背景 + 五张图纸 prompt。
// SheetPrompt 的 ID/Label/Class/Orientation 恒取 spec.Sheets（由分析器按
// Layout() 填）。6 件 × 3×2 恒成立（结构层由分析器/校验保证），BuildSheetPromptStyled
// 不会失败；退化输入（如手工构造的空件表）时头部留空，仍输出朝向段，不 panic。
func AssemblePrompts(spec ThemeSpec) Prompts {
	out := Prompts{
		Background: AssembleBackground(spec),
		Sheets:     make([]SheetPrompt, 0, len(spec.Sheets)),
	}
	for _, sh := range spec.Sheets {
		descs := make([]string, 0, len(sh.Items))
		for _, it := range sh.Items {
			descs = append(descs, it.DescEn)
		}
		sheetPrompt, _ := prompt.BuildSheetPromptStyled(descs, 3, 2)
		parts := make([]string, 0, 3)
		for _, p := range []string{sheetPrompt, prompt.OrientationDesc[sh.Orientation]} {
			if p != "" {
				parts = append(parts, p)
			}
		}
		if sh.Class == "wall_decor" {
			parts = append(parts, WallDecorAppendix) // spec.go 逐字稿（同包常量）
		}
		out.Sheets = append(out.Sheets, SheetPrompt{
			ID:          sh.ID,
			Label:       sh.Label,
			Class:       sh.Class,
			Orientation: sh.Orientation,
			Prompt:      strings.Join(parts, " "),
		})
	}
	return out
}
