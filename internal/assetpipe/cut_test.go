package assetpipe

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"testing"

	"myproduct/internal/pipeline/cutout"
)

// solidRect 画一个实心圆角感的矩形（纯色块）。
func solidRect(dst *image.NRGBA, r image.Rectangle, c color.NRGBA) {
	draw.Draw(dst, r, &image.Uniform{c}, image.Point{}, draw.Src)
}

// makeSheet6 生成一张 3×2 宫格测试图：bg 填满，6 个深色方块按格摆放。
// 每格 cell=100，间隔 20 → 图 340×240。
func makeSheet6(t *testing.T, bg color.NRGBA, fg color.NRGBA, transparentBG bool) *image.NRGBA {
	t.Helper()
	W, H := 340, 240
	img := image.NewNRGBA(image.Rect(0, 0, W, H))
	if !transparentBG {
		solidRect(img, image.Rect(0, 0, W, H), bg)
	}
	cell, gap := 100, 20
	for i := 0; i < 6; i++ {
		col, row := i%3, i/3
		x0 := gap + col*(cell+gap)
		y0 := gap + row*(cell+gap)
		solidRect(img, image.Rect(x0, y0, x0+cell, y0+cell), fg)
	}
	return img
}

// 白底图直接交给线上 CutSheet → 整张图是 1 个连通域（件数不符）。
// 这是 C 步必须先键控的直接原因。
func TestWhiteSheetFailsWithoutKeying(t *testing.T) {
	white := color.NRGBA{255, 255, 255, 255}
	dark := color.NRGBA{60, 40, 30, 255}
	img := makeSheet6(t, white, dark, false)
	if HasTransparency(img) {
		t.Fatal("白底图不应被判定为透明底")
	}
	_, err := cutout.CutSheet(img, 6)
	if !errors.Is(err, cutout.ErrCountMismatch) {
		t.Fatalf("白底图直接切应报件数不符，got err=%v", err)
	}
}

// 白底宫格经 C 步键控后应切出 6 件，且按阅读序排列。
func TestCutSheetWhiteBackground(t *testing.T) {
	white := color.NRGBA{255, 255, 255, 255}
	dark := color.NRGBA{60, 40, 30, 255}
	img := makeSheet6(t, white, dark, false)
	items, err := CutSheet(img, CutSheetOptions{Expected: 6})
	if err != nil {
		t.Fatalf("切件失败: %v", err)
	}
	if len(items) != 6 {
		t.Fatalf("件数 = %d, want 6", len(items))
	}
	// 阅读序：前三件在同一行且 x 递增，第四件换行。
	for i := 0; i < 3; i++ {
		if items[i].Bounds.Min.Y < gapDefault || items[i].Bounds.Min.Y > gapDefault+2 {
			t.Fatalf("item %d 不在首行: minY=%d", i, items[i].Bounds.Min.Y)
		}
	}
	if !(items[0].Bounds.Min.X < items[1].Bounds.Min.X && items[1].Bounds.Min.X < items[2].Bounds.Min.X) {
		t.Fatal("首行三件未按 x 递增")
	}
	if items[3].Bounds.Min.Y <= items[0].Bounds.Max.Y {
		t.Fatal("item 3 应在第二行")
	}
}

const gapDefault = 20

// 透明底宫格应跳过键控，直接切。
func TestCutSheetTransparentBackground(t *testing.T) {
	bg := color.NRGBA{0, 0, 0, 0}
	dark := color.NRGBA{60, 40, 30, 255}
	img := makeSheet6(t, bg, dark, true)
	if !HasTransparency(img) {
		t.Fatal("应判定为透明底")
	}
	items, err := CutSheet(img, CutSheetOptions{Expected: 6})
	if err != nil {
		t.Fatalf("切件失败: %v", err)
	}
	if len(items) != 6 {
		t.Fatalf("件数 = %d, want 6", len(items))
	}
}

// 非白背景（奶白）也应正确取四角中位色并键控。
func TestCutSheetCreamBackground(t *testing.T) {
	cream := color.NRGBA{250, 246, 236, 255}
	dark := color.NRGBA{40, 90, 60, 255}
	img := makeSheet6(t, cream, dark, false)
	if got := BackgroundColor(img); got.R != 250 || got.G != 246 || got.B != 236 {
		t.Fatalf("背景色 = %v, want 奶白", got)
	}
	items, err := CutSheet(img, CutSheetOptions{Expected: 6})
	if err != nil {
		t.Fatalf("切件失败: %v", err)
	}
	if len(items) != 6 {
		t.Fatalf("件数 = %d, want 6", len(items))
	}
}

// 件数不符：返回 CountMismatchError，且仍返回已切出的件（挽救契约）。
func TestCutSheetCountMismatch(t *testing.T) {
	white := color.NRGBA{255, 255, 255, 255}
	dark := color.NRGBA{60, 40, 30, 255}
	img := makeSheet6(t, white, dark, false)
	// 故意把两件粘在一起 → 变 5 个连通域。
	solidRect(img, image.Rect(118, 60, 142, 80), dark)
	items, err := CutSheet(img, CutSheetOptions{Expected: 6})
	if !errors.Is(err, cutout.ErrCountMismatch) {
		t.Fatalf("应报件数不符，got err=%v", err)
	}
	if len(items) != 5 {
		t.Fatalf("应返回 5 个已切出的件, got %d", len(items))
	}
}

