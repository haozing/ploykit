package assetpipe

import (
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"

	_ "image/jpeg" // 参考图可能是 JPEG

	"golang.org/x/image/draw"

	"myproduct/internal/pipeline/cutout"
)

// LoadImage 读盘并转 *image.NRGBA（PNG / JPEG）。
func LoadImage(path string) (*image.NRGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("assetpipe: 打开图片失败 %s: %w", filepath.Base(path), err)
	}
	defer f.Close()
	src, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("assetpipe: 解码图片失败 %s: %w", filepath.Base(path), err)
	}
	return cutout.ToNRGBA(src), nil
}

// writePNG 把图编码为 PNG 落盘（临时文件 + rename，避免半截文件）。
func writePNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("assetpipe: 创建目录失败: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".write-*.png")
	if err != nil {
		return fmt.Errorf("assetpipe: 创建临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	if err := encodePNG(tmp, img); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("assetpipe: 编码 PNG 失败 %s: %w", filepath.Base(path), err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("assetpipe: 落盘失败 %s: %w", filepath.Base(path), err)
	}
	return nil
}

// encodePNG 把图以 PNG 编码写入 w。
func encodePNG(w io.Writer, img image.Image) error {
	return png.Encode(w, img)
}

// WritePNG 把图编码为 PNG 落盘（临时文件 + rename，避免半截文件）。供 CLI 落盘用。
func WritePNG(path string, img image.Image) error { return writePNG(path, img) }

// FitContain 把 src 等比缩放后放进 maxW×maxH，返回缩放后的图（不补边）。
// 用于 E2 拼图前的归一化。只缩不放（k>=1 原样返回）。
func FitContain(src *image.NRGBA, maxW, maxH int) *image.NRGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	if w <= 0 || h <= 0 {
		return src
	}
	k := float64(maxW) / float64(w)
	if kh := float64(maxH) / float64(h); kh < k {
		k = kh
	}
	if k >= 1 {
		return src
	}
	nw, nh := max(1, int(float64(w)*k)), max(1, int(float64(h)*k))
	dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	return dst
}

// ScaleTo 把 src 精确缩放到 w×h（不保持宽高比——调用方保证比例一致）。
// 用于 G 步生成 2× 壳图（A2 风格壳 1152×864 → 1448×1086，同比 1.2569）。
func ScaleTo(src *image.NRGBA, w, h int) *image.NRGBA {
	if w <= 0 || h <= 0 || src.Rect.Dx() == w && src.Rect.Dy() == h {
		return src
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	return dst
}
