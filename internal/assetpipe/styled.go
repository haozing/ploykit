package assetpipe

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"

	xdraw "golang.org/x/image/draw"

	"myproduct/internal/pipeline/cutout"
)

// F2 步：带蒙版切件。把 F1 风格化后的宫格按 E2 的每件蒙版切回透明 PNG，
// 并给出三指标。
//
// 从已验证的 Python 工装 f2-sheet-cut.py 移植（F 段实测的算法来源）：
//  1. 风格化图背景色 = 四角中位色；色彩距离 < KeyDist 判背景；
//  2. 按网格取该格内的非背景内容 → AI 件的 bbox；
//  3. contain 等比缩放 + **底部中心对齐**到蒙版 bbox（物件都「站着」；
//     bbox 拉伸会把细高件拉变形）；
//  4. 用蒙版裁切；蒙版内的背景像素 → 最近邻扩散填充（补洞）；
//  5. 指标：覆盖率 / 溢出率 / 漏底率。
//
// 验收线（规划文档 §4 F）：覆盖 ≥0.95、溢出 ≤0.05、漏底 ≤5%（填充后浅底不可见）。

// StyledMetrics 是单件的三指标。
type StyledMetrics struct {
	Coverage float64 // AI∩蒙版 / 蒙版：蒙版被 AI 内容填了多少
	Spill    float64 // AI\蒙版 / AI：AI 内容溢出蒙版的比例
	Holes    float64 // 漏底率（填充前）：蒙版内是背景色的比例
	Scale    float64 // contain 缩放系数 k
}

// StyledItem 是 F2 切出的一件。
type StyledItem struct {
	Index   int
	Image   *image.NRGBA // 已裁到蒙版尺寸的透明 PNG
	Metrics StyledMetrics
}

// StyledOptions 是 F2 参数。
type StyledOptions struct {
	Cols, Rows int // 宫格行列（须与 E2 一致）
	// FillIters 是补洞的扩散迭代上限（Python 版 80）。0 = 缺省 80。
	FillIters int
}

