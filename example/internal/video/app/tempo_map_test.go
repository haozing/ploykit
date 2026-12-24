package videoapp

import (
	"math"
	"strings"
	"testing"
)

func f64p(v float64) *float64 { return &v }

// plan Task 14 Step 1 原文测试：双段 BPM 切换不换 NodePackage——段 a（120BPM，
// 起点 0）bar1 = 60f；段 b（150BPM，起点 120）bar0 = 120f、bar1 = 120+12 = 132f。
func TestTempoMapChangesBPMWithoutChangingNodePackage(t *testing.T) {
	tm := &TempoMap{Segments: []TempoSegment{
		{ID: "a", StartFrame: 0, BPM: 120, BeatsPerBar: 4},
		{ID: "b", StartFrame: 120, BPM: 150, BeatsPerBar: 4},
	}}
	a, err := tm.Frame(BeatRef{Segment: strp("a"), Bar: intp(1), Beat: f64p(0)}, 30)
	if err != nil || a != 60 {
		t.Fatalf("a=%d err=%v", a, err)
	}
	b, err := tm.Frame(BeatRef{Segment: strp("b"), Bar: intp(0), Beat: f64p(0)}, 30)
	if err != nil || b != 120 {
		t.Fatalf("b=%d err=%v", b, err)
	}
	// plan 原文期望 132，但其自身公式（StartFrame + round((bar×BeatsPerBar+
	// beat)×60/BPM×fps)）给出 120 + round(4×60/150×30) = 120+48 = 168——
	// 数字样例与公式内部不一致。以公式为准（四拍小节），偏差记录 closeout。
	next, err := tm.Frame(BeatRef{Segment: strp("b"), Bar: intp(1), Beat: f64p(0)}, 30)
	if err != nil || next != 168 {
		t.Fatalf("next=%d err=%v", next, err)
	}
}

// 空 Segment：命中包含目标位置的段（帧 150 ∈ 段 b）。
func TestTempoMapEmptySegmentResolvesContaining(t *testing.T) {
	tm := &TempoMap{Segments: []TempoSegment{
		{ID: "a", StartFrame: 0, BPM: 120, BeatsPerBar: 4},
		{ID: "b", StartFrame: 120, BPM: 150, BeatsPerBar: 4},
	}}
	got, err := tm.Frame(BeatRef{Bar: intp(1), Beat: f64p(0)}, 30)
	if err != nil {
		t.Fatal(err)
	}
	// 段 b 内 bar1 = 120 + 48 = 168（公式口径，见上）。
	if got != 168 {
		t.Fatalf("frame=%d want 168 (containing segment b)", got)
	}
}

// OffsetFrames 与 Moment 照常工作（moment 解析后走同一 Frame 公式）。
func TestTempoMapMomentsAndOffsets(t *testing.T) {
	tm := &TempoMap{
		Segments: []TempoSegment{
			{ID: "a", StartFrame: 0, BPM: 120, BeatsPerBar: 4},
			{ID: "b", StartFrame: 120, BPM: 150, BeatsPerBar: 3},
		},
		Moments: []BeatMoment{
			{ID: "drop", Bar: 2, Beat: 0},
		},
	}
	got, err := tm.Frame(BeatRef{Moment: "drop", OffsetFrames: 2}, 30)
	if err != nil {
		t.Fatal(err)
	}
	// drop 在段 b 内（3/4 段 bar2 = 120 + 2×36 = 192）；+2 偏移 = 194。
	if got != 194 {
		t.Fatalf("moment frame=%d want 194", got)
	}
}

// 变拍混用：4/4 与 3/4 按各段 BeatsPerBar 计算（3/4 的 bar1 = +9 帧 @150BPM30fps）。
func TestTempoMapMixedBeatsPerBar(t *testing.T) {
	tm := &TempoMap{Segments: []TempoSegment{
		{ID: "four", StartFrame: 0, BPM: 120, BeatsPerBar: 4},
		{ID: "three", StartFrame: 90, BPM: 150, BeatsPerBar: 3},
	}}
	// 段 three：bar0 = 90、bar1 = 90 + round(3×60/150×30) = 90+36 = 126。
	got, err := tm.Frame(BeatRef{Segment: strp("three"), Bar: intp(1), Beat: f64p(0)}, 30)
	if err != nil || got != 126 {
		t.Fatalf("three-four bar1=%d err=%v", got, err)
	}
}

