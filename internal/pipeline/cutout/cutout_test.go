package cutout

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// fillRect 在 img 上画一个实心矩形（给 RGB 一点区分度，alpha 统一）。
func fillRect(img *image.NRGBA, r image.Rectangle, a uint8, c color.NRGBA) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: a})
		}
	}
}

func TestLabelComponents(t *testing.T) {
	// 16×10：两个独立矩形 + 一个 8 邻接对角连通的 L。
	bin := make([]bool, 16*10)
	w, h := 16, 10
	set := func(x, y int) { bin[y*w+x] = true }
	// 方块 A：(1,1)-(3,3)。
	for y := 1; y <= 3; y++ {
		for x := 1; x <= 3; x++ {
			set(x, y)
		}
	}
	// 方块 B：(6,1)-(8,3)。
	for y := 1; y <= 3; y++ {
		for x := 6; x <= 8; x++ {
			set(x, y)
		}
	}
	// 对角相连（8 邻接必须算同一域）：(11,1) 与 (12,2)。
	set(11, 1)
	set(12, 2)

	labels, comps := LabelComponents(bin, w, h)
	if len(comps) != 3 {
		t.Fatalf("组件数 = %d, want 3: %+v", len(comps), comps)
	}
	if comps[0].Area != 9 || comps[1].Area != 9 || comps[2].Area != 2 {
		t.Fatalf("面积 = %d,%d,%d", comps[0].Area, comps[1].Area, comps[2].Area)
	}
	if comps[0].Bounds != (image.Rect(1, 1, 4, 4)) {
		t.Fatalf("A bounds = %v", comps[0].Bounds)
	}
	if comps[2].Bounds != (image.Rect(11, 1, 13, 3)) {
		t.Fatalf("对角域 bounds = %v（8 邻接应连通）", comps[2].Bounds)
	}
	if labels[1*w+1] != 1 || labels[1*w+6] != 2 || labels[1*w+11] != 3 || labels[2*w+12] != 3 {
		t.Fatalf("标签: A=%d B=%d diag=%d,%d", labels[1*w+1], labels[1*w+6], labels[1*w+11], labels[2*w+12])
	}
	// 背景标签 0。
	if labels[0] != 0 {
		t.Fatal("背景应标 0")
	}
}

func TestFilterSpecksScale(t *testing.T) {
	comps := []Component{
		{ID: 1, Area: 5000, Bounds: image.Rect(0, 0, 50, 100)},
		{ID: 2, Area: 100, Bounds: image.Rect(60, 0, 70, 10)},
		{ID: 3, Area: 10, Bounds: image.Rect(80, 0, 83, 3)},
	}
	// 1024 图：阈值 64 → 保留 1、2（100>=64），丢 3。
	kept := FilterSpecks(comps, 1024, 1024)
	if len(kept) != 2 || kept[0].ID != 1 || kept[1].ID != 2 {
		t.Fatalf("1024: kept = %+v", kept)
	}
	// 2048 图：阈值等比 ×4 = 256 → 只留 1。
	kept = FilterSpecks(comps, 2048, 2048)
	if len(kept) != 1 || kept[0].ID != 1 {
		t.Fatalf("2048: kept = %+v", kept)
	}
}

func TestSortReadingOrder(t *testing.T) {
	comps := []Component{
		{ID: 1, Bounds: image.Rect(50, 40, 60, 50)},
		{ID: 2, Bounds: image.Rect(0, 0, 10, 10)},
		{ID: 3, Bounds: image.Rect(20, 0, 30, 10)},
	}
	SortReadingOrder(comps)
	if comps[0].ID != 2 || comps[1].ID != 3 || comps[2].ID != 1 {
		t.Fatalf("读序 = %d,%d,%d", comps[0].ID, comps[1].ID, comps[2].ID)
	}
}

