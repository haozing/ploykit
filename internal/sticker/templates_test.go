package sticker

// 模板数据面测试（2026-11-10 重构后）：文件版 TemplateRegistry 已删，真源 =
// theme 域 DB（internal/theme）。本文件覆盖三块仍然属于本包的契约：
//  1. TemplateSource 端口的测试 fake（fileSource）——生产适配在装配侧
//    （cmd/app 走 theme.Registry、cmd/render 走 assets 目录），fake 用同一
//    fixture 目录保真（sheet_room 五图纸/真实参考图文件），供 style/
//    integration/rls/routes 测试共用；
//  2. Template 形状的纯校验（ValidateTemplate：draft 拒收、projectDocBase
//     必填、图纸定义词表）；
//  3. AdaptProjectDocBase 字节适配（编辑器形状 → ProjectDocBuilder 平铺输入）。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fileSource 是 TemplateSource 的目录扫描 fake（仅测试基建）：扫
// dir/<子目录>/template.json，ValidateTemplate 通过者驻内存（跳过即拒收，
// 与上架口径一致）。projectDocBase 文件按需读取并经 AdaptProjectDocBase
// 适配——与生产适配器（theme.Registry 投影 + 同一纯函数）同一语义。
type fileSource struct {
	dir  string
	tpls []Template
	byID map[string]Template
}

// testRegistry 是全部 sticker 测试共用的模板源 fixture（testdata/templates：
// room_shell_B / small_room / sheet_room 合法；bad_slots/broken/draft_room/
// no_base 被拒收）。返回端口类型，Deps.Templates 直接收用。
func testRegistry() TemplateSource {
	return newFileSource(filepath.Join("testdata", "templates"))
}

func newFileSource(dir string) *fileSource {
	s := &fileSource{dir: dir, byID: map[string]Template{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return s // 目录缺失 = 空模板集（运行时合法状态，绝不 panic）
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name(), "template.json"))
		if err != nil {
			continue
		}
		var tpl Template
		if err := json.Unmarshal(raw, &tpl); err != nil {
			continue
		}
		if err := ValidateTemplate(&tpl, filepath.Join(dir, e.Name()), dir); err != nil {
			continue
		}
		if _, dup := s.byID[tpl.ID]; dup {
			continue
		}
		s.tpls = append(s.tpls, tpl)
		s.byID[tpl.ID] = tpl
	}
	return s
}

func (s *fileSource) Get(id string) (Template, bool) {
	tpl, ok := s.byID[id]
	return tpl, ok
}

func (s *fileSource) List() []Template {
	return append([]Template(nil), s.tpls...)
}

func (s *fileSource) ProjectDocRaw(id string) (json.RawMessage, bool) {
	tpl, ok := s.byID[id]
	if !ok {
		return nil, false
	}
	raw, err := os.ReadFile(filepath.Join(s.dir, id,
		filepath.Base(strings.TrimPrefix(tpl.ProjectDocBase, "/"))))
	if err != nil {
		return nil, false
	}
	adapted, ok := AdaptProjectDocBase(raw)
	if !ok {
		return nil, false
	}
	return json.RawMessage(adapted), true
}

func TestTemplateSourceScan(t *testing.T) {
	r := testRegistry()
	tpls := r.List()
	require.Len(t, tpls, 3, "合法模板 3 个；bad_slots（slots=0）与 broken（坏 JSON）被跳过")

	byID := map[string]Template{}
	for _, tpl := range tpls {
		byID[tpl.ID] = tpl
	}
	tpl, ok := byID["room_shell_B"]
	require.True(t, ok)
	assert.Equal(t, "Warm Cabin Sticker Scene", tpl.Name)
	assert.Equal(t, "/templates/room_shell_B/preview.png", tpl.PreviewURL)
	assert.Equal(t, "/templates/room_shell_B/project.json", tpl.ProjectDocBase)
	for _, face := range FaceNames {
		assert.Equal(t, 18, tpl.Faces[face].Slots, "faces.%s.slots=18（54 的唯一事实源）", face)
	}
	assert.ElementsMatch(t,
		[]string{"wooden bed", "round rug", "wall clock", "potted fern"}, tpl.Items[FaceLeft])
	assert.Empty(t, tpl.Sheets, "旧模板无图纸定义（回退路径）")

	small, ok := byID["small_room"]
	require.True(t, ok)
	assert.Equal(t, 6, small.Faces[FaceFloor].Slots)

	got, ok := r.Get("room_shell_B")
	require.True(t, ok)
	assert.Equal(t, tpl.ID, got.ID)
	_, ok = r.Get("nope")
	assert.False(t, ok)
}

