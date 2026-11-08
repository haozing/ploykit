// Package cutout 是最简抠图算法（开发文档 §5.4，纯标准库 + x/image）：
//
//	宫格 sheet RGBA → AlphaPreprocess(crush=64) → 二值化(a>=128) → LabelComponents(8邻接 BFS)
//	  → 过滤 speck(<64px@1024 等比) → 件数校验(==该张期望 4/6) → 逐域 bbox 裁切(+4px pad)
//	  → 边缘羽化(3×3 盒模糊一次) → 输出 sticker PNG + 256px 缩略图(CatmullRom)
//
// 粘连三道闸由上层（sticker 域/任务执行器）编排：① 件数校验（本包
// ErrCountMismatch，该张重 roll；件数不符时本包仍返回已切出的合法件供
// salvage，见 CutSheet）；② 面积异常（>3× 张内中位数判疑似粘连直接
// 丢弃）；③ 缺槽走补采。本包只提供确定性几何原语。
package cutout

import (
	"errors"
	"fmt"
	"image"
	"image/draw"

	"myproduct/internal/pipeline/alpha"
)

// 抠图参数（开发文档 §5.4 固化值）。
const (
	CutPad         = 4   // bbox 外扩 pad（px）
	DefaultErode   = 1   // 腐蚀 1px
	DefaultFeather = 1   // 3×3 盒模糊羽化次数（一次）
	BinThreshold   = 128 // 二值化阈值 a>=128
	Crush          = alpha.DefaultCrush

	SpeckRefEdge = 1024 // speck 判据基准边长：64px@1024
	SpeckArea    = 64

	// Wpx 语义：默认显示宽（设计 px，docs/08 §2 → AssetPreset.defaultWPx）。
	// 生成件无语义尺寸，按「bbox 宽 × (1024/图最长边)」等比估计并夹到区间，
	// 使同张内大件 wpx 大、小件小；风格级精调属模板/manifest 数据的事。
	WpxRefEdge = 1024
	WpxMin     = 48
	WpxMax     = 200

	// ThumbEdge 缩略图最长边。
	ThumbEdge = 256
)

// ErrCountMismatch 连通域件数与期望不符（该张应重 roll 的哨兵信号）。
var ErrCountMismatch = errors.New("cutout: 连通域件数与期望不符")

// CountMismatchError 件数校验失败的结构化错误（errors.Is 匹配
// ErrCountMismatch）。
type CountMismatchError struct {
	Got  int // 过滤 speck 后连通域数
	Want int // 该张期望件数（4 或 6）
}

func (e *CountMismatchError) Error() string {
	return fmt.Sprintf("%s: got %d, want %d", ErrCountMismatch.Error(), e.Got, e.Want)
}

func (e *CountMismatchError) Is(target error) bool { return target == ErrCountMismatch }

// Component 连通域：ID 为 1 起的标签值（0 = 背景），按行主序发现顺序编号。
type Component struct {
	ID     int
	Area   int
	Bounds image.Rectangle
}

// Cut 单件裁切产物。
type Cut struct {
	Image *image.NRGBA // 裁切+腐蚀+羽化后的贴纸图
	Comp  Component    // 来源连通域
	Wpx   int          // 估计默认显示宽（设计 px）
}

// LabelComponents 对二值图做 8 邻接连通域标记（栈式 BFS，2048² 毫秒级）。
// 返回逐像素标签（0=背景）与组件表（发现顺序 = 行主序首个像素顺序，确定性）。
func LabelComponents(bin []bool, w, h int) ([]int32, []Component) {
	labels := make([]int32, w*h)
	var comps []Component
	stack := make([]int32, 0, 1024)
	for start, on := range bin {
		if !on || labels[start] != 0 {
			continue
		}
		id := int32(len(comps) + 1)
		minX, minY, maxX, maxY := w, h, -1, -1
		area := 0
		labels[start] = id
		stack = append(stack[:0], int32(start))
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			area++
			x, y := int(p)%w, int(p)/w
			if x < minX {
				minX = x
			}
			if x > maxX {
				maxX = x
			}
			if y < minY {
				minY = y
			}
			if y > maxY {
				maxY = y
			}
			for dy := -1; dy <= 1; dy++ {
				ny := y + dy
				if ny < 0 || ny >= h {
					continue
				}
				for dx := -1; dx <= 1; dx++ {
					nx := x + dx
					if nx < 0 || nx >= w || (dx == 0 && dy == 0) {
						continue
					}
					np := ny*w + nx
					if bin[np] && labels[np] == 0 {
						labels[np] = id
						stack = append(stack, int32(np))
					}
				}
			}
		}
		comps = append(comps, Component{
			ID:     int(id),
			Area:   area,
			Bounds: image.Rect(minX, minY, maxX+1, maxY+1),
		})
	}
	return labels, comps
}

