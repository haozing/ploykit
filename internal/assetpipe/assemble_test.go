package assetpipe

import (
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// gTestTheme 是 G 步单测的最小主题。
func gTestTheme(dir string) error {
	return os.WriteFile(filepath.Join(dir, "theme.json"), []byte(
		`{"id":"candy_sweet_shop","name":"Candy Sweet Shop","status":"draft","subject":"candy","style":"storybook","shell_style":"pink","target_count":30}`), 0o644)
}

// gTestManifest 两件：1 墙面平面件（wall_left）+ 1 落地立体件（center）。
func gTestManifest(t *testing.T, dir string) {
	t.Helper()
	m := SceneManifest{Theme: "candy_sweet_shop", Items: []SceneItem{
		{ID: "lollipop_frame", Desc: "a framed wall art", Label: "Lollipop Picture", BBox: [4]int{152, 282, 63, 86}, IsFlat: true, Plane: "wall", Face: "wall_left", Action: ActionExtractFlat},
		// candy_counter 故意不写 Label → 验证回退 id。
		{ID: "candy_counter", Desc: "a long display counter", BBox: [4]int{640, 415, 250, 185}, Face: "center", Action: ActionExtract},
	}}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "b0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b0", "scene-manifest.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func gTestImages(t *testing.T, run *Run) {
	t.Helper()
	// 各源图用**不同纯色**填充：G 步要按内容区分来源（尤其 shell-1448 必须来自
	// A2 而非 A1），全黑夹具会让「抄错源」的 bug 测不出来。
	mk := func(step Step, name string, w, h int, c color.NRGBA) {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(img, img.Bounds(), &image.Uniform{c}, image.Point{}, draw.Src)
		if err := WritePNG(run.PathFor(step, name), img); err != nil {
			t.Fatal(err)
		}
	}
	// A2 风格壳 = 品红，A1 白模 = 青，A3 场景 = 黄。
	mk(StepA2, "shell-styled.png", 1152, 864, color.NRGBA{220, 40, 160, 255})
	mk(StepA3, "scene.png", 1152, 864, color.NRGBA{240, 220, 40, 255})
	mk(StepA1, "shell-white.png", 1448, 1086, color.NRGBA{40, 200, 220, 255})
	for _, id := range []string{"lollipop_frame", "candy_counter"} {
		img := image.NewNRGBA(image.Rect(0, 0, 60, 40))
		if err := WritePNG(run.PathFor(StepG, id+".png"), img); err != nil {
			t.Fatal(err)
		}
	}
}

// StepG 装配契约：face→图纸分组、piece-NN 命名、projectdoc 七点/资产形状、
// 伺服面 src 用 .webp（包装脚本转码后的名字）。
func TestStepGAssemblesPack(t *testing.T) {
	runDir := t.TempDir()
	run := NewRun(runDir)
	if err := gTestTheme(runDir); err != nil {
		t.Fatal(err)
	}
	gTestManifest(t, runDir)
	gTestImages(t, run)

	out := filepath.Join(t.TempDir(), "room_shell_candy")
	th, err := LoadTheme(filepath.Join(runDir, "theme.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := run.StepG(th, "room_shell_candy", out, "/templates/room_shell_candy", "draft"); err != nil {
		t.Fatal(err)
	}

	// project.template.json：两件资产、piece-NN 命名、webp src、decal/billboard 分流。
	doc, err := os.ReadFile(filepath.Join(out, "project.template.json"))
	if err != nil {
		t.Fatal(err)
	}
	var project struct {
		Background struct {
			Src  string    `json:"src"`
			Crop []float64 `json:"crop"`
			W, H float64
		} `json:"background"`
		Assets []struct {
			ID         string `json:"id"`
			Src        string `json:"src"`
			RenderMode string `json:"renderMode"`
			MountType  string `json:"mountType"`
			Wpx        int    `json:"wpx"`
			Label      string `json:"label"`
		} `json:"assets"`
		Scene struct {
			Scene struct {
				Canvas   struct{ X, Y float64 } `json:"canvas"`
				Geometry struct {
					Points map[string]struct{ X, Y float64 } `json:"points"`
				} `json:"geometry"`
			} `json:"scene"`
		} `json:"scene"`
	}
	if err := json.Unmarshal(doc, &project); err != nil {
		t.Fatal(err)
	}
	// 编辑器背景 src 指伺服面文件（.webp）——伺服面没有 .png。
	if project.Background.Src != "/templates/room_shell_candy/shell.webp" {
		t.Errorf("background.src = %q, want /templates/room_shell_candy/shell.webp", project.Background.Src)
	}
	if len(project.Assets) != 2 {
		t.Fatalf("资产数 = %d, want 2", len(project.Assets))
	}
	a0, a1 := project.Assets[0], project.Assets[1]
	if a0.ID != "piece-01" || a1.ID != "piece-02" {
		t.Fatalf("piece 命名错: %s, %s", a0.ID, a1.ID)
	}
	if a0.Src != "/templates/room_shell_candy/pack/piece-01.webp" {
		t.Fatalf("src 应回 .webp（伺服面约定）: %s", a0.Src)
	}
	if a0.RenderMode != "billboard" || a1.RenderMode != "billboard" {
		t.Fatalf("墙面平面件与落地件都应是 billboard（flat 件是 wall 平面，非 floor decal）: %s %s", a0.RenderMode, a1.RenderMode)
	}
	// wpx：StepG 给 Build 的是 A3 像素空间的 bbox 宽，Build 重标定只乘**一次**
	// k（= canvas 宽 / 裁切区宽）。大件 250 → round(250×k)。
	// （回归：StepG 若自己再乘一次会得到偏大 ~19%——双重缩放。）
	k := project.Scene.Scene.Canvas.X / project.Background.Crop[2]
	if want := int(math.Round(250 * k)); a1.Wpx != want {
		t.Fatalf("大件 wpx = %d, want %d（bbox 250 × k=%.4f，只缩放一次）", a1.Wpx, want, k)
	}
	// 小件下限：挂画 bbox 宽 63×k≈75 < minWpx(90) → 被托到下限。
	// 保住「小件比大件小」的层级（≈90 < 大件），又不至于小到点不中。
	//
	// 契约是「最终 wpx ≥ minWpx」而非「恰好等于」：下限在 A3 空间逆推（除 k
	// 后向上取整），Build 再乘 k 四舍五入——结果落在 [minWpx, minWpx+k) 区间。
	if a0.Wpx < minWpx || float64(a0.Wpx) >= minWpx+k {
		t.Fatalf("小件 wpx = %d, want 落在 [%d, %.1f)（bbox 63×k=%.0f 低于下限，被托底）",
			a0.Wpx, minWpx, minWpx+k, 63*k)
	}
	if a0.Wpx >= a1.Wpx {
		t.Errorf("托底后小件(%d) 不应 ≥ 大件(%d)——下限压扁了比例层级", a0.Wpx, a1.Wpx)
	}
	// label 是给人看的 UI 短名，不是 B0 给 AI 的描述（线上 13 套全是短名）；
	// 未起短名时回退 id。
	if a0.Label != "Lollipop Picture" {
		t.Errorf("label = %q, want 人工短名 \"Lollipop Picture\"（不能是 AI 描述）", a0.Label)
	}
	if a1.Label != "candy_counter" {
		t.Errorf("未写 label 应回退 id, got %q", a1.Label)
	}

	// 2× 壳图必须是 **A2 风格壳**的放大版（1448×1086），绝不能是 A1 白模。
	// 回归 2026-11-27 线上事故：shell-1448 装成 A1 白模，编辑器大屏与导出预览
	// 全部渲染成纯色房间（A1 是参数化白模：纯色面+描边）。
	// 夹具 A2=品红、A1=青，按像素颜色判定来源（全黑夹具测不出抄错源）。
	hi, err := LoadImage(filepath.Join(out, "shell-1448.png"))
	if err != nil {
		t.Fatalf("shell-1448.png 缺失: %v", err)
	}
	if got := hi.Rect.Size(); got.X != 1448 || got.Y != 1086 {
		t.Errorf("shell-1448 尺寸 = %v, want 1448×1086", got)
	}
	px := hi.NRGBAAt(hi.Rect.Dx()/2, hi.Rect.Dy()/2)
	// 品红（A2）≈ (220,40,160)；青（A1）≈ (40,200,220)。R 通道是最强区分位。
	if px.R < 150 {
		t.Errorf("shell-1448 中心色 = %v —— 来自 A1 白模（青）而非 A2 风格壳（品红）；"+
			"编辑器大屏与导出会渲染成纯色房间", px)
	}
	if px.G > 150 {
		t.Errorf("shell-1448 中心色 = %v —— 更像 A1 白模（含大量绿），来源可疑", px)
	}

	// 七点齐全且在画布内（1e-6 容差：Build 重标定乘法会有 960.0000000000001
	// 这类浮点尾差——farm 线上包的点同样是长小数，编辑器按面用不卡边界）。
	if len(project.Scene.Scene.Geometry.Points) != 7 {
		t.Fatalf("七点几何缺: %d", len(project.Scene.Scene.Geometry.Points))
	}
	const eps = 1e-3
	for name, p := range project.Scene.Scene.Geometry.Points {
		if p.X < -eps || p.X > project.Scene.Scene.Canvas.X+eps || p.Y < -eps || p.Y > project.Scene.Scene.Canvas.Y+eps {
			t.Errorf("点 %s 出画布: %v,%v", name, p.X, p.Y)
		}
	}

	// 裁切区 [x,y,w,h]：宽度应 ≈ 房间宽（1020×1152/1448=811.5）。
	if len(project.Background.Crop) != 4 {
		t.Fatalf("crop 应为 [x,y,w,h]")
	}
	if got := project.Background.Crop[2]; got < 800 || got > 830 {
		t.Errorf("crop 宽 = %v, want ≈811.5（房间宽 A2 缩放）", got)
	}
	// 裁切区上边界必须包住 **墙外缘顶 IBu**，不能只到七点的 pInnerTop（墙内缘顶）。
	// 回归 2026-11-27 用户报障「上方少了一个角」：只按七点裁把墙顶带交汇的尖角
	// 切掉 13.8px（A2 内容最上沿 y=65 vs 裁切起点 78.8）。
	// 夹具 A2 = 1152×864；IBu 在 1448 空间的 y=80 → 源图 y≈63.6；margin 6 →
	// 裁切上边界应 ≈57.6，明显高于内缘顶（y≈78.8）。
	sh := DefaultShell()
	sp := BuildShellPoints(sh)
	sy2 := 864.0 / float64(ShellHeight)
	innerTopY := round1(sp.Iu.Y * sy2)
	outerTopY := round1(sp.IBu.Y * sy2)
	if project.Background.Crop[1] > outerTopY {
		t.Errorf("crop 上边界 %v 高于不了墙外缘顶 %v —— 墙顶会被切掉（IBu 未入框）",
			project.Background.Crop[1], outerTopY)
	}
	if project.Background.Crop[1] >= innerTopY {
		t.Errorf("crop 上边界 %v ≥ 墙内缘顶 %v —— 说明只按七点裁切，墙顶带被切",
			project.Background.Crop[1], innerTopY)
	}

	// pack 产物：只有 piece-NN.png（包装脚本转 webp）。pack/ 里**不能有**别的
	// 文件——sync-templates 对 pack/ 递归全拷不看扩展名，13 套线上包的 pack/
	// 里只有 piece-NN.webp（曾把溯源 index.json 放进来，会发布到伺服面）。
	ents, err := os.ReadDir(filepath.Join(out, "pack"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if n := e.Name(); n != "piece-01.png" && n != "piece-02.png" {
			t.Errorf("pack/ 里有多余文件 %q（会被 sync 发布到伺服面）", n)
		}
	}
	// 溯源映射落 run 目录（不在产品树）。
	idxPath := run.PathFor(StepG, "pack-index.json")
	if _, err := os.Stat(idxPath); err != nil {
		t.Fatalf("run 的 g/pack-index.json 缺失: %v", err)
	}
	var idx struct {
		Pieces []struct {
			Piece string `json:"piece"`
			ID    string `json:"id"`
		} `json:"pieces"`
	}
	b, err := os.ReadFile(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &idx); err != nil {
		t.Fatal(err)
	}
	if len(idx.Pieces) != 2 || idx.Pieces[0].ID != "lollipop_frame" || idx.Pieces[1].ID != "candy_counter" {
		t.Errorf("index.json 映射错: %+v", idx.Pieces)
	}

	// template.json（Manifest DTO）：sheets 分组计数。
	dto, err := os.ReadFile(filepath.Join(out, "template.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Sheets []struct {
			ID    string `json:"id"`
			Count int    `json:"count"`
		} `json:"sheets"`
		Faces map[string]struct {
			Slots int `json:"slots"`
		} `json:"faces"`
	}
	if err := json.Unmarshal(dto, &m); err != nil {
		t.Fatal(err)
	}
	// 包 id = 产品包 id（不是管线内部主题 id candy_sweet_shop）；status 透传。
	if m.ID != "room_shell_candy" || m.Status != "draft" {
		t.Errorf("template.json id/status = %s/%s, want room_shell_candy/draft", m.ID, m.Status)
	}
	if len(m.Sheets) != 2 { // wall_left_decor + free_standing
		t.Fatalf("sheets = %d 组, want 2", len(m.Sheets))
	}
	if m.Sheets[0].ID != "wall_left_decor" || m.Sheets[0].Count != 1 {
		t.Errorf("sheet[0] = %s×%d, want wall_left_decor×1", m.Sheets[0].ID, m.Sheets[0].Count)
	}
	if m.Sheets[1].ID != "free_standing" || m.Sheets[1].Count != 1 {
		t.Errorf("sheet[1] = %s×%d, want free_standing×1", m.Sheets[1].ID, m.Sheets[1].Count)
	}
	// faces.slots 是兼容字段，线上 13 套一律 18（engine.DefaultSlots）——
	// 不能写主题目标件数（30 与实际件数对不上，也没有消费者）。
	if len(m.Faces) != 3 {
		t.Fatalf("faces = %d 面, want 3（left/right/floor）", len(m.Faces))
	}
	for face, f := range m.Faces {
		if f.Slots != 18 {
			t.Errorf("faces.%s.slots = %d, want 18（线上惯用值）", face, f.Slots)
		}
	}
}
