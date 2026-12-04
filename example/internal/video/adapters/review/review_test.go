package review

import (
	"context"
	"testing"

	videoapp "myproduct/internal/video/app"
)

// fakeSnapshotter 回放固定 PNG 帧并记录调用。
type fakeSnapshotter struct {
	calls int
}

func (f *fakeSnapshotter) Snapshot(context.Context, videoapp.SnapshotDoc, videoapp.SnapshotSpec) (*videoapp.SnapshotResult, error) {
	f.calls++
	return &videoapp.SnapshotResult{PNG: []byte("frame-png")}, nil
}

// fakeFrames 回放可抽帧（除指定坏 key）。
type fakeFrames struct{ ok bool }

func (f fakeFrames) ExtractFrame(_ context.Context, _ string, _ float64) ([]byte, error) {
	if !f.ok {
		return nil, context.DeadlineExceeded
	}
	return []byte("mp4-frame"), nil
}

// fakeStore 收证据对象。
type fakeStore struct{ keys []string }

func (s *fakeStore) PutEvidence(_ context.Context, key string, _ string, _ []byte) error {
	s.keys = append(s.keys, key)
	return nil
}

func sourceWithHash() videoapp.ComponentSource {
	src := videoapp.ComponentSource{WorkspaceID: "ws", DefinitionRef: "hero@1", Kind: videoapp.ComponentNode}
	_ = src.ComputeSourceHash()
	return src
}

// ReviewComponent：干净变体 PASS；带非目标 capability 的变体 FAIL 坚拒。
func TestReviewComponentStatuses(t *testing.T) {
	r := &GoReviewer{}
	src := sourceWithHash()
	v := videoapp.ComponentVariant{VariantHash: "vh"}
	report, err := r.ReviewComponent(context.Background(), src, v)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != videoapp.ReviewPass {
		t.Fatalf("clean variant must pass: %+v", report)
	}
	if videoapp.RequirePublishable(report, "") != nil {
		t.Fatal("pass must publish")
	}

	v.Degraded = []string{"video-playback"}
	report, err = r.ReviewComponent(context.Background(), src, v)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != videoapp.ReviewFail {
		t.Fatalf("non-goal capability must fail: %+v", report.Status)
	}
	if videoapp.RequirePublishable(report, "accept") == nil {
		t.Fatal("FAIL must not be overridable")
	}
}

// ReviewScene：估算 Tempo WARN + 理由可发布；快照证据入 storagex。
func TestReviewSceneEstimateAndEvidence(t *testing.T) {
	snap := &fakeSnapshotter{}
	store := &fakeStore{}
	spec := videoapp.SceneSpec{SourceHash: "sh"}
	minIR := &videoapp.IR{SchemaVersion: videoapp.IRSchemaVersion,
		Meta: videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 2}}
	r := &GoReviewer{Snapshots: snap, Store: store,
		ProjectScene: func(context.Context, string) (*videoapp.IR, *videoapp.SceneSpec, error) {
			return minIR, &spec, nil
		}}
	spec.Beats = &videoapp.TempoMap{
		Segments:     []videoapp.TempoSegment{{ID: "default", BPM: 120, BeatsPerBar: 4}},
		AnalysisMode: "energy-v1",
		Estimated:    true,
		Confidence:   0.4,
	}
	report, err := r.ReviewScene(context.Background(), "proj-1", spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range report.Checks {
		t.Logf("CHECK %s %s", c.Code, c.Status)
	}
	if report.Status != videoapp.ReviewWarn {
		t.Fatalf("low-confidence estimate must warn: %+v", report.Status)
	}
	if videoapp.RequirePublishable(report, "") == nil {
		t.Fatal("WARN without reason must not publish")
	}
	if videoapp.RequirePublishable(report, "beat-checked by ear") != nil {
		t.Fatal("WARN with reason must publish")
	}
	if len(store.keys) == 0 {
		t.Fatal("snapshot evidence must land in storage")
	}
	if report.Images["contact-sheet"] == "" {
		t.Fatal("report must reference the evidence key")
	}
}

// ReviewRender：可抽帧 PASS、抽帧失败 FAIL（成品证据走编码后真值）。
func TestReviewRenderExtractability(t *testing.T) {
	r := &GoReviewer{Frames: fakeFrames{ok: true}}
	report, err := r.ReviewRender(context.Background(), "render-1")
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != videoapp.ReviewPass {
		t.Fatalf("extractable render must pass: %+v", report.Status)
	}
	if report.RenderID != "render-1" {
		t.Fatalf("render lineage missing: %+v", report)
	}

	r2 := &GoReviewer{Frames: fakeFrames{ok: false}}
	report2, err := r2.ReviewRender(context.Background(), "render-2")
	if err != nil {
		t.Fatal(err)
	}
	if report2.Status != videoapp.ReviewFail {
		t.Fatalf("unextractable render must fail: %+v", report2.Status)
	}
}

// 未接线的桥 fail-closed（不伪称证据）。
func TestReviewUnwiredBridges(t *testing.T) {
	r := &GoReviewer{}
	if _, err := r.ReviewScene(context.Background(), "p", videoapp.SceneSpec{}); err == nil {
		t.Fatal("unwired scene resolver must error")
	}
	if _, err := r.ReviewRender(context.Background(), "r"); err == nil {
		t.Fatal("unwired frame extractor must error")
	}
}
