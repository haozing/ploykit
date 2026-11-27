package assetpipe

import (
	"os"
	"path/filepath"
	"testing"
)

func bbox(w int) [4]int { return [4]int{0, 0, w, w} }

// b0 造一件 B0 盘点出的件：id/desc/bbox/平面/动作。
func b0(id string, flat bool, a Action, w int) SceneItem {
	it := SceneItem{ID: id, Desc: "a " + id, BBox: bbox(w), IsFlat: flat, Action: a}
	if flat {
		it.Plane = "floor"
	}
	return it
}

func TestSceneManifestValidate(t *testing.T) {
	m := &SceneManifest{Theme: "t", Items: []SceneItem{
		b0("a", false, ActionExtract, 100),
		b0("b", true, ActionExtractFlat, 100),
		b0("c", false, ActionReuse, 100),
		{ID: "", Action: ActionIgnore},
	}}
	if err := m.Validate(); err != nil {
		t.Fatalf("合法清单不应报错: %v", err)
	}
}

func TestSceneManifestValidateErrors(t *testing.T) {
	noDesc := b0("a", false, ActionExtract, 100)
	noDesc.Desc = ""
	noPlane := b0("a", true, ActionExtractFlat, 100)
	noPlane.Plane = ""
	badPlane := b0("a", true, ActionExtractFlat, 100)
	badPlane.Plane = "ceiling"
	solidWithPlane := b0("a", false, ActionExtract, 100)
	solidWithPlane.Plane = "floor"

	cases := map[string][]SceneItem{
		"空清单":            {},
		"缺 id":           {{Action: ActionExtract}},
		"重复 id":          {b0("a", false, ActionExtract, 1), b0("a", false, ActionExtract, 1)},
		"进宫格的件缺 desc":    {noDesc},
		"动作无效":           {b0("a", false, "yolo", 1)},
		"bbox 负宽":        {{ID: "a", Desc: "d", Action: ActionExtract, BBox: [4]int{0, 0, -5, 3}}},
		"平面件走 3D":        {b0("a", true, ActionExtract, 1)},
		"平面件 variant":    {b0("a", true, ActionVariant, 1)},
		"立体件标 flat":      {b0("a", false, ActionExtractFlat, 1)},
		"要提取的平面件缺 plane": {noPlane},
		"plane 无效":       {badPlane},
		"立体件带 plane":     {solidWithPlane},
	}
	for name, items := range cases {
		m := &SceneManifest{Theme: "t", Items: items}
		if err := m.Validate(); err == nil {
			t.Errorf("%s: 应报错", name)
		}
	}
}

