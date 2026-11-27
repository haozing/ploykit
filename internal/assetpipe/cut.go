package assetpipe

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"

	"myproduct/internal/pipeline/alpha"
	"myproduct/internal/pipeline/cutout"
)

// C 步：切件（程序，零 AI）。把一张宫格图切成若干透明 PNG。
//
// 复用线上 cutout.CutSheet（连通域标记 → 去噪点 → 件数校验 → 阅读序 → 裁切），
// 它基于 **alpha 通道**切件。B1 宫格可能是白底也可能是透明底，所以先判定：
//   - 图里有真正的透明像素 → 已是透明底，直接切；
//   - 否则按四角中位色做键控（背景色 → alpha 0），再交给 CutSheet。
//
// 键控阈值与 F2 实测一致（色彩距离 26），背景色取四角中位而非写死白色，
// 兼容纯白、奶白、浅灰等底。

// KeyDist 是键控判定背景的色彩距离阈值（与 F2 切件实测值一致）。
const KeyDist = 26

// CutSheetOptions 是 C 步切件参数。
type CutSheetOptions struct {
	// Expected 是期望件数；>0 时件数不符返回 *cutout.CountMismatchError
	//（同时仍返回已切出的合法件，供人工判断）。
	Expected int
	// KeyBackground 为 true 时即使图有 alpha 也强制按键控处理。缺省自动判定。
	KeyBackground bool
	// FragmentRatio 是碎片过滤阈值：面积小于「本张最大件面积 × FragmentRatio」
	// 的连通域视为游离碎片剔除。**零值 = 用 DefaultFragmentRatio**；负数 = 关闭。
	//
	// 线上 CutSheet 的绝对阈值（64px@1024）拦不住「从大件上断开的细小部件」——
	// 实测一张干净的六件宫格切出 7 件，第 7 件 19×20px 是机甲上分离的部件
	//（最大件的 0.18%）。真实件彼此面积在 63%–100% 之间，所以按相对面积
	// 过滤能分开两者，且不依赖分辨率。
	//
	// 注意：同一张宫格里若混放尺寸档相差很大的件（大家具 + 杯子），小件
	// 可能被误删——E2 拼图应按 size_class 同档分组。
	FragmentRatio float64
}

// DefaultFragmentRatio 是碎片过滤缺省阈值（见 CutSheetOptions.FragmentRatio）。
// 实测余量：碎片 0.18%，真实最小件 63%，阈值 1% 居中偏保守。
const DefaultFragmentRatio = 0.01

// ErrCountMismatch 重导出线上 cutout 的件数不符哨兵，供调用方 errors.Is 判断
// （调用方不必直接 import cutout 包）。
var ErrCountMismatch = cutout.ErrCountMismatch

// CutItem 是切出的一件。
type CutItem struct {
	Index  int             // 阅读序序号（0 起）
	Image  *image.NRGBA    // 透明 PNG
	Bounds image.Rectangle // 在宫格图中的外接矩形
	Wpx    int             // 估计显示宽（设计 px，沿用线上估计）
}

// HasTransparency 报告图是否含真正的透明像素（alpha < 255）。
func HasTransparency(src *image.NRGBA) bool {
	for i := 3; i < len(src.Pix); i += 4 {
		if src.Pix[i] < 255 {
			return true
		}
	}
	return false
}

// BackgroundColor 取四角中位色作为背景色（与 F2 切件一致）。
func BackgroundColor(src *image.NRGBA) color.NRGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	// 四角各内缩 2px，避开边框抗锯齿。
	c := [4]color.NRGBA{
		pixelNRGBA(src, 2, 2), pixelNRGBA(src, w-3, 2),
		pixelNRGBA(src, 2, h-3), pixelNRGBA(src, w-3, h-3),
	}
	return color.NRGBA{median4(c[0].R, c[1].R, c[2].R, c[3].R),
		median4(c[0].G, c[1].G, c[2].G, c[3].G),
		median4(c[0].B, c[1].B, c[2].B, c[3].B), 255}
}

func pixelNRGBA(src *image.NRGBA, x, y int) color.NRGBA {
	i := src.PixOffset(x, y)
	return color.NRGBA{src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3]}
}

func median4(a, b, c, d uint8) uint8 {
	v := []int{int(a), int(b), int(c), int(d)}
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
	return uint8((v[1] + v[2]) / 2)
}

// KeyBackground 把背景色附近的像素变透明，返回新的 NRGBA。
//
// 只把「接近背景色」的像素置 alpha=0；其余像素保留原色、alpha 置 255。
func KeyBackground(src *image.NRGBA, bg color.NRGBA, dist int) *image.NRGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	limit := dist * dist
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := src.PixOffset(x, y)
			r, g, b := int(src.Pix[i]), int(src.Pix[i+1]), int(src.Pix[i+2])
			d := (r-int(bg.R))*(r-int(bg.R)) +
				(g-int(bg.G))*(g-int(bg.G)) +
				(b-int(bg.B))*(b-int(bg.B))
			if d <= limit {
				continue // 背景像素：alpha 保持 0
			}
			j := dst.PixOffset(x, y)
			dst.Pix[j] = src.Pix[i]
			dst.Pix[j+1] = src.Pix[i+1]
			dst.Pix[j+2] = src.Pix[i+2]
			dst.Pix[j+3] = 255
		}
	}
	return dst
}

