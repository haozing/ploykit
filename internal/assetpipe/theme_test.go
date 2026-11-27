package assetpipe

import (
	"os"
	"strings"
	"testing"
)

func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	p := t.TempDir() + "/" + name
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// goodTheme 是一份合法的主题定义：只有主题描述，**没有物品清单**。
const goodTheme = `{
  "id": "test_theme", "name": "Test", "status": "draft",
  "subject": "a cozy old fashioned candy shop",
  "style": "storybook", "shell_style": "pink walls"
}`

// ---- Theme：流程输入只有主题描述 ----

func TestLoadTheme(t *testing.T) {
	th, err := LoadTheme(writeTemp(t, "t.json", goodTheme))
	if err != nil {
		t.Fatal(err)
	}
	if th.ID != "test_theme" || th.Subject == "" {
		t.Fatalf("加载结果异常: %+v", th)
	}
	// 未指定 target_count → 取缺省 30（现有模板结构是 5×6）。
	if th.Count() != DefaultTargetCount {
		t.Errorf("缺省件数 = %d, want %d", th.Count(), DefaultTargetCount)
	}
}

func TestLoadThemeTargetCount(t *testing.T) {
	p := writeTemp(t, "t.json", `{"id":"x","subject":"s","style":"y","shell_style":"z","target_count":12}`)
	th, err := LoadTheme(p)
	if err != nil {
		t.Fatal(err)
	}
	if th.Count() != 12 {
		t.Errorf("件数 = %d, want 12", th.Count())
	}
}

func TestThemeValidateErrors(t *testing.T) {
	cases := map[string]string{
		"缺 id":          `{"subject":"s","style":"y","shell_style":"z"}`,
		"缺 subject":     `{"id":"x","style":"y","shell_style":"z"}`,
		"缺 style":       `{"id":"x","subject":"s","shell_style":"z"}`,
		"缺 shell_style": `{"id":"x","subject":"s","style":"y"}`,
		"subject 全空格":   `{"id":"x","subject":"   ","style":"y","shell_style":"z"}`,
	}
	for name, body := range cases {
		if _, err := LoadTheme(writeTemp(t, "t.json", body)); err == nil {
			t.Errorf("%s: 应报错", name)
		}
	}
	if _, err := LoadTheme(t.TempDir() + "/nope.json"); err == nil {
		t.Error("不存在的文件应报错")
	}
	if _, err := LoadTheme(writeTemp(t, "t.json", "{not json")); err == nil {
		t.Error("坏 JSON 应报错")
	}
}