// reuse 的件不进宫格，所以不强制有 desc。
func TestReuseNeedsNoDesc(t *testing.T) {
	m := &SceneManifest{Items: []SceneItem{b0("shelf", false, ActionReuse, 100)}}
	m.Items[0].Desc = ""
	if err := m.Validate(); err != nil {
		t.Errorf("reuse 件缺 desc 不该报错: %v", err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	m := &SceneManifest{Theme: "candy", SourceScene: "a3/scene.png", Items: []SceneItem{
		{ID: "gumball_machine", Desc: "a red gumball machine", BBox: [4]int{10, 20, 300, 400},
			IsUniversal: false, IsFlat: false, Action: ActionExtract, SizeClass: SizeM},
		{ID: "welcome_mat", Desc: "a striped welcome mat", BBox: [4]int{100, 600, 300, 60},
			IsUniversal: false, IsFlat: true, Plane: "floor", Action: ActionExtractFlat},
		{ID: "candy_shelf", Desc: "a tall open candy shelf", BBox: [4]int{0, 0, 500, 600},
			IsUniversal: true, MatchedUID: "u1/shelf_open_m", IsFlat: false, Action: ActionReuse},
	}}
	p := filepath.Join(t.TempDir(), "sub", "scene-manifest.json")
	if err := m.Save(p); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSceneManifest(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 3 {
		t.Fatalf("往返后件数 = %d", len(got.Items))
	}
	if got.Items[0].SizeClass != SizeM || got.Items[2].MatchedUID != "u1/shelf_open_m" {
		t.Errorf("往返后字段不一致: %+v", got.Items)
	}
	if got.Items[1].Plane != "floor" || !got.Items[1].IsFlat {
		t.Errorf("平面件的 plane 丢失: %+v", got.Items[1])
	}
	bad := &SceneManifest{Items: []SceneItem{{ID: "a", Action: "yolo"}}}
	if err := bad.Save(filepath.Join(t.TempDir(), "x.json")); err == nil {
		t.Error("非法清单 Save 应被拒")
	}
}

// 尺寸档：由 bbox 宽相对房间地面宽推。房间地面宽 = 画布宽 × 0.7044。
// 1152 宽的场景 → 地面 811.49px：L ≥284.02 / M ≥121.72 / S ≥40.57 / XS 更小。
// 边界值由计算得出：285 是 L，284 还是 M。
func TestClassifySize(t *testing.T) {
	const sceneW = 1152
	cases := []struct {
		w    int
		want SizeClass
	}{
		{470, SizeL}, {285, SizeL},
		{284, SizeM}, {200, SizeM}, {122, SizeM},
		{121, SizeS}, {80, SizeS}, {41, SizeS},
		{40, SizeXS}, {20, SizeXS},
	}
	for _, c := range cases {
		if got := ClassifySize(c.w, sceneW); got != c.want {
			t.Errorf("ClassifySize(%d) = %s, want %s", c.w, got, c.want)
		}
	}
}

func sizesOf(g [][]SceneItem) []int {
	out := make([]int, len(g))
	for i, x := range g {
		out[i] = len(x)
	}
	return out
}

func eqInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// 分组：同尺寸档一组、每组 ≤6、按 L→XS 排；reuse/ignore 不进组；
// 小组**不合并**：S 只有 1 件也独立成张（件少 = 每件像素多）。
func TestExtractGroups(t *testing.T) {
	m := &SceneManifest{Items: []SceneItem{
		b0("reuse_me", false, ActionReuse, 500),
		b0("L1", false, ActionExtract, 470), b0("L2", false, ActionExtract, 400),
		b0("M1", false, ActionExtract, 200), b0("M2", false, ActionVariant, 200),
		b0("M3", false, ActionExtract, 180),
		b0("S1", true, ActionExtractFlat, 80), // 平面件也进宫格；只有 1 件 → 独立
		{ID: "", Action: ActionIgnore},
	}}
	groups := m.ExtractGroups(1152)
	if len(groups) != 3 {
		t.Fatalf("组数 = %d, want 3 (L / M / S)", len(groups))
	}
	ids := func(g []SceneItem) string {
		s := ""
		for _, it := range g {
			s += it.ID + " "
		}
		return s
	}
	if ids(groups[0]) != "L1 L2 " || ids(groups[1]) != "M1 M2 M3 " || ids(groups[2]) != "S1 " {
		t.Errorf("分组不对: %q | %q | %q", ids(groups[0]), ids(groups[1]), ids(groups[2]))
	}
}

// 不跨档合并：无论小组多小、相邻组多空，都不并。
func TestExtractGroupsNeverMergesAcrossSizes(t *testing.T) {
	mk := func(nM, nS int) *SceneManifest {
		var items []SceneItem
		for i := 0; i < nM; i++ {
			items = append(items, b0("M"+string(rune('a'+i)), false, ActionExtract, 200))
		}
		for i := 0; i < nS; i++ {
			items = append(items, b0("S"+string(rune('a'+i)), false, ActionExtract, 80))
		}
		return &SceneManifest{Items: items}
	}
	cases := []struct {
		name       string
		nM, nS     int
		wantGroups []int
	}{
		{"前组有空位也不并", 4, 2, []int{4, 2}},
		{"S 只有 1 件也不并", 5, 1, []int{5, 1}},
		{"M 只有 1 件也不并", 1, 4, []int{1, 4}},
		{"两档各 1 件", 1, 1, []int{1, 1}},
	}
	for _, c := range cases {
		got := sizesOf(mk(c.nM, c.nS).ExtractGroups(1152))
		if !eqInts(got, c.wantGroups) {
			t.Errorf("%s: 分组 = %v, want %v", c.name, got, c.wantGroups)
		}
	}
}

// 超过 6 件同档 → 拆成多组，每组 ≤6；拆出的 2 件尾组也独立。
func TestExtractGroupsSplitsAtSix(t *testing.T) {
	var items []SceneItem
	for i := 0; i < 8; i++ {
		items = append(items, b0(string(rune('a'+i)), false, ActionExtract, 200))
	}
	groups := (&SceneManifest{Items: items}).ExtractGroups(1152)
	if !eqInts(sizesOf(groups), []int{6, 2}) {
		t.Fatalf("8 件同档应拆成 6+2, got %v", sizesOf(groups))
	}
}

// 显式 size_class 优先于 bbox 推算：tiny_but_L 的 bbox 只有 20px（会判 XS），
// 但显式标了 L → 应排在 M 之前。
func TestExtractGroupsRespectsExplicitSize(t *testing.T) {
	m := &SceneManifest{Items: []SceneItem{
		{ID: "tiny_but_L", Desc: "d", Action: ActionExtract, BBox: bbox(20), SizeClass: SizeL},
		b0("real_M", false, ActionExtract, 200),
	}}
	var order []string
	for _, g := range m.ExtractGroups(1152) {
		for _, it := range g {
			order = append(order, it.ID)
		}
	}
	if len(order) != 2 || order[0] != "tiny_but_L" || order[1] != "real_M" {
		t.Errorf("显式 size_class 应优先（L 应排在 M 之前）: %v", order)
	}
}

// ---- 数量核对（取代了「对照预写清单」）----

// B0 的产出就是清单，没有预写清单可逐件对照；能核对的只有数量。
func TestCountCheck(t *testing.T) {
	m := &SceneManifest{Items: []SceneItem{
		b0("a", false, ActionExtract, 100), b0("b", false, ActionReuse, 100),
		b0("c", true, ActionExtractFlat, 100),
		{ID: "", Action: ActionIgnore}, // 忽略的不计
	}}
	if actual, diff := m.CountCheck(3); actual != 3 || diff != 0 {
		t.Errorf("3 件/期望 3: actual=%d diff=%d, want 3/0", actual, diff)
	}
	if _, diff := m.CountCheck(30); diff != -27 {
		t.Errorf("期望 30 时 diff = %d, want -27", diff)
	}
	if _, diff := m.CountCheck(2); diff != 1 {
		t.Errorf("期望 2 时 diff = %d, want 1", diff)
	}
	if _, diff := m.CountCheck(0); diff != 3-DefaultTargetCount {
		t.Errorf("target=0 应用缺省 %d", DefaultTargetCount)
	}
}

func TestNeeds3DAndGoesToGrid(t *testing.T) {
	cases := []struct {
		it         SceneItem
		needs3D    bool
		goesToGrid bool
	}{
		{b0("a", false, ActionReuse, 1), false, false},
		{b0("a", false, ActionExtract, 1), true, true},
		{b0("a", false, ActionVariant, 1), true, true},
		{b0("a", true, ActionExtractFlat, 1), false, true},
		{b0("a", true, ActionReuse, 1), false, false},
	}
	for _, c := range cases {
		if c.it.Needs3D() != c.needs3D || c.it.GoesToGrid() != c.goesToGrid {
			t.Errorf("%s %s: Needs3D=%v GoesToGrid=%v, want %v %v",
				c.it.ID, c.it.Action, c.it.Needs3D(), c.it.GoesToGrid(), c.needs3D, c.goesToGrid)
		}
	}
}

func TestLoadSceneManifestBadFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "m.json")
	os.WriteFile(p, []byte("{not json"), 0o644)
	if _, err := LoadSceneManifest(p); err == nil {
		t.Error("坏 JSON 应报错")
	}
	if _, err := LoadSceneManifest(filepath.Join(t.TempDir(), "nope.json")); err == nil {
		t.Error("不存在的文件应报错")
	}
}