// FilterSpecks 过滤游离噪点：面积 < 64px@1024 等比（阈值随分辨率平方缩放）的
// 组件剔除，返回保留组件。等比只放大不缩小（图小于 1024 时阈值维持 64px
// 下限）——噪点语义是「相对分辨率成比例」，小图按比例降阈会把一切连通域
// 当噪点，与判据本意相悖。
func FilterSpecks(comps []Component, imgW, imgH int) []Component {
	scale := max(1, float64(max(imgW, imgH))/float64(SpeckRefEdge))
	minArea := int(float64(SpeckArea) * scale * scale)
	if minArea < 1 {
		minArea = 1
	}
	out := comps[:0:0]
	for _, c := range comps {
		if c.Area >= minArea {
			out = append(out, c)
		}
	}
	return out
}

// SortReadingOrder 组件按阅读序排序（先按 Bounds.Min.Y，再 Min.X）——宫格
// 件的 face-idx 编号顺序（extract_layout.py 读序排序同款）。
func SortReadingOrder(comps []Component) {
	// 插入排序：组件数 ≤ 十几个，稳定且无反射开销。
	for i := 1; i < len(comps); i++ {
		for j := i; j > 0 && less(comps[j], comps[j-1]); j-- {
			comps[j], comps[j-1] = comps[j-1], comps[j]
		}
	}
}

func less(a, b Component) bool {
	if a.Bounds.Min.Y != b.Bounds.Min.Y {
		return a.Bounds.Min.Y < b.Bounds.Min.Y
	}
	return a.Bounds.Min.X < b.Bounds.Min.X
}

// CutSticker 按 Component 裁出单件贴纸：bbox+CutPad pad → 组件掩码 erode 腐蚀
// erode px（8 邻域，出图界视为背景，保证边缘内缩）→ alpha 3×3 盒模糊羽化
// feather 次。RGB 原样保留，掩码外 alpha=0。
func CutSticker(src *image.NRGBA, labels []int32, c Component, erode, feather int) *image.NRGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	rect := c.Bounds
	// bbox + pad，夹到图界。
	rect = image.Rect(rect.Min.X-CutPad, rect.Min.Y-CutPad, rect.Max.X+CutPad, rect.Max.Y+CutPad)
	if rect.Min.X < 0 {
		rect.Min.X = 0
	}
	if rect.Min.Y < 0 {
		rect.Min.Y = 0
	}
	if rect.Max.X > w {
		rect.Max.X = w
	}
	if rect.Max.Y > h {
		rect.Max.Y = h
	}
	cw, ch := rect.Dx(), rect.Dy()

	// 组件掩码（相对裁切窗口）。
	mask := make([]bool, cw*ch)
	for y := 0; y < ch; y++ {
		for x := 0; x < cw; x++ {
			if labels[(y+rect.Min.Y)*w+(x+rect.Min.X)] == int32(c.ID) {
				mask[y*cw+x] = true
			}
		}
	}
	// erode 腐蚀 n 次：8 邻域全为组件（含自身）才保留；窗口外视为背景。
	for k := 0; k < erode; k++ {
		next := make([]bool, len(mask))
		for y := 0; y < ch; y++ {
			for x := 0; x < cw; x++ {
				i := y*cw + x
				if !mask[i] {
					continue
				}
				keep := true
			erodeCheck:
				for dy := -1; dy <= 1 && keep; dy++ {
					for dx := -1; dx <= 1; dx++ {
						nx, ny := x+dx, y+dy
						if nx < 0 || ny < 0 || nx >= cw || ny >= ch || !mask[ny*cw+nx] {
							keep = false
							break erodeCheck
						}
					}
				}
				next[i] = keep
			}
		}
		mask = next
	}

	// alpha 提取：掩码内取源 alpha，掩码外 0；再盒模糊 feather 次。
	a := make([]uint8, cw*ch)
	for i, on := range mask {
		if on {
			a[i] = src.Pix[(i/cw+rect.Min.Y)*src.Stride+(i%cw+rect.Min.X)*4+3]
		}
	}
	for k := 0; k < feather; k++ {
		a = boxBlur3(a, cw, ch)
	}

	dst := image.NewNRGBA(image.Rect(0, 0, cw, ch))
	for y := 0; y < ch; y++ {
		srcRow := src.Pix[(y+rect.Min.Y)*src.Stride+rect.Min.X*4:]
		dstRow := dst.Pix[y*dst.Stride : y*dst.Stride+cw*4]
		for x := 0; x < cw; x++ {
			dstRow[x*4] = srcRow[x*4]
			dstRow[x*4+1] = srcRow[x*4+1]
			dstRow[x*4+2] = srcRow[x*4+2]
			dstRow[x*4+3] = a[y*cw+x]
		}
	}
	return dst
}

