package alpha

import (
	"fmt"
	"image"
	"math"
)

// 六项探针（probe_alpha.py 判据逐条移植，P0 v2 实测校准）：
//   1. RGBA 通道（非 *image.NRGBA → 无真透明通道，伪装嫌疑）
//   2. 透明占比（a==0）在 (5%, 95%)——排除全不透明伪装与全透明废图
//   3. 半透明（1~249）占比 < 5%
//   4. 距不透明基准(>=250)超过 3px 的半透明占比 < 1%（宽灰晕检查）
//   5. 平均过渡宽度（半透明像素数/轮廓周长）<= 5px @1024 基准（按分辨率缩放）
//   6. 游离碎块：a>=128 连通域中非最大且面积 > 64px 的数量 = 0
//
// 判定：全部 PASS / 恰好 1 项 FAIL → WARN（python: sum>=4）/ 其余 → FAIL。

// Verdict 探针判定值。
const (
	VerdictPass = "PASS"
	VerdictWarn = "WARN"
	VerdictFail = "FAIL"
)

// Check 单项探针结果（FAIL 原因结构化返回：name + 实测值 + 判据）。
type Check struct {
	Name     string  `json:"name"`
	Pass     bool    `json:"pass"`
	Value    float64 `json:"value"`
	Criteria string  `json:"criteria"`
	Detail   string  `json:"detail"`
}

// Result 六项探针结果。
type Result struct {
	Verdict string  `json:"verdict"`
	Checks  []Check `json:"checks"`
}

// FailedNames 返回未通过的探针名（结构化失败原因）。
func (r Result) FailedNames() []string {
	var out []string
	for _, c := range r.Checks {
		if !c.Pass {
			out = append(out, c.Name)
		}
	}
	return out
}

// Probe 对一张解码后的贴纸图跑六项探针。img 必须是 *image.NRGBA（PNG 解码
// 透明图的产物）；其他类型判第 1 项 FAIL 并短路（对应 python mode!=RGBA）。
func Probe(img image.Image) Result {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	scale := float64(max(w, h)) / 1024.0

	src, ok := img.(*image.NRGBA)
	if !ok {
		return Result{Verdict: VerdictFail, Checks: []Check{{
			Name: "rgba_mode", Pass: false, Criteria: "解码类型须为 *image.NRGBA（真透明通道）",
			Detail: fmt.Sprintf("got %T（无透明通道，棋盘格/白底伪装嫌疑）", img),
		}}}
	}

	// 提取 alpha 行主序矩阵。
	a := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		row := src.Pix[y*src.Stride : y*src.Stride+w*4]
		for x := 0; x < w; x++ {
			a[y*w+x] = row[x*4+3]
		}
	}
	return probeAlpha(a, w, h, scale)
}

