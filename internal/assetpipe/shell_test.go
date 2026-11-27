package assetpipe

import (
	"image/color"
	"math"
	"testing"
)

// ---- A1 白模：关键点公式 ----
//
// 期望值不是手算的，是从已验证的 canvas 渲染器 shell-white-iso.html 源码里
// 抽出 DEFAULTS 与 buildPoints 公式独立复算得到（规划文档 §9.1 同式）。

func closePt(a, b Pt) bool {
	return math.Abs(a.X-b.X) < 1e-9 && math.Abs(a.Y-b.Y) < 1e-9
}

func TestShellPointsFloor(t *testing.T) {
	q := BuildShellPoints(DefaultShell())
	// 地板面四点（平行四边形：FA = convL + convR − IB）。
	if !closePt(q.IB, Pt{568, 440}) {
		t.Errorf("IB = %v", q.IB)
	}
	if !closePt(q.ConvL, Pt{138, 667.9}) {
		t.Errorf("convL = %v", q.ConvL)
	}
	if !closePt(q.ConvR, Pt{1158, 752.7}) {
		t.Errorf("convR = %v", q.ConvR)
	}
	if !closePt(q.FA, Pt{728, 980.6}) {
		t.Errorf("FA = %v", q.FA)
	}
	// 平行四边形不变量。
	if fx, fy := q.ConvL.X+q.ConvR.X-q.IB.X, q.ConvL.Y+q.ConvR.Y-q.IB.Y; !closePt(q.FA, Pt{fx, fy}) {
		t.Errorf("FA ≠ convL + convR − IB: %v", q.FA)
	}
}

func TestShellPointsWalls(t *testing.T) {
	q := BuildShellPoints(DefaultShell())
	if !closePt(q.I, Pt{568, 459.08}) {
		t.Errorf("I（内墙角）= %v", q.I)
	}
	if !closePt(q.ConvLin, Pt{156, 677.44}) {
		t.Errorf("convLin = %v", q.ConvLin)
	}
	if !closePt(q.ConvRin, Pt{1140, 762.24}) {
		t.Errorf("convRin = %v", q.ConvRin)
	}
	// 竖向挤出：墙顶 = 墙脚上移 wallH（x 不变）。
	if q.Iu.X != q.I.X || q.Iu.Y != q.I.Y-360 {
		t.Errorf("Iu = %v, want I 上移 360", q.Iu)
	}
	if q.IBu.Y != q.IB.Y-360 || q.ConvLu.Y != q.ConvL.Y-360 {
		t.Errorf("墙外缘顶未正确上移: IBu=%v ConvLu=%v", q.IBu, q.ConvLu)
	}
	// 地台下移 slabT。
	if q.FAb.Y != q.FA.Y+30 || q.ConvLb.Y != q.ConvL.Y+30 {
		t.Errorf("地台底未正确下移 30: FAb=%v", q.FAb)
	}
}

// 地面轴斜率的绝对值必须等于 k：左地边 convL→IB 是右上（−k），右地边 IB→convR
// 是右下（+k）——两条地面轴对称倾斜，正是等距投影的形状。
// 这是 E1 三维机位对齐的根据（k=0.53 → asin(k)=32°）。
func TestShellFloorSlopeEqualsK(t *testing.T) {
	q := BuildShellPoints(DefaultShell())
	k := (q.IB.Y - q.ConvL.Y) / (q.IB.X - q.ConvL.X)
	if math.Abs(math.Abs(k)-0.53) > 1e-12 || k > 0 {
		t.Errorf("左地边斜率 = %.12f, want -0.53（右上）", k)
	}
	k2 := (q.ConvR.Y - q.IB.Y) / (q.ConvR.X - q.IB.X)
	if math.Abs(math.Abs(k2)-0.53) > 1e-12 || k2 < 0 {
		t.Errorf("右地边斜率 = %.12f, want +0.53（右下）", k2)
	}
}

// 参数变化应按预期传导（wallH=0 时墙顶与墙脚重合）。
func TestShellWallHeightZero(t *testing.T) {
	p := DefaultShell()
	p.WallH = 0
	q := BuildShellPoints(p)
	if q.Iu != q.I || q.IBu != q.IB {
		t.Errorf("wallH=0 时墙顶应与墙脚重合: Iu=%v I=%v", q.Iu, q.I)
	}
}

// ---- A1 渲染 ----

func TestRenderShellSize(t *testing.T) {
	img := RenderShell(DefaultShell())
	if img.Rect.Dx() != ShellWidth || img.Rect.Dy() != ShellHeight {
		t.Fatalf("尺寸 = %dx%d, want 1448×1086", img.Rect.Dx(), img.Rect.Dy())
	}
}

// 三个面的颜色必须精确等于参数色（面内取一点，避开线）。
func TestRenderShellFaceColors(t *testing.T) {
	p := DefaultShell()
	img := RenderShell(p)
	cases := []struct {
		name string
		x, y int
		want color.NRGBA
	}{
		{"左墙", 300, 400, p.ColorWallL},
		{"右墙", 900, 400, p.ColorWallR},
		{"地面", 728, 900, p.ColorFloor},
	}
	for _, c := range cases {
		got := img.NRGBAAt(c.x, c.y)
		if got != c.want {
			t.Errorf("%s (%d,%d) = %v, want %v", c.name, c.x, c.y, got, c.want)
		}
	}
}

// 背景必须透明（A1 是 i2i 垫图；不透明黑底会被当成画面内容）。
func TestRenderShellTransparentBackground(t *testing.T) {
	img := RenderShell(DefaultShell())
	for _, pt := range [][2]int{{2, 2}, {ShellWidth - 3, 2}, {2, ShellHeight - 3}, {ShellWidth - 3, ShellHeight - 3}} {
		if a := img.NRGBAAt(pt[0], pt[1]).A; a != 0 {
			t.Errorf("角 (%d,%d) alpha = %d, want 0", pt[0], pt[1], a)
		}
	}
}

// 内角 IB 处应落着结构线（线色），证明线画在了正确位置。
func TestRenderShellInnerCornerHasLine(t *testing.T) {
	img := RenderShell(DefaultShell())
	if got := img.NRGBAAt(568, 440); got.R != shellLine.R || got.G != shellLine.G || got.B != shellLine.B {
		t.Errorf("IB 处 = %v, want 线色 %v", got, shellLine)
	}
}

// 渲染是确定性的：同参数两次渲染逐像素相同。
func TestRenderShellDeterministic(t *testing.T) {
	a, b := RenderShell(DefaultShell()), RenderShell(DefaultShell())
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			t.Fatalf("两次渲染在第 %d 字节不同", i)
		}
	}
}
