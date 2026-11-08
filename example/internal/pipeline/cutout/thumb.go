package cutout

import (
	"image"

	"golang.org/x/image/draw"
)

// Thumb 等比缩放贴纸图使最长边 = maxEdge（CatmullRom 高质量重采样，
// golang.org/x/image/draw）。已达标的图原样返回（不放大）。
func Thumb(im *image.NRGBA, maxEdge int) *image.NRGBA {
	w, h := im.Rect.Dx(), im.Rect.Dy()
	longest := max(w, h)
	if longest <= maxEdge {
		return im
	}
	var nw, nh int
	if w >= h {
		nw = maxEdge
		nh = int(float64(h)*float64(maxEdge)/float64(w) + 0.5)
	} else {
		nh = maxEdge
		nw = int(float64(w)*float64(maxEdge)/float64(h) + 0.5)
	}
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	draw.CatmullRom.Scale(dst, dst.Bounds(), im, im.Bounds(), draw.Src, nil)
	return dst
}