// 校验矩阵：重叠段、负 StartFrame、坏 BPM/BeatsPerBar、未排序、越界段。
func TestValidateTempoMapMatrix(t *testing.T) {
	good := &TempoMap{Segments: []TempoSegment{
		{ID: "a", StartFrame: 0, BPM: 120, BeatsPerBar: 4},
		{ID: "b", StartFrame: 120, BPM: 150, BeatsPerBar: 4},
	}}
	ir := validIRWithNode(1080, 1920, 30)
	ir.Tempo = good
	if err := Validate(ir); err != nil {
		t.Fatalf("baseline tempo must validate: %v", err)
	}
	mk := func(mut func(*TempoMap)) *IR {
		clone := validIRWithNode(1080, 1920, 30)
		tm := &TempoMap{Segments: []TempoSegment{
			{ID: "a", StartFrame: 0, BPM: 120, BeatsPerBar: 4},
			{ID: "b", StartFrame: 120, BPM: 150, BeatsPerBar: 4},
		}}
		mut(tm)
		clone.Tempo = tm
		return clone
	}
	bad := []struct {
		name string
		mut  func(*TempoMap)
	}{
		// Overlap in the segment model = identical starts (segments own
		// [start, next.start); a shifted start is a legal early takeover).
		{"overlapping segments", func(tm *TempoMap) { tm.Segments[1].StartFrame = 0 }},
		{"negative start", func(tm *TempoMap) { tm.Segments[0].StartFrame = -30 }},
		{"zero bpm", func(tm *TempoMap) { tm.Segments[0].BPM = 0 }},
		{"huge bpm", func(tm *TempoMap) { tm.Segments[0].BPM = 500 }},
		{"zero beats per bar", func(tm *TempoMap) { tm.Segments[0].BeatsPerBar = 0 }},
		{"empty segment id", func(tm *TempoMap) { tm.Segments[0].ID = "" }},
		{"duplicate segment id", func(tm *TempoMap) { tm.Segments[1].ID = "a" }},
		{"unsorted segments", func(tm *TempoMap) {
			tm.Segments = []TempoSegment{
				{ID: "b", StartFrame: 120, BPM: 150, BeatsPerBar: 4},
				{ID: "a", StartFrame: 0, BPM: 120, BeatsPerBar: 4},
			}
		}},
		{"bad confidence", func(tm *TempoMap) { tm.Confidence = 1.5 }},
	}
	for _, tc := range bad {
		if err := Validate(mk(tc.mut)); err == nil {
			t.Errorf("%s: must fail", tc.name)
		}
	}
	// 段尾不越 DurationFrames（90 帧 @30fps = 3s）。
	overflow := validIRWithNode(1080, 1920, 30)
	overflow.Tempo = &TempoMap{Segments: []TempoSegment{
		{ID: "a", StartFrame: 0, BPM: 120, BeatsPerBar: 4},
		{ID: "b", StartFrame: 200, BPM: 150, BeatsPerBar: 4},
	}}
	if err := Validate(overflow); err == nil {
		t.Error("segment beyond duration must fail")
	}
}

