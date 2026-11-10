package theme

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"myproduct/internal/providers/llm"
)

// themeFakeChat 测试用 ChatJSONer：固定响应 / 固定错误，记录调用次数与最近请求。
type themeFakeChat struct {
	calls   int
	resp    string
	err     error
	lastReq llm.ChatRequest
}

func (f *themeFakeChat) ChatJSON(ctx context.Context, req llm.ChatRequest, out any) error {
	f.calls++
	f.lastReq = req
	if f.err != nil {
		return f.err
	}
	return json.Unmarshal([]byte(f.resp), out)
}

// validAnalyzeResponse 构造一份必过 clampValidate 的 LLM 输出（30 件直接取 dino
// 骨架清单——已知全部通过禁词/去重/rug 纪律）。
func validAnalyzeResponse() analyzeResponse {
	sk := fallbackSkeletons["dino"]
	out := analyzeResponse{
		Name:             "Dino Explorer Room",
		Keywords:         []string{"dinosaur room", "dino stickers", "kids decor"},
		Mood:             "Friendly and playful",
		CharactersPolicy: "animals",
		Brief:            "A friendly dinosaur kids room.",
	}
	out.Style.StylePhrase = "soft sage green walls with a gentle painted dinosaur mural, warm oak plank floor"
	out.Style.PaletteText = "sage green, sand and warm wood with sky blue accents"
	out.Style.Materials = []string{"painted wood", "plush fleece", "felt"}
	for i := 0; i < SheetCount; i++ {
		s := responseSheet{ID: fmt.Sprintf("sheet%d", i+1)}
		for _, it := range sk.items[i] {
			s.Items = append(s.Items, responseItem{DescEn: it.DescEn, LabelZh: it.LabelZh})
		}
		out.Sheets = append(out.Sheets, s)
	}
	return out
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	return string(b)
}

// checkSpecInvariants 断言一个 ThemeSpec 满足全部系统限制（兜底骨架与 LLM 产出
// 的不变式；LLM 路径之外的兜底产物没有经过 clampValidate，用同一把尺子量）。
func checkSpecInvariants(t *testing.T, spec ThemeSpec) {
	t.Helper()
	if spec.Version != 1 {
		t.Errorf("Version = %d, want 1", spec.Version)
	}
	if spec.SceneDomain != "indoor_room" {
		t.Errorf("SceneDomain = %q, want indoor_room", spec.SceneDomain)
	}
	switch spec.CharactersPolicy {
	case "none", "animals", "stylized_human":
	default:
		t.Errorf("CharactersPolicy = %q 非白名单", spec.CharactersPolicy)
	}
	if utf8.RuneCountInString(spec.Name) > MaxName {
		t.Errorf("name 超 MaxName: %d", utf8.RuneCountInString(spec.Name))
	}
	if utf8.RuneCountInString(spec.Mood) > MaxMood {
		t.Errorf("mood 超 MaxMood")
	}
	if utf8.RuneCountInString(spec.Style.StylePhrase) > MaxStylePhrase {
		t.Errorf("style_phrase 超 MaxStylePhrase")
	}
	if utf8.RuneCountInString(spec.Style.PaletteText) > MaxPaletteText {
		t.Errorf("palette_text 超 MaxPaletteText")
	}
	if utf8.RuneCountInString(spec.Brief) > MaxBrief {
		t.Errorf("brief 超 MaxBrief")
	}
	if len(spec.Keywords) > MaxKeywords {
		t.Errorf("keywords %d 条 > %d", len(spec.Keywords), MaxKeywords)
	}
	if len(spec.Style.Materials) > MaxMaterials {
		t.Errorf("materials %d 条 > %d", len(spec.Style.Materials), MaxMaterials)
	}
	for _, c := range []struct{ field, val string }{
		{"name", spec.Name}, {"mood", spec.Mood},
		{"style_phrase", spec.Style.StylePhrase}, {"palette_text", spec.Style.PaletteText},
		{"brief", spec.Brief},
	} {
		if err := checkIPNSFW(c.val); err != nil {
			t.Errorf("%s 违禁: %v", c.field, err)
		}
	}
	if err := checkStyleWords(spec.Style.StylePhrase); err != nil {
		t.Errorf("style_phrase 违禁: %v", err)
	}
	for _, kw := range spec.Keywords {
		if err := checkIPNSFW(kw); err != nil {
			t.Errorf("keyword %q 违禁: %v", kw, err)
		}
	}
	for _, m := range spec.Style.Materials {
		if err := checkIPNSFW(m); err != nil {
			t.Errorf("material %q 违禁: %v", m, err)
		}
	}
	layout := Layout()
	if len(spec.Sheets) != SheetCount {
		t.Fatalf("sheets %d 张 != %d", len(spec.Sheets), SheetCount)
	}
	seen := map[string]bool{}
	for i, sh := range spec.Sheets {
		sp := layout[i]
		if sh.ID != sp.ID || sh.Label != sp.Label || sh.Class != sp.Class || sh.Orientation != sp.Orientation {
			t.Errorf("sheet%d 结构层偏离 Layout: got %v/%v/%v/%v", i+1, sh.ID, sh.Label, sh.Class, sh.Orientation)
		}
		if len(sh.Items) != ItemsPerSheet {
			t.Errorf("%s 件数 %d != %d", sh.ID, len(sh.Items), ItemsPerSheet)
		}
		for _, it := range sh.Items {
			if it.DescEn == "" {
				t.Errorf("%s 存在空 desc_en", sh.ID)
			}
			if utf8.RuneCountInString(it.DescEn) > MaxDescEn {
				t.Errorf("%s desc_en 超 MaxDescEn: %q", sh.ID, it.DescEn)
			}
			if utf8.RuneCountInString(it.LabelZh) > MaxLabelZh {
				t.Errorf("%s label_zh 超 MaxLabelZh: %q", sh.ID, it.LabelZh)
			}
			if err := checkIPNSFW(it.DescEn); err != nil {
				t.Errorf("%s desc_en %q 违禁: %v", sh.ID, it.DescEn, err)
			}
			if err := checkIPNSFW(it.LabelZh); err != nil {
				t.Errorf("%s label_zh %q 违禁: %v", sh.ID, it.LabelZh, err)
			}
			if err := checkDescWords(it.DescEn); err != nil {
				t.Errorf("%s desc_en %q 违禁: %v", sh.ID, it.DescEn, err)
			}
			key := strings.ToLower(it.DescEn)
			if seen[key] {
				t.Errorf("desc_en 重复: %s", it.DescEn)
			}
			seen[key] = true
			if sp.Class == "rug_floor" && !rugRoot(it.DescEn) {
				t.Errorf("%s 物品 %q 非平铺物", sp.ID, it.DescEn)
			}
		}
	}
}

