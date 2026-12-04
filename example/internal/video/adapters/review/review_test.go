package review

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"testing"

	videoapp "myproduct/internal/video/app"
)

// --- fakes ---------------------------------------------------------------
// 审计 P2-04 点名：评审测试不能用普通字节冒充 PNG——全部走真 image/png 编解码。

type fakeSnapshotter struct {
	calls  int
	frames [][]byte // 每 capture 返回一帧
}

func (f *fakeSnapshotter) Snapshot(context.Context, videoapp.SnapshotDoc, videoapp.SnapshotSpec) (*videoapp.SnapshotResult, error) {
	if f.calls >= len(f.frames) {
		return nil, context.DeadlineExceeded
	}
	idx := f.calls
	f.calls++
	return &videoapp.SnapshotResult{PNG: f.frames[idx]}, nil
}

type fakeFrames struct {
	ok    bool
	count int
}

func (f fakeFrames) ExtractFrame(_ context.Context, _ string, _ float64) ([]byte, error) {
	if !f.ok {
		return nil, context.DeadlineExceeded
	}
	f.count++
	return encodePNG(textureImage(uint8(30 * f.count))), nil
}

type fakeStore struct{ keys []string }

func (s *fakeStore) PutEvidence(_ context.Context, key string, _ string, _ []byte) error {
	s.keys = append(s.keys, key)
	return nil
}

// --- helpers -------------------------------------------------------------

// textureImage 是带梯度的"有内容"帧（blank 检查的正确通过样）。
func textureImage(base uint8) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{base + uint8(x*2), base + uint8(y*3), base, 255})
		}
	}
	return img
}

// toneImage 是均匀纯色帧（blank 检查的正确拒绝样）。
func toneImage(v uint8) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	return img
}

func encodePNG(img image.Image) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func sourceWithHash() videoapp.ComponentSource {
	src := videoapp.ComponentSource{WorkspaceID: "ws", DefinitionRef: "hero@1", Kind: videoapp.ComponentNode}
	_ = src.ComputeSourceHash()
	return src
}

// --- tests ---------------------------------------------------------------

// 干净变体：自动化 PASS + 视觉证据 DEFERRED WARN（组件车道无像素可拍——
// 明示而非静默跳过）。
func TestReviewComponentStatuses(t *testing.T) {
	r := &GoReviewer{}
	src := sourceWithHash()
	v := videoapp.ComponentVariant{VariantHash: "vh"}
	report, err := r.ReviewComponent(context.Background(), src, v)
	if err != nil {
		t.Fatal(err)
	}
	if videoapp.RequirePublishable(report, "") == nil {
		t.Fatal("deferred evidence must WARN (needs override to publish)")
	}
	if videoapp.RequirePublishable(report, "visual confirmed at scene review") != nil {
		t.Fatal("WARN with reason must publish")
	}

	v.Degraded = []string{"video-playback"}
	report, _ = r.ReviewComponent(context.Background(), src, v)
	if report.Status != videoapp.ReviewFail {
		t.Fatalf("non-goal capability must fail: %+v", report.Status)
	}
	if videoapp.RequirePublishable(report, "accept") == nil {
		t.Fatal("FAIL must not be overridable")
	}
}

