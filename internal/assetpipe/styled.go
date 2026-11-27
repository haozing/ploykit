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
	// EdgeErode 是输出蒙版的腐蚀像素数（零值 = 缺省 1）。见 CutStyled 的边缘处理说明。
	EdgeErode int
	// EdgeFeather 是 alpha 的 3×3 盒模糊次数（零值 = 缺省 1）。
	EdgeFeather int
	// EdgeDepth 是边缘色彩去污的环宽（px，零值 = 缺省 4；负数 = 关闭）。
	// 蒙版边界这么宽的环里、**颜色接近页白**的像素视为待填，从内部取色——
	// AI 画不到蒙版边界的抗锯齿白晕就落在这一环里。只处理近白像素，细长深色
	// 部件（挂钩/把手）与浅色本体不会被误填。
	EdgeDepth int
}

// CutStyled 把风格化宫格 styled 按蒙版 masks（E2 的 Cells，阅读序）切件。
// styled 与 masks 数量应一致；某格无内容时该件返回 nil 并在 err 中报告。
//
// 边缘处理（2026-11-27 用户报障「裁边没有之前的干净」后修正）：
//
//   - 蒙版来自 E1 渲染的剪影，**比 AI 实际画到的边界略大**（F1 只做表面重绘，
//     不透出蒙版外），所以蒙版内最外 1–2px 是白纸底色——实测 candy 12 件立体
//     件边缘 7–46% 的像素接近纯白（平面件走 C 步、有 erode+feather，白晕 0）。
//   - 旧实现补洞时把**蒙版外的白纸也当成「已知像素」**（known = !hole），边缘
//     洞像素取邻域均值时把白色掺了回来，填完仍是白边。现在 known 限定在蒙版内。
//   - 输出蒙版腐蚀 1px + alpha 盒模糊 1 次，与 C 步 cutout.CutSticker 的
//     erode=1/feather=1 同一配方：去掉残余描边、给边缘 1px 抗锯齿。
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
	if opt.EdgeErode <= 0 {
		opt.EdgeErode = 1
	}
	if opt.EdgeFeather <= 0 {
		opt.EdgeFeather = 1
	}
	if opt.EdgeDepth == 0 {
		opt.EdgeDepth = 4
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

		// 漏底：蒙版内是背景色的像素（含 AI 件没盖到的位置）。指标口径保持在
		// 原始 mask 上（下面填色用的 hole 会再叠加「边缘环」，不影响指标）。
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

		// 最近邻扩散填充补洞——**已知源限定在蒙版内**（maskOut）。
		// 旧实现 known = !hole 把蒙版外的白纸也算已知，边缘洞像素被白色污染，
		// 填完仍是白边（2026-11-27 实测 candy 立体件边缘 7–46% 近白）。
		maskOut := erodeMask(mask, mw, mh, opt.EdgeErode)

		// 填色范围 = 整个 mask（含被腐蚀掉的外圈）：羽化会把 alpha 扩到 maskOut
		// 之外 1px，那一圈颜色也必须是本体色，否则残留一圈淡白边（实测 alpha 85
		// 的近白环）。所以 mask 内除「确认是本体色」的像素外全部当洞来填。
		for i := range mask {
			if mask[i] && !maskOut[i] {
				hole[i] = true
			}
		}

		// 边缘色彩去污：蒙版边界 EdgeDepth 像素内、**颜色接近页白**的环也从内部取色。
		//
		// 为什么单靠背景色判据不够：AI 件边缘是与白纸混合后的抗锯齿色（如 238），
		// 与纯白色差 ≈35 > KeyDist(26)——既不算背景（不进 bbox）、也不算洞，于是
		// 留在成品边缘成白晕。几何上它必然落在剪影最外环，所以按「到蒙版外的
		// 距离 ≤ EdgeDepth」识别，比调色差阈值可靠（也不伤内部浅色件）。
		if opt.EdgeDepth > 0 {
			ring := boundaryRing(maskOut, mw, mh, opt.EdgeDepth)
			for i := range ring {
				if !ring[i] {
					continue
				}
				x, y := i%mw, i/mw
				if colorDist(pixelNRGBA(canvas, x, y), bg) < edgeFringeDist {
					hole[i] = true
				}
			}
		}
		fillHoles(canvas, mask, maskOut, hole, opt.FillIters)

		// 输出 alpha：以腐蚀后的蒙版为二值，再 3×3 盒模糊羽化（与 C 步同配方）。
		alpha := make([]uint8, mw*mh)
		for i := range maskOut {
			if maskOut[i] {
				alpha[i] = 255
			}
		}
		for k := 0; k < opt.EdgeFeather; k++ {
			alpha = boxBlur3(alpha, mw, mh)
		}
		for i := range maskOut {
			x, y := i%mw, i/mw
			canvas.Pix[canvas.PixOffset(x, y)+3] = alpha[i]
		}

		items[i] = StyledItem{Index: i, Image: canvas, Metrics: StyledMetrics{
			Coverage: cov, Spill: spill, Holes: holePct, Scale: k,
		}}
	}
	return items, nil
}

