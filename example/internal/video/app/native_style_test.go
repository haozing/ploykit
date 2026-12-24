package videoapp

import (
	"math"
	"strings"
	"testing"
)

// midnightProfile 为主线测试用的风格档案（§22.1 midnightStyle 的同构，本地
// 重建以让本文件自包含——具名 fixture 由 helper 文件持有）。
func midnightProfile() StyleProfile {
	return StyleProfile{
		Name: "midnight", Version: "1",
		Node: NodeStyleRef{Name: "editorial-mcp", Version: "1"},
		Visual: VisualTokens{
			Background: "#000000", Text: "#fff", Accent: "#3EC1D3",
			Muted: "#9aa0a6", Surface: "#1b1b1f", Stroke: "#444",
		},
		Typography: TypographyTokens{Family: "Noto Sans SC Sub", Weight: "700", Scale: 1.1, LineHeight: 1.2},
		Layout:     LayoutTokens{SafeMargin: 96, Gap: 24},
		Motion:     MotionTokens{Mood: "calm", Enter: "", Exit: "", Easing: "power2.out", DurationFrames: 12},
	}
}

// plan Task 9 Step 1 原文测试：显式字段必须压过 token 继承，Node 映射不丢。
func TestNativeStyleUsesRoleAndPreservesExplicitOverride(t *testing.T) {
	p := StyleProfile{Name: "midnight", Version: "1", Node: NodeStyleRef{Name: "editorial-mcp", Version: "1"},
		Visual: VisualTokens{Background: "#000", Text: "#fff", Accent: "#3EC1D3"}}
	title := Element{Role: "title", Color: "#123456"}
	body := Element{Role: "body"}
	if err := ApplyNativeStyle(p, &title); err != nil {
		t.Fatal(err)
	}
	if err := ApplyNativeStyle(p, &body); err != nil {
		t.Fatal(err)
	}
	if title.Color != "#123456" || body.Color != "#fff" {
		t.Fatalf("override mismatch: %+v %+v", title, body)
	}
	if name, version := p.NodeStyleRef(); name != "editorial-mcp" || version != "1" {
		t.Fatal("node mapping lost")
	}
}

// 全角色矩阵：每个合法 Role 落到正确的 token，未知 Role 拒绝。
func TestResolveNativeStyleRoleMatrix(t *testing.T) {
	p := midnightProfile()
	cases := []struct {
		role  string
		color string
	}{
		{"title", "#fff"}, {"body", "#fff"}, {"label", "#9aa0a6"},
		{"data", "#3EC1D3"}, {"accent", "#3EC1D3"}, {"background", "#000000"},
		{"muted", "#9aa0a6"}, {"decoration", "#1b1b1f"},
	}
	for _, tc := range cases {
		got, err := ResolveNativeStyle(p, tc.role)
		if err != nil {
			t.Fatalf("role %s: %v", tc.role, err)
		}
		if got.Color != tc.color {
			t.Errorf("role %s: color=%s want %s", tc.role, got.Color, tc.color)
		}
		if got.Background != "#000000" {
			t.Errorf("role %s: background=%s want canvas #000000", tc.role, got.Background)
		}
	}
	if _, err := ResolveNativeStyle(p, "hero"); err == nil {
		t.Fatal("unknown role must fail")
	}
}

// 空档案（零值）没有可继承的 token：capability error，不静默回退。
func TestResolveNativeStyleZeroProfileErrors(t *testing.T) {
	if _, err := ResolveNativeStyle(StyleProfile{}, "title"); err == nil {
		t.Fatal("zero profile must fail closed")
	}
}

// 只填未设字段：显式 fontFamily/lineHeight/fontWeight 保留，空位继承 token；
// stroke 永不被 Apply 单边改写（描边对必须成对，半套会被 IR 校验拒绝）。
func TestApplyNativeStyleOnlyUnsetFields(t *testing.T) {
	p := midnightProfile()
	el := Element{Role: "title", FontFamily: "Custom Face", LineHeight: 0.9, FontWeight: 400}
	if err := ApplyNativeStyle(p, &el); err != nil {
		t.Fatal(err)
	}
	if el.FontFamily != "Custom Face" {
		t.Fatalf("explicit family lost: %s", el.FontFamily)
	}
	if el.LineHeight != 0.9 {
		t.Fatalf("explicit lineHeight lost: %v", el.LineHeight)
	}
	if el.FontWeight != 400 {
		t.Fatalf("explicit weight lost: %v", el.FontWeight)
	}
	el2 := Element{Role: "title"}
	if err := ApplyNativeStyle(p, &el2); err != nil {
		t.Fatal(err)
	}
	if el2.FontFamily != "Noto Sans SC Sub" || el2.FontWeight != 700 || el2.LineHeight != 1.2 {
		t.Fatalf("token inheritance missing: %+v", el2)
	}
	if el2.StrokeColor != "" || el2.StrokeWidth != 0 {
		t.Fatalf("stroke must not be single-sidedly applied: %+v", el2)
	}
}

