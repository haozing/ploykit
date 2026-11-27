package assetpipe

import (
	"fmt"
	"image"
	"image/color"
	"math"
)

// A1 步：参数化白模（算法，零 AI）。
//
// 从已验证的 canvas 渲染器 shell-white-iso.html 移植，几何公式逐行一致：
// 全部关键点由 8 个参数线性外推，没有任何拟合。
//
//	① 4 点地板面（平行四边形）：内角 IB / 地左角 convL / 地右角 convR / 前尖 FA
//	② 地板面向下挤出 slabT → 地台（顶面 + 2 个可见侧面 + 前尖竖缝）
//	③ 两条后边向上挤出 wallH → 墙面；沿地面法向内量 wallT 得墙基条带，
//	   内缘升起为墙面、外缘升高为墙顶带、两端为墙端面
//
// 关键点是几何真源（E1 的 3D 机位按它对齐），由浮点公式保证确定性；
// 填充/描边的抗锯齿像素与 canvas 不逐像素相同（光栅化器不同），A1 只是
// A2 的垫图与几何基准，不作为最终素材。

// ShellParams 是白模的 8 个几何参数 + 3 个面颜色。零值取 DefaultShell。
type ShellParams struct {
	IBX, IBY   float64 // 内角屏幕坐标
	WL, WR     float64 // 左/右地面边的水平跨度
	K          float64 // 等距斜率（地面轴在屏幕上的斜率）
	WallH      float64 // 墙高（屏幕竖直）
	WallT      float64 // 墙板厚（沿地面法向）
	SlabT      float64 // 地台厚（屏幕竖直）
	ColorWallL color.NRGBA
	ColorWallR color.NRGBA
	ColorFloor color.NRGBA
}

// DefaultShell 是与 canvas 版一致的缺省参数（规划文档 §2.1）。
//
// k=0.53 → 正交相机仰角 asin(0.53)≈32°、方位 45°；E1 的 3D 渲染必须用这组
// 机位，物品才与房间同角。
func DefaultShell() ShellParams {
	return ShellParams{
		IBX: 568, IBY: 440, WL: 430, WR: 590, K: 0.53,
		WallH: 360, WallT: 18, SlabT: 30,
		ColorWallL: color.NRGBA{0x9d, 0xbb, 0xdf, 255},
		ColorWallR: color.NRGBA{0xe8, 0xb4, 0x89, 255},
		ColorFloor: color.NRGBA{0xb8, 0xcf, 0x9e, 255},
	}
}

// ShellCanvas 是白模画布尺寸（4:3）。
const (
	ShellWidth  = 1448
	ShellHeight = 1086
)

// Pt 是屏幕坐标点（浮点）。
type Pt struct{ X, Y float64 }

// ShellPoints 是白模的全部关键点。
type ShellPoints struct {
	IB, ConvL, ConvR, FA   Pt // 地板面四点
	ConvLb, ConvRb, FAb    Pt // 地台底面
	I, ConvLin, ConvRin    Pt // 墙基条带内缘（内脚线）
	IBu, ConvLu, ConvRu    Pt // 墙外缘顶
	Iu, ConvLinu, ConvRinu Pt // 墙内缘顶
}

func add(a, b Pt) Pt        { return Pt{a.X + b.X, a.Y + b.Y} }
func up(p Pt, h float64) Pt { return Pt{p.X, p.Y - h} }
func dn(p Pt, h float64) Pt { return Pt{p.X, p.Y + h} }

