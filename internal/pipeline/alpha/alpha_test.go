package alpha

import (
	"image"
	"image/color"
	"testing"
)

func eqBytes(t *testing.T, got []uint8, want []uint8, msg string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: 长度 %d != %d", msg, len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: [%d]=%d want %d", msg, i, got[i], want[i])
		}
	}
}

// crush：a<=64 → 0，其余原样（recipe.py:97-107）。
func TestPreprocessAlphaCrush(t *testing.T) {
	a := []uint8{0, 10, 64, 65, 128, 254, 255}
	PreprocessAlpha(a, DefaultCrush)
	eqBytes(t, a, []uint8{0, 0, 0, 65, 128, 254, 255}, "crush")
}

// 归一化：max=254 → ×255/254，修 gpt-image 254 上限怪癖（probe_alpha.py 附注/
// recipe.py:104-106）。
func TestPreprocessAlphaNormalize254(t *testing.T) {
	a := []uint8{0, 254, 254, 254}
	PreprocessAlpha(a, DefaultCrush)
	eqBytes(t, a, []uint8{0, 255, 255, 255}, "归一化 254→255")
}

// 归一化只动非零值：0 保持 0（背景不被拉亮）。
func TestPreprocessAlphaNormalizeKeepsZero(t *testing.T) {
	a := []uint8{0, 0, 100, 200}
	PreprocessAlpha(a, DefaultCrush)
	// 100*255/200 = 127.5 → 128（四舍五入）；200 → 255。
	eqBytes(t, a, []uint8{0, 0, 128, 255}, "比例缩放")
}

// max 已是 255 → 归一化不动（避免把满 alpha 区二次拉伸；64 仍被 crush）。
func TestPreprocessAlphaNoChangeWhenMax255(t *testing.T) {
	a := []uint8{0, 64, 200, 255}
	PreprocessAlpha(a, DefaultCrush)
	eqBytes(t, a, []uint8{0, 0, 200, 255}, "max=255 不归一化")
}

// crush 后全零 → 不归一化（除零保护）。
func TestPreprocessAlphaAllZero(t *testing.T) {
	a := []uint8{64, 32, 1}
	PreprocessAlpha(a, DefaultCrush)
	eqBytes(t, a, []uint8{0, 0, 0}, "全零")
}

func TestPreprocessImage(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	src.SetNRGBA(0, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 40})  // crush 掉
	src.SetNRGBA(1, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 254}) // → 255
	src.SetNRGBA(2, 0, color.NRGBA{R: 99, G: 98, B: 97, A: 0})
	dst := PreprocessImage(src, DefaultCrush)
	if got := dst.NRGBAAt(0, 0); got.A != 0 || got.R != 10 || got.B != 30 {
		t.Fatalf("crush 像素 = %+v", got)
	}
	if got := dst.NRGBAAt(1, 0); got.A != 255 {
		t.Fatalf("归一化像素 = %+v", got)
	}
	if got := dst.NRGBAAt(2, 0); got.R != 99 {
		t.Fatalf("透明像素 RGB 应原样 = %+v", got)
	}
	// 源图不被原地修改。
	if src.NRGBAAt(1, 0).A != 254 {
		t.Fatal("PreprocessImage 不应改源图")
	}
}

// ---------- 六项探针 ----------

// fixture：透明底 + 实心圆盘（alpha 统一），可选边缘半透明环。
func diskFixture(t *testing.T, size int, alphaVal uint8, midRing bool) *image.NRGBA {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	cx, cy, r := float64(size)/2, float64(size)/2, float64(size)*0.3
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			d := dist(x, y, cx, cy)
			var a uint8 = 0
			switch {
			case d <= r-1:
				a = alphaVal
			case d <= r:
				if midRing {
					a = 200 // 边缘过渡带（半透明）
				} else {
					a = alphaVal
				}
			}
			img.SetNRGBA(x, y, color.NRGBA{R: 120, G: 80, B: 60, A: a})
		}
	}
	return img
}