// 主题定义里**不该有物品清单**：物品清单是 B0 的产出。
// 若有人在 Theme 上加了 items 字段并把清单喂给 A3，这个测试会拦住。
func TestThemeHasNoItemList(t *testing.T) {
	// 含 items 的 JSON 能被解析，但 items 不会进 Theme（字段不存在）。
	p := writeTemp(t, "t.json", `{"id":"x","subject":"s","style":"y","shell_style":"z",
		"items":[{"id":"a","desc":"a lollipop"}]}`)
	th, err := LoadTheme(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(PromptA3(th), "a lollipop") {
		t.Fatal("A3 提示词出现了预写清单里的物品——物品应由 AI 决定、B0 认出")
	}
}

// ---- 提示词：原则不许退化 ----

// A3 提示词只给主题与数量，**不列物品、不写位置、不写朝向**。
func TestPromptA3ThemeOnly(t *testing.T) {
	th, _ := LoadTheme(writeTemp(t, "t.json", goodTheme))
	p := PromptA3(th)
	lower := strings.ToLower(p)

	// 必须有：主题描述、数量、风格、「由你决定摆什么」。
	for _, r := range []string{"cozy old fashioned candy shop", "30", "storybook", "you decide what the objects are"} {
		if !strings.Contains(lower, r) {
			t.Errorf("A3 提示词缺 %q", r)
		}
	}
	// 不得有：按位置/朝向的指令，或物品清单。
	banned := []string{
		"on the left wall", "on the right wall", "left rear", "right rear",
		"in the back", "top-left", "wall_left", "wall_right",
		"isometric view", "same angle", "must be drawn in", "objects listed below",
	}
	for _, b := range banned {
		if strings.Contains(lower, b) {
			t.Errorf("A3 提示词含 %q——违反「只给主题，不写位置/清单」", b)
		}
	}
}

// A3 提示词随件数变：改 target_count → 提示词变。
func TestPromptA3VariesWithCount(t *testing.T) {
	a, _ := LoadTheme(writeTemp(t, "a.json", goodTheme))
	b, _ := LoadTheme(writeTemp(t, "b.json",
		`{"id":"t","subject":"s","style":"y","shell_style":"z","target_count":20}`))
	if PromptA3(a) == PromptA3(b) {
		t.Error("件数不同，A3 提示词应不同")
	}
	if !strings.Contains(PromptA3(b), "20") {
		t.Error("A3 提示词应包含指定的件数")
	}
}

// b0Items 是一组 B0 盘点出的件（B1 的输入）。
func b0Items() []SceneItem {
	return []SceneItem{
		{ID: "gumball", Desc: "a red gumball machine", IsFlat: false, Action: ActionExtract},
		{ID: "rug", Desc: "a round pink rug", IsFlat: true, Plane: "floor", Action: ActionExtractFlat},
		{ID: "sign", Desc: "a hanging shop sign", IsFlat: true, Plane: "wall", Action: ActionExtractFlat},
	}
}

// B1 提示词：列出要取的件（用 B0 认出的描述），**不要求「保持原角度」**，
// 但平面件有贴合约束。
func TestPromptB1FromB0(t *testing.T) {
	p := strings.ToLower(PromptB1(b0Items()))
	for _, r := range []string{"3 objects", "a red gumball machine", "a round pink rug", "a hanging shop sign", "lie flat"} {
		if !strings.Contains(p, r) {
			t.Errorf("B1 提示词缺 %q", r)
		}
	}
	banned := []string{"keep each object's exact", "same angle as", "do not rotate", "original angle"}
	for _, b := range banned {
		if strings.Contains(p, b) {
			t.Errorf("B1 提示词含「保持原角度」规定 %q", b)
		}
	}
	if !strings.Contains(p, "floor pieces") || !strings.Contains(p, "wall-hung pieces") {
		t.Error("B1 提示词应分别给贴地/贴墙约束")
	}
}

// 只有立体件时，不该出现平面件的贴合约束（不给立体件规定角度）。
func TestPromptB1NoPlaneConstraintForSolids(t *testing.T) {
	p := strings.ToLower(PromptB1([]SceneItem{
		{ID: "a", Desc: "a wooden chair", Action: ActionExtract},
		{ID: "b", Desc: "a tall shelf", Action: ActionExtract},
	}))
	if strings.Contains(p, "lie flat") {
		t.Error("只有立体件时不该有贴合约束")
	}
}

// F1 提示词**必须**要求保持位置/剪影——F2 的蒙版对齐依赖它。
func TestPromptF1KeepsLayout(t *testing.T) {
	th, _ := LoadTheme(writeTemp(t, "t.json", goodTheme))
	p := strings.ToLower(PromptF1(th))
	for _, r := range []string{"same position", "same silhouette", "same number of objects", "plain white", "storybook"} {
		if !strings.Contains(p, r) {
			t.Errorf("F1 提示词缺必要约束 %q", r)
		}
	}
}

// A2 提示词必须要求保持房间结构。
func TestPromptA2KeepsStructure(t *testing.T) {
	th, _ := LoadTheme(writeTemp(t, "t.json", goodTheme))
	p := strings.ToLower(PromptA2(th))
	for _, r := range []string{"identical structure", "camera view", "no furniture", "pink walls"} {
		if !strings.Contains(p, r) {
			t.Errorf("A2 提示词缺必要约束 %q", r)
		}
	}
	// A2 只管房间壳，不该把主题内容（要摆的东西）带进来。
	if strings.Contains(p, "candy shop") {
		t.Error("A2 提示词不应包含主题内容（那是 A3 的事）")
	}
}

// ---- 断点续跑 key ----

// key 必须随输入变化：改提示词或改参考图 → key 变 → 自动重新提交。
func TestTaskKeyChangesWithInput(t *testing.T) {
	dir := t.TempDir()
	refA := dir + "/a.png"
	refB := dir + "/b.png"
	os.WriteFile(refA, []byte("image-A"), 0o644)
	os.WriteFile(refB, []byte("image-B"), 0o644)

	base := taskKey(StepA3, "prompt v1", []string{refA})
	if taskKey(StepA3, "prompt v1", []string{refA}) != base {
		t.Fatal("同输入 key 应相同（否则幂等失效、重复计费）")
	}
	if taskKey(StepA3, "prompt v2", []string{refA}) == base {
		t.Fatal("改提示词后 key 必须变")
	}
	if taskKey(StepA3, "prompt v1", []string{refB}) == base {
		t.Fatal("改参考图内容后 key 必须变")
	}
	if taskKey(StepA2, "prompt v1", []string{refA}) == base {
		t.Fatal("不同步骤 key 必须不同")
	}
	os.WriteFile(refA, []byte("image-A2"), 0o644)
	if taskKey(StepA3, "prompt v1", []string{refA}) == base {
		t.Fatal("参考图内容更新后 key 必须变")
	}
}

// 改主题描述 → A3 提示词变 → key 变（不会复用旧场景）。
func TestA3KeyChangesWithTheme(t *testing.T) {
	dir := t.TempDir()
	ref := dir + "/a2.png"
	os.WriteFile(ref, []byte("shell"), 0o644)
	a, _ := LoadTheme(writeTemp(t, "a.json", goodTheme))
	b, _ := LoadTheme(writeTemp(t, "b.json",
		`{"id":"test_theme","subject":"a haunted candy shop","style":"storybook","shell_style":"pink walls"}`))
	if taskKey(StepA3, PromptA3(a), []string{ref}) == taskKey(StepA3, PromptA3(b), []string{ref}) {
		t.Fatal("主题描述不同，A3 的 key 必须不同")
	}
}

// ---- 宫格布局 ----

// 布局表：一行放几件决定每件像素。只有 6 件=3×2 有实测依据，其余是推出的默认。
func TestGridFor(t *testing.T) {
	want := map[int][2]int{1: {1, 1}, 2: {2, 1}, 3: {2, 2}, 4: {2, 2}, 5: {3, 2}, 6: {3, 2}}
	for n, w := range want {
		c, r := GridFor(n)
		if c != w[0] || r != w[1] {
			t.Errorf("GridFor(%d) = %d×%d, want %d×%d", n, c, r, w[0], w[1])
		}
		if c*r < n {
			t.Errorf("GridFor(%d) = %d×%d 装不下 %d 件", n, c, r, n)
		}
	}
	for _, n := range []int{0, -3} {
		if c, _ := GridFor(n); c < 1 {
			t.Errorf("GridFor(%d) 列数 = %d, 应 ≥1", n, c)
		}
	}
}

// ---- A1 落盘：喂 i2i 的白模必须不透明 ----

func TestStepA1WritesOpaque(t *testing.T) {
	r := NewRun(t.TempDir() + "/run")
	p, err := r.StepA1(DefaultShell())
	if err != nil {
		t.Fatal(err)
	}
	img, err := LoadImage(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, pt := range [][2]int{{2, 2}, {ShellWidth - 3, ShellHeight - 3}} {
		if a := img.NRGBAAt(pt[0], pt[1]).A; a != 255 {
			t.Errorf("A1 产物 (%d,%d) alpha = %d, want 255（透明底会被通道当成黑色）", pt[0], pt[1], a)
		}
	}
	if _, err := r.StepA1(DefaultShell()); err != nil {
		t.Fatalf("A1 重跑失败: %v", err)
	}
}

// ---- 真实主题定义 ----

// Candy Sweet Shop 的主题定义必须自洽，且**不含物品清单**。
func TestCandySweetShopTheme(t *testing.T) {
	th, err := LoadTheme("../../tmp/pipeline-v2/themes/candy_sweet_shop.json")
	if err != nil {
		t.Fatal(err)
	}
	if th.ID != "candy_sweet_shop" {
		t.Errorf("id = %s", th.ID)
	}
	if !strings.Contains(th.Subject, "candy") {
		t.Errorf("subject 应描述糖果店: %q", th.Subject)
	}
}