// CutStyled 把风格化宫格 styled 按蒙版 masks（E2 的 Cells，阅读序）切件。
// styled 与 masks 数量应一致；某格无内容时该件返回 nil 并在 err 中报告。
func CutStyled(styled *image.NRGBA, masks []*image.NRGBA, opt StyledOptions) ([]StyledItem, error) {
	if opt.Cols <= 0 {
		opt.Cols = 3
	}
	if opt.Rows <= 0 {
		opt.Rows = 2
	}
	if opt.FillIters <= 0 {
		opt.FillIters = 80
	}
	if len(masks) > opt.Cols*opt.Rows {
		return nil, fmt.Errorf("assetpipe: 蒙版数 %d 超过宫格容量 %d", len(masks), opt.Cols*opt.Rows)
	}

	src := cutout.ToNRGBA(styled)
	W, H := src.Rect.Dx(), src.Rect.Dy()
	bg := BackgroundColor(src)
	isBG := func(x, y int) bool {
		c := pixelNRGBA(src, x, y)
		return colorDist(c, bg) < KeyDist
	}

	items := make([]StyledItem, len(masks))
	for i, maskImg := range masks {
		mw0, mh0 := maskImg.Rect.Dx(), maskImg.Rect.Dy()
		// 蒙版 alpha：>20 视为件（与 Python 版 alpha>20 一致）。
		maskFull := make([]bool, mw0*mh0)
		for y := 0; y < mh0; y++ {
			for x := 0; x < mw0; x++ {
				if maskImg.Pix[maskImg.PixOffset(x, y)+3] > 20 {
					maskFull[y*mw0+x] = true
				}
			}
		}
		// 蒙版 bbox（alpha>20 区域的外接矩形）——缩放与对齐都以【bbox 尺寸】
		// 为准，不是蒙版图像尺寸。Python 版 mask = alpha[ys.min():ys.max()+1, ...]
		// 同义。E2 产物已裁到内容，二者相等；但 C 步切件带 pad 时图像比 bbox 大，
		// 用图像尺寸会把 k 和对齐位置都算错。
		bx0, by0, bx1, by1 := mw0, mh0, -1, -1
		for y := 0; y < mh0; y++ {
			for x := 0; x < mw0; x++ {
				if maskFull[y*mw0+x] {
					if x < bx0 {
						bx0 = x
					}
					if x > bx1 {
						bx1 = x
					}
					if y < by0 {
						by0 = y
					}
					if y > by1 {
						by1 = y
					}
				}
			}
		}
		if bx1 < 0 {
			return nil, fmt.Errorf("assetpipe: 蒙版 %d 为空", i)
		}
		mw, mh := bx1-bx0+1, by1-by0+1
		mask := make([]bool, mw*mh)
		cnt := 0
		for y := 0; y < mh; y++ {
			for x := 0; x < mw; x++ {
				if maskFull[(y+by0)*mw0+(x+bx0)] {
					mask[y*mw+x] = true
					cnt++
				}
			}
		}

		// 该格的搜索区域（等比网格）。
		cw, ch := float64(W)/float64(opt.Cols), float64(H)/float64(opt.Rows)
		col, row := i%opt.Cols, i/opt.Cols
		cx0, cy0 := int(float64(col)*cw), int(float64(row)*ch)
		cx1, cy1 := int(float64(col+1)*cw), int(float64(row+1)*ch)
		// AI 件 bbox：格内非背景像素。
		ax0, ay0, ax1, ay1 := cx1, cy1, -1, -1
		for y := cy0; y < cy1; y++ {
			for x := cx0; x < cx1; x++ {
				if !isBG(x, y) {
					if x < ax0 {
						ax0 = x
					}
					if x > ax1 {
						ax1 = x
					}
					if y < ay0 {
						ay0 = y
					}
					if y > ay1 {
						ay1 = y
					}
				}
			}
		}
		if ax1 < 0 {
			return nil, fmt.Errorf("assetpipe: 第 %d 格无内容", i)
		}
		aw, ah := ax1-ax0+1, ay1-ay0+1

		// contain 缩放 + 底部中心对齐。k 与 Python 版同式。
		k := math.Min(float64(mw)/float64(aw), float64(mh)/float64(ah))
		nw, nh := max(1, int(float64(aw)*k)), max(1, int(float64(ah)*k))

		// 先裁出 AI 件区域并高质量缩放到 (nw,nh)，**再在缩放后的图上**判背景
		//（与 Python 版 crop().resize(LANCZOS) 的顺序一致：边缘抗锯齿像素的
		// 归类取决于缩放后的颜色，而不是源图最近邻）。
		region := image.NewNRGBA(image.Rect(0, 0, aw, ah))
		draw.Draw(region, region.Bounds(), src, image.Pt(ax0, ay0), draw.Src)
		scaled := image.NewNRGBA(image.Rect(0, 0, nw, nh))
		xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), region, region.Bounds(), xdraw.Src, nil)

		ai := make([]bool, nw*nh)
		for y := 0; y < nh; y++ {
			for x := 0; x < nw; x++ {
				ai[y*nw+x] = colorDist(pixelNRGBA(scaled, x, y), bg) >= KeyDist
			}
		}

		ox, oy := (mw-nw)/2, mh-nh
		place := make([]bool, mw*mh)
		canvas := image.NewNRGBA(image.Rect(0, 0, mw, mh))
		for y := 0; y < nh; y++ {
			for x := 0; x < nw; x++ {
				px, py := ox+x, oy+y
				if px < 0 || py < 0 || px >= mw || py >= mh {
					continue
				}
				place[py*mw+px] = ai[y*nw+x]
				si := scaled.PixOffset(x, y)
				di := canvas.PixOffset(px, py)
				canvas.Pix[di] = scaled.Pix[si]
				canvas.Pix[di+1] = scaled.Pix[si+1]
				canvas.Pix[di+2] = scaled.Pix[si+2]
				canvas.Pix[di+3] = 255
			}
		}
		cov := float64(countTrue(placeAnd(place, mask))) / float64(cnt)
		spill := float64(countTrue(placeAnd(place, not(mask)))) / math.Max(1, float64(countTrue(place)))

		// 漏底：蒙版内是背景色的像素（含 AI 件没盖到的位置）。
		hole := make([]bool, mw*mh)
		holes := 0
		for i := range mask {
			if !mask[i] {
				continue
			}
			x, y := i%mw, i/mw
			c := pixelNRGBA(canvas, x, y)
			if canvas.Pix[canvas.PixOffset(x, y)+3] == 0 || colorDist(c, bg) < KeyDist {
				hole[i] = true
				holes++
			}
		}
		holePct := float64(holes) / float64(cnt)

		// 最近邻扩散填充补洞。
		fillHoles(canvas, mask, hole, opt.FillIters)

		// 用蒙版裁切：蒙版外 alpha=0（剪影 = E2 蒙版，这是姿势锁的保证）。
		for i := range mask {
			if !mask[i] {
				x, y := i%mw, i/mw
				canvas.Pix[canvas.PixOffset(x, y)+3] = 0
			} else {
				x, y := i%mw, i/mw
				canvas.Pix[canvas.PixOffset(x, y)+3] = 255
			}
		}

		items[i] = StyledItem{Index: i, Image: canvas, Metrics: StyledMetrics{
			Coverage: cov, Spill: spill, Holes: holePct, Scale: k,
		}}
	}
	return items, nil
}

