package projectdoc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testTemplate 七点模板（demo.json 同款形状）。
const testTemplate = `{
  "id": "room_shell_B",
  "background": {
    "src": "/templates/room_shell_B/shell.png",
    "x": 0, "y": 0, "w": 1280, "h": 720,
    "crop": [93.6, 24, 951.6, 805]
  },
  "points": {
    "pInnerTop":        {"x": 537.5,  "y": -8.6},
    "pInnerBottom":     {"x": 539.6,  "y": 238.3},
    "pOuterLeftTop":    {"x": 219.8,  "y": 161.0},
    "pOuterLeftBottom": {"x": 220.9,  "y": 475.5},
    "pOuterRightTop":   {"x": 1060.2, "y": 147.0},
    "pOuterRightBottom":{"x": 1060.2, "y": 445.4},
    "pNearCenter":      {"x": 703.9,  "y": 711.6}
  }
}`

// testManifest：2 墙件 ok + 1 地面件 ok（无 renderMode → face 映射 decal）+
// 1 missing（跳过）+ anchor 自定义。
const testManifest = `{
  "taskId": "01JTEST",
  "templateId": "room_shell_B",
  "status": "done",
  "stickers": [
    { "id": "left-01", "face": "left", "index": 1, "status": "ok",
      "wpx": 120, "anchor": [0.5, 1], "renderMode": "billboard",
      "file": "/uploads/gen/01JTEST/stickers/left-01.png",
      "thumb": "/uploads/gen/01JTEST/thumbs/left-01.png", "missingReason": null },
    { "id": "left-02", "face": "left", "index": 2, "status": "ok",
      "wpx": 80, "anchor": [0, 1],
      "file": "/uploads/gen/01JTEST/stickers/left-02.png" },
    { "id": "left-03", "face": "left", "index": 3, "status": "missing",
      "missingReason": "count_mismatch", "file": null },
    { "id": "floor-01", "face": "floor", "index": 1, "status": "ok",
      "wpx": 150,
      "file": "/uploads/gen/01JTEST/stickers/floor-01.png" }
  ],
  "errors": []
}`

func TestBuild(t *testing.T) {
	out, err := Build([]byte(testManifest), []byte(testTemplate))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	s := string(out)
	// 背景与 crop 透传。
	if !strings.Contains(s, `"src":"/templates/room_shell_B/shell.png"`) ||
		!strings.Contains(s, `"crop":[93.6,24,951.6,805]`) {
		t.Fatalf("background 不符: %s", s)
	}
	// 七点齐全（schemaVersion 4 + 透视 + 显式画布）。
	for _, p := range requiredPoints {
		if !strings.Contains(s, `"`+p+`"`) {
			t.Errorf("缺七点 %s", p)
		}
	}
	if !strings.Contains(s, `"schemaVersion":4`) || !strings.Contains(s, `"projectionMode":"perspective"`) ||
		!strings.Contains(s, `"canvas":{"x":960,"y":812}`) {
		t.Fatalf("scene 不符: %s", s)
	}
	// 画布重标定（2026-11-10）：背景重写为 960×812 满屏、七点/货架 wpx 同乘 k≈1.1279。
	if !strings.Contains(s, `"x":0,"y":0,"w":960,"h":812`) {
		t.Fatalf("background 应重标定为 960×812: %s", s)
	}
	if !strings.Contains(s, `"id":"sc_01JTEST"`) {
		t.Fatalf("scene.id 不符: %s", s)
	}
	// missing 件跳过：left-03 不出现。
	if strings.Contains(s, "left-03") {
		t.Fatal("missing 件不进货架")
	}
	// 墙面件 billboard（无 mountType——契约 billboard 不产）。
	if !strings.Contains(s, `"id":"left-01","wpx":135,"anchorX":0.5,"anchorY":1,`+
		`"src":"/uploads/gen/01JTEST/stickers/left-01.png","renderMode":"billboard"`) {
		t.Fatalf("left-01 资产不符: %s", s)
	}
	// anchor 0 是合法值（不能被 omitempty 吃掉）。
	if !strings.Contains(s, `"anchorX":0,"anchorY":1`) {
		t.Fatalf("left-02 anchor 不符: %s", s)
	}
	// 地面件 → decal + mountType floor + 缺省 UV 尺寸。
	if !strings.Contains(s, `"renderMode":"decal","mountType":"floor","w":0.3,"h":0.3`) {
		t.Fatalf("floor-01 应映射 decal: %s", s)
	}
	compareGolden(t, "project_doc.json", out)
}