// BuildShellPoints 由参数外推全部关键点（与 canvas 版 buildPoints 同式）。
func BuildShellPoints(p ShellParams) ShellPoints {
	IB := Pt{p.IBX, p.IBY}
	eL := Pt{-p.WL, p.WL * p.K}
	eR := Pt{p.WR, p.WR * p.K}
	convL, convR := add(IB, eL), add(IB, eR)
	FA := add(convL, eR)

	offInR := Pt{p.WallT, p.WallT * p.K}
	offInL := Pt{-p.WallT, p.WallT * p.K}
	I := add(IB, add(offInR, offInL))
	convLin, convRin := add(convL, offInR), add(convR, offInL)

	return ShellPoints{
		IB: IB, ConvL: convL, ConvR: convR, FA: FA,
		ConvLb: dn(convL, p.SlabT), ConvRb: dn(convR, p.SlabT), FAb: dn(FA, p.SlabT),
		I: I, ConvLin: convLin, ConvRin: convRin,
		IBu: up(IB, p.WallH), ConvLu: up(convL, p.WallH), ConvRu: up(convR, p.WallH),
		Iu: up(I, p.WallH), ConvLinu: up(convLin, p.WallH), ConvRinu: up(convRin, p.WallH),
	}
}

// 线色（与 canvas 版一致）。
var (
	shellLine = color.NRGBA{126, 118, 113, 255}
	shellEdge = color.NRGBA{96, 90, 85, 255}
)

func shade(c color.NRGBA, f float64) color.NRGBA {
	cl := func(v uint8) uint8 {
		x := int(math.Round(float64(v) * f))
		if x < 0 {
			x = 0
		}
		if x > 255 {
			x = 255
		}
		return uint8(x)
	}
	return color.NRGBA{cl(c.R), cl(c.G), cl(c.B), 255}
}

// shellSS 是超采样倍数（canvas 版为 3）。
const shellSS = 3

// RenderShell 画出白模，返回 ShellWidth×ShellHeight 的不透明图。
//
// 在 shellSS 倍超采样画布上绘制后盒式缩小（与 canvas 版同一抗锯齿思路）。
// 所有点先放大到超采样坐标系，线宽同样放大。
func RenderShell(p ShellParams) *image.NRGBA {
	q := BuildShellPoints(p)
	hi := image.NewNRGBA(image.Rect(0, 0, ShellWidth*shellSS, ShellHeight*shellSS))

	// 点放大到超采样坐标系。
	type Q = ShellPoints
	var qs Q
	all := []struct {
		src *Pt
		dst *Pt
	}{
		{&q.IB, &qs.IB}, {&q.ConvL, &qs.ConvL}, {&q.ConvR, &qs.ConvR}, {&q.FA, &qs.FA},
		{&q.ConvLb, &qs.ConvLb}, {&q.ConvRb, &qs.ConvRb}, {&q.FAb, &qs.FAb},
		{&q.I, &qs.I}, {&q.ConvLin, &qs.ConvLin}, {&q.ConvRin, &qs.ConvRin},
		{&q.IBu, &qs.IBu}, {&q.ConvLu, &qs.ConvLu}, {&q.ConvRu, &qs.ConvRu},
		{&q.Iu, &qs.Iu}, {&q.ConvLinu, &qs.ConvLinu}, {&q.ConvRinu, &qs.ConvRinu},
	}
	for _, m := range all {
		*m.dst = Pt{m.src.X * shellSS, m.src.Y * shellSS}
	}

	cL, cR, cF := p.ColorWallL, p.ColorWallR, p.ColorFloor
	cLt, cRt := shade(cL, 1.08), shade(cR, 1.08)
	cLe, cRe := shade(cL, 0.82), shade(cR, 0.82)
	cFs, cFs2 := shade(cF, 0.88), shade(cF, 0.74)

	s := func(pts ...Pt) []Pt { return pts }
	fillPolySS(hi, s(qs.IB, qs.ConvL, qs.FA, qs.ConvR), cF)              // 地板顶面
	fillPolySS(hi, s(qs.I, qs.ConvLin, qs.ConvLinu, qs.Iu), cL)          // 左墙内侧面
	fillPolySS(hi, s(qs.I, qs.ConvRin, qs.ConvRinu, qs.Iu), cR)          // 右墙内侧面
	fillPolySS(hi, s(qs.ConvL, qs.ConvLin, qs.ConvLinu, qs.ConvLu), cLe) // 左墙端面
	fillPolySS(hi, s(qs.ConvR, qs.ConvRin, qs.ConvRinu, qs.ConvRu), cRe) // 右墙端面
	fillGradSS(hi, s(qs.ConvL, qs.FA, qs.FAb, qs.ConvLb), qs.ConvL, qs.ConvLb, cFs, cFs2)
	fillGradSS(hi, s(qs.FA, qs.ConvR, qs.ConvRb, qs.FAb), qs.ConvR, qs.ConvRb, cFs, cFs2)
	fillPolySS(hi, s(qs.Iu, qs.ConvLinu, qs.ConvLu, qs.IBu), cLt) // 左墙顶带
	fillPolySS(hi, s(qs.Iu, qs.ConvRinu, qs.ConvRu, qs.IBu), cRt) // 右墙顶带

	// 结构线：所有「面与面」的交界。线宽按屏幕单位给定，strokeSegSS 内部放大。
	line := func(a, b Pt, w float64) { strokeSegSS(hi, a, b, shellLine, w) }
	line(qs.I, qs.ConvLin, 2.2)
	line(qs.I, qs.ConvRin, 2.2)
	line(qs.I, qs.Iu, 2.4)
	line(qs.Iu, qs.ConvLinu, 2)
	line(qs.Iu, qs.ConvRinu, 2)
	line(qs.ConvLinu, qs.ConvLu, 2)
	line(qs.ConvRinu, qs.ConvRu, 2)
	line(qs.ConvLin, qs.ConvLinu, 2)
	line(qs.ConvRin, qs.ConvRinu, 2)
	line(qs.ConvL, qs.FA, 2.2)
	line(qs.FA, qs.ConvR, 2.2)
	line(qs.FA, qs.FAb, 2.2)
	// 外轮廓。
	strokePolySS(hi, s(qs.IBu, qs.ConvLu, qs.ConvL, qs.ConvLb, qs.FAb, qs.ConvRb, qs.ConvR, qs.ConvRu), shellEdge, 2.6)

	return downscale(hi, shellSS)
}

