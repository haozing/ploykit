package sticker

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"myproduct/internal/pipeline"
)

// ---- P1-6：ProjectDoc 组装契约测试 ----
//
// 编辑器（apps/editor/src/project.ts normalizeProject）是 ProjectDoc 的消费
// 契约：background 必填五项（src/x/y/w/h 有限数）+ scene 存在（深层七点由
// loadScene 校验，这里按组装契约一并断言）+ assets 逐条校验（id 非空唯一、
// 禁 aspectPx、renderMode 枚举、decal 必带 w/h、mountType 枚举）。
// 真实现（pipeline.ProjectDocService）与 fake（FakeProjectDocBuilder）产出都
// 必须可过同一套规则——契约不因 fake/真实现而分叉。

// validateProjectDocNormalize 是 project.ts normalizeProject 校验规则的 Go 侧
// 移植（结构性损坏大声失败），另加 scene 七点齐全断言（组装契约承诺）。
func validateProjectDocNormalize(t *testing.T, doc []byte) {
	t.Helper()
	var d map[string]any
	require.NoError(t, json.Unmarshal(doc, &d), "ProjectDoc 应为合法 JSON")

	// --- background：五项必填 ---
	bg, ok := d["background"].(map[string]any)
	require.True(t, ok, "background 缺失（需 { src, x, y, w, h } 对象）")
	src, _ := bg["src"].(string)
	require.NotEmpty(t, src, "background.src 应为非空 string")
	for _, k := range []string{"x", "y", "w", "h"} {
		v, ok := bg[k].(float64)
		require.True(t, ok, "background.%s 应为有限数", k)
		require.False(t, math.IsNaN(v) || math.IsInf(v, 0), "background.%s 应为有限数", k)
	}

	// --- scene：存在 + 七点齐全 + 空 items/recycleBin ---
	scene, ok := d["scene"].(map[string]any)
	require.True(t, ok, "scene 缺失（引擎 Scene JSON，由 loadScene 深校验）")
	assert.Equal(t, float64(4), scene["schemaVersion"], "Scene JSON v4（画布重标定时代）")
	inner, ok := scene["scene"].(map[string]any)
	require.True(t, ok, "scene.scene 缺失")
	// 每文档画布（2026-11-10）：显式画布尺寸必在（编辑器 normalizeProject 幂等键）
	canvas, okC := inner["canvas"].(map[string]any)
	require.True(t, okC, "scene.scene.canvas 缺失（显式画布尺寸）")
	cx, _ := canvas["x"].(float64)
	cy, _ := canvas["y"].(float64)
	require.True(t, cx > 0 && cy > 0, "scene.scene.canvas 应为 {x,y} 正数")
	geo, ok := inner["geometry"].(map[string]any)
	require.True(t, ok, "scene.scene.geometry 缺失")
	pts, ok := geo["points"].(map[string]any)
	require.True(t, ok, "scene 七点缺失")
	for _, name := range []string{
		"pInnerTop", "pInnerBottom",
		"pOuterLeftTop", "pOuterLeftBottom",
		"pOuterRightTop", "pOuterRightBottom",
		"pNearCenter",
	} {
		p, ok := pts[name].(map[string]any)
		require.True(t, ok, "scene 七点 %s 缺失", name)
		_, okX := p["x"].(float64)
		_, okY := p["y"].(float64)
		require.True(t, okX && okY, "scene 七点 %s 应为 {x,y} 有限数", name)
	}
	assert.Equal(t, []any{}, inner["items"], "scene.items 应为空数组")
	assert.NotNil(t, inner["recycleBin"], "scene.recycleBin 应存在")

	// --- assets：逐条校验（normalizeProject 规则）---
	rawAssets, present := d["assets"]
	if !present {
		return
	}
	assets, ok := rawAssets.([]any)
	require.True(t, ok, "assets 给出时应为数组")
	seen := map[string]bool{}
	for i, a := range assets {
		path := fmt.Sprintf("assets[%d]", i)
		m, ok := a.(map[string]any)
		require.True(t, ok, "%s 条目应为对象", path)
		id, _ := m["id"].(string)
		require.NotEmpty(t, id, "%s.id 应为非空 string", path)
		require.False(t, seen[id], "%s.id 重复：'%s'", path, id)
		seen[id] = true
		_, hasAspect := m["aspectPx"]
		require.False(t, hasAspect, "%s.aspectPx 契约不许填（宽高比由 trimSprite 实测）", path)
		rm, _ := m["renderMode"].(string)
		if rm == "" {
			rm = "billboard"
		}
		require.Contains(t, []string{"billboard", "decal"}, rm, "%s.renderMode 非法", path)
		if rm == "decal" {
			for _, k := range []string{"w", "h"} {
				v, ok := m[k].(float64)
				require.True(t, ok, "%s.%s（decal 必填）应为有限数", path, k)
				require.False(t, math.IsNaN(v) || math.IsInf(v, 0), "%s.%s 应为有限数", path, k)
			}
		}
		if mt, hasMt := m["mountType"]; hasMt {
			require.Contains(t, []string{"wall", "floor", "any"}, mt, "%s.mountType 非法", path)
		}
		asrc, _ := m["src"].(string)
		require.NotEmpty(t, asrc, "%s.src 应有贴图 URL（组装器总是给出）", path)
	}
}

