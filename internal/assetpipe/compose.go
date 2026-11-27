package assetpipe

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"sort"

	xdraw "golang.org/x/image/draw"
)

// E2 步：拼图。把 N 件透明 PNG 排进白底宫格，并导出每件的蒙版。
//
// 这是从已验证的 Python 工装 f1-sheet-compose.py 移植的：
//   - 每件按 alpha 裁到内容，等比放进 cell（留 16px 内边距）；
//   - 在格内水平垂直居中；
//   - 同时保存缩放后的每件（蒙版），供 F2 对齐与裁切。
//
// 只做尺度归一化，不要求真实尺寸（规划文档 §4 E）。

// ComposeOptions 是 E2 拼图参数。零值取缺省：3×2、cell 480、gap 24。
type ComposeOptions struct {
	Cols, Rows int
	Cell       int // 单格边长（px）
	Gap        int // 格间距与外边距（px）
	// InnerPad 是件在格内的内边距。Python 版写死 16。
	InnerPad int
}

// ComposeResult 是一次拼图的产物。
type ComposeResult struct {
	Sheet *image.NRGBA   // 白底宫格
	Cells []*image.NRGBA // 每件缩放后的图（= F2 的对齐蒙版），与输入同序
	Size  image.Point    // 宫格尺寸
}

// composePad 与 Python 版的「cell - 16」一致。
const composePad = 16

// ComposeSheet 把 items（透明 PNG，已加载）排成宫格。
func ComposeSheet(items []*image.NRGBA, opt ComposeOptions) (*ComposeResult, error) {
	if opt.Cols <= 0 {
		opt.Cols = 3
	}
	if opt.Rows <= 0 {
		opt.Rows = 2
	}
	if opt.Cell <= 0 {
		opt.Cell = 480
	}
	if opt.Gap <= 0 {
		opt.Gap = 24
	}
	if opt.InnerPad <= 0 {
		opt.InnerPad = composePad
	}
	if len(items) > opt.Cols*opt.Rows {
		return nil, fmt.Errorf("assetpipe: 件数 %d 超过宫格容量 %d", len(items), opt.Cols*opt.Rows)
	}

	W := opt.Cols*opt.Cell + (opt.Cols+1)*opt.Gap
	H := opt.Rows*opt.Cell + (opt.Rows+1)*opt.Gap
	sheet := image.NewNRGBA(image.Rect(0, 0, W, H))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.NRGBA{255, 255, 255, 255}), image.Point{}, draw.Src)

	cells := make([]*image.NRGBA, len(items))
	maxSide := opt.Cell - opt.InnerPad
	for i, it := range items {
		cropped := cropAlpha(it)
		fitted := scaleLanczos(cropped, maxSide)
		cells[i] = fitted
		cx := opt.Gap + (i%opt.Cols)*(opt.Cell+opt.Gap) + (opt.Cell-fitted.Rect.Dx())/2
		cy := opt.Gap + (i/opt.Cols)*(opt.Cell+opt.Gap) + (opt.Cell-fitted.Rect.Dy())/2
		draw.Draw(sheet, fitted.Bounds().Add(image.Pt(cx, cy)), fitted, image.Point{}, draw.Over)
	}
	return &ComposeResult{Sheet: sheet, Cells: cells, Size: image.Pt(W, H)}, nil
}

// cropAlpha 按 alpha 裁到内容bbox（全透明返回 1×1 透明图）。
func cropAlpha(src *image.NRGBA) *image.NRGBA {
	minX, minY, maxX, maxY := src.Rect.Dx(), src.Rect.Dy(), -1, -1
	for y := 0; y < src.Rect.Dy(); y++ {
		row := src.Pix[y*src.Stride : y*src.Stride+src.Rect.Dx()*4]
		for x := 0; x < src.Rect.Dx(); x++ {
			if row[x*4+3] != 0 {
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
			}
		}
	}
	if maxX < 0 {
		return image.NewNRGBA(image.Rect(0, 0, 1, 1))
	}
	r := image.Rect(minX, minY, maxX+1, maxY+1)
	dst := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(dst, dst.Bounds(), src, r.Min, draw.Src)
	return dst
}

// scaleLanczos 等比缩放，使最长边 ≤ maxSide。尺寸计算与 Python 版一致
// （int(w*k) 向下取整，最小 1）。缩放核用 CatmullRom（x/image 最接近
// Pillow LANCZOS 的高质量核；二者非逐像素等价，见包文档）。
func scaleLanczos(src *image.NRGBA, maxSide int) *image.NRGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	k := float64(maxSide) / float64(w)
	if kh := float64(maxSide) / float64(h); kh < k {
		k = kh
	}
	nw, nh := max(1, int(float64(w)*k)), max(1, int(float64(h)*k))
	if nw == w && nh == h {
		return src
	}
	dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Over, nil)
	return dst
}

// LoadItemDir 按文件名排序读取目录下所有 PNG。
func LoadItemDir(dir string) ([]*image.NRGBA, []string, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("assetpipe: 读取目录失败: %w", err)
	}
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		if e.IsDir() || (filepath.Ext(e.Name()) != ".png" && filepath.Ext(e.Name()) != ".PNG") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	items := make([]*image.NRGBA, 0, len(names))
	for _, n := range names {
		img, err := LoadImage(filepath.Join(dir, n))
		if err != nil {
			return nil, nil, err
		}
		items = append(items, img)
	}
	return items, names, nil
}