func TestAnalyzeThemeValidLLM(t *testing.T) {
	out := validAnalyzeResponse()
	out.Sheets[0], out.Sheets[4] = out.Sheets[4], out.Sheets[0] // 乱序返回，布局仍须来自 Layout
	fake := &themeFakeChat{resp: mustJSON(t, out)}
	spec, err := AnalyzeTheme(context.Background(), fake, "恐龙主题儿童房")
	if err != nil {
		t.Fatalf("AnalyzeTheme: %v", err)
	}
	if fake.calls != 1 {
		t.Errorf("calls = %d, want 1（合法输出一次通过）", fake.calls)
	}
	if spec.Fallback {
		t.Error("Fallback = true, want false")
	}
	if spec.Name != "Dino Explorer Room" {
		t.Errorf("name = %q, want LLM 的 name", spec.Name)
	}
	checkSpecInvariants(t, spec)
	// items 对号入座：sheet1 槽位拿的是 LLM sheet1（被换位到输出末尾）的内容
	sk := fallbackSkeletons["dino"]
	if spec.Sheets[0].ID != "sheet1" || spec.Sheets[0].Items[0].DescEn != sk.items[0][0].DescEn {
		t.Errorf("sheet1 items 未按 id 对号入座: %s / %s", spec.Sheets[0].ID, spec.Sheets[0].Items[0].DescEn)
	}
	if spec.Sheets[4].Items[0].DescEn != sk.items[4][0].DescEn {
		t.Errorf("sheet5 items 对号错误: %s", spec.Sheets[4].Items[0].DescEn)
	}
	if req := fake.lastReq; req.System != analyzeSystemPrompt || req.MaxTokens != 4096 ||
		!strings.Contains(req.User, "恐龙主题儿童房") {
		t.Error("LLM 请求未按钉版提示词/透传源文本组装")
	}
}