// 奶白件在白底上：与背景同色的内部区域会被打洞，但连通域个数不受影响
// （洞不与外部背景连通）。这是已知风险 R3，行为在此固定下来。
func TestCutSheetCreamObjectHoles(t *testing.T) {
	white := color.NRGBA{255, 255, 255, 255}
	cream := color.NRGBA{252, 250, 242, 255} // 与白色距离 ≈ 13 < 26 → 被当背景
	dark := color.NRGBA{60, 40, 30, 255}
	img := makeSheet6(t, white, dark, false)
	// 在第一件中心挖一块奶白（模拟奶白件的浅色表面）。
	solidRect(img, image.Rect(50, 50, 90, 90), cream)
	items, err := CutSheet(img, CutSheetOptions{Expected: 6})
	if err != nil {
		t.Fatalf("件数不应受内部洞影响: %v", err)
	}
	if len(items) != 6 {
		t.Fatalf("件数 = %d, want 6", len(items))
	}
	// 洞中心的像素应为透明（打洞发生）。
	it := items[0]
	// it.Image 是裁切后的窗口，找到洞中心相对位置。
	cx := 70 - it.Bounds.Min.X
	cy := 70 - it.Bounds.Min.Y
	if cx < 0 || cy < 0 || cx >= it.Image.Rect.Dx() || cy >= it.Image.Rect.Dy() {
		t.Fatalf("洞中心不在裁切窗口内")
	}
	a := it.Image.Pix[it.Image.PixOffset(cx, cy)+3]
	if a != 0 {
		t.Fatalf("奶白内部应被打洞(alpha=0), got %d", a)
	}
}

