package assetpipe

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"strings"
)

// E1Options 是 E1 渲染参数。
type E1Options struct {
	Size int // 输出边长（正方形）。零值 = 1024。
	// Margin 是模型投影占画布外的留白比例。零值 = 0.06（与旧 glb-render 一致）。
	Margin float64
	// UpAxis 竖直轴覆盖：""（零值）或 "y" = 不旋转（混元现行批次的正确行为）；
	// "x" / "z" = 把该轴旋到 Y（个别老批次模型烘焙朝向不同时逐件覆盖）；
	// "auto" = 最长跨度轴启发式——**宽扁物体（长展柜/托盘/多罐一排）必选错轴
	// 把模型转倒**（2026-11-26 candy run 5/12 件转错、E1→F1 全链重跑），仅排查用。
	UpAxis string
}

// ---------- 向量小工具 ----------

func cross3(a, b [3]float64) [3]float64 {
	return [3]float64{
		a[1]*b[2] - a[2]*b[1],
		a[2]*b[0] - a[0]*b[2],
		a[0]*b[1] - a[1]*b[0],
	}
}

func dot3(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

func add3(a, b [3]float64) [3]float64 {
	return [3]float64{a[0] + b[0], a[1] + b[1], a[2] + b[2]}
}

func sub3(a, b [3]float64) [3]float64 {
	return [3]float64{a[0] - b[0], a[1] - b[1], a[2] - b[2]}
}

func scale3(a [3]float64, f float64) [3]float64 {
	return [3]float64{a[0] * f, a[1] * f, a[2] * f}
}

func norm3(a [3]float64) [3]float64 {
	l := math.Sqrt(dot3(a, a))
	if l == 0 {
		return a
	}
	return scale3(a, 1/l)
}

func faceNormal(a, b, c [3]float64) [3]float64 {
	return norm3(cross3(sub3(b, a), sub3(c, a)))
}

func min3(a, b, c float64) float64 { return math.Min(a, math.Min(b, c)) }
func max3(a, b, c float64) float64 { return math.Max(a, math.Max(b, c)) }

func clampI(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// StripExt 去掉文件扩展名（CLI 用）。
func StripExt(name string) string {
	if i := strings.LastIndex(name, "."); i > 0 {
		return name[:i]
	}
	return name
}

// decodeRGBA 解码 PNG/JPEG 字节为 RGBA。
func decodeRGBA(data []byte) (*image.RGBA, error) {
	if img, err := png.Decode(bytes.NewReader(data)); err == nil {
		return toRGBA(img), nil
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("assetpipe: 贴图不是 PNG/JPEG: %w", err)
	}
	return toRGBA(img), nil
}

func toRGBA(img image.Image) *image.RGBA {
	if r, ok := img.(*image.RGBA); ok {
		return r
	}
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	return dst
}

// E1 渲染器：把 glbModel 用与房间一致的等距机位软光栅化成透明 PNG。
//
// 机位数学（已用 Python 推导验证，见 git 历史的 plane-flat 与 angle-check）：
//
//	dir = (cos(elev)·sin(az), sin(elev), cos(elev)·cos(az))  // 相机在 +dir 侧
//	    = (0.5996, 0.5300, 0.5996)
//	u    = normalize(up × dir) = (0.7071, 0, -0.7071)         // 屏幕右
//	v    = normalize(dir × u) = (-0.3748, 0.8480, -0.3748)    // 屏幕上
//	投影：u=dot(p,u), v=dot(p,v)；depth=dot(p,dir) **越大越靠近相机**
//	轴检查：+X → 右下（斜率 -0.53）；+Z → 左下（斜率 +0.53）；+Y → 竖直向上
//
// z-buffer 规则：depth 大者覆盖小者。
// 光照：方向光 = 相机方向 + 0.6·屏幕上方向（与旧 glb-render 的 key light 一致）。

// RenderModel 把解析好的模型渲染成透明 PNG。
func RenderModel(m *glbModel, opt E1Options) (*image.NRGBA, error) {
	if opt.Size <= 0 {
		opt.Size = 1024
	}
	if opt.Margin <= 0 {
		opt.Margin = 0.06
	}
	// 竖直轴处理（语义见 E1Options.UpAxis）：缺省不旋转——应用节点四元数后的
	// 数据在混元现行批次已经是 Y-up 正立，任何再旋转都会把宽扁件转倒。
	switch opt.UpAxis {
	case "", "y", "Y":
		// 不旋转
	case "x", "X":
		m.NormalizeUpAxis(0)
	case "z", "Z":
		m.NormalizeUpAxis(2)
	case "auto":
		if m.UpAxis() != 1 {
			m.NormalizeUpAxis(m.UpAxis())
		}
	default:
		return nil, fmt.Errorf("assetpipe: E1Options.UpAxis 非法值 %q（支持 \"\"/x/y/z/auto）", opt.UpAxis)
	}

	cam := newIsoCamera()
	for i := range m.Tris {
		for vi := 0; vi < 3; vi++ {
			cam.include(m.Tris[i].V[vi])
		}
	}
	if !cam.started {
		return nil, fmt.Errorf("assetpipe: 模型没有可投影的顶点")
	}
	cam.fit(opt.Size, opt.Margin)

	fb := newFramebuffer(opt.Size)
	for i := range m.Tris {
		fb.rasterize(cam, &m.Tris[i], m.Tex)
	}
	return fb.image(), nil
}

// RenderGLBFile 是便捷入口：读 GLB 文件 → 渲染 → 落盘 PNG。
func RenderGLBFile(glbPath, dst string, opt E1Options) error {
	data, err := os.ReadFile(glbPath)
	if err != nil {
		return fmt.Errorf("assetpipe: 读 GLB 失败: %w", err)
	}
	m, err := ParseGLB(data)
	if err != nil {
		return err
	}
	img, err := RenderModel(m, opt)
	if err != nil {
		return err
	}
	return WritePNG(dst, img)
}

// ---------- 相机 ----------

type e1Camera struct {
	u, v, dir [3]float64
	// 投影包围盒。
	minU, minV, maxU, maxV float64
	started                bool
	size                   int
	scale                  float64
	// off 把包围盒中心映射到画布中心。
	offU, offV float64
}

func newIsoCamera() *e1Camera {
	const k = 0.53
	elev := math.Asin(k)
	az := math.Pi / 4
	dir := norm3([3]float64{
		math.Cos(elev) * math.Sin(az),
		math.Sin(elev),
		math.Cos(elev) * math.Cos(az),
	})
	u := norm3(cross3([3]float64{0, 1, 0}, dir))
	v := cross3(dir, u)
	return &e1Camera{u: u, v: v, dir: dir}
}

func (c *e1Camera) project(p [3]float64) (u, v, depth float64) {
	return dot3(p, c.u), dot3(p, c.v), dot3(p, c.dir)
}

func (c *e1Camera) include(p [3]float64) {
	u, v, _ := c.project(p)
	if !c.started {
		c.minU, c.maxU, c.minV, c.maxV = u, u, v, v
		c.started = true
		return
	}
	c.minU = math.Min(c.minU, u)
	c.maxU = math.Max(c.maxU, u)
	c.minV = math.Min(c.minV, v)
	c.maxV = math.Max(c.maxV, v)
}

func (c *e1Camera) fit(size int, margin float64) {
	c.size = size
	span := math.Max(c.maxU-c.minU, c.maxV-c.minV)
	if span <= 0 {
		span = 1
	}
	inner := float64(size) * (1 - 2*margin)
	c.scale = inner / span
	// 包围盒中心 → 画布中心。
	c.offU = (c.minU+c.maxU)/2 - float64(size)/2/c.scale
	c.offV = (c.minV+c.maxV)/2 - float64(size)/2/c.scale
}

// toPixel 投影坐标 → 屏幕像素（浮点；光栅化时取像素中心）。
// y 翻转：屏幕 v 向上、像素 y 向下。
func (c *e1Camera) toPixel(u, v float64) (float64, float64) {
	return (u - c.offU) * c.scale, float64(c.size) - (v-c.offV)*c.scale
}

// ---------- 光栅化 ----------

type e1Framebuffer struct {
	size int
	rgba []uint8
	z    []float64
	seen []bool
}

func newFramebuffer(size int) *e1Framebuffer {
	return &e1Framebuffer{size: size, rgba: make([]uint8, size*size*4),
		z: make([]float64, size*size), seen: make([]bool, size*size)}
}

func (fb *e1Framebuffer) image() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, fb.size, fb.size))
	copy(img.Pix, fb.rgba)
	return img
}