// runEngineForDoc 跑一个真引擎产出真 manifest（54 槽全 ok 的契约形状）。
func runEngineForDoc(t *testing.T) RunOutcome {
	t.Helper()
	out, _ := runEngine(t, &fakeGen{}, &fakeCut{}, testInput())
	require.NotNil(t, out.Manifest)
	return out
}

func TestProjectDocRealBuildPassesNormalizeContract(t *testing.T) {
	// 真 BuildProjectDoc（pipeline/projectdoc）+ 真 project.template.json
	// （assets/templates/room_shell_B 的 projectDocBase）→ 按 project.ts
	// normalizeProject 规则可过（P1-6 修正点：ProjectDocBuilder 的第二输入是
	// projectDocBase，不是 template.json）。
	r := newFileSource("../../assets/templates")
	base, ok := r.ProjectDocRaw("room_shell_B")
	require.True(t, ok, "真模板 room_shell_B 应有 projectDocBase 文件")
	assert.Contains(t, string(base), `"pInnerTop"`, "projectDocBase 应是壳图+七点几何形状")
	_, ok = r.Get("room_shell_A")
	assert.True(t, ok, "真模板 room_shell_A 已补齐七点并上架（published），应注册")
	draftSkip := testRegistry()
	_, ok = draftSkip.Get("draft_room")
	assert.False(t, ok, "draft 模板不注册（P1-7，fixture 口径）")

	out := runEngineForDoc(t)
	doc, err := pipeline.ProjectDocService{}.BuildProjectDoc(out.Manifest, base)
	require.NoError(t, err)
	validateProjectDocNormalize(t, doc)

	// 壳图与七点来自 project.template.json（而非 template.json）。
	var head struct {
		Background struct {
			Src string  `json:"src"`
			W   float64 `json:"w"`
			H   float64 `json:"h"`
		} `json:"background"`
		Assets []struct {
			ID         string  `json:"id"`
			RenderMode string  `json:"renderMode"`
			Src        string  `json:"src"`
			AnchorX    float64 `json:"anchorX"`
			AnchorY    float64 `json:"anchorY"`
		} `json:"assets"`
	}
	require.NoError(t, json.Unmarshal(doc, &head))
	// 2026-11-11 WebP 化：模板壳构建期转 .webp（ffmpeg q80，-87.9%），断言跟随真实数据
	assert.Equal(t, "/templates/room_shell_B/shell.webp", head.Background.Src)
	assert.Equal(t, 960.0, head.Background.W) // 画布重标定：宽恒 960 满屏
	assert.Len(t, head.Assets, 54)
	for _, a := range head.Assets {
		assert.NotEmpty(t, a.Src, "asset %s 应带贴纸 URL", a.ID)
	}
}

func TestProjectDocRealBuildRejectsBrokenInputs(t *testing.T) {
	// templateJSON 不是 projectDocBase 形状（如误传 template.json——P1-6 修复
	// 前的行为）→ 大声失败，绝不产出坏文档进编辑器。
	out := runEngineForDoc(t)
	_, err := pipeline.ProjectDocService{}.BuildProjectDoc(out.Manifest, []byte(`{"id":"room_shell_B","faces":{}}`))
	require.Error(t, err, "template.json 形状缺 background/points，应被拒收")
}

func TestFakeProjectDocPassesNormalizeContract(t *testing.T) {
	// fake 契约化（P1-6）：占位实现产出同样符合编辑器契约的真形状。
	out := runEngineForDoc(t)
	doc, err := (FakeProjectDocBuilder{}).BuildProjectDoc(out.Manifest, nil)
	require.NoError(t, err)
	validateProjectDocNormalize(t, doc)
}