// TestTemplateSourceSheetMode 图纸化模板（2026-11-11 契约）：五张图纸注册、
// 校验与参考图绝对路径解析（解析走 Deps.TemplatesDir 生产路径 resolveSheetRefs）。
func TestTemplateSourceSheetMode(t *testing.T) {
	r := testRegistry()
	tpl, ok := r.Get("sheet_room")
	require.True(t, ok, "sheet_room（5 图纸）应注册")
	require.Len(t, tpl.Sheets, 5)

	wantIDs := []string{"wall_left_furniture", "wall_right_furniture", "wall_decor", "free_standing", "rug_floor"}
	wantClasses := []string{"billboard", "billboard", "wall_decor", "free_standing", "rug_floor"}
	wantOrientations := []string{"wall_left", "wall_right", "wall_left", "center", "flat_top"}
	total := 0
	for i, sp := range tpl.Sheets {
		assert.Equal(t, wantIDs[i], sp.ID)
		assert.Equal(t, wantClasses[i], sp.Class)
		assert.Equal(t, wantOrientations[i], sp.Orientation)
		assert.Equal(t, 6, sp.Count)
		assert.Len(t, sp.Items, sp.Count, "len(Items)==Count 契约")
		assert.NotEmpty(t, sp.Refs, "双参考（白膜在前、彩图在后）")
		assert.NotEmpty(t, sp.Label, "中文 label")
		total += sp.Count
	}
	assert.Equal(t, 30, total, "5 张 × 6 件 = 30 件")

	// Refs 解析为绝对路径（相对模板自身目录 = TemplatesDir/<id>），双参考顺序保持。
	orig, _ := r.Get("sheet_room")
	d := &Deps{TemplatesDir: filepath.Join("testdata", "templates")}
	d.resolveSheetRefs(&tpl)
	require.Len(t, tpl.Sheets, 5)
	for i, sp := range tpl.Sheets {
		require.Len(t, sp.Refs, len(orig.Sheets[i].Refs), "sheet %s 参考数应一致", sp.ID)
		for _, ref := range sp.Refs {
			assert.True(t, filepath.IsAbs(ref), "参考图应解析为绝对路径: %s", ref)
		}
	}
	assert.Contains(t, tpl.Sheets[0].Refs[0], "sheet_room", "相对模板自身目录解析")
	assert.True(t, strings.HasSuffix(filepath.ToSlash(tpl.Sheets[4].Refs[1]), "gen_fs_4.png"),
		"地毯参考用验收过的正俯视地毯 gen_fs_4")

	// 无图纸模板：resolveSheetRefs 不改写任何 refs（no-op）。
	base, _ := r.Get("room_shell_B")
	fresh, _ := r.Get("room_shell_B")
	d.resolveSheetRefs(&base)
	assert.Equal(t, fresh, base, "无图纸模板解析应为 no-op")
}