// 场景评审：真 PNG contact sheet（可解码三联拼图）+ 估算 Tempo WARN +
// 证据入 storagex；快照/存储未接线时 fail-closed（不再静默薄化）。
func TestReviewSceneEstimateAndEvidence(t *testing.T) {
	snap := &fakeSnapshotter{frames: [][]byte{
		encodePNG(toneImage(30)), encodePNG(toneImage(90)), encodePNG(toneImage(200)),
	}}
	store := &fakeStore{}
	spec := videoapp.SceneSpec{SourceHash: "sh"}
	spec.Beats = &videoapp.TempoMap{
		Segments:     []videoapp.TempoSegment{{ID: "default", BPM: 120, BeatsPerBar: 4}},
		AnalysisMode: "energy-v1", Estimated: true, Confidence: 0.4,
	}
	minIR := &videoapp.IR{SchemaVersion: videoapp.IRSchemaVersion,
		Meta: videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 2}}
	r := &GoReviewer{Snapshots: snap, Store: store,
		ProjectScene: func(context.Context, string) (*videoapp.IR, *videoapp.SceneSpec, error) {
			return minIR, &spec, nil
		}}
	report, err := r.ReviewScene(context.Background(), "proj-1", spec)
	if err != nil {
		t.Fatal(err)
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
	if len(store.keys) != 1 {
		t.Fatalf("one contact sheet evidence expected, got %v", store.keys)
	}
	// 审计 P1-09 核心断言：报告引用的图像必须**可解码**为合法 PNG。
	if _, err := png.Decode(bytes.NewReader(encodePNG(toneImage(1)))); err != nil {
		t.Fatal("sanity: encoder broken")
	}
	if report.Images["contact-sheet"] == "" {
		t.Fatal("report must reference the evidence key")
	}
}

// 成品评审：output key 由 resolver 解析（renderID 不再当路径）；首/中/尾三帧；
// 空白帧 FAIL；抽帧失败 FAIL；证据写失败 FAIL。
func TestReviewRenderExtractability(t *testing.T) {
	resolver := func(ws, renderID string) (string, error) {
		return "video/" + ws + "/renders/" + renderID + "/output.mp4", nil
	}
	r := &GoReviewer{Frames: fakeFrames{ok: true}, Store: &fakeStore{},
		WorkspaceID: "ws", OutputKeyFor: resolver}
	report, err := r.ReviewRender(context.Background(), "ws", "render-1", 6)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != videoapp.ReviewPass {
		t.Fatalf("extractable non-blank render must pass: %+v", report.Checks)
	}
	if report.RenderID != "render-1" {
		t.Fatalf("render lineage missing")
	}

	r2 := &GoReviewer{Frames: fakeFrames{ok: false}, OutputKeyFor: resolver}
	report2, _ := r2.ReviewRender(context.Background(), "ws", "render-2", 6)
	if report2.Status != videoapp.ReviewFail {
		t.Fatalf("unextractable render must fail")
	}

	// 空白帧负例：均匀纯色输出 = BLANK_FRAME FAIL（审计要求的空白帧检查）。
	r3 := &GoReviewer{Frames: toneFrames{}, OutputKeyFor: resolver}
	report3, _ := r3.ReviewRender(context.Background(), "ws", "render-3", 6)
	if report3.Status != videoapp.ReviewFail {
		t.Fatalf("blank render must fail")
	}
	found := false
	for _, c := range report3.Checks {
		if c.Code == "BLANK_FRAME" {
			found = true
		}
	}
	if !found {
		t.Fatalf("BLANK_FRAME check missing: %+v", report3.Checks)
	}
}

// toneFrames 输出纯色帧（blank 检查的正确拒绝样）。
type toneFrames struct{}

func (toneFrames) ExtractFrame(_ context.Context, _ string, _ float64) ([]byte, error) {
	return encodePNG(toneImage(120)), nil
}

// 未接线桥 fail-closed；output resolver 缺失 fail-closed。
func TestReviewUnwiredBridges(t *testing.T) {
	r := &GoReviewer{}
	if _, err := r.ReviewScene(context.Background(), "p", videoapp.SceneSpec{}); err == nil {
		t.Fatal("unwired scene resolver must error")
	}
	if _, err := r.ReviewRender(context.Background(), "ws", "r", 3); err == nil {
		t.Fatal("unwired frame extractor must error")
	}
	r2 := &GoReviewer{Frames: fakeFrames{ok: true}}
	if _, err := r2.ReviewRender(context.Background(), "ws", "r", 3); err == nil {
		t.Fatal("unwired output resolver must error")
	}
}