// manifest 显式 renderMode/mountType/w/h 优先于 face 映射。
func TestBuildExplicitDecalFields(t *testing.T) {
	man := `{"taskId":"T","stickers":[
		{"id":"floor-01","face":"floor","status":"ok","file":"/f.png",
		 "renderMode":"decal","mountType":"any","w":0.26,"h":0.16}]}`
	out, err := Build([]byte(man), []byte(testTemplate))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `"renderMode":"decal","mountType":"any","w":0.26,"h":0.16`) {
		t.Fatalf("显式 decal 字段应透传: %s", s)
	}
	// wall_decor 富值收敛到 wall（manifest §6 示例用值）。
	man2 := `{"taskId":"T","stickers":[
		{"id":"left-01","face":"left","status":"ok","file":"/f.png",
		 "renderMode":"decal","mountType":"wall_decor"}]}`
	out2, err := Build([]byte(man2), []byte(testTemplate))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out2), `"mountType":"wall"`) {
		t.Fatalf("wall_decor 应收敛 wall: %s", out2)
	}
}

func TestBuildValidation(t *testing.T) {
	cases := []struct {
		name     string
		man, tpl string
		wantPath string
	}{
		{"缺点", testManifest, `{"background":{"src":"a","x":0,"y":0,"w":1,"h":1},
			"points":{"pInnerTop":{"x":1,"y":1}}}`, "template.points.pInnerBottom"},
		{"缺背景", testManifest, `{"points":{"pNearCenter":{"x":0,"y":0}}}`, "template.background"},
		{"背景空src", testManifest, `{"background":{"src":"","x":0,"y":0,"w":1,"h":1},"points":{
			"pInnerTop":{"x":0,"y":0},"pInnerBottom":{"x":0,"y":0},"pOuterLeftTop":{"x":0,"y":0},
			"pOuterLeftBottom":{"x":0,"y":0},"pOuterRightTop":{"x":0,"y":0},
			"pOuterRightBottom":{"x":0,"y":0},"pNearCenter":{"x":0,"y":0}}}`, "template.background.src"},
		{"ok件缺file", `{"taskId":"T","stickers":[{"id":"a","face":"left","status":"ok"}]}`,
			testTemplate, "manifest.stickers[0].file"},
		{"重复id", `{"taskId":"T","stickers":[
			{"id":"a","face":"left","status":"ok","file":"/1.png"},
			{"id":"a","face":"left","status":"ok","file":"/2.png"}]}`,
			testTemplate, "manifest.stickers[1].id"},
		{"非法face", `{"taskId":"T","stickers":[{"id":"a","face":"Left Wall","status":"ok","file":"/1.png"}]}`,
			testTemplate, "manifest.stickers[0].face"},
		{"坏JSON", `{`, testTemplate, "manifest"},
	}
	for _, tc := range cases {
		_, err := Build([]byte(tc.man), []byte(tc.tpl))
		if err == nil {
			t.Errorf("%s: 应报错", tc.name)
			continue
		}
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.wantPath) {
			t.Errorf("%s: err = %v（应含字段路径 %s）", tc.name, err, tc.wantPath)
		}
	}
}