// downscale 把超采样图按 SS 倍缩小（盒式平均）。
func downscale(src *image.NRGBA, ss int) *image.NRGBA {
	w, h := src.Rect.Dx()/ss, src.Rect.Dy()/ss
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var r, g, b, a int
			for dy := 0; dy < ss; dy++ {
				for dx := 0; dx < ss; dx++ {
					i := src.PixOffset(x*ss+dx, y*ss+dy)
					r += int(src.Pix[i])
					g += int(src.Pix[i+1])
					b += int(src.Pix[i+2])
					a += int(src.Pix[i+3])
				}
			}
			n := ss * ss
			j := dst.PixOffset(x, y)
			dst.Pix[j] = uint8(r / n)
			dst.Pix[j+1] = uint8(g / n)
			dst.Pix[j+2] = uint8(b / n)
			dst.Pix[j+3] = uint8(a / n)
		}
	}
	return dst
}

// fillPolySS 填充多边形（扫描线，非零环绕不处理自交；本白模的面均为凸/简单多边形）。
func fillPolySS(dst *image.NRGBA, pts []Pt, c color.NRGBA) {
	fillGradSS(dst, pts, Pt{}, Pt{1, 0}, c, c)
}

// fillGradSS 填充多边形，颜色沿 (g0→g1) 从 c0 线性过渡到 c1；g0==g1 时纯色。
func fillGradSS(dst *image.NRGBA, pts []Pt, g0, g1 Pt, c0, c1 color.NRGBA) {
	if len(pts) < 3 {
		return
	}
	minY, maxY := pts[0].Y, pts[0].Y
	for _, p := range pts[1:] {
		if p.Y < minY {
			minY = p.Y
		}
		if p.Y > maxY {
			maxY = p.Y
		}
	}
	solid := g0 == g1
	gx, gy := g1.X-g0.X, g1.Y-g0.Y
	glen2 := gx*gx + gy*gy

	mix := func(x, y float64) color.NRGBA {
		if solid || glen2 == 0 {
			return c0
		}
		t := ((x-g0.X)*gx + (y-g0.Y)*gy) / glen2
		if t < 0 {
			t = 0
		}
		if t > 1 {
			t = 1
		}
		return color.NRGBA{
			uint8(float64(c0.R) + (float64(c1.R)-float64(c0.R))*t + 0.5),
			uint8(float64(c0.G) + (float64(c1.G)-float64(c0.G))*t + 0.5),
			uint8(float64(c0.B) + (float64(c1.B)-float64(c0.B))*t + 0.5), 255}
	}

	W, H := dst.Rect.Dx(), dst.Rect.Dy()
	y0, y1 := int(math.Floor(minY)), int(math.Ceil(maxY))
	if y0 < 0 {
		y0 = 0
	}
	if y1 > H {
		y1 = H
	}
	for y := y0; y < y1; y++ {
		yc := float64(y) + 0.5
		var xs []float64
		n := len(pts)
		for i := 0; i < n; i++ {
			a, b := pts[i], pts[(i+1)%n]
			if (a.Y <= yc && b.Y > yc) || (b.Y <= yc && a.Y > yc) {
				xs = append(xs, a.X+(yc-a.Y)*(b.X-a.X)/(b.Y-a.Y))
			}
		}
		if len(xs) < 2 {
			continue
		}
		// 排序交点，成对填充。
		for i := 1; i < len(xs); i++ {
			for j := i; j > 0 && xs[j] < xs[j-1]; j-- {
				xs[j], xs[j-1] = xs[j-1], xs[j]
			}
		}
		for k := 0; k+1 < len(xs); k += 2 {
			xa, xb := int(math.Ceil(xs[k]-0.5)), int(math.Floor(xs[k+1]-0.5))
			if xa < 0 {
				xa = 0
			}
			if xb > W-1 {
				xb = W - 1
			}
			for x := xa; x <= xb; x++ {
				i := dst.PixOffset(x, y)
				cc := mix(float64(x)+0.5, yc)
				dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = cc.R, cc.G, cc.B, 255
			}
		}
	}
}

