package videoapp

import (
	"math"
	"testing"
)

func hFloatPtr(v float64) *float64 { return &v }

// plan Task 8 Step 1 原文测试：atFrame=10、duration=10 的 1→2 缩放在中点帧
// 采样 1.5；未设置轴保持默认（opacity 1、translate 0）。
func TestHostTransformSamplesCenteredUniformScale(t *testing.T) {
	tr := &HostTransform{Scale: &ScalarTween{From: 1, To: 2, AtFrame: intp(10), DurationFrames: 10}}
	got := sampleHostTransform(tr, 15)
	if got.Scale != 1.5 {
		t.Fatalf("scale=%v", got.Scale)
	}
	if got.Opacity != 1 || got.TranslateX != 0 {
		t.Fatal("default changed")
	}
}

// plan Task 8 Step 1 原文测试：scale To:0 拒绝（非均匀/越界/非法值全 fail-closed）。
func TestHostTransformRejectsNonUniformOrInvalid(t *testing.T) {
	if err := ValidateHostTransform(&HostTransform{Scale: &ScalarTween{From: 1, To: 0, AtFrame: intp(0), DurationFrames: 10}}, DefaultHostProfile); err == nil {
		t.Fatal("scale zero must fail")
	}
}

// 首前 hold From、末后 hold To（GSAP 绝对 seek 语义）。
func TestHostTransformHoldSemantics(t *testing.T) {
	tr := &HostTransform{Opacity: &ScalarTween{From: 0, To: 1, AtFrame: intp(10), DurationFrames: 10}}
	if got := sampleHostTransform(tr, 5).Opacity; got != 0 {
		t.Fatalf("pre-window must hold From: %v", got)
	}
	if got := sampleHostTransform(tr, 20).Opacity; got != 1 {
		t.Fatalf("post-window must hold To: %v", got)
	}
	if got := sampleHostTransform(tr, 10).Opacity; got != 0 {
		t.Fatalf("start frame is progress 0: %v", got)
	}
	if got := sampleHostTransform(tr, 20+60).Opacity; got != 1 {
		t.Fatalf("far past end keeps holding To: %v", got)
	}
}

// 缓动曲线与 GSAP 同名曲线同公式（JS consumer 用同一套公式自采样，两端
// 字节级一致是任意 seek 顺序画面一致的前提）。
func TestHostTransformEasingCurves(t *testing.T) {
	const tiny = 1e-9
	cases := []struct {
		easing  string
		t, want float64
	}{
		{"linear", 0.5, 0.5},
		{"power1.out", 0.5, 0.75},
		{"power2.out", 0.5, 0.875},
		{"power3.out", 0.5, 1 - math.Pow(0.5, 4)},
		{"power2.inOut", 0.25, 4 * 0.25 * 0.25 * 0.25},
		{"expo.out", 1, 1},
	}
	for _, tc := range cases {
		if got := hostEasingCurve(tc.easing, tc.t); math.Abs(got-tc.want) > tiny {
			t.Errorf("%s(%v)=%v want %v", tc.easing, tc.t, got, tc.want)
		}
	}
	// back.out 过冲：中段必须超过 1。
	if got := hostEasingCurve("back.out", 0.6); got <= 1 {
		t.Errorf("back.out must overshoot mid-tween, got %v", got)
	}
	// 未知 easing（不会通过校验，但采样器必须安全）：退化线性。
	if got := hostEasingCurve("mystery", 0.5); got != 0.5 {
		t.Errorf("unknown easing must fall back to linear, got %v", got)
	}
}

// 平移与多轴同时采样。
func TestHostTransformTranslateAndCombined(t *testing.T) {
	tr := &HostTransform{
		Translate: &PointTween{From: Point{X: 100, Y: 200}, To: Point{X: 300, Y: 400}, AtFrame: intp(0), DurationFrames: 20},
		Opacity:   &ScalarTween{From: 0, To: 1, AtFrame: intp(0), DurationFrames: 10},
		Scale:     &ScalarTween{From: 1, To: 2, AtFrame: intp(10), DurationFrames: 10},
	}
	got := sampleHostTransform(tr, 5)
	if got.TranslateX != 150 || got.TranslateY != 250 {
		t.Fatalf("translate mid: %v,%v", got.TranslateX, got.TranslateY)
	}
	if got.Opacity != 0.5 {
		t.Fatalf("opacity mid: %v", got.Opacity)
	}
	if got.Scale != 1 {
		t.Fatalf("scale must hold From before its own window: %v", got.Scale)
	}
	end := sampleHostTransform(tr, 20)
	if end.TranslateX != 300 || end.TranslateY != 400 || end.Scale != 2 || end.Opacity != 1 {
		t.Fatalf("final state: %+v", end)
	}
}