// CutSticker：pad/erode/feather 行为。
func TestCutSticker(t *testing.T) {
	// 40×40 图，实心方块 (10,10)-(19,19)（10×10）。
	img := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	fillRect(img, image.Rect(10, 10, 20, 20), 254, color.NRGBA{R: 200, G: 100, B: 50})
	a := AlphaChannel(img)
	bin := Binarize(a, BinThreshold)
	labels, comps := LabelComponents(bin, 40, 40)
	if len(comps) != 1 {
		t.Fatal("应有 1 个组件")
	}
	cut := CutSticker(img, labels, comps[0], DefaultErode, DefaultFeather)
	// bbox 10 + 2*pad(4) = 18。
	if cut.Bounds().Dx() != 18 || cut.Bounds().Dy() != 18 {
		t.Fatalf("裁切尺寸 = %dx%d, want 18x18", cut.Bounds().Dx(), cut.Bounds().Dy())
	}
	// 四角：pad 区（原透明 + 腐蚀后仍空）→ alpha 0。
	if cut.NRGBAAt(0, 0).A != 0 {
		t.Fatal("角落应为透明")
	}
	// 中心：不透明 254。
	if got := cut.NRGBAAt(9, 9); got.A != 254 {
		t.Fatalf("中心 alpha = %d, want 254", got.A)
	}
	// 组件最外圈被 erode 1px：原 bbox 边缘 (10,10)→cut (4,4) 处应为 0 或弱羽化。
	if got := cut.NRGBAAt(4, 4); got.A >= 254 {
		t.Fatalf("bbox 边缘应被腐蚀/羽化, alpha=%d", got.A)
	}
	// 羽化过渡：腐蚀边内侧一圈应有 0 < a < 254。
	if got := cut.NRGBAAt(5, 9); got.A == 0 || got.A >= 254 {
		t.Fatalf("羽化带 alpha = %d（应半透明）", got.A)
	}
	// RGB 保留源色。
	if got := cut.NRGBAAt(9, 9); got.R != 200 || got.G != 100 || got.B != 50 {
		t.Fatalf("RGB = %+v", got)
	}
}

// 图界裁切：组件贴边时 pad 夹紧不出界。
func TestCutStickerClampAtEdges(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 20, 20))
	fillRect(img, image.Rect(0, 0, 10, 10), 254, color.NRGBA{R: 1, G: 2, B: 3})
	a := AlphaChannel(img)
	labels, comps := LabelComponents(Binarize(a, BinThreshold), 20, 20)
	cut := CutSticker(img, labels, comps[0], DefaultErode, DefaultFeather)
	if cut.Bounds().Dx() != 14 || cut.Bounds().Dy() != 14 {
		t.Fatalf("贴边裁切尺寸 = %dx%d, want 14x14（pad 夹紧）", cut.Bounds().Dx(), cut.Bounds().Dy())
	}
}

// CutSheet 件数校验：2 件图期望 3 → ErrCountMismatch + 2 件 salvage。
func TestCutSheetCountMismatch(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	fillRect(img, image.Rect(10, 10, 40, 40), 254, color.NRGBA{R: 1, G: 2, B: 3})
	fillRect(img, image.Rect(60, 10, 90, 40), 254, color.NRGBA{R: 4, G: 5, B: 6})
	cuts, err := CutSheet(img, 3)
	if !errors.Is(err, ErrCountMismatch) {
		t.Fatalf("应 ErrCountMismatch: %v", err)
	}
	var cm *CountMismatchError
	if !errors.As(err, &cm) || cm.Got != 2 || cm.Want != 3 {
		t.Fatalf("结构化错误 = %v", err)
	}
	// salvage 契约：件数不符仍返回已切出的合法件（上层按 missing 挽回）。
	if len(cuts) != 2 {
		t.Fatalf("salvage 应返回已切 2 件, got %d", len(cuts))
	}
	// 期望 2 → 正常。
	cuts, err = CutSheet(img, 2)
	if err != nil {
		t.Fatalf("CutSheet: %v", err)
	}
	if len(cuts) != 2 {
		t.Fatalf("cuts = %d", len(cuts))
	}
	// 读序：左先于右。
	if cuts[0].Comp.Bounds.Min.X > cuts[1].Comp.Bounds.Min.X {
		t.Fatal("读序应左→右")
	}
	// Wpx：40px bbox @100 图 → 40*1024/100=410 → 夹到 WpxMax=200。
	if cuts[0].Wpx != WpxMax {
		t.Fatalf("Wpx = %d, want %d", cuts[0].Wpx, WpxMax)
	}
}