// TestTemplateSkipsBadSheets 图纸定义不合法的模板整目录拒收。
func TestTemplateSkipsBadSheets(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"bad_class", `{"id":"bad_class","name":"n","projectDocBase":"/p.json",
			"faces":{"left":{"slots":1},"right":{"slots":1},"floor":{"slots":1}},
			"sheets":[{"id":"s1","label":"l","class":"rug","orientation":"center","count":1,"items":["x"]}]}`},
		{"bad_orientation", `{"id":"bad_orientation","name":"n","projectDocBase":"/p.json",
			"faces":{"left":{"slots":1},"right":{"slots":1},"floor":{"slots":1}},
			"sheets":[{"id":"s1","label":"l","class":"billboard","orientation":"top","count":1,"items":["x"]}]}`},
		{"count_mismatch", `{"id":"count_mismatch","name":"n","projectDocBase":"/p.json",
			"faces":{"left":{"slots":1},"right":{"slots":1},"floor":{"slots":1}},
			"sheets":[{"id":"s1","label":"l","class":"billboard","orientation":"center","count":2,"items":["x"]}]}`},
		{"missing_refs", `{"id":"missing_refs","name":"n","projectDocBase":"/p.json",
			"faces":{"left":{"slots":1},"right":{"slots":1},"floor":{"slots":1}},
			"sheets":[{"id":"s1","label":"l","class":"billboard","orientation":"center","count":1,"items":["x"],"refs":["refs/nope.png"]}]}`},
		{"dup_id", `{"id":"dup_id","name":"n","projectDocBase":"/p.json",
			"faces":{"left":{"slots":1},"right":{"slots":1},"floor":{"slots":1}},
			"sheets":[{"id":"s1","label":"l","class":"billboard","orientation":"center","count":1,"items":["x"]},
				{"id":"s1","label":"l2","class":"billboard","orientation":"center","count":1,"items":["x"]}]}`},
	}
	for _, tc := range cases {
		sub := filepath.Join(t.TempDir(), tc.name)
		require.NoError(t, os.MkdirAll(sub, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(sub, "template.json"), []byte(tc.body), 0o644))
		tpl := Template{}
		require.NoError(t, json.Unmarshal([]byte(tc.body), &tpl))
		err := ValidateTemplate(&tpl, sub)
		require.Error(t, err, "%s 应拒收", tc.name)
		t.Logf("%s rejected: %v", tc.name, err)
	}
}

func TestTemplateSourceMissingDir(t *testing.T) {
	// 运行时目录不存在是合法状态：空列表，不 panic（部署早期/模板未上架）。
	r := newFileSource(filepath.Join("testdata", "definitely-missing"))
	assert.Empty(t, r.List())
	_, ok := r.Get("room_shell_B")
	assert.False(t, ok)
	_, ok = r.ProjectDocRaw("room_shell_B")
	assert.False(t, ok)
}

func TestValidateTemplateRejectsDraft(t *testing.T) {
	// P1-7：status "draft" 拒收——room_shell_A（七点未补齐）不进
	// List/RegisterPaths/API，杜绝编辑器拿不完整模板建任务。
	err := ValidateTemplate(&Template{
		ID: "draft", Name: "n", Status: "draft", ProjectDocBase: "/x/project.json",
		Faces: map[string]TemplateFace{FaceLeft: {18}, FaceRight: {18}, FaceFloor: {18}},
	})
	require.ErrorContains(t, err, "draft")
}

func TestValidateTemplateRequiresProjectDocBase(t *testing.T) {
	// P1-6 姊妹约束：非 draft 但缺 projectDocBase 的模板同样拒收（编辑器
	// ProjectDoc 组装无输入，注册即带病上架）。
	err := ValidateTemplate(&Template{
		ID: "no_base", Name: "n",
		Faces: map[string]TemplateFace{FaceLeft: {18}, FaceRight: {18}, FaceFloor: {18}},
	})
	require.ErrorContains(t, err, "projectDocBase")
}

func TestTemplateSourceSkipsDraftTemplate(t *testing.T) {
	// 上架口径：draft_room / no_base fixture 均不上架（跳过）。
	r := testRegistry()
	ids := map[string]bool{}
	for _, tpl := range r.List() {
		ids[tpl.ID] = true
	}
	assert.False(t, ids["draft_room"], "draft 模板不注册")
	assert.False(t, ids["no_base"], "缺 projectDocBase 的模板不注册")
	assert.True(t, ids["room_shell_B"] && ids["small_room"], "合法模板仍在")
}

func TestProjectDocRawAdaptsEditorShape(t *testing.T) {
	// P1-6：ProjectDocRaw 输出是 ProjectDocBuilder 的平铺输入（七点展开到
	// 顶层），不是编辑器 ProjectDoc 原文。
	r := testRegistry()
	raw, ok := r.ProjectDocRaw("room_shell_B")
	require.True(t, ok, "projectDocBase 适配字节应可取")
	type xy struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
	}
	var flat struct {
		Background json.RawMessage `json:"background"`
		Points     map[string]xy   `json:"points"`
	}
	require.NoError(t, json.Unmarshal(raw, &flat))
	assert.NotEmpty(t, flat.Background)
	assert.Len(t, flat.Points, 7, "七点展开到顶层")
	assert.NotContains(t, string(raw), `"scene"`, "编辑器嵌套形状不应透传")
	_, ok = r.ProjectDocRaw("nope")
	assert.False(t, ok)
}