// 封闭校验矩阵：坏颜色 token、越界 scale、负 margin、非法 easing、坏 weight。
func TestValidateStyleProfileMatrix(t *testing.T) {
	good := midnightProfile()
	if err := ValidateStyleProfile(&good); err != nil {
		t.Fatalf("baseline profile must validate: %v", err)
	}
	mk := func(mut func(*StyleProfile)) StyleProfile {
		p := midnightProfile()
		mut(&p)
		return p
	}
	bad := []struct {
		name string
		p    StyleProfile
	}{
		{"bad hex", mk(func(p *StyleProfile) { p.Visual.Text = "white" })},
		{"bad accent", mk(func(p *StyleProfile) { p.Visual.Accent = "#GGGGGG" })},
		{"negative scale", mk(func(p *StyleProfile) { p.Typography.Scale = -1 })},
		{"huge scale", mk(func(p *StyleProfile) { p.Typography.Scale = 9 })},
		{"nan scale", mk(func(p *StyleProfile) { p.Typography.Scale = math.NaN() })},
		{"bad weight", mk(func(p *StyleProfile) { p.Typography.Weight = "bold" })},
		{"negative margin", mk(func(p *StyleProfile) { p.Layout.SafeMargin = -1 })},
		{"negative gap", mk(func(p *StyleProfile) { p.Layout.Gap = -4 })},
		{"bad easing", mk(func(p *StyleProfile) { p.Motion.Easing = "spring(1)" })},
		{"negative duration", mk(func(p *StyleProfile) { p.Motion.DurationFrames = -3 })},
		{"bad tempo bpm", mk(func(p *StyleProfile) { bpm := 0.0; p.Motion.Tempo = &TempoSegment{ID: "a", BPM: bpm, BeatsPerBar: 4} })},
	}
	for _, tc := range bad {
		if err := ValidateStyleProfile(&tc.p); err == nil {
			t.Errorf("%s: must fail", tc.name)
		} else if !strings.Contains(err.Error(), ":") {
			t.Errorf("%s: error must carry a field path: %v", tc.name, err)
		}
	}
}

// 重排/重时序标记：排版/布局 token 非零 ⇒ 需要 relayout；motion 非零 ⇒ 需要
// 重解时间窗口；纯视觉（换色）档案两者都不需要。
func TestStyleProfileRelayoutFlags(t *testing.T) {
	if RequiresNativeRelayout(midnightProfile()) != true {
		t.Fatal("typography+layout tokens set: relayout required")
	}
	colorOnly := midnightProfile()
	colorOnly.Typography = TypographyTokens{}
	colorOnly.Layout = LayoutTokens{}
	if RequiresNativeRelayout(colorOnly) {
		t.Fatal("visual-only profile must not force relayout")
	}
	if !RequiresMotionRecompute(midnightProfile()) {
		t.Fatal("motion tokens set: recompute required")
	}
	colorOnly.Motion = MotionTokens{}
	if RequiresMotionRecompute(colorOnly) || RequiresNativeRelayout(colorOnly) {
		t.Fatal("pure color swap must be the cheap path")
	}
}

// Node 映射缺失：显式 capability error（供作者层 lowering fail-closed 用），
// 不静默回退到不相关风格。
func TestRequireNodeStyleRef(t *testing.T) {
	p := midnightProfile()
	ref, err := RequireNodeStyleRef(p)
	if err != nil || ref.Name != "editorial-mcp" {
		t.Fatalf("ref=%+v err=%v", ref, err)
	}
	empty := StyleProfile{Name: "ink", Version: "1"}
	if _, err := RequireNodeStyleRef(empty); err == nil {
		t.Fatal("missing node mapping must fail closed")
	}
}

// IR 层接线：Element.Role 封闭枚举 + IR.Style 走同一校验（经 Validate 全门）。
func TestValidateWiresRoleAndStyle(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	ir.Elements[0].Role = "wizard"
	if err := Validate(ir); err == nil {
		t.Fatal("unknown element role must fail closed")
	}
	ir.Elements[0].Role = "title"
	style := midnightProfile()
	ir.Style = &style
	if err := Validate(ir); err != nil {
		t.Fatalf("legal role + valid style must pass: %v", err)
	}
	style.Typography.Scale = -1
	if err := Validate(ir); err == nil {
		t.Fatal("invalid style profile must fail through IR.Validate")
	}
}