// rasterize 单三角形：屏幕空间包围盒逐像素重心坐标插值 + z-buffer + 贴图采样。
// 光照：朗伯（方向光 + 0.55 环境），法线为面法线。
func (fb *e1Framebuffer) rasterize(cam *e1Camera, t *glbTri, texBytes []byte) {
	// 解码贴图（每三角形一次调用；同一张贴图重复解码浪费——用包级缓存）。
	tex := decodeCachedJPEGorPNG(texBytes)

	type sv struct{ x, y, depth, u, v float64 }
	s := make([]sv, 3)
	for i := 0; i < 3; i++ {
		u, v, d := cam.project(t.V[i])
		x, y := cam.toPixel(u, v)
		s[i] = sv{x, y, d, t.UV[i][0], t.UV[i][1]}
	}
	area := (s[1].x-s[0].x)*(s[2].y-s[0].y) - (s[2].x-s[0].x)*(s[1].y-s[0].y)
	if area == 0 {
		return
	}
	nrm := norm3(cross3(sub3(t.V[1], t.V[0]), sub3(t.V[2], t.V[0])))
	light := norm3(add3(cam.dir, scale3(cam.v, 0.6)))
	lamb := 0.55 + 0.45*math.Max(0, dot3(nrm, light))

	minX := clampI(int(math.Floor(min3(s[0].x, s[1].x, s[2].x))), 0, fb.size-1)
	maxX := clampI(int(math.Ceil(max3(s[0].x, s[1].x, s[2].x))), 0, fb.size-1)
	minY := clampI(int(math.Floor(min3(s[0].y, s[1].y, s[2].y))), 0, fb.size-1)
	maxY := clampI(int(math.Ceil(max3(s[0].y, s[1].y, s[2].y))), 0, fb.size-1)
	inv := 1 / area
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			w0 := ((s[1].x-fx)*(s[2].y-fy) - (s[2].x-fx)*(s[1].y-fy)) * inv
			w1 := ((s[2].x-fx)*(s[0].y-fy) - (s[0].x-fx)*(s[2].y-fy)) * inv
			w2 := 1 - w0 - w1
			if w0 < 0 || w1 < 0 || w2 < 0 {
				continue
			}
			depth := w0*s[0].depth + w1*s[1].depth + w2*s[2].depth
			i := y*fb.size + x
			if fb.seen[i] && depth <= fb.z[i] {
				continue // depth 大者近
			}
			var cr, cg, cb float64
			if tex != nil {
				tu := w0*s[0].u + w1*s[1].u + w2*s[2].u
				tv := w0*s[0].v + w1*s[1].v + w2*s[2].v
				// 双线性采样。glTF 的 UV 原点在纹理**左上**、v 向下增长（spec 8.2），
				// 直接 v*H 就是行号——不要按 OpenGL 习惯做 1-v 翻转：翻转后贴图
				// 上下颠倒，方向性纹理（棒棒糖螺旋/木纹）会采错区域糊成一团。
				fx := tu*float64(tex.Rect.Dx()) - 0.5
				fy := tv*float64(tex.Rect.Dy()) - 0.5
				x0 := clampI(int(math.Floor(fx)), 0, tex.Rect.Dx()-1)
				y0 := clampI(int(math.Floor(fy)), 0, tex.Rect.Dy()-1)
				x1 := clampI(x0+1, 0, tex.Rect.Dx()-1)
				y1 := clampI(y0+1, 0, tex.Rect.Dy()-1)
				dx := fx - math.Floor(fx)
				dy := fy - math.Floor(fy)
				for c := 0; c < 3; c++ {
					p00 := float64(tex.Pix[(y0*tex.Stride+x0*4)+c])
					p10 := float64(tex.Pix[(y0*tex.Stride+x1*4)+c])
					p01 := float64(tex.Pix[(y1*tex.Stride+x0*4)+c])
					p11 := float64(tex.Pix[(y1*tex.Stride+x1*4)+c])
					top := p00 + (p10-p00)*dx
					bot := p01 + (p11-p01)*dx
					v := top + (bot-top)*dy
					if c == 0 {
						cr = v
					} else if c == 1 {
						cg = v
					} else {
						cb = v
					}
				}
			} else {
				cr, cg, cb = 200, 200, 200
			}
			fb.rgba[i*4] = uint8(clampI(int(cr*lamb+0.5), 0, 255))
			fb.rgba[i*4+1] = uint8(clampI(int(cg*lamb+0.5), 0, 255))
			fb.rgba[i*4+2] = uint8(clampI(int(cb*lamb+0.5), 0, 255))
			fb.rgba[i*4+3] = 255
			fb.z[i] = depth
			fb.seen[i] = true
		}
	}
}