// CutSheet speck 过滤：噪点不计件数。
func TestCutSheetIgnoresSpecks(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	fillRect(img, image.Rect(10, 10, 40, 40), 254, color.NRGBA{R: 1, G: 2, B: 3})
	fillRect(img, image.Rect(60, 10, 90, 40), 254, color.NRGBA{R: 4, G: 5, B: 6})
	// 2px 噪点。
	fillRect(img, image.Rect(95, 95, 97, 97), 254, color.NRGBA{R: 9, G: 9, B: 9})
	cuts, err := CutSheet(img, 2)
	if err != nil {
		t.Fatalf("噪点不应计件: %v", err)
	}
	if len(cuts) != 2 {
		t.Fatalf("cuts = %d", len(cuts))
	}
}

// CutSheet 254 上限怪癖：全件 alpha 254 经归一化 → 贴纸内部 255。
func TestCutSheetNormalizes254(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 60, 60))
	fillRect(img, image.Rect(5, 5, 25, 25), 254, color.NRGBA{R: 1, G: 2, B: 3})
	fillRect(img, image.Rect(35, 5, 55, 25), 254, color.NRGBA{R: 4, G: 5, B: 6})
	cuts, err := CutSheet(img, 2)
	if err != nil {
		t.Fatal(err)
	}
	maxA := 0
	for i := 3; i < len(cuts[0].Image.Pix); i += 4 {
		if int(cuts[0].Image.Pix[i]) > maxA {
			maxA = int(cuts[0].Image.Pix[i])
		}
	}
	if maxA != 255 {
		t.Fatalf("归一化后最大 alpha = %d, want 255", maxA)
	}
}

// 粘连：两个矩形相连成一个域 → 件数不符（粘连三道闸第一道），粘连域随
// 错误 salvage 返回（丢弃与否由上层面积异常闸决定）。
func TestCutSheetMergedBlobMismatch(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	fillRect(img, image.Rect(10, 10, 40, 40), 254, color.NRGBA{R: 1, G: 2, B: 3})
	fillRect(img, image.Rect(40, 10, 70, 40), 254, color.NRGBA{R: 4, G: 5, B: 6}) // 与左件相接
	cuts, err := CutSheet(img, 2)
	if !errors.Is(err, ErrCountMismatch) {
		t.Fatalf("粘连应判件数不符: %v", err)
	}
	if len(cuts) != 1 {
		t.Fatalf("粘连域应随错误 salvage 返回, got %d 件", len(cuts))
	}
}

func TestThumb(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 300, 100))
	th := Thumb(img, ThumbEdge)
	if th.Bounds().Dx() != 256 || th.Bounds().Dy() != 85 {
		t.Fatalf("thumb = %dx%d, want 256x85", th.Bounds().Dx(), th.Bounds().Dy())
	}
	// 已小于上限 → 原样。
	small := image.NewNRGBA(image.Rect(0, 0, 100, 50))
	if Thumb(small, ThumbEdge) != small {
		t.Fatal("小图应原样返回")
	}
	// 竖图。
	tall := image.NewNRGBA(image.Rect(0, 0, 100, 512))
	th = Thumb(tall, ThumbEdge)
	if th.Bounds().Dx() != 50 || th.Bounds().Dy() != 256 {
		t.Fatalf("竖 thumb = %dx%d", th.Bounds().Dx(), th.Bounds().Dy())
	}
}

func TestEstimateWpx(t *testing.T) {
	if got := EstimateWpx(image.Rect(0, 0, 300, 200), 1024, 1024); got != WpxMax {
		t.Fatalf("大件 wpx = %d", got)
	}
	if got := EstimateWpx(image.Rect(0, 0, 80, 60), 1024, 1024); got != 80 {
		t.Fatalf("小件 wpx = %d, want 80", got)
	}
	if got := EstimateWpx(image.Rect(0, 0, 4, 4), 1024, 1024); got != WpxMin {
		t.Fatalf("微小件 wpx = %d, want %d", got, WpxMin)
	}
}