// strokeSegSS 画粗线段（把线段当作细长矩形填充，宽度按屏幕单位 × SS）。
func strokeSegSS(dst *image.NRGBA, a, b Pt, c color.NRGBA, w float64) {
	// 点已在超采样坐标系中由调用方传入；线宽也按超采样放大。
	hw := w * shellSS / 2
	dx, dy := b.X-a.X, b.Y-a.Y
	L := math.Hypot(dx, dy)
	if L == 0 {
		return
	}
	nx, ny := -dy/L*hw, dx/L*hw
	fillPolySS(dst, []Pt{
		{a.X + nx, a.Y + ny}, {b.X + nx, b.Y + ny},
		{b.X - nx, b.Y - ny}, {a.X - nx, a.Y - ny},
	}, c)
}

// strokePolySS 逐边描粗线。
func strokePolySS(dst *image.NRGBA, pts []Pt, c color.NRGBA, w float64) {
	for i := range pts {
		strokeSegSS(dst, pts[i], pts[(i+1)%len(pts)], c, w)
	}
}

// String 返回关键点的紧凑表示（调试/断言用）。
func (q ShellPoints) String() string {
	return fmt.Sprintf("IB(%g,%g) convL(%g,%g) convR(%g,%g) FA(%g,%g)",
		q.IB.X, q.IB.Y, q.ConvL.X, q.ConvL.Y, q.ConvR.X, q.ConvR.Y, q.FA.X, q.FA.Y)
}