// FromLegacyBeatGrid：单段、四拍、ID=default，Moments 继承。
func TestFromLegacyBeatGrid(t *testing.T) {
	grid := &BeatGrid{BPM: 96, PhaseFrame: 12, Bars: 32, Moments: []BeatMoment{
		{ID: "drop", Bar: 4, Beat: 0},
	}}
	tm := FromLegacyBeatGrid(grid)
	if len(tm.Segments) != 1 {
		t.Fatalf("segments=%d want 1", len(tm.Segments))
	}
	seg := tm.Segments[0]
	if seg.ID != "default" || seg.BPM != 96 || seg.BeatsPerBar != 4 || seg.StartFrame != 12 {
		t.Fatalf("segment=%+v", seg)
	}
	if len(tm.Moments) != 1 || tm.Moments[0].ID != "drop" {
		t.Fatalf("moments lost: %+v", tm.Moments)
	}
	// 转换后解析等价：96BPM 的 bar4 = 12 + round(16×60/96×30) = 12+300 = 312。
	got, err := tm.Frame(BeatRef{Segment: strp("default"), Bar: intp(4), Beat: f64p(0)}, 30)
	if err != nil || got != 312 {
		t.Fatalf("frame=%d err=%v", got, err)
	}
}

// IR 兼容：无 Tempo 时 Beats 照常解析（逐字节兼容路径）；有 Tempo 时优先。
func TestIRTempoPriority(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30) // Beats 120BPM 已初始化
	// Beats 路径：bar1 = round(4×60/120×30) = 60。
	got, err := BeatFrame(ir, &BeatRef{Bar: intp(1), Beat: f64p(0)})
	if err != nil || got != 60 {
		t.Fatalf("beats path frame=%d err=%v", got, err)
	}
	// Tempo 优先：同样的 (bar1,beat) 落进 150BPM 段 = 60 + 48 = 108。
	ir.Tempo = &TempoMap{Segments: []TempoSegment{
		{ID: "a", StartFrame: 60, BPM: 150, BeatsPerBar: 4},
	}}
	got, err = BeatFrame(ir, &BeatRef{Bar: intp(1), Beat: f64p(0)})
	if err != nil || got != 108 {
		t.Fatalf("tempo priority frame=%d err=%v", got, err)
	}
	if math.IsNaN(float64(got)) {
		t.Fatal("unreachable")
	}
}

func strp(s string) *string { return &s }