// ToNRGBA：不透明 PNG（image.RGBA）转换。
func TestToNRGBA(t *testing.T) {
	opaque := image.NewRGBA(image.Rect(0, 0, 5, 5))
	n := ToNRGBA(opaque)
	if n.Bounds().Dx() != 5 {
		t.Fatal("尺寸保持")
	}
	// NRGBA 零拷贝透传。
	src := image.NewNRGBA(image.Rect(0, 0, 3, 3))
	if ToNRGBA(src) != src {
		t.Fatal("NRGBA 应透传")
	}
}

// ---------- golden ----------

var update = os.Getenv("UPDATE_GOLDEN") == "1"

func goldenPath(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join("testdata", "golden", name)
}

func compareGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := goldenPath(t, name)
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
	if !bytes.Equal(want, got) {
		t.Fatalf("%s 与 golden 不一致（%d vs %d 字节）；若为有意变更请 UPDATE_GOLDEN=1 重生成", name, len(got), len(want))
	}
}

// buildFixtureSheet 程序化宫格：2×2 宫格四件，尺寸各异 + 一个 speck 噪点。
func buildFixtureSheet() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	fillRect(img, image.Rect(8, 8, 56, 40), 254, color.NRGBA{R: 200, G: 100, B: 50})   // 左上宽件
	fillRect(img, image.Rect(76, 8, 120, 60), 254, color.NRGBA{R: 60, G: 120, B: 200}) // 右上高件
	fillRect(img, image.Rect(10, 70, 40, 120), 254, color.NRGBA{R: 90, G: 160, B: 90}) // 左下竖件
	fillRect(img, image.Rect(70, 76, 110, 110), 254, color.NRGBA{R: 180, G: 60, B: 160})
	fillRect(img, image.Rect(122, 122, 124, 124), 254, color.NRGBA{R: 0, G: 0, B: 0}) // speck
	return img
}

func TestCutSheetGoldenStickerAndThumb(t *testing.T) {
	cuts, err := CutSheet(buildFixtureSheet(), 4)
	if err != nil {
		t.Fatalf("CutSheet: %v", err)
	}
	if len(cuts) != 4 {
		t.Fatalf("cuts = %d, want 4", len(cuts))
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, cuts[0].Image); err != nil {
		t.Fatal(err)
	}
	compareGolden(t, "sticker_0.png", buf.Bytes())

	var tb bytes.Buffer
	if err := png.Encode(&tb, Thumb(cuts[0].Image, ThumbEdge)); err != nil {
		t.Fatal(err)
	}
	compareGolden(t, "sticker_0_thumb.png", tb.Bytes())

	// 读序与 wpx。
	wantWpx := []int{WpxMax, WpxMax, WpxMax, WpxMax} // 全部夹顶 200
	for i, c := range cuts {
		if c.Wpx != wantWpx[i] {
			t.Errorf("cuts[%d].Wpx = %d", i, c.Wpx)
		}
	}
	// golden 尺寸自检。
	if cuts[0].Image.Bounds().Dx() != 56 { // 48 bbox + 8 pad
		t.Fatalf("cuts[0] 尺寸 = %d", cuts[0].Image.Bounds().Dx())
	}
}

// 2048 等比 speck 阈值 fixture 的回归：阈值随分辨率平方缩放。
func TestCutSheetSpeckScaleRegression(t *testing.T) {
	// 2048 图：主件 400×400；一个 100px 噪点（在 1024 基准下会保留、2048 下应滤掉）。
	img := image.NewNRGBA(image.Rect(0, 0, 2048, 2048))
	fillRect(img, image.Rect(100, 100, 500, 500), 254, color.NRGBA{R: 1, G: 2, B: 3})
	fillRect(img, image.Rect(1500, 100, 1550, 102), 254, color.NRGBA{R: 1, G: 1, B: 1}) // 100px
	cuts, err := CutSheet(img, 1)
	if err != nil {
		t.Fatalf("2048 噪点应被等比滤掉: %v", err)
	}
	if len(cuts) != 1 {
		t.Fatalf("cuts = %d", len(cuts))
	}
}
