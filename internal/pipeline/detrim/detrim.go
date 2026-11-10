// Package detrim 是主题背景的去底处理（P1 步骤，docs/template-themes-art-prompt-2026-11-09.md
// §5.4）：把 t2i 背景图四周的奶油外底转成透明（alpha=0），产出双 PNG——「同框版」（画布
// 原尺寸，编辑器场景背景，crop 由返回的不透明 bbox 推导，替代 v1 手调 crop）与「紧裁切
// 版」（营销位：/templates 卡片、homepage hero、preview，+DefaultPad 外扩）。
//
// 算法：从画图边界做 BFS flood-fill，凡与边界参考色（四角+四边中点采样的逐通道中位色）
// RGB 距离 ≤ TOL 的像素判为外底置透明；房间厚墨线轮廓是防渗漏堤坝。与演练稿
//（tmp/detrim.py）逐算法同构——2026-11-09 nativity 背景实测清除 27% 画布、零渗漏后
// 由本包承接为生产实现。
//
// 纪律：纯本地图像处理，零 AI 调用（§5.4「便宜门禁本地先行」原则）；运行时零
// Python/Node 依赖（ThemePack runner 为纯 Go 单二进制，运行时依赖审计见同文档 §5.2）。
package detrim

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
)

// DefaultTOL 外底判定的 RGB 逐通道容差。42 按 nativity 奶油底（#fef5e2）实测标定：
// 覆盖外底的轻微颗粒噪声，同时被房间厚墨线轮廓（深棕 ≈#3a2a1a，蓝通道差 >80）可靠截停。
const DefaultTOL = 42

// DefaultPad 紧裁切版四周外扩像素。
const DefaultPad = 12

// Result 去底结果元数据。
type Result struct {
	BBox    image.Rectangle // 不透明区域（全含边界）——同框版的 crop 推导依据
	Cleared int             // 置透明像素数
}

// Detrim 读 PNG 字节，返回同框版与紧裁切版 PNG 字节。tol ≤0 时取 DefaultTOL。
func Detrim(pngBytes []byte, tol int) (sameCanvas, tight []byte, res Result, err error) {
	if tol <= 0 {
		tol = DefaultTOL
	}
	src, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, nil, res, fmt.Errorf("detrim: decode: %w", err)
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	// 统一转 NRGBA（对位写入 alpha），保留原画布坐标。
	n := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			n.SetNRGBA(x, y, color.NRGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA))
		}
	}

	// 边界参考色：四角 + 四边中点共 8 处采样，逐通道取中位（n=8 取中间两值均值）。
	samples := [8]color.NRGBA{}
	spos := [8][2]int{{2, 2}, {w - 3, 2}, {2, h - 3}, {w - 3, h - 3}, {w / 2, 2}, {w / 2, h - 3}, {2, h / 2}, {w - 3, h / 2}}
	for i, p := range spos {
		samples[i] = n.NRGBAAt(p[0], p[1])
	}
	ref := [3]int{}
	for c := 0; c < 3; c++ {
		vs := make([]int, len(samples))
		for i, s := range samples {
			switch c {
			case 0:
				vs[i] = int(s.R)
			case 1:
				vs[i] = int(s.G)
			case 2:
				vs[i] = int(s.B)
			}
		}
		for i := 0; i < len(vs); i++ {
			for j := i + 1; j < len(vs); j++ {
				if vs[j] < vs[i] {
					vs[i], vs[j] = vs[j], vs[i]
				}
			}
		}
		ref[c] = (vs[3] + vs[4]) / 2
	}
	closeToRef := func(x, y int) bool {
		c := n.NRGBAAt(x, y)
		return abs(int(c.R)-ref[0]) <= tol && abs(int(c.G)-ref[1]) <= tol && abs(int(c.B)-ref[2]) <= tol
	}

	// 边界 BFS flood-fill（与演练稿同构：seen 防重入，四邻域扩散）。
	seen := make([]bool, w*h)
	queue := make([]int, 0, 1024)
	enqueue := func(x, y int) {
		k := y*w + x
		if !seen[k] && closeToRef(x, y) {
			seen[k] = true
			queue = append(queue, k)
		}
	}
	for x := 0; x < w; x++ {
		enqueue(x, 0)
		enqueue(x, h-1)
	}
	for y := 0; y < h; y++ {
		enqueue(0, y)
		enqueue(w-1, y)
	}
	for len(queue) > 0 {
		k := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		x, y := k%w, k/w
		n.Pix[k*4+3] = 0
		res.Cleared++
		if x > 0 {
			enqueue(x-1, y)
		}
		if x < w-1 {
			enqueue(x+1, y)
		}
		if y > 0 {
			enqueue(x, y-1)
		}
		if y < h-1 {
			enqueue(x, y+1)
		}
	}

	// 不透明 bbox（同框版 crop 推导依据）。
	minx, miny, maxx, maxy := w, h, -1, -1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if !seen[y*w+x] {
				if x < minx {
					minx = x
				}
				if x > maxx {
					maxx = x
				}
				if y < miny {
					miny = y
				}
				if y > maxy {
					maxy = y
				}
			}
		}
	}
	if maxx < minx {
		return nil, nil, res, fmt.Errorf("detrim: 全图皆为外底（参考色 #%02x%02x%02x tol=%d）", ref[0], ref[1], ref[2], tol)
	}
	res.BBox = image.Rect(minx, miny, maxx+1, maxy+1)

	if sameCanvas, err = encode(n); err != nil {
		return nil, nil, res, err
	}
	tightRect := image.Rect(
		max(0, minx-DefaultPad), max(0, miny-DefaultPad),
		min(w, maxx+1+DefaultPad), min(h, maxy+1+DefaultPad))
	if tight, err = encode(n.SubImage(tightRect)); err != nil {
		return nil, nil, res, err
	}
	return sameCanvas, tight, res, nil
}

func encode(m image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, m); err != nil {
		return nil, fmt.Errorf("detrim: encode: %w", err)
	}
	return buf.Bytes(), nil
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
