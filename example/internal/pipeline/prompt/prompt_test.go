package prompt

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------- 原文照搬校验（recipe.py:27-29 / orientation_prompts.py:42-55） ----------

func TestPromptTailVerbatim(t *testing.T) {
	want := "cozy hand-drawn storybook illustration style matching the reference image, " +
		"warm brown and cream palette, thick dark outlines, flat isometric 3/4 view from above " +
		"at 45 degrees, single object centered, no background, no shadow, no text"
	if PromptTail != want {
		t.Fatalf("PromptTail 与 recipe.py 原文不符:\n got %q\nwant %q", PromptTail, want)
	}
}

func TestOrientationDescVerbatim(t *testing.T) {
	want := map[string]string{
		"wall_left": "Viewed from the front-right, showing its right side face and top face, " +
			"with isometric 30 degree edge angles.",
		"wall_right": "Viewed from the front-left, showing its left side face and top face, " +
			"with isometric 30 degree edge angles.",
		"wall_back": "Viewed straight on from the front, its front face parallel to the picture " +
			"plane with vertical sides kept vertical, and the top face slightly " +
			"visible above.",
		"center": "Viewed in a balanced three-quarter isometric view from above, showing its " +
			"front face, one side face and the top face in equal measure, with " +
			"isometric 30 degree edge angles.",
		"flat_top": "Seen from directly above as a flat diamond shape lying flat on the ground, " +
			"its outline following the isometric 30 degree floor grid.",
	}
	if len(OrientationDesc) != len(want) {
		t.Fatalf("朝向数 = %d, want %d", len(OrientationDesc), len(want))
	}
	for k, v := range want {
		if OrientationDesc[k] != v {
			t.Errorf("ORIENTATION_DESC[%s] 与 orientation_prompts.py 原文不符:\n got %q\nwant %q", k, OrientationDesc[k], v)
		}
	}
}

// ---------- 单件 prompt ----------

func TestBuildSinglePrompt(t *testing.T) {
	got, err := BuildSinglePrompt("round wall clock", "center")
	if err != nil {
		t.Fatal(err)
	}
	want := "Create a single round wall clock sticker element, " +
		OrientationDesc["center"] + ", " + PromptTail + "."
	if got != want {
		t.Fatalf("BuildSinglePrompt:\n got %q\nwant %q", got, want)
	}
}

func TestBuildSinglePromptUnknownOrientation(t *testing.T) {
	if _, err := BuildSinglePrompt("x", "left_wall"); !errors.Is(err, ErrUnknownOrientation) {
		t.Fatalf("应 ErrUnknownOrientation: %v", err)
	}
}

// ---------- 宫格 prompt ----------

func TestBuildSheetPrompt(t *testing.T) {
	got, err := BuildSheetPrompt([]string{"round wall clock", "small potted fern", "woven basket", "desk lamp"}, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	// 结构断言。
	if !strings.HasPrefix(got, "Create a sticker sheet containing 4 separate objects, in this order: "+
		"round wall clock, small potted fern, woven basket, desk lamp. ") {
		t.Fatalf("头部/清单不符: %q", got)
	}
	if !strings.Contains(got, SheetTail) {
		t.Fatal("应含宫格尾巴")
	}
	if !strings.Contains(got, "Arrange the objects in a 2 by 2 grid reading left to right and top to bottom, "+
		"evenly spaced with generous clear space around every object, each object fully separated "+
		"from its neighbors and shown from the front, on a plain transparent background.") {
		t.Fatalf("排版指令不符: %q", got)
	}
	compareGolden(t, "sheet_prompt_2x2.txt", []byte(got))
}

// 负面词教训：宫格排版段只用正面措辞（orientation_prompts.py:9-11）。
// PROMPT_TAIL 的 "no background..." 属实测配方原文，不在此约束内。
func TestBuildSheetPromptPositiveWordingOnly(t *testing.T) {
	got, err := BuildSheetPrompt([]string{"a", "b"}, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	layout := got[strings.LastIndex(got, "Arrange the objects"):]
	for _, bad := range []string{"no ", "not ", "never", "without", "avoid", "don't", "do not"} {
		if strings.Contains(layout, bad) {
			t.Errorf("排版指令含负面词 %q: %q", bad, layout)
		}
	}
	// 正面措辞锚点。
	for _, good := range []string{"fully separated", "evenly spaced", "transparent background", "shown from the front"} {
		if !strings.Contains(layout, good) {
			t.Errorf("排版指令缺正面措辞 %q", good)
		}
	}
}

func TestBuildSheetPromptValidation(t *testing.T) {
	if _, err := BuildSheetPrompt(nil, 2, 2); err == nil {
		t.Fatal("空清单应报错")
	}
	if _, err := BuildSheetPrompt([]string{"a"}, 0, 1); err == nil {
		t.Fatal("行列 0 应报错")
	}
	if _, err := BuildSheetPrompt([]string{"a", "b", "c"}, 2, 1); err == nil {
		t.Fatal("宫格容不下件数应报错")
	}
	// cols*rows > n 允许（空位自然留白）。
	if _, err := BuildSheetPrompt([]string{"a", "b"}, 3, 2); err != nil {
		t.Fatalf("宫格大于件数应允许: %v", err)
	}
}

// ---------- 分类路由（recipe.py 移植） ----------

func TestRoute(t *testing.T) {
	for cls, want := range StrategyByClass {
		got, err := Route(cls)
		if err != nil || got != want {
			t.Fatalf("Route(%q) = %q, %v", cls, got, err)
		}
	}
	if _, err := Route("unknown"); !errors.Is(err, ErrUnknownClass) {
		t.Fatalf("应 ErrUnknownClass: %v", err)
	}
}

func TestBuildPrompt(t *testing.T) {
	// S1 默认路由 + slim_hanging 俯视强化。
	got, err := BuildPrompt("floor lamp", "slim_hanging", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, PromptTail) || !strings.Contains(got, TopViewBoost) {
		t.Fatalf("slim_hanging prompt = %q", got)
	}
	// S2 双图指令。
	got, err = BuildPrompt("cabinet", "solid_large", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, S2SilhouetteInstr) {
		t.Fatalf("S2 prompt = %q", got)
	}
	// flat + S2 显式组合 → 报错（recipe.py:62-64）。
	if _, err := BuildPrompt("rug", "flat", "S2", ""); err == nil {
		t.Fatal("flat+S2 应报错")
	}
	// 朝向注入。
	got, err = BuildPrompt("vase", "flat", "S1", "flat_top")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, OrientationDesc["flat_top"]) {
		t.Fatalf("朝向 prompt = %q", got)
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
		t.Fatalf("%s 与 golden 不一致；若为有意变更请 UPDATE_GOLDEN=1 重生成\n got %q\nwant %q", name, got, want)
	}
}

// 五朝向单件 prompt golden。
func TestBuildSinglePromptGolden(t *testing.T) {
	var b strings.Builder
	for _, ori := range OrientationClasses {
		p, err := BuildSinglePrompt("small wooden stool", ori)
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString("## " + ori + "\n" + p + "\n\n")
	}
	compareGolden(t, "single_prompts_five_orientations.txt", []byte(b.String()))
}
