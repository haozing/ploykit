package theme

import (
	"reflect"
	"strings"
	"testing"

	"myproduct/internal/pipeline/prompt"
)

// bgSpec 构造装配用 ThemeSpec（只填自由文本槽位；结构层走 Layout）。
func bgSpec() ThemeSpec {
	layout := Layout()
	sheets := make([]ThemeSheet, SheetCount)
	sk := fallbackSkeletons["cabin"]
	for i, sp := range layout {
		items := make([]ThemeItem, ItemsPerSheet)
		copy(items, sk.items[i][:])
		sheets[i] = ThemeSheet{ID: sp.ID, Label: sp.Label, Class: sp.Class, Orientation: sp.Orientation, Items: items}
	}
	return ThemeSpec{
		Version:          1,
		Name:             "Warm Cabin Sticker Scene",
		SceneDomain:      "indoor_room",
		CharactersPolicy: "none",
		Style: ThemeStyle{
			StylePhrase: "warm honey-brown wooden plank walls with a warm oak plank floor",
			PaletteText: "warm honey brown and cream",
		},
		Brief:  "A classic warm cabin room.",
		Sheets: sheets,
	}
}

func TestAssembleBackground(t *testing.T) {
	spec := bgSpec()
	bg := AssembleBackground(spec)
	if !strings.HasPrefix(bg, FixedStructureSection) {
		t.Error("背景 prompt 未以固定结构段开头")
	}
	if !strings.Contains(bg, " "+spec.Style.StylePhrase) {
		t.Errorf("背景 prompt 缺主题风格段")
	}
	if !strings.Contains(bg, " Color palette: "+spec.Style.PaletteText+".") {
		t.Errorf("调色板句未按裁决 1 拼接: %s", bg)
	}
	if strings.Index(bg, spec.Style.StylePhrase) > strings.Index(bg, " Color palette: ") {
		t.Error("调色板句应拼在风格段之后")
	}
	// 调色板为空 → 不追加调色板句
	spec.Style.PaletteText = ""
	if strings.Contains(AssembleBackground(spec), "Color palette:") {
		t.Error("空 palette_text 不应产生调色板句")
	}
}

func TestAssemblePromptsSheets(t *testing.T) {
	spec := bgSpec()
	p := AssemblePrompts(spec)
	if !strings.HasPrefix(p.Background, FixedStructureSection) {
		t.Error("Prompts.Background 未复用 AssembleBackground")
	}
	if len(p.Sheets) != SheetCount {
		t.Fatalf("sheets %d != %d", len(p.Sheets), SheetCount)
	}
	// sheet1：BuildSheetPromptStyled 头 + Styled 尾关键短语 + 3×2 排版段 + wall_left 朝向
	s1 := p.Sheets[0]
	if s1.ID != "sheet1" || s1.Class != "billboard" || s1.Orientation != "wall_left" {
		t.Errorf("SheetPrompt 结构字段错误: %+v", s1)
	}
	for _, want := range []string{
		"Create a sticker sheet containing 6 separate objects, in this order: wooden bed with patchwork quilt",
		"each object fully visible in its own cell", // SheetTailStyled 关键短语
		"Arrange the objects in a 3 by 2 grid",
		prompt.OrientationDesc["wall_left"],
	} {
		if !strings.Contains(s1.Prompt, want) {
			t.Errorf("sheet1 prompt 缺 %q", want)
		}
	}
	if strings.Contains(s1.Prompt, WallDecorAppendix) {
		t.Error("wall_decor 附加句不应出现在 billboard 图纸")
	}
	// sheet2：wall_right 朝向
	if !strings.Contains(p.Sheets[1].Prompt, prompt.OrientationDesc["wall_right"]) {
		t.Error("sheet2 缺 wall_right 朝向描述")
	}
	// sheet3：wall_decor 附加句，且拼在朝向描述之后
	s3 := p.Sheets[2]
	if s3.Class != "wall_decor" {
		t.Fatalf("sheet3 class = %q, want wall_decor", s3.Class)
	}
	if !strings.Contains(s3.Prompt, WallDecorAppendix) {
		t.Error("sheet3 缺 wall_decor 附加句")
	}
	if strings.Index(s3.Prompt, prompt.OrientationDesc["wall_left"]) == -1 ||
		strings.Index(s3.Prompt, WallDecorAppendix) < strings.Index(s3.Prompt, prompt.OrientationDesc["wall_left"]) {
		t.Error("wall_decor 附加句应拼在朝向描述之后（docs §3 组装序）")
	}
	// sheet5：flat_top 朝向
	if !strings.Contains(p.Sheets[4].Prompt, prompt.OrientationDesc["flat_top"]) {
		t.Error("sheet5 缺 flat_top 朝向描述")
	}
	// 附加句全卷只出现一次（只在 sheet3）
	count := 0
	for _, sp := range p.Sheets {
		if strings.Contains(sp.Prompt, WallDecorAppendix) {
			count++
		}
	}
	if count != 1 {
		t.Errorf("wall_decor 附加句出现 %d 次, want 1（仅 sheet3）", count)
	}
}

func TestAssemblePromptsDeterministic(t *testing.T) {
	spec := bgSpec()
	a := AssemblePrompts(spec)
	b := AssemblePrompts(spec)
	if !reflect.DeepEqual(a, b) {
		t.Error("两次装配结果不一致（装配必须确定性）")
	}
}

func TestAssemblePromptsDegenerateInput(t *testing.T) {
	// 退化输入（空件表）不 panic：头部留空仍输出朝向段
	spec := ThemeSpec{
		Style: ThemeStyle{StylePhrase: "plain walls"},
		Sheets: []ThemeSheet{
			{ID: "sheet1", Label: "x", Class: "billboard", Orientation: "wall_left"},
		},
	}
	p := AssemblePrompts(spec)
	if p.Sheets[0].Prompt != prompt.OrientationDesc["wall_left"] {
		t.Errorf("退化输入 prompt = %q", p.Sheets[0].Prompt)
	}
}
