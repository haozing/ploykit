package theme

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// mutBase 返回一份可改的合法 LLM 输出（各规则用例在其上做单点变异）。
func mutBase() analyzeResponse { return validAnalyzeResponse() }

func TestClampValidateValid(t *testing.T) {
	out := mutBase()
	spec, err := clampValidate(&out)
	if err != nil {
		t.Fatalf("clampValidate: %v", err)
	}
	if spec.Name != "Dino Explorer Room" || spec.CharactersPolicy != "animals" {
		t.Errorf("name/policy = %q/%q 未透传", spec.Name, spec.CharactersPolicy)
	}
	if spec.Version != 1 || spec.SceneDomain != "indoor_room" {
		t.Errorf("Version/SceneDomain = %d/%q", spec.Version, spec.SceneDomain)
	}
	if spec.Style.PaletteText == "" {
		t.Error("palette_text 丢失")
	}
	checkSpecInvariants(t, spec)
}

func TestClampValidateStructure(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*analyzeResponse)
	}{
		{"缺图纸", func(o *analyzeResponse) { o.Sheets = o.Sheets[:4] }},
		{"未知图纸", func(o *analyzeResponse) { o.Sheets[4].ID = "sheet9" }},
		{"图纸重复", func(o *analyzeResponse) { o.Sheets[4].ID = "sheet1" }},
		{"件数不足", func(o *analyzeResponse) { o.Sheets[1].Items = o.Sheets[1].Items[:4] }},
		{"件数超出", func(o *analyzeResponse) {
			o.Sheets[1].Items = append(o.Sheets[1].Items, o.Sheets[1].Items[0])
		}},
		{"空desc", func(o *analyzeResponse) { o.Sheets[0].Items[2].DescEn = "   " }},
	}
	for _, tc := range cases {
		out := mutBase()
		tc.mut(&out)
		if _, err := clampValidate(&out); err == nil {
			t.Errorf("%s: want error", tc.name)
		}
	}
}

func TestClampValidateDedup(t *testing.T) {
	out := mutBase()
	out.Sheets[1].Items[3].DescEn = strings.ToUpper(out.Sheets[0].Items[0].DescEn) // 大小写不敏感去重
	if _, err := clampValidate(&out); err == nil || !strings.Contains(err.Error(), "重复") {
		t.Errorf("大小写不敏感去重违例未报错: %v", err)
	}
}

func TestClampValidateRugHard(t *testing.T) {
	out := mutBase()
	out.Sheets[4].Items[2].DescEn = "wooden stool with round seat"
	if _, err := clampValidate(&out); err == nil || !strings.Contains(err.Error(), "平铺") {
		t.Errorf("sheet5 非平铺件未硬拒绝: %v", err)
	}
	// 正面对照：rug/mat/carpet/blanket/doormat/pad 词根全部放行
	for i, desc := range []string{"round rug", "play mat", "woven carpet", "wool blanket", "piped doormat", "seat pad"} {
		o := mutBase()
		o.Sheets[4].Items[i].DescEn = desc
		if _, err := clampValidate(&o); err != nil {
			t.Errorf("平铺词 %q 被误拒: %v", desc, err)
		}
	}
}

func TestClampValidateDescBans(t *testing.T) {
	cases := []struct {
		name string
		desc string
	}{
		{"负面no", "rug with no fringe"},
		{"负面without", "rug without tassels"},
		{"调色板palette", "rug in a warm palette"},
		{"调色板color scheme", "rug in a muted color scheme"},
		{"调色板color story", "rug with a warm color story"},
	}
	for _, tc := range cases {
		out := mutBase()
		out.Sheets[4].Items[0].DescEn = tc.desc
		if _, err := clampValidate(&out); err == nil {
			t.Errorf("%s: want error", tc.name)
		}
	}
	// 正面对照：颜色/材质词合法（docs §3 三主题清单大量存在）
	out := mutBase()
	out.Sheets[4].Items[0].DescEn = "round braided rug in muted blue and cream"
	if _, err := clampValidate(&out); err != nil {
		t.Errorf("颜色材质词被误拒: %v", err)
	}
}

func TestClampValidateStyleBans(t *testing.T) {
	cases := []struct {
		name  string
		style string
	}{
		{"窗", "soft sage green walls with a big window view"},
		{"开口", "walls with an opening to the hall"},
		{"拱门", "walls with an archway"},
		{"门洞", "walls with a doorway"},
		{"负面", "walls without texture"},
	}
	for _, tc := range cases {
		out := mutBase()
		out.Style.StylePhrase = tc.style
		if _, err := clampValidate(&out); err == nil {
			t.Errorf("%s: want error", tc.name)
		}
	}
	out := mutBase()
	out.Style.StylePhrase = "soft sage green walls, warm oak plank floor with sage green tones"
	if _, err := clampValidate(&out); err != nil {
		t.Errorf("合法风格段被误拒: %v", err)
	}
}

func TestClampValidateIPNSFWInOutput(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*analyzeResponse)
	}{
		{"name含IP", func(o *analyzeResponse) { o.Name = "Disney Princess Room" }},
		{"mood含NSFW", func(o *analyzeResponse) { o.Mood = "bloody and dark vibes" }},
		{"brief含IP", func(o *analyzeResponse) { o.Brief = "A pokemon themed kids room." }},
		{"keyword含NSFW", func(o *analyzeResponse) { o.Keywords = []string{"dino porn decor"} }},
		{"material含NSFW", func(o *analyzeResponse) { o.Style.Materials = []string{"gun metal"} }},
		{"desc含IP", func(o *analyzeResponse) { o.Sheets[0].Items[0].DescEn = "mickey mouse plush chair" }},
		{"label含IPzh", func(o *analyzeResponse) { o.Sheets[0].Items[0].LabelZh = "冰雪奇缘挂画" }},
		{"style含NSFW", func(o *analyzeResponse) { o.Style.StylePhrase = "walls painted with porn posters" }},
		{"palette含IP", func(o *analyzeResponse) { o.Style.PaletteText = "barbie pink and cream" }},
	}
	for _, tc := range cases {
		out := mutBase()
		tc.mut(&out)
		if _, err := clampValidate(&out); err == nil {
			t.Errorf("%s: want error（LLM 转写违规词应重试兜底）", tc.name)
		}
	}
}