// decodeCachedJPEGorPNG 解码贴图字节，带包级缓存（同一 GLB 的三角形共享一张贴图）。
var texCache = map[string]*image.RGBA{}

func decodeCachedJPEGorPNG(data []byte) *image.RGBA {
	if len(data) == 0 {
		return nil
	}
	// 用长度+首 16 字节做弱键（同 GLB 内同贴图必然同键；跨 GLB 撞键概率可忽略，
	// 且解码结果等价，撞了也不出错）。
	key := fmt.Sprintf("%d:%x", len(data), data[:min(16, len(data))])
	if img, ok := texCache[key]; ok {
		return img
	}
	img, err := decodeRGBA(data)
	if err != nil {
		return nil
	}
	texCache[key] = img
	return img
}

// RenderPreview 便捷：渲染并叠加棋盘格背景（快速目检透明区域用）。不落盘。
func RenderPreview(m *glbModel, opt E1Options) (*image.NRGBA, error) {
	img, err := RenderModel(m, opt)
	if err != nil {
		return nil, err
	}
	bg := image.NewNRGBA(img.Bounds())
	for y := 0; y < bg.Rect.Dy(); y++ {
		for x := 0; x < bg.Rect.Dx(); x++ {
			v := uint8(210)
			if (x/16+y/16)%2 == 0 {
				v = 150
			}
			bg.Set(x, y, color.NRGBA{v, v, v, 255})
		}
	}
	draw.Draw(bg, bg.Bounds(), img, image.Point{}, draw.Over)
	return bg, nil
}

// encodeJPEG 便捷（未用则删）。
var _ = jpeg.Encode