// edgeFringeDist 是边缘白晕判定的色差上限（与页白的距离）。实测 AI 抗锯齿
// 边缘 ≈238 灰（距纯白 ≈35）；本体即便浅色也很少 <60 与背景同调，故取 60。
const edgeFringeDist = 60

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

// fillHoles 用已知像素的 8 邻域均值迭代填洞。
//
// known 初值 = **蒙版内且非洞**的像素（source）；每轮只给「蒙版内、未知、且至少
// 有一个已知邻居」的像素赋值并标为已知，直到没有可填的或达到 iters。
//
// 与 Python 版（np.roll 实现）的差异：Python 版 known = !hole，把蒙版外的白纸
// 也算作已知，边缘洞像素取邻域均值时把白色掺回来——填完仍是白边。这里蒙版外
// 一律不算已知（source），洞只能从蒙版内的成品色向外扩散。
func fillHoles(img *image.NRGBA, mask, source, hole []bool, iters int) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	n := w * h
	buf := make([]float64, n*3)
	known := make([]bool, n)
	for i := 0; i < n; i++ {
		buf[i*3] = float64(img.Pix[i*4])
		buf[i*3+1] = float64(img.Pix[i*4+1])
		buf[i*3+2] = float64(img.Pix[i*4+2])
		known[i] = source[i] && !hole[i]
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

// erodeMask 把二值蒙版腐蚀 n 次（8 邻域全为真才保留；窗口外视为背景）。
// 与 C 步 cutout.CutSticker 的 erode 同义：去掉「蒙版比 AI 实际画到的位置略大」
// 造成的外圈白边，并给后续羽化一个干净的起点。
func erodeMask(mask []bool, w, h, n int) []bool {
	cur := mask
	for k := 0; k < n; k++ {
		next := make([]bool, len(cur))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				i := y*w + x
				if !cur[i] {
					continue
				}
				keep := true
				for dy := -1; dy <= 1 && keep; dy++ {
					for dx := -1; dx <= 1; dx++ {
						nx, ny := x+dx, y+dy
						if nx < 0 || ny < 0 || nx >= w || ny >= h || !cur[ny*w+nx] {
							keep = false
							break
						}
					}
				}
				next[i] = keep
			}
		}
		cur = next
	}
	return cur
}

// boxBlur3 3×3 盒模糊一次（窗口外按 0 计——对应件外 alpha=0）。
// 与 C 步 cutout.CutSticker 的 feather 同义：给硬边 alpha 一个 1px 过渡。
func boxBlur3(a []uint8, w, h int) []uint8 {
	out := make([]uint8, len(a))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sum, cnt := 0, 0
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					nx, ny := x+dx, y+dy
					if nx < 0 || ny < 0 || nx >= w || ny >= h {
						cnt++ // 越界按 0 计入分母（与窗口外 alpha=0 一致）
						continue
					}
					sum += int(a[ny*w+nx])
					cnt++
				}
			}
			out[y*w+x] = uint8((sum + cnt/2) / cnt)
		}
	}
	return out
}

// boundaryRing 返回「到蒙版外距离 ≤ depth」的蒙版内像素（4 邻域 BFS 距离变换）。
//
// 用途见 CutStyled 的边缘色彩去污：AI 件的白晕必然落在剪影最外环，按几何位置
// 识别比按颜色阈值识别可靠（浅色件内部不会被误伤）。
func boundaryRing(mask []bool, w, h, depth int) []bool {
	if depth <= 0 {
		return make([]bool, len(mask))
	}
	const inf = 1 << 30
	dist := make([]int32, len(mask))
	queue := make([]int32, 0, len(mask))
	for i := range dist {
		if mask[i] {
			dist[i] = inf
		} else {
			dist[i] = 0
			queue = append(queue, int32(i))
		}
	}
	// 多源 BFS（8 邻域 = 切比雪夫距离：环的"厚度"在任何方向一致；4 邻域会把
	// 对角方向的环量厚一格，导致对角残留白边）。
	diag := [8][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {1, -1}, {-1, 1}, {-1, -1}}
	for head := 0; head < len(queue); head++ {
		i := int(queue[head])
		x, y := i%w, i/w
		for _, d := range diag {
			nx, ny := x+d[0], y+d[1]
			if nx < 0 || ny < 0 || nx >= w || ny >= h {
				continue
			}
			j := ny*w + nx
			if dist[j] > dist[i]+1 {
				dist[j] = dist[i] + 1
				queue = append(queue, int32(j))
			}
		}
	}
	out := make([]bool, len(mask))
	d := int32(depth)
	for i := range out {
		out[i] = mask[i] && dist[i] <= d
	}
	return out
}
