package sticker

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testRegistry() *TemplateRegistry {
	return NewTemplateRegistry(filepath.Join("testdata", "templates"), nil)
}

func TestTemplateRegistryScan(t *testing.T) {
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

	// Get / Raw（ProjectDocBuilder 的 templateJSON 输入）
	got, ok := r.Get("room_shell_B")
	require.True(t, ok)
	assert.Equal(t, tpl.ID, got.ID)
	raw, ok := r.Raw("room_shell_B")
	require.True(t, ok)
	require.NoError(t, json.Unmarshal(raw, &got))
	_, ok = r.Raw("nope")
	assert.False(t, ok)
}

// TestTemplateRegistrySheetMode 图纸化模板（2026-11-11 契约）：五张图纸注册、
// 校验与参考图绝对路径解析。
func TestTemplateRegistrySheetMode(t *testing.T) {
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

	// Refs 解析为绝对路径（相对模板自身目录），双参考顺序保持。
	paths, ok := r.SheetRefPaths("sheet_room")
	require.True(t, ok)
	require.Len(t, paths, 5)
	for i, p := range paths {
		require.Len(t, p, len(tpl.Sheets[i].Refs), "sheet %s 参考数应一致", tpl.Sheets[i].ID)
		for _, ref := range p {
			assert.True(t, filepath.IsAbs(ref), "参考图应解析为绝对路径: %s", ref)
		}
	}
	assert.Contains(t, paths[0][0], "sheet_room", "相对模板自身目录解析")
	assert.True(t, strings.HasSuffix(filepath.ToSlash(paths[4][1]), "gen_fs_4.png"),
		"地毯参考用验收过的正俯视地毯 gen_fs_4")
	_, ok = r.SheetRefPaths("room_shell_B")
	assert.False(t, ok, "无图纸模板没有参考解析")
}

// TestTemplateRegistrySkipsBadSheets 图纸定义不合法的模板整目录拒收。
func TestTemplateRegistrySkipsBadSheets(t *testing.T) {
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
		err := validateTemplate(&tpl, sub)
		require.Error(t, err, "%s 应拒收", tc.name)
		t.Logf("%s rejected: %v", tc.name, err)
	}
}

func TestTemplateRegistryCache(t *testing.T) {
	r := testRegistry()
	require.Len(t, r.List(), 3)

	// 新增模板目录后，缓存仍然生效；Reload 后可见。
	newDir := filepath.Join("testdata", "templates", "hot_added")
	require.NoError(t, os.MkdirAll(newDir, 0o755))
	t.Cleanup(func() { _ = os.RemoveAll(newDir) })
	body := `{"id":"hot_added","name":"热加","previewUrl":"/p.png","projectDocBase":"/p.json",
		"faces":{"left":{"slots":2},"right":{"slots":2},"floor":{"slots":2}}}`
	require.NoError(t, os.WriteFile(filepath.Join(newDir, "template.json"), []byte(body), 0o644))
	// P1-6：projectDocBase 文件随模板一起注册（缺它/形状不合法则模板不上架）。
	// 编辑器 ProjectDoc 形状（七点在 scene.scene.geometry.points）。
	require.NoError(t, os.WriteFile(filepath.Join(newDir, "p.json"), []byte(`{
		"background": {"src": "/p.png", "x": 0, "y": 0, "w": 10, "h": 10},
		"scene": {"schemaVersion": 3, "scene": {"id": "sc_tpl_hot", "projectionMode": "perspective",
			"geometry": {"points": {
				"pInnerTop": {"x": 1, "y": 2}, "pInnerBottom": {"x": 1, "y": 2},
				"pOuterLeftTop": {"x": 1, "y": 2}, "pOuterLeftBottom": {"x": 1, "y": 2},
				"pOuterRightTop": {"x": 1, "y": 2}, "pOuterRightBottom": {"x": 1, "y": 2},
				"pNearCenter": {"x": 1, "y": 2}}},
			"items": [], "recycleBin": {"entries": []}}}}`), 0o644))

	assert.Len(t, r.List(), 3, "内存缓存生效（扫盘只发生在首调/Reload）")
	r.Reload()
	require.Len(t, r.List(), 4, "Reload 后新模板可见")
	base, ok := r.ProjectDocBaseRaw("hot_added")
	require.True(t, ok, "projectDocBase 原始字节应随模板缓存")
	assert.Contains(t, string(base), `"background"`)
	_, ok = r.ProjectDocBaseRaw("nope")
	assert.False(t, ok)
}

func TestTemplateRegistryMissingDir(t *testing.T) {
	// 运行时目录不存在是合法状态：空列表，不 panic（部署早期/模板未上架）。
	r := NewTemplateRegistry(filepath.Join("testdata", "definitely-missing"), nil)
	assert.Empty(t, r.List())
	_, ok := r.Get("room_shell_B")
	assert.False(t, ok)
}

func TestListTemplatesHandler(t *testing.T) {
	d := &Deps{Templates: testRegistry()}
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/templates", nil)
	d.listTemplates(w, req)
	require.Equal(t, 200, w.Code)

	var body struct {
		Templates []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			PreviewURL string `json:"previewUrl"`
			Faces      map[string]struct {
				Slots int `json:"slots"`
			} `json:"faces"`
		} `json:"templates"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Templates, 3)
	first := body.Templates[0]
	assert.Equal(t, "room_shell_B", first.ID)
	assert.Equal(t, 18, first.Faces["left"].Slots)
	assert.NotContains(t, w.Body.String(), "projectDocBase", "§6 输出 schema 只含 id/name/previewUrl/faces")
}

func TestListTemplatesNilRegistry(t *testing.T) {
	d := &Deps{}
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/templates", nil)
	d.listTemplates(w, req)
	require.Equal(t, 200, w.Code)
	assert.JSONEq(t, `{"templates":[]}`, w.Body.String())
}

func TestValidateTemplateRejectsDraft(t *testing.T) {
	// P1-7：status "draft" 拒收——room_shell_A（七点未补齐）不进
	// List/RegisterPaths/API，杜绝编辑器拿不完整模板建任务。
	err := validateTemplate(&Template{
		ID: "draft", Name: "n", Status: "draft", ProjectDocBase: "/x/project.json",
		Faces: map[string]TemplateFace{FaceLeft: {18}, FaceRight: {18}, FaceFloor: {18}},
	})
	require.ErrorContains(t, err, "draft")
}

func TestValidateTemplateRequiresProjectDocBase(t *testing.T) {
	// P1-6 姊妹约束：非 draft 但缺 projectDocBase 的模板同样拒收（编辑器
	// ProjectDoc 组装无输入，注册即带病上架）。
	err := validateTemplate(&Template{
		ID: "no_base", Name: "n",
		Faces: map[string]TemplateFace{FaceLeft: {18}, FaceRight: {18}, FaceFloor: {18}},
	})
	require.ErrorContains(t, err, "projectDocBase")
}

func TestTemplateRegistrySkipsDraftTemplate(t *testing.T) {
	// 扫盘口径：draft_room / no_base fixture 均不上架（警告 + 跳过）。
	r := testRegistry()
	ids := map[string]bool{}
	for _, tpl := range r.List() {
		ids[tpl.ID] = true
	}
	assert.False(t, ids["draft_room"], "draft 模板不注册")
	assert.False(t, ids["no_base"], "缺 projectDocBase 的模板不注册")
	assert.True(t, ids["room_shell_B"] && ids["small_room"], "合法模板仍在")
}