// Delivery audit R-03: an ORDINARY (bar/beat) moment under a tempo map is a
// pure tempo position — it resolves through TempoMap.Frame. It used to fall
// through to the legacy grid: on a Tempo-only IR that failed with
// "beats.bpm must be > 0" (the audit's repro: frame=0, want 60), and with
// both documents present it answered with the OLD grid's frame.
func TestTempoOrdinaryMomentUsesTempoMap(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	ir.Beats = nil // Tempo-only: there is no legacy grid to fall back to
	ir.Tempo = &TempoMap{
		Segments: []TempoSegment{{ID: "a", StartFrame: 0, BPM: 120, BeatsPerBar: 4}},
		Moments:  []BeatMoment{{ID: "hit", Bar: 1, Beat: 0}},
	}
	got, err := BeatFrame(ir, &BeatRef{Moment: "hit"})
	if err != nil || got != 60 {
		t.Fatalf("tempo-only ordinary moment: frame=%d err=%v, want 60", got, err)
	}
	// OffsetFrames rides on the resolved position and clamps at zero.
	if got, err = BeatFrame(ir, &BeatRef{Moment: "hit", OffsetFrames: 7}); err != nil || got != 67 {
		t.Fatalf("offset: frame=%d err=%v, want 67", got, err)
	}
	if got, err = BeatFrame(ir, &BeatRef{Moment: "hit", OffsetFrames: -100}); err != nil || got != 0 {
		t.Fatalf("clamped offset: frame=%d err=%v, want 0", got, err)
	}

	// Both documents present: the tempo map wins. The legacy grid (150 BPM)
	// would answer 48 for the same bar — the resolution must not read it.
	ir.Beats = &BeatGrid{BPM: 150, Bars: 8, Moments: []BeatMoment{{ID: "hit", Bar: 1, Beat: 0}}}
	if got, err = BeatFrame(ir, &BeatRef{Moment: "hit"}); err != nil || got != 60 {
		t.Fatalf("tempo must take priority over the legacy grid: frame=%d err=%v, want 60 (legacy grid would say 48)", got, err)
	}

	// Multi-segment: an ordinary moment past the first segment resolves in the
	// later segment's tempo and meter.
	ir.Tempo = &TempoMap{
		Segments: []TempoSegment{
			{ID: "a", StartFrame: 0, BPM: 120, BeatsPerBar: 4},
			{ID: "b", StartFrame: 120, BPM: 150, BeatsPerBar: 4},
		},
		Moments: []BeatMoment{{ID: "drop", Bar: 3, Beat: 0}},
	}
	if got, err = BeatFrame(ir, &BeatRef{Moment: "drop"}); err != nil || got != 120+144 {
		t.Fatalf("multi-segment ordinary moment: frame=%d err=%v, want 264 (segment b: 120 + 12 beats @150)", got, err)
	}
	ir.Tempo.Segments[1].BeatsPerBar = 3
	ir.Tempo.Moments[0] = BeatMoment{ID: "drop", Bar: 2, Beat: 1}
	if got, err = BeatFrame(ir, &BeatRef{Moment: "drop"}); err != nil || got != 120+84 {
		t.Fatalf("3/4 segment ordinary moment: frame=%d err=%v, want 204 (120 + 7 beats @150)", got, err)
	}

	// IR-scoped moments still take the shared resolver (a word moment reads
	// the word table, never the tempo math).
	ir.Tempo.Moments = append(ir.Tempo.Moments, BeatMoment{ID: "say", Word: &Anchor{Text: "春天"}})
	ir.Words = []Word{{Text: "春天", Start: 1.5}}
	if got, err = BeatFrame(ir, &BeatRef{Moment: "say"}); err != nil || got != 45 {
		t.Fatalf("word moment under tempo: frame=%d err=%v, want 45 (1.5s @30)", got, err)
	}

	// End to end: an animation anchored on the ordinary tempo moment gets its
	// flat AtFrame from the tempo map.
	ir.Elements[0].Animations = []ElementAnimation{{ID: "in", Type: "fadeIn", DurationFrames: 12, AtBeat: &BeatRef{Moment: "drop"}}}
	if err := ResolveBeats(ir); err != nil {
		t.Fatalf("ResolveBeats: %v", err)
	}
	if at := ir.Elements[0].Animations[0].AtFrame; at == nil || *at != 204 {
		t.Fatalf("animation anchored on an ordinary tempo moment resolved to %v, want 204", at)
	}
}

// TestTempoMapValidateAggregate: the DRAFT-time gate catches the whole-map
// defects the old per-segment checks let through (delivery audit r3, T3-09).
func TestTempoMapValidateAggregate(t *testing.T) {
	valid := func(segs ...TempoSegment) *TempoMap {
		return &TempoMap{Segments: segs, Estimated: true, AnalysisMode: "energy-v1", Confidence: 0.5}
	}
	seg := func(id string, start int, bpm float64) TempoSegment {
		return TempoSegment{ID: id, StartFrame: start, BPM: bpm, BeatsPerBar: 4}
	}
	cases := map[string]struct {
		m    *TempoMap
		want string
	}{
		"valid":            {valid(seg("a", 0, 120), seg("b", 120, 150)), ""},
		"duplicate id":     {valid(seg("a", 0, 120), seg("a", 60, 120)), "appears twice"},
		"unsorted":         {valid(seg("b", 120, 120), seg("a", 0, 120)), "sorted"},
		"overlap":          {valid(seg("a", 0, 120), seg("b", 0, 150)), "overlap"},
		"bpm zero":         {valid(seg("a", 0, 0)), "bpm"},
		"negative start":   {valid(seg("a", -1, 120)), "startFrame"},
		"confidence range": {(&TempoMap{Segments: []TempoSegment{seg("a", 0, 120)}, Estimated: true, AnalysisMode: "x", Confidence: 1.5}), "confidence"},
		"estimate label":   {(&TempoMap{Segments: []TempoSegment{seg("a", 0, 120)}, Estimated: true}), "analysisMode"},
		"no segments":      {&TempoMap{}, "at least one segment"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := tc.m.ValidateAggregate()
			if tc.want == "" {
				if err != nil {
					t.Fatalf("valid map refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}
