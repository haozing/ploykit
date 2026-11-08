// ogtool 生成模板落地页 / 分享卡 OG 图（docs/09-tool-site-dev-plan.md §4.2、§7）。
//
// 流程：stdlib image/png 解码壳图 → 居中裁切至 1200:630 比例 → 缩放 1200x630
// → JPEG quality 85 落盘。纯标准库，无第三方依赖。
//
// 用法（仓库根或 example/ 下执行）：
//
//	go run ./cmd/ogtool -in <输入PNG> -out <输出JPG>
//
// 示例：
//
//	go run ./example/cmd/ogtool -in example/assets/templates/room_shell_B/shell.png \
//	  -out example/assets/templates/room_shell_B/og.jpg
package main

import (
	"flag"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png" // 注册 PNG 解码器
	"log"
	"math"
	"os"
	"path/filepath"
)

const (
	ogWidth  = 1200
	ogHeight = 630
	quality  = 85
)

// subImager 是标准库全部解码产物（RGBA/NRGBA/Gray/Paletted/…）共有的能力。
type subImager interface {
	SubImage(r image.Rectangle) image.Image
}

func main() {
	in := flag.String("in", "", "输入 PNG（模板壳图）")
	out := flag.String("out", "", "输出 JPEG（1200x630，q85）")
	flag.Parse()
	if *in == "" || *out == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*in, *out); err != nil {
		log.Fatalf("ogtool: %v", err)
	}
}

func run(inPath, outPath string) error {
	src, err := loadPNG(inPath)
	if err != nil {
		return err
	}
	cropped := centerCrop(src, ogWidth, ogHeight)
	og := scaleBilinear(cropped, ogWidth, ogHeight)
	if err := writeJPEG(og, outPath); err != nil {
		return err
	}
	fmt.Printf("ogtool: %s (%dx%d) -> %s (%dx%d, jpeg q%d)\n",
		inPath, src.Bounds().Dx(), src.Bounds().Dy(), outPath, ogWidth, ogHeight, quality)
	return nil
}

func loadPNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("打开输入文件: %w", err)
	}
	defer f.Close()
	img, format, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("解码 %s: %w", path, err)
	}
	if format != "png" {
		return nil, fmt.Errorf("输入须为 PNG，实际 %s", format)
	}
	return img, nil
}

// centerCrop 居中裁切到与 targetW:targetH 相同的宽高比（不放大，只裁一边）。
func centerCrop(img image.Image, targetW, targetH int) image.Image {
	b := img.Bounds()
	bw, bh := b.Dx(), b.Dy()
	ratio := float64(targetW) / float64(targetH)
	cw, ch := bw, bh
	switch {
	case float64(bw)/float64(bh) > ratio: // 太宽 → 裁宽
		cw = int(math.Round(float64(bh) * ratio))
	case float64(bw)/float64(bh) < ratio: // 太高 → 裁高
		ch = int(math.Round(float64(bw) / ratio))
	}
	r := image.Rect(b.Min.X+(bw-cw)/2, b.Min.Y+(bh-ch)/2,
		b.Min.X+(bw-cw)/2+cw, b.Min.Y+(bh-ch)/2+ch)
	if sub, ok := img.(subImager); ok {
		return sub.SubImage(r)
	}
	// 兜底：不支持 SubImage 的类型手工拷贝
	dst := image.NewRGBA(image.Rect(0, 0, cw, ch))
	for y := 0; y < ch; y++ {
		for x := 0; x < cw; x++ {
			dst.Set(x, y, img.At(r.Min.X+x, r.Min.Y+y))
		}
	}
	return dst
}

// scaleBilinear 双线性缩放到 w x h。JPEG 不带 alpha：半透明像素先在白底上
// 合成（透明壳图出图不发黑）。
func scaleBilinear(src image.Image, w, h int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	b := src.Bounds()
	sx := float64(b.Dx()) / float64(w)
	sy := float64(b.Dy()) / float64(h)
	for y := 0; y < h; y++ {
		fy := (float64(y)+0.5)*sy - 0.5 + float64(b.Min.Y)
		y0, dy := floorFrac(fy)
		for x := 0; x < w; x++ {
			fx := (float64(x)+0.5)*sx - 0.5 + float64(b.Min.X)
			x0, dx := floorFrac(fx)
			r, g, bl := bilinear(src, x0, y0, dx, dy)
			off := dst.PixOffset(x, y)
			dst.Pix[off+0] = r
			dst.Pix[off+1] = g
			dst.Pix[off+2] = bl
			dst.Pix[off+3] = 0xff
		}
	}
	return dst
}

func floorFrac(f float64) (int, float64) {
	i := int(math.Floor(f))
	return i, f - float64(i)
}

// bilinear 四邻加权；采样点越界夹取到图内。返回白底合成后的 RGB。
func bilinear(src image.Image, x0, y0 int, dx, dy float64) (uint8, uint8, uint8) {
	x1, y1 := x0+1, y0+1
	var rs, gs, bs float64
	for i, xx := range [2]int{x0, x1} {
		wx := lerpWeight(i, dx)
		for j, yy := range [2]int{y0, y1} {
			wy := lerpWeight(j, dy)
			r, g, b := flatOverWhite(src, xx, yy)
			w := wx * wy
			rs += r * w
			gs += g * w
			bs += b * w
		}
	}
	return clamp8(rs), clamp8(gs), clamp8(bs)
}

func lerpWeight(i int, d float64) float64 {
	if i == 0 {
		return 1 - d
	}
	return d
}

// flatOverWhite 取 (x,y) 像素并按 alpha 合成到白底（越界夹取）。
func flatOverWhite(src image.Image, x, y int) (float64, float64, float64) {
	b := src.Bounds()
	x = clampInt(x, b.Min.X, b.Max.X-1)
	y = clampInt(y, b.Min.Y, b.Max.Y-1)
	r, g, bb, a := src.At(x, y).RGBA() // 0..65535，预乘
	const max = 65535.0
	if a == max {
		return float64(r) / max * 255, float64(g) / max * 255, float64(bb) / max * 255
	}
	if a == 0 { // 全透明 → 白底
		return 255, 255, 255
	}
	// At() 对 NRGBA 返回直通色经 RGBA() 预乘；还原非预乘后 over 白底
	af := float64(a) / max
	out := func(c float64) float64 {
		nc := c / max / af // 还原直通色 0..1
		return nc*af + 1*(1-af)
	}
	return out(float64(r)) * 255, out(float64(g)) * 255, out(float64(bb)) * 255
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clamp8(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(math.Round(v))
}

func writeJPEG(img image.Image, path string) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("创建输出目录: %w", err)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("创建输出文件: %w", err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: quality}); err != nil {
		return fmt.Errorf("编码 JPEG: %w", err)
	}
	return nil
}
