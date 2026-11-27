package assetpipe

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

// ---- E2 拼图 ----

func solidItem(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	// 四周留 5px 透明，验证按 alpha 裁切。
	draw.Draw(img, image.Rect(5, 5, w-5, h-5), &image.Uniform{c}, image.Point{}, draw.Src)
	return img
}

// 六件等大 → 宫格尺寸 1536×1032（3×480 + 4×24），每件缩放到 ≤464。
func TestComposeSheetLayout(t *testing.T) {
	items := make([]*image.NRGBA, 6)
	for i := range items {
		items[i] = solidItem(600, 600, color.NRGBA{80, 60, 40, 255})
	}
	res, err := ComposeSheet(items, ComposeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Size.X != 1536 || res.Size.Y != 1032 {
		t.Fatalf("宫格尺寸 = %v, want (1536,1032)", res.Size)
	}
	for i, c := range res.Cells {
		if c.Rect.Dx() != 464 || c.Rect.Dy() != 464 {
			t.Fatalf("cell %d = %dx%d, want 464×464", i, c.Rect.Dx(), c.Rect.Dy())
		}
	}
	// 第一件应居中在首格：格起点 gap=24，件 464 → 偏移 24+8=32。
	if c := res.Cells[0]; c.Rect.Min != (image.Point{}) {
		t.Fatalf("cell 应从 (0,0) 起: %v", c.Rect)
	}
}

// 件数超容量应报错。
func TestComposeSheetOverflow(t *testing.T) {
	items := make([]*image.NRGBA, 7)
	for i := range items {
		items[i] = solidItem(10, 10, color.NRGBA{1, 1, 1, 255})
	}
	if _, err := ComposeSheet(items, ComposeOptions{}); err == nil {
		t.Fatal("7 件放进 3×2 应报错")
	}
}

// 细高件不被拉伸：按 alpha 裁后等比缩放，宽高比保持。
func TestComposeSheetKeepsAspectRatio(t *testing.T) {
	// 内容区 100×400（比例 1:4），放进 464 的格 → 116×464。
	items := []*image.NRGBA{solidItem(110, 410, color.NRGBA{80, 60, 40, 255})}
	res, err := ComposeSheet(items, ComposeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c := res.Cells[0]
	if c.Rect.Dy() < 463 || c.Rect.Dy() > 464 {
		t.Fatalf("高 = %d, want 464（允许浮点截断到 463，与 Python int() 同行为）", c.Rect.Dy())
	}
	ratio := float64(c.Rect.Dx()) / float64(c.Rect.Dy())
	if ratio < 0.24 || ratio > 0.26 {
		t.Fatalf("宽高比 = %.3f, want ≈0.25（细高件被拉伸）", ratio)
	}
}

// 宫格是白底不透明。
func TestComposeSheetWhiteOpaque(t *testing.T) {
	res, _ := ComposeSheet([]*image.NRGBA{solidItem(50, 50, color.NRGBA{1, 1, 1, 255})}, ComposeOptions{})
	c := res.Sheet.NRGBAAt(2, 2)
	if c.R != 255 || c.G != 255 || c.B != 255 || c.A != 255 {
		t.Fatalf("宫格角应为不透明白, got %v", c)
	}
}

// ---- F2 带蒙版切件 ----

// makeStyledCase 造一组「蒙版 + 风格化图」：风格化图里放一个与蒙版同形状、
// 同位置、缩放系数已知的色块。
func TestCutStyledPerfectAlignment(t *testing.T) {
	// 蒙版：100×100 的方块（件）。
	mask := solidItem(100, 100, color.NRGBA{0, 0, 0, 255})
	// 风格化图：3×2 宫格，首格放一个 80×80 的同色块（k = 100/80 = 1.25）。
	W, H := 1536, 1032
	styled := image.NewNRGBA(image.Rect(0, 0, W, H))
	draw.Draw(styled, styled.Bounds(), &image.Uniform{color.NRGBA{255, 255, 255, 255}}, image.Point{}, draw.Src)
	draw.Draw(styled, image.Rect(100, 100, 180, 180), &image.Uniform{color.NRGBA{200, 50, 50, 255}}, image.Point{}, draw.Src)

	items, err := CutStyled(styled, []*image.NRGBA{mask}, StyledOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m := items[0].Metrics
	if m.Coverage < 0.99 {
		t.Errorf("完全对齐时覆盖率应 ≈1, got %.3f", m.Coverage)
	}
	if m.Spill > 0.01 {
		t.Errorf("完全对齐时溢出应 ≈0, got %.3f", m.Spill)
	}
	if m.Holes > 0.01 {
		t.Errorf("完全对齐时漏底应 ≈0, got %.3f", m.Holes)
	}
	// 剪影必须等于蒙版（姿势锁）：输出尺寸 = 蒙版 bbox（90×90，不含 5px 透明边）。
	// 内部实心（alpha=255），边界 1px 羽化——2026-11-27 起 alpha 不再是硬二值
	//（与 C 步 cutout.CutSticker 的 erode=1/feather=1 同配方）。
	it := items[0].Image
	if it.Rect.Dx() != 90 || it.Rect.Dy() != 90 {
		t.Fatalf("输出尺寸 = %dx%d, want 90×90（蒙版 bbox）", it.Rect.Dx(), it.Rect.Dy())
	}
	for y := 4; y < 86; y++ {
		for x := 4; x < 86; x++ {
			if a := it.Pix[it.PixOffset(x, y)+3]; a != 255 {
				t.Fatalf("内部 alpha at (%d,%d) = %d, want 255（内部应实心）", x, y, a)
			}
		}
	}
	soft := 0
	for y := 0; y < 90; y++ {
		for x := 0; x < 90; x++ {
			if a := it.Pix[it.PixOffset(x, y)+3]; a > 0 && a < 255 {
				soft++
			}
		}
	}
	if soft == 0 {
		t.Error("边界没有半透明像素——alpha 仍是硬二值（应有 1px 羽化）")
	}
}

// 蒙版内最外圈是白纸（F1 只做表面重绘，物件画不到蒙版边界）→ 切完不能留白边。
//
// 2026-11-27 用户报障「这批物品裁边没有之前的干净」：线上 candy 12 件立体件
// 边缘 7–46% 的像素接近纯白（平面件走 C 步、有 erode+feather，白晕 0）。
// 根因两处：① 补洞把蒙版外的白纸当成已知像素，白色被掺回来；② 输出 alpha 是
// 硬二值、没有 erode/feather。本测试钉住修复后的行为。
func TestCutStyledRemovesWhiteFringe(t *testing.T) {
	mask := solidItem(100, 100, color.NRGBA{0, 0, 0, 255}) // 件 = 90×90（含 5px 透明边）
	W, H := 1536, 1032
	styled := image.NewNRGBA(image.Rect(0, 0, W, H))
	draw.Draw(styled, styled.Bounds(), &image.Uniform{color.NRGBA{255, 255, 255, 255}}, image.Point{}, draw.Src)
	// 复现真实 F1 输出的形态：AI 件最外约 2px 是与白纸混合的抗锯齿色（238 灰，
	// 与纯白色差 ≈35 > KeyDist 26 —— 不算背景也不算洞），里面才是本体色。
	// 这圈浅灰被 contain 缩放到蒙版尺寸后，就成了成品边缘的白晕。
	// 厚度按真实产物实测取 2px（实测白边深度：1px 708 / 2px 204 / ≥3px 可忽略）。
	draw.Draw(styled, image.Rect(118, 118, 202, 202), &image.Uniform{color.NRGBA{238, 238, 238, 255}}, image.Point{}, draw.Src)
	draw.Draw(styled, image.Rect(120, 120, 200, 200), &image.Uniform{color.NRGBA{120, 60, 30, 255}}, image.Point{}, draw.Src)

	items, err := CutStyled(styled, []*image.NRGBA{mask}, StyledOptions{})
	if err != nil {
		t.Fatal(err)
	}
	it := items[0].Image
	w, h := it.Rect.Dx(), it.Rect.Dy()

	// 口径：在「可见像素」（alpha ≥ 64）里统计接近纯白的占比。件本体是深棕
	// （120,60,30），近白像素只可能来自那圈抗锯齿环。修复前该比例与边缘白晕
	// 同量级（真实产物 7–46%）；修复后应趋近 0。
	vis, white := 0, 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := it.PixOffset(x, y)
			if it.Pix[i+3] < 64 {
				continue
			}
			vis++
			if it.Pix[i] >= 235 && it.Pix[i+1] >= 235 && it.Pix[i+2] >= 235 {
				white++
			}
		}
	}
	if vis == 0 {
		t.Fatal("没有可见像素——测试构造有问题")
	}
	if pct := float64(white) / float64(vis) * 100; pct > 2 {
		t.Errorf("可见像素里近白 %.1f%%（%d/%d），want ≤2%%——白边没被去掉", pct, white, vis)
	}
}

// AI 件比蒙版小且偏上 → 被底部中心对齐，覆盖率仍高（contain 缩放补上）。
func TestCutStyledScalesAndAligns(t *testing.T) {
	mask := solidItem(100, 100, color.NRGBA{0, 0, 0, 255})
	W, H := 1536, 1032
	styled := image.NewNRGBA(image.Rect(0, 0, W, H))
	draw.Draw(styled, styled.Bounds(), &image.Uniform{color.NRGBA{255, 255, 255, 255}}, image.Point{}, draw.Src)
	// 小块放在格子角落，不居中——验证底部中心对齐会把它拉回。
	draw.Draw(styled, image.Rect(10, 10, 50, 50), &image.Uniform{color.NRGBA{200, 50, 50, 255}}, image.Point{}, draw.Src)

	items, err := CutStyled(styled, []*image.NRGBA{mask}, StyledOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m := items[0].Metrics
	// 正确 k = 蒙版 bbox 90 / AI 40 = 2.25。
	if m.Scale < 2.24 || m.Scale > 2.26 {
		t.Errorf("k 应 ≈2.25（蒙版 bbox 90 / AI 40）, got %.2f", m.Scale)
	}
	if m.Coverage < 0.95 {
		t.Errorf("缩放对齐后覆盖率应 ≥0.95, got %.3f", m.Coverage)
	}
}

// 蒙版内有 AI 没画到的洞 → 漏底率上升，但补洞后被填上（不透明白斑）。
func TestCutStyledFillsHoles(t *testing.T) {
	mask := solidItem(100, 100, color.NRGBA{0, 0, 0, 255})
	W, H := 1536, 1032
	styled := image.NewNRGBA(image.Rect(0, 0, W, H))
	draw.Draw(styled, styled.Bounds(), &image.Uniform{color.NRGBA{255, 255, 255, 255}}, image.Point{}, draw.Src)
	// 红方块中间挖一块白（模拟 AI 漏画）。
	draw.Draw(styled, image.Rect(100, 100, 200, 200), &image.Uniform{color.NRGBA{200, 50, 50, 255}}, image.Point{}, draw.Src)
	draw.Draw(styled, image.Rect(140, 140, 160, 160), &image.Uniform{color.NRGBA{255, 255, 255, 255}}, image.Point{}, draw.Src)

	items, err := CutStyled(styled, []*image.NRGBA{mask}, StyledOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if items[0].Metrics.Holes < 0.02 {
		t.Errorf("应有漏底（AI 漏画了一块）, got %.3f", items[0].Metrics.Holes)
	}
	// 补洞后：蒙版内不应残留「接近背景色」的像素。
	it := items[0].Image
	bg := BackgroundColor(styled)
	for y := 5; y < 95; y++ {
		for x := 5; x < 95; x++ {
			c := it.NRGBAAt(x, y)
			if c.A == 255 && colorDist(c, bg) < KeyDist {
				t.Fatalf("补洞后 (%d,%d) 仍是背景色 %v", x, y, c)
			}
		}
	}
}

// 蒙版图四周带透明边时（例如 C 步切件带 4px pad），缩放与对齐必须按
// 蒙版 **bbox** 算，不能按蒙版图像尺寸算。
//
// 回归背景：移植时曾误用图像尺寸，E2 产物（已裁到内容）上两者相等所以
// 真实数据测试没暴露；C 步切件带 pad 时会把缩放系数和对齐位置都算错。
func TestCutStyledMaskWithTransparentMargin(t *testing.T) {
	const margin = 12
	// 件内容 90×90，外面包 margin 透明边 → 蒙版图像 114×114。
	padded := image.NewNRGBA(image.Rect(0, 0, 90+2*margin, 90+2*margin))
	draw.Draw(padded, image.Rect(margin, margin, margin+90, margin+90),
		&image.Uniform{color.NRGBA{0, 0, 0, 255}}, image.Point{}, draw.Src)

	// 风格化图：首格放 60×60 色块。
	styled := image.NewNRGBA(image.Rect(0, 0, 1536, 1032))
	draw.Draw(styled, styled.Bounds(), &image.Uniform{color.NRGBA{255, 255, 255, 255}}, image.Point{}, draw.Src)
	draw.Draw(styled, image.Rect(100, 100, 160, 160), &image.Uniform{color.NRGBA{200, 50, 50, 255}}, image.Point{}, draw.Src)

	items, err := CutStyled(styled, []*image.NRGBA{padded}, StyledOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m := items[0].Metrics
	// 正确 k = 蒙版 bbox 90 / AI 60 = 1.5；若误用图像尺寸 114/60 = 1.9。
	if m.Scale < 1.49 || m.Scale > 1.51 {
		t.Fatalf("k = %.3f, want 1.5（按蒙版 bbox 算；误用图像尺寸会得 1.9）", m.Scale)
	}
	if m.Coverage < 0.99 {
		t.Errorf("完全对齐时覆盖率应 ≈1, got %.3f", m.Coverage)
	}
	if m.Spill > 0.01 {
		t.Errorf("完全对齐时溢出应 ≈0, got %.3f（对齐位置算错）", m.Spill)
	}
	// 输出应裁到 bbox，不含透明边。
	if it := items[0].Image; it.Rect.Dx() != 90 || it.Rect.Dy() != 90 {
		t.Errorf("输出尺寸 = %dx%d, want 90×90", it.Rect.Dx(), it.Rect.Dy())
	}
}

// 空格应报错而不是产出空图。
func TestCutStyledEmptyCell(t *testing.T) {
	mask := solidItem(100, 100, color.NRGBA{0, 0, 0, 255})
	styled := image.NewNRGBA(image.Rect(0, 0, 1536, 1032))
	draw.Draw(styled, styled.Bounds(), &image.Uniform{color.NRGBA{255, 255, 255, 255}}, image.Point{}, draw.Src)
	if _, err := CutStyled(styled, []*image.NRGBA{mask}, StyledOptions{}); err == nil {
		t.Fatal("空格应报错")
	}
}

// ---- 用真实 F 段实测数据做回归（指标须落在 Python 实测的 ±0.005 内）----
//
// 数据：E2 蒙版 sheet-glb6-cell-{0..5}.png + F1 风格化图 sheet-glb6-styled.png。
// Python 实测（规划文档 §2.7）：
//
//	件     覆盖    溢出    漏底
//	0     0.990  0.008  0.99%
//	1     0.976  0.008  2.39%
//	2     0.973  0.033  2.55%
//	3     0.980  0.021  1.91%
//	4     0.985  0.019  1.46%
//	5     0.981  0.006  1.91%
func TestCutStyledRealFStepRegression(t *testing.T) {
	styled, err := LoadImage("../../tmp/pipeline-v2/renders/sheet-glb6-styled.png")
	if err != nil {
		t.Skipf("真实数据不可读，跳过: %v", err)
	}
	masks := make([]*image.NRGBA, 6)
	for i := range masks {
		masks[i], err = LoadImage("../../tmp/pipeline-v2/renders/sheet-glb6-cell-" + itoa(i) + ".png")
		if err != nil {
			t.Skipf("真实蒙版不可读，跳过: %v", err)
		}
	}
	want := [6][3]float64{
		{0.990, 0.008, 0.0099}, {0.976, 0.008, 0.0239}, {0.973, 0.033, 0.0255},
		{0.980, 0.021, 0.0191}, {0.985, 0.019, 0.0146}, {0.981, 0.006, 0.0191},
	}
	items, err := CutStyled(styled, masks, StyledOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for i, it := range items {
		m := it.Metrics
		if d := m.Coverage - want[i][0]; d < -0.002 || d > 0.002 {
			t.Errorf("item %d 覆盖 = %.3f, want %.3f ±0.002", i, m.Coverage, want[i][0])
		}
		if d := m.Spill - want[i][1]; d < -0.005 || d > 0.005 {
			t.Errorf("item %d 溢出 = %.3f, want %.3f ±0.005", i, m.Spill, want[i][1])
		}
		if d := m.Holes - want[i][2]; d < -0.005 || d > 0.005 {
			t.Errorf("item %d 漏底 = %.4f, want %.4f ±0.005", i, m.Holes, want[i][2])
		}
	}
}