// boxBlur3 3×3 盒模糊一次（窗口外按 0 计——对应组件外 alpha=0）。
func boxBlur3(a []uint8, w, h int) []uint8 {
	out := make([]uint8, len(a))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sum := 0
			for dy := -1; dy <= 1; dy++ {
				ny := y + dy
				if ny < 0 || ny >= h {
					continue
				}
				for dx := -1; dx <= 1; dx++ {
					nx := x + dx
					if nx < 0 || nx >= w {
						continue
					}
					sum += int(a[ny*w+nx])
				}
			}
			out[y*w+x] = uint8(sum / 9)
		}
	}
	return out
}

// Binarize alpha >= threshold 布尔图。
func Binarize(a []uint8, threshold int) []bool {
	bin := make([]bool, len(a))
	for i, v := range a {
		bin[i] = int(v) >= threshold
	}
	return bin
}

// AlphaChannel 提取 NRGBA 的 alpha 行主序数组。
func AlphaChannel(src *image.NRGBA) []uint8 {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	a := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		row := src.Pix[y*src.Stride : y*src.Stride+w*4]
		for x := 0; x < w; x++ {
			a[y*w+x] = row[x*4+3]
		}
	}
	return a
}

// CutSheet 完整单张管线：alpha 标准化（crush+归一化）→ 二值化 → 连通域 →
// 过滤 speck → 件数校验（不符返回 *CountMismatchError，errors.Is 命中
// ErrCountMismatch，**同时返回已切出的合法件**——salvage 契约：上层按
// missing 挽回，不整张丢弃）→ 阅读序排序 → 逐件裁切（erode/feather 缺省 1）。
// 组件表为空（全透明废图）同样件数不符，此时返回 nil 件 + 错误。
func CutSheet(src *image.NRGBA, expected int) ([]Cut, error) {
	pre := alpha.PreprocessImage(src, Crush)
	bin := Binarize(AlphaChannel(pre), BinThreshold)
	labels, comps := LabelComponents(bin, src.Rect.Dx(), src.Rect.Dy())
	comps = FilterSpecks(comps, src.Rect.Dx(), src.Rect.Dy())
	if len(comps) != expected {
		return cutComponents(pre, labels, comps, src), &CountMismatchError{Got: len(comps), Want: expected}
	}
	return cutComponents(pre, labels, comps, src), nil
}

// cutComponents 阅读序排序 + 逐件裁切（CutSheet 的共用尾段，salvage 与正常
// 路径同款几何处理）。
func cutComponents(pre *image.NRGBA, labels []int32, comps []Component, src *image.NRGBA) []Cut {
	SortReadingOrder(comps)
	cuts := make([]Cut, 0, len(comps))
	for _, c := range comps {
		img := CutSticker(pre, labels, c, DefaultErode, DefaultFeather)
		cuts = append(cuts, Cut{
			Image: img,
			Comp:  c,
			Wpx:   EstimateWpx(c.Bounds, src.Rect.Dx(), src.Rect.Dy()),
		})
	}
	return cuts
}

// EstimateWpx 估计默认显示宽（设计 px）：bbox 宽按 1024 基准等比缩放后夹到
// [WpxMin, WpxMax]。
func EstimateWpx(bounds image.Rectangle, imgW, imgH int) int {
	scale := float64(WpxRefEdge) / float64(max(imgW, imgH))
	w := int(float64(bounds.Dx())*scale + 0.5)
	if w < WpxMin {
		w = WpxMin
	}
	if w > WpxMax {
		w = WpxMax
	}
	return w
}

// ToNRGBA 任意解码图 → *image.NRGBA（PNG 透明图解码即 NRGBA，零拷贝透传；
// 不透明 PNG（image.RGBA 等）走标准库 draw 转换）。
func ToNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok && n.Rect.Min == (image.Point{}) {
		return n
	}
	dst := image.NewNRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	draw.Draw(dst, dst.Bounds(), img, img.Bounds().Min, draw.Src)
	return dst
}