// nil 变换与 nil tween：恒等态。
func TestHostTransformNilSafe(t *testing.T) {
	if got := sampleHostTransform(nil, 7); got != (HostFrameState{Opacity: 1, Scale: 1}) {
		t.Fatalf("nil transform: %+v", got)
	}
	if got := sampleHostTransform(&HostTransform{}, 7); got != (HostFrameState{Opacity: 1, Scale: 1}) {
		t.Fatalf("empty transform: %+v", got)
	}
}

// 校验矩阵：越界 opacity/scale、非有限值、duration、双锚/缺锚、easing、profile 门。
func TestValidateHostTransformMatrix(t *testing.T) {
	good := func() *HostTransform {
		return &HostTransform{
			Opacity:   &ScalarTween{From: 0, To: 1, AtFrame: intp(0), DurationFrames: 10, Easing: "power2.out"},
			Scale:     &ScalarTween{From: 1, To: 2, AtFrame: intp(0), DurationFrames: 10},
			Translate: &PointTween{From: Point{X: 0, Y: 0}, To: Point{X: 100, Y: 100}, AtFrame: intp(0), DurationFrames: 10},
		}
	}
	if err := ValidateHostTransform(good(), DefaultHostProfile); err != nil {
		t.Fatalf("baseline must pass: %v", err)
	}
	bad := []struct {
		name    string
		mutate  func(*HostTransform)
		profile HostProfile
	}{
		{"opacity above 1", func(x *HostTransform) { x.Opacity.To = 1.5 }, DefaultHostProfile},
		{"opacity negative", func(x *HostTransform) { x.Opacity.From = -0.1 }, DefaultHostProfile},
		{"scale below floor", func(x *HostTransform) { x.Scale.From = 0.05 }, DefaultHostProfile},
		{"scale above cap", func(x *HostTransform) { x.Scale.To = 9 }, DefaultHostProfile},
		{"scale nan", func(x *HostTransform) { x.Scale.To = math.NaN() }, DefaultHostProfile},
		{"translate inf", func(x *HostTransform) { x.Translate.To.X = math.Inf(1) }, DefaultHostProfile},
		{"zero duration", func(x *HostTransform) { x.Scale.DurationFrames = 0 }, DefaultHostProfile},
		{"negative duration", func(x *HostTransform) { x.Scale.DurationFrames = -3 }, DefaultHostProfile},
		{"both anchors", func(x *HostTransform) {
			x.Scale.AtBeat = &BeatRef{Bar: intp(1), Beat: hFloatPtr(0)}
		}, DefaultHostProfile},
		{"no anchor", func(x *HostTransform) { x.Scale.AtFrame = nil }, DefaultHostProfile},
		{"bad easing", func(x *HostTransform) { x.Scale.Easing = "spring(2)" }, DefaultHostProfile},
		{"translate without profile", func(x *HostTransform) {}, HostProfile{AllowOpacity: true, AllowUniformScale: true}},
		{"opacity without profile", func(x *HostTransform) {}, HostProfile{AllowTranslate: true, AllowUniformScale: true}},
		{"scale without profile", func(x *HostTransform) {}, HostProfile{AllowTranslate: true, AllowOpacity: true}},
	}
	for _, tc := range bad {
		tr := good()
		tc.mutate(tr)
		err := ValidateHostTransform(tr, tc.profile)
		if err == nil {
			t.Errorf("%s: must fail", tc.name)
			continue
		}
		if _, ok := err.(*ValidationError); !ok {
			t.Errorf("%s: error must be field-level ValidationError, got %T", tc.name, err)
		}
	}
}

// AtBeat 锚解析：合法节拍锚解析为绝对帧；无节拍网格 fail-closed。
func TestResolveHostTransformBeatAnchor(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30) // Beats 已初始化（120 BPM，bar1=60f）
	tr := &HostTransform{Scale: &ScalarTween{From: 1, To: 2, AtBeat: &BeatRef{Bar: intp(1), Beat: hFloatPtr(0)}, DurationFrames: 10}}
	resolved, err := ResolveHostTransform(tr, ir)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Scale.AtFrame == nil || *resolved.Scale.AtFrame != 60 {
		t.Fatalf("beat anchor must resolve to absolute frame: %+v", resolved.Scale)
	}
	if resolved.Scale.AtBeat != nil {
		t.Fatal("resolved transform must not carry the beat anchor")
	}
	if _, err := ResolveHostTransform(&HostTransform{Scale: &ScalarTween{From: 1, To: 2, AtBeat: &BeatRef{Bar: intp(1), Beat: hFloatPtr(0)}, DurationFrames: 10}}, &IR{Meta: ir.Meta}); err == nil {
		t.Fatal("beat anchor without a grid must fail closed")
	}
	// 原变换不被改写（防御性拷贝）。
	if tr.Scale.AtBeat == nil {
		t.Fatal("input must stay beat-anchored")
	}
}
