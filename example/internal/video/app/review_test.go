package videoapp

import (
	"testing"
)

// plan Task 15 Step 1 原文测试：FAIL 坚拒。
func TestReviewFailBlocksComponentPublication(t *testing.T) {
	report := &ReviewReport{Status: ReviewFail, Checks: []ReviewCheck{{Code: "TEXT_OVERFLOW", Status: ReviewFail}}}
	if err := RequirePublishable(report, ""); err == nil {
		t.Fatal("FAIL must block")
	}
	// 文本理由也救不了 FAIL。
	if err := RequirePublishable(report, "I accept this"); err == nil {
		t.Fatal("FAIL must not be overridable by prose")
	}
}

// plan Task 15 Step 1 原文测试：WARN 需要显式理由。
func TestReviewWarnNeedsExplicitReason(t *testing.T) {
	report := &ReviewReport{Status: ReviewWarn}
	if err := RequirePublishable(report, ""); err == nil {
		t.Fatal("WARN needs reason")
	}
	if err := RequirePublishable(report, "accepted static line-boil for this host"); err != nil {
		t.Fatal(err)
	}
}

// plan Task 15 Step 1 原文测试：lineage 必须齐。
func TestReviewLineageLinksSourceVariantAndRender(t *testing.T) {
	source := validComponentSource()
	if err := source.ComputeSourceHash(); err != nil {
		t.Fatal(err)
	}
	variant := variantFor(source, midnightStyle(), Viewport{Width: 960, Height: 540}, 30)
	if err := variant.ComputeVariantHash(); err != nil {
		t.Fatal(err)
	}
	report := &ReviewReport{
		SourceHash:  source.SourceHash,
		VariantHash: variant.VariantHash,
	}
	checks := CheckVariantIdentity(source, variant)
	if report.SourceHash == "" || report.VariantHash == "" {
		t.Fatal("missing lineage")
	}
	for _, c := range checks {
		if c.Status == ReviewFail {
			t.Fatalf("complete lineage must not fail: %+v", c)
		}
	}
}

// nil 报告与空检查表 fail-closed（跑了门但什么都没证明 ≠ 通过）。
func TestReviewNilAndEmptyFailClosed(t *testing.T) {
	if err := RequirePublishable(nil, "anything"); err == nil {
		t.Fatal("nil report must block")
	}
	if AggregateStatus(nil) != ReviewFail {
		t.Fatal("empty checks must aggregate to fail")
	}
	if AggregateStatus([]ReviewCheck{{Code: "A", Status: ReviewPass}}) != ReviewPass {
		t.Fatal("single pass must pass")
	}
	if AggregateStatus([]ReviewCheck{{Code: "A", Status: ReviewWarn}}) != ReviewWarn {
		t.Fatal("single warn must warn")
	}
	if AggregateStatus([]ReviewCheck{
		{Code: "A", Status: ReviewWarn},
		{Code: "B", Status: ReviewFail},
	}) != ReviewFail {
		t.Fatal("fail dominates warn")
	}
}

// capability 检查：非目标 FAIL、普通降级 WARN。
func TestCheckManifestCapabilities(t *testing.T) {
	v := variant("v")
	v.Degraded = []string{"video-frame-sampling", "libass-absent"}
	checks := CheckManifestCapabilities(&v)
	if len(checks) != 2 {
		t.Fatalf("checks=%d want 2", len(checks))
	}
	if checks[0].Status != ReviewFail || checks[0].Code != "CAPABILITY_NON_GOAL" {
		t.Fatalf("non-goal must FAIL: %+v", checks[0])
	}
	if checks[1].Status != ReviewWarn || checks[1].Code != "CAPABILITY_DEGRADED" {
		t.Fatalf("ordinary degradation must WARN: %+v", checks[1])
	}
}

// Tempo 估算检查：估算必 WARN，低置信度点名人工复核。
func TestCheckTempoEstimate(t *testing.T) {
	spec := validSceneSpec()
	spec.Beats = &TempoMap{Segments: []TempoSegment{{ID: "default", StartFrame: 0, BPM: 120, BeatsPerBar: 4}}}
	if checks := CheckTempoEstimate(&spec); len(checks) != 0 {
		t.Fatalf("manual map must not warn: %+v", checks)
	}
	spec.Beats.AnalysisMode = "energy-v1"
	spec.Beats.Estimated = true
	spec.Beats.Confidence = 0.4
	checks := CheckTempoEstimate(&spec)
	if len(checks) != 1 || checks[0].Status != ReviewWarn || checks[0].Code != "TEMPO_ESTIMATE_LOW_CONFIDENCE" {
		t.Fatalf("low confidence must warn hard: %+v", checks)
	}
	spec.Beats.Confidence = 0.9
	checks = CheckTempoEstimate(&spec)
	if len(checks) != 1 || checks[0].Status != ReviewWarn || checks[0].Code != "TEMPO_ESTIMATE" {
		t.Fatalf("estimate must still warn: %+v", checks)
	}
	// 交付审计 R-11：只分析了长轨前段的估算，截断是独立的一条 WARN。
	spec.Beats.Truncated = true
	spec.Beats.AnalyzedSeconds = 600
	checks = CheckTempoEstimate(&spec)
	if len(checks) != 2 || checks[1].Code != "TEMPO_ESTIMATE_TRUNCATED" || checks[1].Status != ReviewWarn {
		t.Fatalf("a truncated analysis must add its own WARN: %+v", checks)
	}
	// 手写谱不可能"被截断"：校验拒绝这个组合。
	spec.Beats.Estimated = false
	spec.Beats.AnalysisMode = ""
	if err := spec.Beats.validate(3600); err == nil {
		t.Fatal("a manual map must not be marked truncated")
	}
}

// IR 地面检查：空文本 WARN、无 src 图像 FAIL、越界锚 FAIL。
func TestCheckIRGround(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	ir.Elements = append(ir.Elements,
		Element{ID: "e1", Type: "text", Text: "  ", X: 0, Y: 0, W: 100, H: 50, Z: 1},
		Element{ID: "e2", Type: "image", X: 0, Y: 0, W: 100, H: 50, Z: 1},
	)
	ir.Effects = append(ir.Effects, Effect{ID: "fx", Type: "pulse", TargetElementID: "e1", AtFrame: intp(99999)})
	checks := CheckIRGround(ir)
	codes := map[string]ReviewStatus{}
	for _, c := range checks {
		codes[c.Code] = c.Status
	}
	if codes["TEXT_EMPTY"] != ReviewWarn {
		t.Fatalf("empty text must warn: %+v", codes)
	}
	if codes["IMAGE_MISSING"] != ReviewFail {
		t.Fatalf("missing image must fail: %+v", codes)
	}
	if codes["ANCHOR_OUT_OF_TIMELINE"] != ReviewFail {
		t.Fatalf("out-of-timeline anchor must fail: %+v", codes)
	}
}