// CutSheet 从宫格图切件：判定底色 →（必要时）键控 → 连通域切件 → 过滤游离碎片。
//
// 实现用线上 cutout 包的导出原语按同一顺序拼装（alpha 标准化 → 二值化 →
// 连通域 → 去噪点），在「件数校验之前」插入相对面积碎片过滤——线上
// CutSheet 自带的绝对阈值拦不住从大件上断开的小部件。
//
// 件数不符时返回 *cutout.CountMismatchError（errors.Is cutout.ErrCountMismatch），
// 同时仍返回已切出的件——契约与线上 CutSheet 一致，由调用方决定重跑还是挽救。
func CutSheet(src *image.NRGBA, opt CutSheetOptions) ([]CutItem, error) {
	ratio := opt.FragmentRatio
	if ratio == 0 {
		ratio = DefaultFragmentRatio // 零值 = 安全缺省；显式负数才关闭
	}
	if opt.KeyBackground || !HasTransparency(src) {
		src = KeyBackground(src, BackgroundColor(src), KeyDist)
	}
	pre := alpha.PreprocessImage(src, cutout.Crush)
	bin := cutout.Binarize(cutout.AlphaChannel(pre), cutout.BinThreshold)
	labels, comps := cutout.LabelComponents(bin, src.Rect.Dx(), src.Rect.Dy())
	comps = cutout.FilterSpecks(comps, src.Rect.Dx(), src.Rect.Dy())
	comps = filterFragments(comps, ratio)
	cutout.SortReadingOrder(comps)

	items := make([]CutItem, 0, len(comps))
	for i, c := range comps {
		img := cutout.CutSticker(pre, labels, c, cutout.DefaultErode, cutout.DefaultFeather)
		items = append(items, CutItem{Index: i, Image: img, Bounds: c.Bounds,
			Wpx: cutout.EstimateWpx(c.Bounds, src.Rect.Dx(), src.Rect.Dy())})
	}
	if opt.Expected > 0 && len(items) != opt.Expected {
		return items, &cutout.CountMismatchError{Got: len(items), Want: opt.Expected}
	}
	return items, nil
}

// filterFragments 剔除面积小于「最大件 × ratio」的连通域。ratio<=0 或组件
// 为空时原样返回。用最大件而非中位数：宫格里可能只有一件大的。
func filterFragments(comps []cutout.Component, ratio float64) []cutout.Component {
	if ratio <= 0 || len(comps) == 0 {
		return comps
	}
	maxArea := 0
	for _, c := range comps {
		if c.Area > maxArea {
			maxArea = c.Area
		}
	}
	limit := float64(maxArea) * ratio
	out := comps[:0:0]
	for _, c := range comps {
		if float64(c.Area) >= limit {
			out = append(out, c)
		}
	}
	return out
}

// CellOrder 把阅读序切件映射回宫格格位号（0..cols×rows-1）。
//
// 为什么不能直接拿阅读序当清单序：SortReadingOrder 按 Min.Y（再 Min.X）排，
// 顶排各件 Min.Y 相近时排序翻串——2026-11-26 candy run 实际发生（sheet-03/04
// 共 3 对互换，2 个立体件被当成平面件漏掉了 3D 生成）。B1 提示词按格位点名、
// AI 照格位画（五张 B1 目检全对），所以外接框**中心**落在哪个格位才是可靠对应。
//
// 返回 len(items) 长的切片，result[i] = 阅读序第 i 件的格位号。正常结果是
// 0..cols*rows-1 的一个排列；出现重复/缺格说明有件溢出格位或误检，调用方
// 应停下人工复核，不要静默沿用。
func CellOrder(items []CutItem, cols, rows, sheetW, sheetH int) []int {
	cellW := float64(sheetW) / float64(cols)
	cellH := float64(sheetH) / float64(rows)
	out := make([]int, len(items))
	for i, it := range items {
		cx := float64(it.Bounds.Min.X+it.Bounds.Max.X) / 2
		cy := float64(it.Bounds.Min.Y+it.Bounds.Max.Y) / 2
		ccx := clampI(int(cx/cellW), 0, cols-1)
		ccy := clampI(int(cy/cellH), 0, rows-1)
		out[i] = ccy*cols + ccx
	}
	return out
}

// WriteCutItems 把切件按序号落盘：<dir>/<prefix>-<i>.png。
func WriteCutItems(items []CutItem, dir, prefix string) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("assetpipe: 创建切件目录失败: %w", err)
	}
	paths := make([]string, 0, len(items))
	for _, it := range items {
		p := filepath.Join(dir, fmt.Sprintf("%s-%d.png", prefix, it.Index))
		if err := writePNG(p, it.Image); err != nil {
			return paths, err
		}
		paths = append(paths, p)
	}
	return paths, nil
}