func TestAdaptProjectDocBaseShapes(t *testing.T) {
	editor := `{
		"background": {"src": "/p.png", "x": 0, "y": 0, "w": 10, "h": 10},
		"scene": {"schemaVersion": 3, "scene": {"id": "sc_tpl_hot", "projectionMode": "perspective",
			"geometry": {"points": {
				"pInnerTop": {"x": 1, "y": 2}, "pInnerBottom": {"x": 1, "y": 2},
				"pOuterLeftTop": {"x": 1, "y": 2}, "pOuterLeftBottom": {"x": 1, "y": 2},
				"pOuterRightTop": {"x": 1, "y": 2}, "pOuterRightBottom": {"x": 1, "y": 2},
				"pNearCenter": {"x": 1, "y": 2}}},
			"items": [], "recycleBin": {"entries": []}}}}`
	adapted, ok := AdaptProjectDocBase([]byte(editor))
	require.True(t, ok, "编辑器形状（七点在 scene.scene.geometry.points）应适配")
	var flat map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(adapted, &flat))
	assert.Contains(t, flat, "background")
	assert.Contains(t, flat, "points")
	assert.Contains(t, flat, "projectionMode")
	assert.NotContains(t, flat, "scene", "嵌套 scene 展开后不保留")

	flatDoc := `{"background":{"src":"/b.png"},"points":{"pInnerTop":{"x":1,"y":2},"pInnerBottom":{"x":1,"y":2},"pOuterLeftTop":{"x":1,"y":2},"pOuterLeftBottom":{"x":1,"y":2},"pOuterRightTop":{"x":1,"y":2},"pOuterRightBottom":{"x":1,"y":2},"pNearCenter":{"x":1,"y":2}}}`
	passthrough, ok := AdaptProjectDocBase([]byte(flatDoc))
	require.True(t, ok, "已是平铺形状的原样透传")
	assert.JSONEq(t, flatDoc, string(passthrough))

	_, ok = AdaptProjectDocBase([]byte(`{"background":{"src":"/b.png"}}`))
	assert.False(t, ok, "缺七点 = 草稿，拒收")
	_, ok = AdaptProjectDocBase([]byte(`not json`))
	assert.False(t, ok, "坏 JSON 拒收")
}

// TestProjectDocAssets pins the marketing-page projection used by the SSR
// loaders (2026-11-13: What's inside sticker grid must be server-rendered).
// Distinction from AdaptProjectDocBase is the point: that one deliberately
// drops assets (pipeline rebuilds them from sheets), this one keeps them.
func TestProjectDocAssets(t *testing.T) {
	doc := `{
		"assetsBase": "/templates/t1/pack/",
		"assets": [
			{"id": "piece-01", "label": "Wardrobe", "wpx": 226},
			{"id": "piece-02", "label": "Bookshelf", "src": "/custom/b.webp"}
		]
	}`
	got, ok := ProjectDocAssets([]byte(doc))
	require.True(t, ok)
	require.Len(t, got, 2)
	assert.Equal(t, "piece-01", got[0].ID)
	assert.Equal(t, "Wardrobe", got[0].Label)
	assert.Equal(t, "/templates/t1/pack/piece-01.png", got[0].Src,
		"src 缺省按 assetsBase + id + .png 补齐（与编辑器 joinAssetSrc 同式）")
	assert.Equal(t, "/custom/b.webp", got[1].Src, "显式 src 原样透传")

	// assetsBase 省略 → 裸文件名；尾斜杠两种写法等价
	bare, ok := ProjectDocAssets([]byte(`{"assets":[{"id":"a"}]}`))
	require.True(t, ok)
	assert.Equal(t, "a.png", bare[0].Src)
	noSlash, ok := ProjectDocAssets([]byte(`{"assetsBase":"/p","assets":[{"id":"a"}]}`))
	require.True(t, ok)
	assert.Equal(t, "/p/a.png", noSlash[0].Src)

	// 缺省/空/坏形状 → ok=false（页面侧整节不渲染，不报错）
	for _, raw := range []string{`{}`, `{"assets":[]}`, `{"assets":[{"label":"no id"}]}`, `not json`} {
		_, ok := ProjectDocAssets([]byte(raw))
		assert.False(t, ok, "raw=%s 应拒收", raw)
	}
}