func dist(x, y int, cx, cy float64) float64 {
	dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
	return sqrt(dx*dx + dy*dy)
}

func sqrt(v float64) float64 { // 二分，避免引 math 到处都是
	if v <= 0 {
		return 0
	}
	lo, hi := 0.0, v+1
	for i := 0; i < 64; i++ {
		mid := (lo + hi) / 2
		if mid*mid <= v {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}

// 全六项 PASS：真透明圆盘（alpha=254 命中 250 基准），边缘抗锯齿属正常。
func TestProbePass(t *testing.T) {
	img := diskFixture(t, 256, 254, true)
	r := Probe(img)
	if r.Verdict != VerdictPass {
		t.Fatalf("verdict = %s, failed=%v\n%+v", r.Verdict, r.FailedNames(), r.Checks)
	}
	if len(r.Checks) != 6 {
		t.Fatalf("六项探针应有 6 项, got %d", len(r.Checks))
	}
	for _, c := range r.Checks {
		if !c.Pass {
			t.Errorf("%s 应 PASS: %+v", c.Name, c)
		}
	}
}

// 全不透明伪装：透明占比 0% → [2] FAIL → 5/6 → WARN。
func TestProbeOpaqueFakeWarn(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i+3] = 255
	}
	r := Probe(img)
	if r.Verdict != VerdictWarn {
		t.Fatalf("verdict = %s（应为 WARN）\n%+v", r.Verdict, r.Checks)
	}
	failed := r.FailedNames()
	if len(failed) != 1 || failed[0] != "transparent_ratio" {
		t.Fatalf("failed = %v", failed)
	}
}

// 宽灰晕 + 半透明泛滥 + 过渡宽爆表 → FAIL（结构化失败原因）。
func TestProbeSemiTransparentFail(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i+3] = 100 // 全图半透明
	}
	r := Probe(img)
	if r.Verdict != VerdictFail {
		t.Fatalf("verdict = %s（应为 FAIL）\n%+v", r.Verdict, r.Checks)
	}
	if len(r.FailedNames()) < 3 {
		t.Fatalf("failed = %v", r.FailedNames())
	}
}

// 游离碎块：主体 + 100px 碎块 → [6] FAIL。
func TestProbeStraySpecks(t *testing.T) {
	img := diskFixture(t, 256, 254, false)
	// 右上角画一个 10×10 碎块（100px > 64px）。
	for y := 5; y < 15; y++ {
		for x := 200; x < 210; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 120, G: 80, B: 60, A: 254})
		}
	}
	r := Probe(img)
	if r.Verdict != VerdictWarn {
		t.Fatalf("verdict = %s（应为 WARN）\n%+v", r.Verdict, r.Checks)
	}
	failed := r.FailedNames()
	if len(failed) != 1 || failed[0] != "stray_components" {
		t.Fatalf("failed = %v", failed)
	}
	for _, c := range r.Checks {
		if c.Name == "stray_components" && c.Value != 1 {
			t.Fatalf("碎块计数 = %v", c.Value)
		}
	}
}

// ≤64px 噪点不算游离碎块（判据：>64px 才计数）。
func TestProbeTinySpeckOK(t *testing.T) {
	img := diskFixture(t, 256, 254, false)
	for y := 5; y < 9; y++ {
		for x := 200; x < 204; x++ {
			img.SetNRGBA(x, y, color.NRGBA{A: 254})
		}
	}
	r := Probe(img)
	if r.Verdict != VerdictPass {
		t.Fatalf("verdict = %s\n%+v", r.Verdict, r.Checks)
	}
}

// 非 NRGBA（无透明通道伪装）→ 第 1 项 FAIL 短路。
func TestProbeNonNRGBA(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	r := Probe(img)
	if r.Verdict != VerdictFail || len(r.Checks) != 1 || r.Checks[0].Name != "rgba_mode" {
		t.Fatalf("应 rgba_mode FAIL 短路: %+v", r)
	}
}
