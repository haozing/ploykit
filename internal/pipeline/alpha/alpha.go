// Package alpha 是生成图 alpha 通道的后处理与真伪探针（移植自老管线
// pipeline/providers/recipe.py:97-120 与 probe_alpha.py，判据为
// gpt-image-2.5-flare 实测校准值，勿随手改）。
//
// 已知通道怪癖（实测固化）：
//   - alpha 上限 254，永远不到 255 → 不透明基准取 >=250，勿用 ==255；
//   - 归一化（物件区 ×255/max）在白墨派生前修掉 254 上限；
//   - 极淡面纱（S2 剪影型残渣）→ crush：a<=64 → 0。
package alpha

import "image"

// DefaultCrush 默认压碎阈值（rules/pet-sticker.yaml alpha_postprocess.
// crush_threshold 的固化值）：a<=crush → 0，清极淡面纱。
const DefaultCrush = 64

// OpaqueRef 不透明基准。gpt-image alpha 上限 254，基准取 >=250，勿用 ==255。
const OpaqueRef = 250

// PreprocessAlpha 单通道 alpha 标准化（原地修改）：先压碎（a<=crush→0），
// 再归一化（非零值 ×255/max，修 254 上限怪癖；max 已是 255 或全零则不动）。
// 对应 recipe.py:_pp_channel。
func PreprocessAlpha(a []uint8, crush int) {
	var max int
	for _, v := range a {
		if int(v) > max {
			max = int(v)
		}
	}
	// 压碎与归一化分两遍：python 里先 a[a<=thr]=0 再求 max。
	if crush > 0 {
		for i, v := range a {
			if int(v) <= crush {
				a[i] = 0
			}
		}
		max = 0
		for _, v := range a {
			if int(v) > max {
				max = int(v)
			}
		}
	}
	if max <= 0 || max >= 255 {
		return
	}
	for i, v := range a {
		if v == 0 {
			continue
		}
		// 四舍五入（np.round 的实值近似；半值偏差 ≤1/255，视觉无差）。
		s := (2*int(v)*255 + max) / (2 * max)
		if s > 255 {
			s = 255
		}
		a[i] = uint8(s)
	}
}

// PreprocessImage 返回 src 的副本（仅 alpha 通道被标准化，RGB 原样）。
func PreprocessImage(src *image.NRGBA, crush int) *image.NRGBA {
	dst := image.NewNRGBA(src.Rect)
	copy(dst.Pix, src.Pix)
	a := make([]uint8, src.Rect.Dx()*src.Rect.Dy())
	for i := range a {
		a[i] = dst.Pix[i*4+3]
	}
	PreprocessAlpha(a, crush)
	for i, v := range a {
		dst.Pix[i*4+3] = v
	}
	return dst
}