// assets 空货架：全 missing manifest → 空 assets 数组（不是 null）。
func TestBuildEmptyShelf(t *testing.T) {
	man := `{"taskId":"T","stickers":[{"id":"a","face":"left","status":"missing"}]}`
	out, err := Build([]byte(man), []byte(testTemplate))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"assets":[]`) {
		t.Fatalf("空货架应为 []: %s", out)
	}
	// stickers 字段缺省 → 空货架。
	man2 := `{"taskId":"T"}`
	out2, err := Build([]byte(man2), []byte(testTemplate))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out2), `"assets":[]`) {
		t.Fatalf("无 stickers 应空货架: %s", out2)
	}
}

// ---------- golden ----------

var update = os.Getenv("UPDATE_GOLDEN") == "1"

func compareGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	if update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 golden（UPDATE_GOLDEN=1 生成）: %v", err)
	}
	if string(want) != string(got) {
		t.Fatalf("%s 与 golden 不一致；若为有意变更请 UPDATE_GOLDEN=1 重生成", name)
	}
}

// 产出对 demo.json 的 scene 七点结构同构性冒烟：老项目 ProjectDoc 能否被同样
// 形状消费（字段名逐一比对 demo.json）。
func TestSceneShapeMatchesDemo(t *testing.T) {
	// demo.json（apps/editor/public/projects/demo.json）的 scene 骨架字段序。
	out, err := Build([]byte(testManifest), []byte(testTemplate))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, frag := range []string{
		`"schemaVersion":4`,
		`"canvas":{"x":960,"y":812}`,
		`"projectionMode":"perspective"`,
		`"geometry":{"points":{`,
		`"items":[]`,
		`"recycleBin":{"entries":[]}`,
		`"pOuterLeftTop":{"x":6.0459576853019605,"y":181.59590864508897}`,
	} {
		if !strings.Contains(s, frag) {
			t.Errorf("scene 骨架缺片段 %s", frag)
		}
	}
}

// 图纸化契约（2026-11-11）：face=sheet.ID 的 manifest 条目合法；renderMode/
// mountType/w/h/label 显式值透传（引擎按 sheet.Class 映射）。
func TestBuildSheetModeManifest(t *testing.T) {
	man := `{"taskId":"T","stickers":[
		{"id":"wall_left_furniture-01","face":"wall_left_furniture","index":1,"status":"ok",
		 "wpx":120,"anchor":[0.5,1],"renderMode":"billboard","mountType":"wall_decor",
		 "file":"/api/v1/generations/T/stickers/wall_left_furniture-01.png"},
		{"id":"wall_decor-03","face":"wall_decor","index":3,"status":"ok",
		 "renderMode":"billboard","mountType":"wall_decor","label":"墙饰·round wall clock",
		 "file":"/api/v1/generations/T/stickers/wall_decor-03.png"},
		{"id":"rug_floor-06","face":"rug_floor","index":6,"status":"ok",
		 "renderMode":"decal","mountType":"floor","w":0.2884,"h":0.1442,
		 "file":"/api/v1/generations/T/stickers/rug_floor-06.png"},
		{"id":"rug_floor-02","face":"rug_floor","index":2,"status":"missing",
		 "missingReason":"count_mismatch"}]}`
	out, err := Build([]byte(man), []byte(testTemplate))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	s := string(out)
	// 30 件货架里的三类代表：billboard 无 mountType、decal 带 floor+w/h、label 透传。
	if !strings.Contains(s, `"id":"wall_left_furniture-01"`) ||
		!strings.Contains(s, `"renderMode":"billboard"`) {
		t.Fatalf("图纸 billboard 条目不符: %s", s)
	}
	if !strings.Contains(s, `"label":"墙饰·round wall clock"`) {
		t.Fatalf("wall_decor label 应透传: %s", s)
	}
	if !strings.Contains(s, `"renderMode":"decal","mountType":"floor","w":0.2884,"h":0.1442`) {
		t.Fatalf("rug_floor decal 字段应透传: %s", s)
	}
	if strings.Contains(s, "rug_floor-02") {
		t.Fatal("missing 件不进货架")
	}
}

// face 形状校验：图纸 ID（小写标识符+下划线）合法，其余仍大声失败。
func TestBuildSheetFaceValidation(t *testing.T) {
	ok := `{"taskId":"T","stickers":[{"id":"a","face":"free_standing","status":"ok","file":"/f.png","renderMode":"billboard"}]}`
	if _, err := Build([]byte(ok), []byte(testTemplate)); err != nil {
		t.Fatalf("图纸 ID face 应合法: %v", err)
	}
	bad := `{"taskId":"T","stickers":[{"id":"a","face":"Left Wall","status":"ok","file":"/f.png"}]}`
	if _, err := Build([]byte(bad), []byte(testTemplate)); err == nil {
		t.Fatal("非法 face 仍应报错")
	}
}