// runEngineForDocSheets 跑图纸模式引擎产出 30 件 manifest（5 张图纸 × 6 件）。
func runEngineForDocSheets(t *testing.T) (RunOutcome, []byte) {
	t.Helper()
	in := sheetTestInput(t)
	base, ok := testRegistry().ProjectDocRaw(in.Template.ID)
	require.True(t, ok, "sheet_room fixture 应有 projectDocBase")
	out, _ := runEngine(t, &fakeGen{}, &fakeCut{}, in)
	require.NotNil(t, out.Manifest)
	return out, base
}

func TestProjectDocSheetModePassesNormalizeContract(t *testing.T) {
	// 图纸化契约（2026-11-11）：30 件 ProjectDoc 过 normalizeProject 规则；
	// decal 条目（rug_floor）带 mountType=floor + UV w/h；wall_decor 资产带
	// 「墙饰·」label；billboard 不产 mountType。
	out, base := runEngineForDocSheets(t)
	doc, err := pipeline.ProjectDocService{}.BuildProjectDoc(out.Manifest, base)
	require.NoError(t, err)
	validateProjectDocNormalize(t, doc)

	var head struct {
		Assets []struct {
			ID         string   `json:"id"`
			RenderMode string   `json:"renderMode"`
			MountType  string   `json:"mountType,omitempty"`
			W          *float64 `json:"w,omitempty"`
			H          *float64 `json:"h,omitempty"`
			Label      string   `json:"label,omitempty"`
			Src        string   `json:"src"`
		} `json:"assets"`
	}
	require.NoError(t, json.Unmarshal(doc, &head))
	require.Len(t, head.Assets, 30, "5 张图纸 × 6 件 = 30 资产")

	in := sheetTestInput(t)
	for i, sp := range in.Template.Sheets {
		for idx := 1; idx <= 6; idx++ {
			a := head.Assets[i*6+idx-1]
			assert.Equal(t, fmt.Sprintf("%s-%02d", sp.ID, idx), a.ID)
			assert.NotEmpty(t, a.Src, "asset %s 应带贴纸 URL", a.ID)
			switch sp.Class {
			case SheetClassRugFloor:
				assert.Equal(t, "decal", a.RenderMode, "%s 应为 decal", a.ID)
				assert.Equal(t, "floor", a.MountType, "%s decal 必带 mountType", a.ID)
				require.NotNil(t, a.W, "%s decal 必带 w", a.ID)
				require.NotNil(t, a.H, "%s decal 必带 h", a.ID)
				assert.Greater(t, *a.W, 0.0)
				assert.Greater(t, *a.H, 0.0)
			case SheetClassWallDecor:
				assert.Equal(t, "billboard", a.RenderMode)
				assert.Empty(t, a.MountType, "billboard 不产 mountType")
				// docs/10 v2：label = 物品名（无「墙饰·」前缀），projectdoc 透传。
				assert.Equal(t, sp.Items[idx-1], a.Label, "%s label 应为物品名", a.ID)
			default:
				assert.Equal(t, "billboard", a.RenderMode)
				assert.Empty(t, a.MountType)
				assert.Empty(t, a.Label)
			}
		}
	}
}

func TestFakeProjectDocSheetModePassesNormalizeContract(t *testing.T) {
	// fake 与真实现同口径（契约不分叉）：图纸模式 manifest 同样过 normalize。
	out, _ := runEngineForDocSheets(t)
	doc, err := (FakeProjectDocBuilder{}).BuildProjectDoc(out.Manifest, nil)
	require.NoError(t, err)
	validateProjectDocNormalize(t, doc)
	var head struct {
		Assets []struct {
			ID         string  `json:"id"`
			RenderMode string  `json:"renderMode"`
			MountType  string  `json:"mountType"`
			W          float64 `json:"w"`
			H          float64 `json:"h"`
			Label      string  `json:"label"`
		} `json:"assets"`
	}
	require.NoError(t, json.Unmarshal(doc, &head))
	require.Len(t, head.Assets, 30)
	for _, a := range head.Assets {
		if strings.HasPrefix(a.ID, "rug_floor-") {
			assert.Equal(t, "decal", a.RenderMode, "%s fake 应为 decal", a.ID)
			assert.Equal(t, "floor", a.MountType)
			assert.Greater(t, a.W, 0.0)
			assert.Greater(t, a.H, 0.0)
		}
	}
}