func TestAnalyzeThemeBadJSONRetriesThenFallback(t *testing.T) {
	fake := &themeFakeChat{resp: "not json at all"}
	spec, err := AnalyzeTheme(context.Background(), fake, "恐龙乐园")
	if err != nil {
		t.Fatalf("兜底不应报错: %v", err)
	}
	if fake.calls != 1+PlanRetries {
		t.Errorf("calls = %d, want %d", fake.calls, 1+PlanRetries)
	}
	if !spec.Fallback {
		t.Error("Fallback = false, want true")
	}
	// 中文源 → name 用骨架默认英文名、brief 放净化后的用户原文
	if spec.Name != fallbackSkeletons["dino"].name {
		t.Errorf("name = %q, want 骨架默认名", spec.Name)
	}
	if !strings.Contains(spec.Brief, "恐龙") {
		t.Errorf("brief = %q, want 含用户原文", spec.Brief)
	}
	checkSpecInvariants(t, spec)
}

func TestAnalyzeThemeTransportErrRetriesThenFallback(t *testing.T) {
	fake := &themeFakeChat{err: errors.New("boom")}
	spec, err := AnalyzeTheme(context.Background(), fake, "恐龙乐园")
	if err != nil {
		t.Fatalf("兜底不应报错: %v", err)
	}
	if fake.calls != 1+PlanRetries || !spec.Fallback {
		t.Errorf("calls=%d fallback=%v, want %d/true", fake.calls, spec.Fallback, 1+PlanRetries)
	}
}

func TestAnalyzeThemeWrongCountsRetryThenFallback(t *testing.T) {
	for _, n := range []int{4, 7} {
		out := validAnalyzeResponse()
		out.Sheets[2].Items = out.Sheets[2].Items[:n]
		fake := &themeFakeChat{resp: mustJSON(t, out)}
		spec, err := AnalyzeTheme(context.Background(), fake, "恐龙乐园")
		if err != nil {
			t.Fatalf("%d 件: %v", n, err)
		}
		if fake.calls != 1+PlanRetries {
			t.Errorf("%d 件: calls = %d, want %d（校验失败应重试到底）", n, fake.calls, 1+PlanRetries)
		}
		if !spec.Fallback {
			t.Errorf("%d 件: Fallback = false, want true", n)
		}
		checkSpecInvariants(t, spec)
	}
}

func TestAnalyzeThemeBannedDescRetryThenFallback(t *testing.T) {
	cases := []struct {
		name string
		desc string
	}{
		{"负面式样", "round rug with no fringe"},
		{"调色板短语", "round rug in a warm color palette"},
	}
	for _, tc := range cases {
		out := validAnalyzeResponse()
		out.Sheets[4].Items[0].DescEn = tc.desc
		fake := &themeFakeChat{resp: mustJSON(t, out)}
		spec, err := AnalyzeTheme(context.Background(), fake, "恐龙乐园")
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if fake.calls != 1+PlanRetries || !spec.Fallback {
			t.Errorf("%s: calls=%d fallback=%v, want 重试后兜底", tc.name, fake.calls, spec.Fallback)
		}
		checkSpecInvariants(t, spec)
	}
}

func TestAnalyzeThemeNilLLMFallback(t *testing.T) {
	spec, err := AnalyzeTheme(context.Background(), nil, "姜饼糖果屋")
	if err != nil {
		t.Fatalf("nil LLM 应静默兜底: %v", err)
	}
	if !spec.Fallback {
		t.Error("Fallback = false, want true")
	}
	if spec.Name != fallbackSkeletons["gingerbread"].name {
		t.Errorf("name = %q, want gingerbread 骨架名", spec.Name)
	}
	if !strings.Contains(spec.Brief, "姜饼") {
		t.Errorf("brief = %q, want 含用户原文", spec.Brief)
	}
	checkSpecInvariants(t, spec)
}

func TestAnalyzeThemeEnglishFallbackName(t *testing.T) {
	spec, err := AnalyzeTheme(context.Background(), nil, "dinosaur room decor")
	if err != nil {
		t.Fatalf("AnalyzeTheme: %v", err)
	}
	if !spec.Fallback {
		t.Error("Fallback = false, want true")
	}
	// 英文源 → name 直接用净化后的用户文本
	if spec.Name != "dinosaur room decor" {
		t.Errorf("name = %q, want 源文本", spec.Name)
	}
	// 词表命中 dino 骨架
	if spec.Sheets[3].Items[0].DescEn != "chubby plush brontosaurus with a smiling face" {
		t.Errorf("未命中 dino 骨架: %s", spec.Sheets[3].Items[0].DescEn)
	}
	checkSpecInvariants(t, spec)
}