// 落盘：按序号命名，文件可读回。
func TestWriteCutItems(t *testing.T) {
	white := color.NRGBA{255, 255, 255, 255}
	dark := color.NRGBA{60, 40, 30, 255}
	img := makeSheet6(t, white, dark, false)
	items, err := CutSheet(img, CutSheetOptions{Expected: 6})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	paths, err := WriteCutItems(items, dir, "c")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 6 {
		t.Fatalf("落盘 %d 个, want 6", len(paths))
	}
	for i, p := range paths {
		want := filepath.Join(dir, "c-"+itoa(i)+".png")
		if p != want {
			t.Errorf("path[%d] = %s, want %s", i, p, want)
		}
		if _, err := os.Stat(p); err != nil {
			t.Errorf("文件不存在: %s", p)
		}
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}

// ---- 碎片过滤（真实数据发现的问题）----
//
// 用真实的 F 实测宫格图：一张干净的六件宫格，线上 CutSheet 切出 7 件——
// 第 7 件是机甲上断开的细小部件（最大件的 0.18%）。

// realSheetPath 指向仓库内已验证的六件宫格（F 段实测产物）。
const realSheetPath = "../../tmp/pipeline-v2/renders/sheet-glb6.png"

func loadRealSheet(t *testing.T) *image.NRGBA {
	t.Helper()
	img, err := LoadImage(realSheetPath)
	if err != nil {
		t.Skipf("真实宫格图不可读，跳过: %v", err)
	}
	return img
}

// 不开碎片过滤 → 切出 7 件（复现问题）。
func TestRealSheetFragmentReproduced(t *testing.T) {
	items, err := CutSheet(loadRealSheet(t), CutSheetOptions{Expected: 6, FragmentRatio: -1})
	if !errors.Is(err, cutout.ErrCountMismatch) {
		t.Fatalf("不过滤时应报件数不符（复现 7 件），got %d 件 err=%v", len(items), err)
	}
	if len(items) != 7 {
		t.Fatalf("不过滤时应为 7 件, got %d", len(items))
	}
}

// 开碎片过滤（缺省阈值）→ 正确切出 6 件。
func TestRealSheetFragmentFiltered(t *testing.T) {
	items, err := CutSheet(loadRealSheet(t), CutSheetOptions{Expected: 6, FragmentRatio: DefaultFragmentRatio})
	if err != nil {
		t.Fatalf("过滤后应切出 6 件: %v (got %d)", err, len(items))
	}
	if len(items) != 6 {
		t.Fatalf("件数 = %d, want 6", len(items))
	}
	// 六件都应是实质大小（没有残留碎片）。
	for i, it := range items {
		if it.Bounds.Dx() < 100 || it.Bounds.Dy() < 100 {
			t.Errorf("item %d 尺寸异常 %v，疑似残留碎片", i, it.Bounds)
		}
	}
	// 阅读序：前 3 件首行，后 3 件次行。
	for i := 0; i < 3; i++ {
		if items[i].Bounds.Min.Y > 100 {
			t.Errorf("item %d 应在首行: %v", i, items[i].Bounds)
		}
	}
	for i := 3; i < 6; i++ {
		if items[i].Bounds.Min.Y < 500 {
			t.Errorf("item %d 应在次行: %v", i, items[i].Bounds)
		}
	}
}

// 边界：大件 + 真小件同张时，小件面积超过阈值不能被误删。
// 造一张 1 大 5 小的图：大件 300×300，小件 50×50（面积是大件的 2.8% > 1%）。
func TestFragmentFilterKeepsSmallRealItems(t *testing.T) {
	white := color.NRGBA{255, 255, 255, 255}
	dark := color.NRGBA{60, 40, 30, 255}
	img := image.NewNRGBA(image.Rect(0, 0, 340, 380))
	solidRect(img, image.Rect(0, 0, 340, 380), white)
	solidRect(img, image.Rect(10, 10, 310, 310), dark) // 大件 300×300
	for i := 0; i < 5; i++ {                           // 五个小件在大件下方一行，彼此不接触
		x0 := 12 + i*64
		solidRect(img, image.Rect(x0, 320, x0+50, 370), dark)
	}
	items, err := CutSheet(img, CutSheetOptions{Expected: 6, FragmentRatio: DefaultFragmentRatio})
	if err != nil {
		t.Fatalf("真小件不应被误删: %v (got %d 件)", err, len(items))
	}
	if len(items) != 6 {
		t.Fatalf("件数 = %d, want 6", len(items))
	}
}

// 零值 FragmentRatio 必须等于安全缺省（否则调用方忘传就退回到 7 件的错误行为）。
func TestZeroFragmentRatioMeansDefault(t *testing.T) {
	items, err := CutSheet(loadRealSheet(t), CutSheetOptions{Expected: 6})
	if err != nil || len(items) != 6 {
		t.Fatalf("零值应等于缺省阈值 → 6 件, got %d err=%v", len(items), err)
	}
}

// 反向边界：碎片阈值确实会删掉「最大件 < 1%」的连通域。
func TestFragmentFilterRemovesTinySpeck(t *testing.T) {
	white := color.NRGBA{255, 255, 255, 255}
	dark := color.NRGBA{60, 40, 30, 255}
	img := image.NewNRGBA(image.Rect(0, 0, 340, 240))
	solidRect(img, image.Rect(0, 0, 340, 240), white)
	solidRect(img, image.Rect(20, 20, 320, 220), dark)   // 一件大件
	solidRect(img, image.Rect(330, 230, 338, 238), dark) // 游离碎片 8×8
	items, err := CutSheet(img, CutSheetOptions{Expected: 1, FragmentRatio: DefaultFragmentRatio})
	if err != nil {
		t.Fatalf("碎片应被剔除、件数为 1: %v (got %d)", err, len(items))
	}
	if len(items) != 1 {
		t.Fatalf("件数 = %d, want 1", len(items))
	}
}

// CellOrder 必须按几何格位映射，不能信阅读序。回归背景（2026-11-26 candy run）：
// sheet-03 顶排三件 Min.Y 相近（边桌 41 / 挂画 56 / 木桶 67），SortReadingOrder
// 把边桌排到最前，按「阅读序=清单序」命名导致 3 对互换、2 个立体件漏掉 3D 生成。
func TestCellOrderYtieMapsByGridCell(t *testing.T) {
	// 3×2 格，格 100px。顶排：格 1 画得最高（y=10），格 0 最矮（y=20）——
	// 阅读序变 [格1, 格2, 格0, …]。
	// items 按**阅读序**排：格 1（y=10）最先，格 2（y=15）次之，格 0（y=20）第三。
	items := []CutItem{
		{Bounds: image.Rect(130, 10, 180, 90)},   // 格 1
		{Bounds: image.Rect(230, 15, 280, 55)},   // 格 2
		{Bounds: image.Rect(30, 20, 80, 60)},     // 格 0
		{Bounds: image.Rect(30, 120, 80, 180)},   // 格 3
		{Bounds: image.Rect(130, 120, 180, 180)}, // 格 4
		{Bounds: image.Rect(230, 120, 280, 180)}, // 格 5
	}
	got := CellOrder(items, 3, 2, 300, 200)
	want := []int{1, 2, 0, 3, 4, 5}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("CellOrder[%d] = %d, want %d（完整结果 %v）", i, got[i], want[i], got)
		}
	}
}

// 正常对齐的宫格：阅读序 = 格位序，映射应为恒等。
func TestCellOrderIdentityOnAlignedGrid(t *testing.T) {
	items := make([]CutItem, 6)
	for i := range items {
		col, row := i%3, i/3
		items[i] = CutItem{Bounds: image.Rect(20+col*100, 20+row*100, 80+col*100, 80+row*100)}
	}
	got := CellOrder(items, 3, 2, 320, 220)
	for i := range got {
		if got[i] != i {
			t.Fatalf("CellOrder[%d] = %d, want %d（恒等映射）", i, got[i], i)
		}
	}
}