func TestClampValidatePolicyClamp(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"robots", "none"},
		{"", "none"},
		{"wizard", "none"},
		{"STYLIZED_HUMAN", "stylized_human"},
		{"animals", "animals"},
		{"none", "none"},
	}
	for _, tc := range cases {
		out := mutBase()
		out.CharactersPolicy = tc.in
		spec, err := clampValidate(&out)
		if err != nil {
			t.Fatalf("policy %q: %v", tc.in, err)
		}
		if spec.CharactersPolicy != tc.want {
			t.Errorf("policy %q 钳制为 %q, want %q", tc.in, spec.CharactersPolicy, tc.want)
		}
	}
}

func TestClampValidateLengths(t *testing.T) {
	out := mutBase()
	out.Name = strings.Repeat("name ", 30)              // 150 > 80
	out.Mood = strings.Repeat("mood ", 40)              // 200 > 120
	out.Brief = strings.Repeat("brief ", 60)            // 300 > 200
	out.Style.StylePhrase = strings.Repeat("wall ", 90) // 450 > 400
	out.Style.PaletteText = strings.Repeat("tone ", 50) // 250 > 200
	out.Keywords = []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	out.Style.Materials = []string{"m1", "m2", "m3", "m4", "m5", "m6", "m7", "m8", "m9", "m10"}
	out.Sheets[0].Items[0].DescEn = strings.Repeat("chair ", 40) // 240 > 120
	out.Sheets[0].Items[0].LabelZh = strings.Repeat("椅", 50)     // 50 > 40
	spec, err := clampValidate(&out)
	if err != nil {
		t.Fatalf("clampValidate: %v", err)
	}
	// 词边界截断长度 ≤ 上限且必有内容（中文无空格硬切时恰等于上限）
	if n := utf8.RuneCountInString(spec.Name); n > MaxName || n == 0 {
		t.Errorf("name rune 数 = %d, want 0 < n ≤ %d", n, MaxName)
	}
	if n := utf8.RuneCountInString(spec.Mood); n > MaxMood || n == 0 {
		t.Errorf("mood rune 数 = %d, want 0 < n ≤ %d", n, MaxMood)
	}
	if n := utf8.RuneCountInString(spec.Brief); n > MaxBrief || n == 0 {
		t.Errorf("brief rune 数 = %d, want 0 < n ≤ %d", n, MaxBrief)
	}
	if n := utf8.RuneCountInString(spec.Style.StylePhrase); n > MaxStylePhrase || n == 0 {
		t.Errorf("style_phrase rune 数 = %d, want 0 < n ≤ %d", n, MaxStylePhrase)
	}
	if n := utf8.RuneCountInString(spec.Style.PaletteText); n > MaxPaletteText || n == 0 {
		t.Errorf("palette_text rune 数 = %d, want 0 < n ≤ %d", n, MaxPaletteText)
	}
	if len(spec.Keywords) != MaxKeywords {
		t.Errorf("keywords %d 条, want %d", len(spec.Keywords), MaxKeywords)
	}
	if len(spec.Style.Materials) != MaxMaterials {
		t.Errorf("materials %d 条, want %d", len(spec.Style.Materials), MaxMaterials)
	}
	if n := utf8.RuneCountInString(spec.Sheets[0].Items[0].DescEn); n > MaxDescEn || n == 0 {
		t.Errorf("desc_en rune 数 = %d, want 0 < n ≤ %d", n, MaxDescEn)
	}
	if n := utf8.RuneCountInString(spec.Sheets[0].Items[0].LabelZh); n != MaxLabelZh { // 中文硬切恰等于上限
		t.Errorf("label_zh rune 数 = %d, want %d", n, MaxLabelZh)
	}
	checkSpecInvariants(t, spec)
}

func TestClampValidateEmptyRequired(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*analyzeResponse)
	}{
		{"name空", func(o *analyzeResponse) { o.Name = "  " }},
		{"style_phrase空", func(o *analyzeResponse) { o.Style.StylePhrase = "" }},
		{"brief空", func(o *analyzeResponse) { o.Brief = "" }},
	}
	for _, tc := range cases {
		out := mutBase()
		tc.mut(&out)
		if _, err := clampValidate(&out); err == nil {
			t.Errorf("%s: want error", tc.name)
		}
	}
}

func TestClampValidateLabelFallbackToDesc(t *testing.T) {
	out := mutBase()
	out.Sheets[0].Items[1].LabelZh = ""
	spec, err := clampValidate(&out)
	if err != nil {
		t.Fatalf("clampValidate: %v", err)
	}
	if spec.Sheets[0].Items[1].LabelZh != spec.Sheets[0].Items[1].DescEn {
		t.Errorf("空 label_zh 未回退 desc_en: %q", spec.Sheets[0].Items[1].LabelZh)
	}
}

func TestClampValidateKeywordsEmptyDropped(t *testing.T) {
	out := mutBase()
	out.Keywords = []string{"dino", "  ", "decor"}
	spec, err := clampValidate(&out)
	if err != nil {
		t.Fatalf("clampValidate: %v", err)
	}
	if len(spec.Keywords) != 2 {
		t.Errorf("keywords = %v, want 空条被丢弃", spec.Keywords)
	}
}