func TestAnalyzeThemeInputErrors(t *testing.T) {
	cases := []struct {
		source string
		kind   string
	}{
		{"", "empty"},
		{"   \t ", "empty"},
		{"disney castle sticker room", "banned_ip"},
		{"色情主题房间", "banned_nsfw"},
	}
	for _, tc := range cases {
		spec, err := AnalyzeTheme(context.Background(), &themeFakeChat{resp: "{}"}, tc.source)
		if err == nil {
			t.Fatalf("%q: want InputError %s, got spec %+v", tc.source, tc.kind, spec.Name)
		}
		var ie *InputError
		if !errors.As(err, &ie) {
			t.Fatalf("%q: err %T 非 InputError", tc.source, err)
		}
		if ie.Kind != tc.kind {
			t.Errorf("%q: Kind = %s, want %s", tc.source, ie.Kind, tc.kind)
		}
		if ie.Message == "" {
			t.Errorf("%q: Message 为空", tc.source)
		}
	}
}

func TestAnalyzeThemeOverlongSourceTruncated(t *testing.T) {
	source := strings.Repeat("alpha bravo ", 60) + "zulu marker" // 700+ 字符，zulu 仅在尾部
	out := validAnalyzeResponse()
	fake := &themeFakeChat{resp: mustJSON(t, out)}
	spec, err := AnalyzeTheme(context.Background(), fake, source)
	if err != nil {
		t.Fatalf("超长输入应截断后继续分析: %v", err)
	}
	if spec.Fallback {
		t.Error("Fallback = false, want true（合法输出应被采用）")
	}
	if !strings.Contains(fake.lastReq.User, "alpha bravo") {
		t.Error("透传文本缺头部")
	}
	if strings.Contains(fake.lastReq.User, "zulu") {
		t.Error("透传文本未按 MaxSourceText 截断（尾部 zulu 仍在）")
	}
}

func TestAnalyzeFallbackSkeletonsPassInvariants(t *testing.T) {
	cases := []struct {
		source string
		wantID string
	}{
		{"圣诞马槽降生故事", "nativity"},
		{"姜饼糖果屋主题", "gingerbread"},
		{"恐龙乐园儿童房", "dino"},
		{"温馨的小屋", "cabin"}, // 未命中词表 → 默认 cabin
	}
	for _, tc := range cases {
		if got := matchThemeID(tc.source); got != tc.wantID {
			t.Errorf("matchThemeID(%q) = %s, want %s", tc.source, got, tc.wantID)
		}
		spec, err := AnalyzeTheme(context.Background(), nil, tc.source)
		if err != nil {
			t.Fatalf("%q: %v", tc.source, err)
		}
		if !spec.Fallback {
			t.Errorf("%q: Fallback = false, want true", tc.source)
		}
		checkSpecInvariants(t, spec)
	}
}

func TestAssemblePromptsFromValidatedLLMSpec(t *testing.T) {
	out := validAnalyzeResponse()
	fake := &themeFakeChat{resp: mustJSON(t, out)}
	spec, err := AnalyzeTheme(context.Background(), fake, "恐龙主题儿童房")
	if err != nil {
		t.Fatalf("AnalyzeTheme: %v", err)
	}
	prompts := AssemblePrompts(spec)
	if len(prompts.Sheets) != SheetCount {
		t.Fatalf("sheets %d != %d", len(prompts.Sheets), SheetCount)
	}
	for i, sp := range prompts.Sheets {
		if sp.ID != spec.Sheets[i].ID || sp.Class != spec.Sheets[i].Class || sp.Orientation != spec.Sheets[i].Orientation {
			t.Errorf("SheetPrompt[%d] 结构字段与 spec 不一致", i)
		}
	}
}

// 防 clampText 词边界回退误吞内容的护栏断言。
func TestClampTextBasics(t *testing.T) {
	if got := clampText("  hello   world  ", 100); got != "hello world" {
		t.Errorf("clampText trim/折叠: %q", got)
	}
	if got := clampText(strings.Repeat("word ", 40), 10); got != "word word" {
		t.Errorf("clampText 词边界截断: %q", got)
	}
	long := strings.Repeat("字", 30)
	if got := clampText(long, 10); utf8.RuneCountInString(got) != 10 {
		t.Errorf("clampText 硬切 rune 数 = %d, want 10", utf8.RuneCountInString(got))
	}
	if got := clampText("ok", 80); got != "ok" {
		t.Error("clampText 短文本不应改动")
	}
}