func colorDist(a, b color.NRGBA) int {
	dr, dg, db := int(a.R)-int(b.R), int(a.G)-int(b.G), int(a.B)-int(b.B)
	return int(math.Sqrt(float64(dr*dr + dg*dg + db*db)))
}

func countTrue(b []bool) int {
	n := 0
	for _, v := range b {
		if v {
			n++
		}
	}
	return n
}

func placeAnd(a, b []bool) []bool {
	out := make([]bool, len(a))
	for i := range a {
		out[i] = a[i] && b[i]
	}
	return out
}

func not(a []bool) []bool {
	out := make([]bool, len(a))
	for i, v := range a {
		out[i] = !v
	}
	return out
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// fillHoles 用已知像素的 8 邻域均值迭代填洞（与 Python 版 np.roll 实现等价）。
//
// known 初值 = 非洞的像素；每轮只给「洞且至少有一个已知邻居」的像素赋值并
// 标为已知，直到没有可填的或达到 iters。蒙版外的像素 alpha 恒为 0，不参与。
func fillHoles(img *image.NRGBA, mask, hole []bool, iters int) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	n := w * h
	buf := make([]float64, n*3)
	known := make([]bool, n)
	for i := 0; i < n; i++ {
		buf[i*3] = float64(img.Pix[i*4])
		buf[i*3+1] = float64(img.Pix[i*4+1])
		buf[i*3+2] = float64(img.Pix[i*4+2])
		known[i] = !hole[i]
	}
	nbrs := [8][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {1, -1}, {-1, 1}, {-1, -1}}
	for it := 0; it < iters; it++ {
		// 本轮要填的洞：至少有一个已知邻居。
		type fill struct {
			r, g, b float64
		}
		next := make([]fill, 0, 64)
		idx := make([]int, 0, 64)
		for i := 0; i < n; i++ {
			if !mask[i] || known[i] {
				continue
			}
			x, y := i%w, i/w
			var sr, sg, sb float64
			cnt := 0
			for _, d := range nbrs {
				nx, ny := x+d[0], y+d[1]
				if nx < 0 || ny < 0 || nx >= w || ny >= h {
					continue
				}
				ni := ny*w + nx
				if known[ni] {
					sr += buf[ni*3]
					sg += buf[ni*3+1]
					sb += buf[ni*3+2]
					cnt++
				}
			}
			if cnt > 0 {
				next = append(next, fill{sr / float64(cnt), sg / float64(cnt), sb / float64(cnt)})
				idx = append(idx, i)
			}
		}
		if len(next) == 0 {
			break
		}
		for j, i := range idx {
			buf[i*3] = next[j].r
			buf[i*3+1] = next[j].g
			buf[i*3+2] = next[j].b
			known[i] = true
		}
	}
	for i := 0; i < n; i++ {
		img.Pix[i*4] = uint8(clamp(int(buf[i*3]+0.5), 0, 255))
		img.Pix[i*4+1] = uint8(clamp(int(buf[i*3+1]+0.5), 0, 255))
		img.Pix[i*4+2] = uint8(clamp(int(buf[i*3+2]+0.5), 0, 255))
	}
}