func probeAlpha(a []uint8, w, h int, scale float64) Result {
	total := w * h
	checks := make([]Check, 0, 6)

	// [1] RGBA 通道。
	checks = append(checks, Check{Name: "rgba_mode", Pass: true, Criteria: "解码类型须为 *image.NRGBA（真透明通道）"})

	// [2] 透明占比 ∈ (5%, 95%)。
	var zeroCount int
	for _, v := range a {
		if v == 0 {
			zeroCount++
		}
	}
	t := float64(zeroCount) / float64(total)
	checks = append(checks, Check{
		Name: "transparent_ratio", Pass: t > 0.05 && t < 0.95,
		Value: t, Criteria: "透明占比 ∈ (5%, 95%)",
		Detail: fmt.Sprintf("%.1f%%", t*100),
	})

	// [3] 半透明（1~249）占比 < 5%。
	var midCount int
	opaque := make([]bool, total)
	for i, v := range a {
		if v > 0 && int(v) < OpaqueRef {
			midCount++
		}
		opaque[i] = int(v) >= OpaqueRef
	}
	midRatio := float64(midCount) / float64(total)
	checks = append(checks, Check{
		Name: "mid_ratio", Pass: midRatio < 0.05,
		Value: midRatio, Criteria: fmt.Sprintf("半透明(1~%d)占比 < 5%%", OpaqueRef-1),
		Detail: fmt.Sprintf("%.2f%%", midRatio*100),
	})

	// [4] 距不透明区 >3px 的半透明占比 < 1%（宽灰晕；膨胀半径 3*scale，≥1）。
	it := max(1, int(math.Round(3*scale)))
	near := dilateN(opaque, w, h, it)
	var farMid int
	for i, v := range a {
		if v > 0 && int(v) < OpaqueRef && !near[i] {
			farMid++
		}
	}
	farRatio := float64(farMid) / float64(total)
	checks = append(checks, Check{
		Name: "far_mid_ratio", Pass: farRatio < 0.01,
		Value: farRatio, Criteria: "距不透明区>3px 的半透明占比 < 1%",
		Detail: fmt.Sprintf("%.2f%%", farRatio*100),
	})

	// [5] 平均过渡宽度 = 半透明像素数 / 轮廓周长 <= 5px @1024 基准。
	//     轮廓周长 ≈ 与透明相邻的像素数（python: dilate(a==0,1) & (a>0)）。
	transparent := make([]bool, total)
	for i, v := range a {
		transparent[i] = v == 0
	}
	boundary := dilateN(transparent, w, h, 1)
	var perim int
	for i, v := range a {
		if v > 0 && boundary[i] {
			perim++
		}
	}
	if perim < 1 {
		perim = 1
	}
	width := float64(midCount) / float64(perim)
	checks = append(checks, Check{
		Name: "transition_width", Pass: width <= 5*scale,
		Value: width, Criteria: fmt.Sprintf("平均过渡宽度 <= %.0fpx（5px@1024 基准）", 5*scale),
		Detail: fmt.Sprintf("%.1fpx", width),
	})

	// [6] 游离碎块：a>=128 连通域（8 邻接）中非最大且面积 > 64 的数量 = 0。
	bin := make([]bool, total)
	for i, v := range a {
		bin[i] = int(v) >= 128
	}
	_, comps := label8(bin, w, h)
	var specks int
	if n := len(comps); n > 1 {
		main := 0
		for _, c := range comps {
			if c.Area > main {
				main = c.Area
			}
		}
		for _, c := range comps {
			if c.Area != main && c.Area > 64 {
				specks++
			}
		}
	}
	checks = append(checks, Check{
		Name: "stray_components", Pass: specks == 0,
		Value: float64(specks), Criteria: "游离碎块(>64px)数量 = 0",
		Detail: fmt.Sprintf("%d", specks),
	})

	// 判定（probe_alpha.py:100-107）：全过 PASS；恰 1 项 FAIL → WARN；否则 FAIL。
	failed := 0
	for _, c := range checks {
		if !c.Pass {
			failed++
		}
	}
	switch {
	case failed == 0:
		return Result{Verdict: VerdictPass, Checks: checks}
	case failed == 1:
		return Result{Verdict: VerdictWarn, Checks: checks}
	default:
		return Result{Verdict: VerdictFail, Checks: checks}
	}
}

// dilateN 3×3 方形结构元膨胀 it 次（probe_alpha.py dilate 的 8 邻域语义，
// 方形结构元可分离：横一遍 + 竖一遍 = 3×3 一遍）。
func dilateN(m []bool, w, h int, it int) []bool {
	cur := make([]bool, len(m))
	copy(cur, m)
	for k := 0; k < it; k++ {
		tmp := make([]bool, len(cur))
		// 横向。
		for y := 0; y < h; y++ {
			row := y * w
			for x := 0; x < w; x++ {
				tmp[row+x] = cur[row+x] ||
					(x > 0 && cur[row+x-1]) || (x < w-1 && cur[row+x+1])
			}
		}
		// 纵向。
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				i := y*w + x
				cur[i] = tmp[i] ||
					(y > 0 && tmp[i-w]) || (y < h-1 && tmp[i+w])
			}
		}
	}
	return cur
}

// probeComp 探针内部连通域统计量。
type probeComp struct{ Area int }

// label8 8 邻接连通域标记（栈式 flood fill，仅供探针第 6 项统计面积；
// 探针不需要 bbox，避免与 cutout 包互相依赖）。
func label8(bin []bool, w, h int) ([]int32, []probeComp) {
	labels := make([]int32, len(bin))
	var comps []probeComp
	stack := make([]int, 0, 256)
	for i, on := range bin {
		if !on || labels[i] != 0 {
			continue
		}
		id := int32(len(comps) + 1)
		area := 0
		labels[i] = id
		stack = append(stack[:0], i)
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			area++
			x, y := p%w, p/w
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
						stack = append(stack, np)
					}
				}
			}
		}
		comps = append(comps, probeComp{Area: area})
	}
	return labels, comps
}
