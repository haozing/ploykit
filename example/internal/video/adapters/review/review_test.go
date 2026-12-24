package review

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/haozing/ploykit/platform/storagex"

	videoapp "myproduct/internal/video/app"
)

// --- fakes ---------------------------------------------------------------
// 审计 P2-04 点名：评审测试不能用普通字节冒充 PNG——全部走真 image/png 编解码。

// fakeSnapshotter photographs a deterministic frame per frame number (a
// gradient tinted by the frame) and remembers every document it was asked to
// capture — the assertion that the evidence lane photographs the REAL
// projection, not an empty document.
type fakeSnapshotter struct {
	mu    sync.Mutex
	docs  []videoapp.SnapshotDoc
	specs []videoapp.SnapshotSpec
	blank bool
	err   error
}

func (f *fakeSnapshotter) Snapshot(_ context.Context, doc videoapp.SnapshotDoc, spec videoapp.SnapshotSpec) (*videoapp.SnapshotResult, error) {
	f.mu.Lock()
	f.docs = append(f.docs, doc)
	f.specs = append(f.specs, spec)
	blank, err := f.blank, f.err
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	// The capture honors the requested canvas at 1/8 (tests stay small; the
	// composites' geometry stays proportional to the real thing).
	w, h := spec.Width/captureShrink, spec.Height/captureShrink
	if w < 1 || h < 1 {
		w, h = 64, 32
	}
	if blank {
		return &videoapp.SnapshotResult{PNG: encodePNG(toneCanvas(w, h, 60)), Frame: spec.Frame}, nil
	}
	return &videoapp.SnapshotResult{PNG: encodePNG(textureCanvas(w, h, uint8(20+spec.Frame*7))), Frame: spec.Frame}, nil
}

// captureShrink is the fake's canvas reduction factor.
const captureShrink = 8

func textureCanvas(w, h int, base uint8) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{base + uint8(x*2%200), base + uint8(y*3%200), base, 255})
		}
	}
	return img
}

func toneCanvas(w, h int, v uint8) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	return img
}

// htmlOf returns the projection the n-th capture photographed.
func (f *fakeSnapshotter) htmlOf(t *testing.T, n int) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if n >= len(f.docs) {
		t.Fatalf("capture %d never happened (%d captures)", n, len(f.docs))
	}
	return string(f.docs[n].HTML)
}

func (f *fakeSnapshotter) scopeOf(t *testing.T, n int) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.docs[n].CacheScope
}

// memStore is an in-memory storagex.Store: the artifact the preview reads,
// the evidence the reviewer writes and (for the render lane) the encoded
// output the frame extractor materializes.
type memStore struct {
	objects map[string][]byte
	failPut bool
}

func newMemStore() *memStore { return &memStore{objects: map[string][]byte{}} }

func (s *memStore) Put(_ context.Context, key, _ string, r io.Reader) (storagex.Object, error) {
	if s.failPut {
		return storagex.Object{}, errors.New("disk full")
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return storagex.Object{}, err
	}
	s.objects[key] = data
	return storagex.Object{Key: key, Size: int64(len(data))}, nil
}

func (s *memStore) Open(_ context.Context, key string) (io.ReadCloser, storagex.Object, error) {
	data, ok := s.objects[key]
	if !ok {
		return nil, storagex.Object{}, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(data)), storagex.Object{Key: key, Size: int64(len(data))}, nil
}

func (s *memStore) List(context.Context, string) ([]storagex.Object, error) { return nil, nil }
func (s *memStore) Delete(context.Context, string) error                    { return nil }
func (s *memStore) DeleteMulti(context.Context, ...string) error            { return nil }
func (s *memStore) URL(key string) string                                   { return "/" + key }
func (s *memStore) Presign(_ context.Context, key string, _ time.Duration) (string, error) {
	return "/" + key, nil
}

// fakeFrames extracts a textured (non-blank) frame and records what it was
// asked to read — the materialized path must exist while it is read.
type fakeFrames struct {
	blank  bool
	garble bool
	err    error
	paths  []string
	exists []bool
}

func (f *fakeFrames) ExtractFrame(_ context.Context, path string, _ float64) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	_, statErr := os.Stat(path)
	f.paths = append(f.paths, path)
	f.exists = append(f.exists, statErr == nil)
	if f.garble {
		return []byte("not a png"), nil
	}
	if f.blank {
		return encodePNG(toneImage(120)), nil
	}
	return encodePNG(textureImage(40)), nil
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

// goIRVariant seeds a persisted go-ir variant (a small native text card) in
// store: the snapshot object at its GoIRVariantKeys shape with a consistent
// hash twin — what the compile lane leaves behind.
func goIRVariant(t *testing.T, store *memStore, ws, variantHash string, durationSec float64) *videoapp.ComponentVariant {
	t.Helper()
	snapshot := videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: 640, Height: 360, DurationSec: durationSec},
		Script:        "evidence fixture",
		Beats:         &videoapp.BeatGrid{BPM: 120, Bars: 8},
		Elements: []videoapp.Element{{
			ID: "title", Type: videoapp.ElementText, Role: "title",
			Text: "证据夹具",
			X:    40, Y: 120, W: 560, H: 80, Z: 5,
			FontSize: 48,
		}},
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	semantic, err := videoapp.SemanticBundleHash(raw)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	v := &videoapp.ComponentVariant{
		ID: "var-" + variantHash[:8], WorkspaceID: ws, VariantHash: variantHash,
		SourceHash: strings.Repeat("11", 32), ArtifactKind: videoapp.ArtifactKindGoIR,
		BundleHash: semantic, BundleBytesSHA256: hex.EncodeToString(sum[:]),
		FPS: 30, Viewport: videoapp.Viewport{Width: 640, Height: 360},
	}
	v.BundleKey, v.ManifestKey = videoapp.GoIRVariantKeys(ws, variantHash)
	store.objects[v.BundleKey] = raw
	return v
}

// --- component lane ------------------------------------------------------

// 作者期独立预览：从一个已落盘变体出发，拍出 contact sheet + motion strip +
// 关键帧，全部是真 PNG、落在该变体的租户前缀下、摘要自洽（VerifyEvidence
// 通过）；拍摄的是真实投影文档，不是空页面。
func TestReviewComponentCollectsStandaloneEvidence(t *testing.T) {
	store := newMemStore()
	v := goIRVariant(t, store, "ws-evidence", strings.Repeat("ab", 32), 3)
	snap := &fakeSnapshotter{}
	r := &GoReviewer{Snapshots: snap, Store: store}

	report, err := r.ReviewComponent(context.Background(), "ws-evidence", v)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != videoapp.ReviewPass {
		t.Fatalf("a textured native card must pass its automated + evidence checks: %+v", report.Checks)
	}
	prefix := videoapp.ReviewEvidencePrefix("ws-evidence", videoapp.EvidenceKindVariant, v.VariantHash)
	want := map[string]bool{"contact-sheet": true, "motion-strip": true, "key-00": true, "key-01": true, "key-02": true}
	if len(report.Images) != len(want) {
		t.Fatalf("evidence set = %v, want %v", report.Images, want)
	}
	for name, key := range report.Images {
		if !want[name] || !strings.HasPrefix(key, prefix) {
			t.Fatalf("image %q at %s is outside this variant's evidence set/prefix %s", name, key, prefix)
		}
		if _, derr := png.Decode(bytes.NewReader(store.objects[key])); derr != nil {
			t.Fatalf("evidence %s is not a decodable PNG: %v", key, derr)
		}
		sum := sha256.Sum256(store.objects[key])
		if report.ImageHashes[name] != hex.EncodeToString(sum[:]) {
			t.Fatalf("image %s hash record disagrees with the stored bytes", name)
		}
	}
	// Geometry: three native key frames side by side; the strip shows eight
	// downscaled tiles with gaps.
	cw, ch := 640/captureShrink, 360/captureShrink
	sheet, _ := png.Decode(bytes.NewReader(store.objects[report.Images["contact-sheet"]]))
	if sheet.Bounds().Dx() != cw*contactSheetFrames || sheet.Bounds().Dy() != ch {
		t.Fatalf("contact sheet = %v, want %d native captures side by side (%dx%d)", sheet.Bounds(), contactSheetFrames, cw*contactSheetFrames, ch)
	}
	strip, _ := png.Decode(bytes.NewReader(store.objects[report.Images["motion-strip"]]))
	tile := cw / motionStripScale
	if strip.Bounds().Dx() != tile*motionStripFrames+stripGap*(motionStripFrames-1) {
		t.Fatalf("motion strip width = %d, want %d", strip.Bounds().Dx(), tile*motionStripFrames+stripGap*(motionStripFrames-1))
	}
	// The strip tiles DIFFER (the fake tints by frame): the one image that
	// proves something moves is not eight copies of one frame.
	if strip.Bounds().Dx() > 0 && !stripHasVariation(strip) {
		t.Fatal("motion strip tiles are identical — the strip photographed one frame eight times")
	}
	// Digest self-consistency: the byte-level gate accepts this evidence.
	if report.EvidenceDigest == "" {
		t.Fatal("report must carry its evidence digest")
	}
	probe := *v
	probe.Review, _ = json.Marshal(report)
	if err := videoapp.VerifyEvidence(context.Background(), store, &probe); err != nil {
		t.Fatalf("VerifyEvidence must accept the reviewer's own evidence: %v", err)
	}
	// The photographs are of the REAL projection: the document carries the
	// variant's IR, and the capture cache is scoped to this tenant + variant.
	if html := snap.htmlOf(t, 0); !strings.Contains(html, "证据夹具") || !strings.Contains(html, "<html") {
		t.Fatalf("the evidence lane photographed something other than the projected preview (%d bytes)", len(html))
	}
	if scope := snap.scopeOf(t, 0); scope != "ws-evidence/variants/"+v.VariantHash {
		t.Fatalf("capture cache scope = %q, want tenant + variant scoped", scope)
	}
}

// stripHasVariation reports whether two strip tiles differ.
func stripHasVariation(strip image.Image) bool {
	b := strip.Bounds()
	tile := b.Dx() / motionStripFrames
	mid := b.Dy() / 2
	for x := 0; x < tile; x++ {
		if strip.At(b.Min.X+x, mid) != strip.At(b.Min.X+tile+stripGap+x, mid) {
			return true
		}
	}
	return false
}

// 没有截图桥：明示 WARN、零图像——结构门禁拒绝发布（不是静默 PASS）。
func TestReviewComponentWithoutBridgeIsUnreviewable(t *testing.T) {
	r := &GoReviewer{}
	v := &videoapp.ComponentVariant{WorkspaceID: "ws", VariantHash: strings.Repeat("ab", 32), SourceHash: strings.Repeat("11", 32)}
	report, err := r.ReviewComponent(context.Background(), "ws", v)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != videoapp.ReviewWarn || len(report.Images) != 0 {
		t.Fatalf("no bridge must be an explicit WARN with no evidence, got %s / %v", report.Status, report.Images)
	}
	if err := videoapp.ReviewAllowsPublish(mustJSON(report)); err == nil {
		t.Fatal("a report without evidence must never satisfy the publication gate")
	}
	found := false
	for _, c := range report.Checks {
		if c.Code == "VISUAL_EVIDENCE_UNAVAILABLE" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the unavailable-evidence check is missing: %+v", report.Checks)
	}
}

// 全部探针帧近乎单色：证据照常生成，但报告带 WARN（必须有人看过才能发布）。
func TestReviewComponentBlankEvidenceWarns(t *testing.T) {
	store := newMemStore()
	v := goIRVariant(t, store, "ws", strings.Repeat("ab", 32), 3)
	r := &GoReviewer{Snapshots: &fakeSnapshotter{blank: true}, Store: store}
	report, err := r.ReviewComponent(context.Background(), "ws", v)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != videoapp.ReviewWarn || len(report.Images) == 0 {
		t.Fatalf("blank evidence must WARN with the images still on the report, got %s / %v", report.Status, report.Images)
	}
	codes := map[bool]bool{}
	for _, c := range report.Checks {
		if c.Code == "VISUAL_EVIDENCE_BLANK" && c.Status == videoapp.ReviewWarn {
			codes[true] = true
		}
	}
	if !codes[true] {
		t.Fatalf("VISUAL_EVIDENCE_BLANK warn missing: %+v", report.Checks)
	}
}

// 基础设施故障（截图桥报错、存储写失败）是 ERROR 而不是 verdict：调用方保持
// draft 重试——浏览器崩一次不该把变体永久 rejected。
func TestReviewComponentInfrastructureFailureIsAnErrorNotAVerdict(t *testing.T) {
	store := newMemStore()
	v := goIRVariant(t, store, "ws", strings.Repeat("ab", 32), 3)

	if report, err := (&GoReviewer{Snapshots: &fakeSnapshotter{err: context.DeadlineExceeded}, Store: store}).
		ReviewComponent(context.Background(), "ws", v); err == nil || report != nil {
		t.Fatalf("a capture failure must be an error with no report, got %+v / %v", report, err)
	}
	store.failPut = true
	if report, err := (&GoReviewer{Snapshots: &fakeSnapshotter{}, Store: store}).
		ReviewComponent(context.Background(), "ws", v); err == nil || report != nil {
		t.Fatalf("an evidence-store failure must be an error with no report, got %+v / %v", report, err)
	}
}

// 租户边界（R-15 #2）：工作区显式传入且必须与行一致——跨租户评审请求直接
// 拒绝，且不落任何证据对象。
func TestReviewComponentRefusesWorkspaceMismatch(t *testing.T) {
	store := newMemStore()
	v := goIRVariant(t, store, "ws-a", strings.Repeat("ab", 32), 3)
	r := &GoReviewer{Snapshots: &fakeSnapshotter{}, Store: store}
	if _, err := r.ReviewComponent(context.Background(), "ws-b", v); err == nil {
		t.Fatal("reviewing ws-a's variant as ws-b must be refused")
	}
	if _, err := r.ReviewComponent(context.Background(), "", v); err == nil {
		t.Fatal("an empty workspace must be refused")
	}
	for key := range store.objects {
		if strings.Contains(key, "/review/") {
			t.Fatalf("a refused review must write no evidence, found %s", key)
		}
	}
	// The same instance reviews several tenants, each under its own prefix.
	vB := goIRVariant(t, store, "ws-b", strings.Repeat("cd", 32), 3)
	if _, err := r.ReviewComponent(context.Background(), "ws-a", v); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReviewComponent(context.Background(), "ws-b", vB); err != nil {
		t.Fatal(err)
	}
	for key := range store.objects {
		ws, kind, _, ok := videoapp.EvidenceOwner(key)
		if !ok {
			continue
		}
		if kind != videoapp.EvidenceKindVariant || (ws != "ws-a" && ws != "ws-b") {
			t.Fatalf("evidence landed under the wrong tenant/kind: %s", key)
		}
	}
}

// 非目标能力照旧 FAIL（自动化硬门在证据之前就成立）。
func TestReviewComponentNonGoalCapabilityFails(t *testing.T) {
	store := newMemStore()
	v := goIRVariant(t, store, "ws", strings.Repeat("ab", 32), 3)
	v.Degraded = []string{"video-playback"}
	r := &GoReviewer{Snapshots: &fakeSnapshotter{}, Store: store}
	report, err := r.ReviewComponent(context.Background(), "ws", v)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != videoapp.ReviewFail {
		t.Fatalf("non-goal capability must fail: %s", report.Status)
	}
	if videoapp.RequirePublishable(report, "accept") == nil {
		t.Fatal("FAIL must not be overridable")
	}
}

// --- scene lane ----------------------------------------------------------

// 场景评审：真 PNG contact sheet（三联拼图）+ 估算 Tempo WARN + 证据入租户
// 前缀；桥未接线是报告上的 FAIL（fail-closed，不再静默薄化）。
func TestReviewSceneEstimateAndEvidence(t *testing.T) {
	snap := &fakeSnapshotter{}
	store := newMemStore()
	spec := videoapp.SceneSpec{SourceHash: "sh"}
	spec.Beats = &videoapp.TempoMap{
		Segments:     []videoapp.TempoSegment{{ID: "default", BPM: 120, BeatsPerBar: 4}},
		AnalysisMode: "energy-v1", Estimated: true, Confidence: 0.4,
	}
	minIR := &videoapp.IR{SchemaVersion: videoapp.IRSchemaVersion,
		Meta: videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 2}}
	r := &GoReviewer{Snapshots: snap, Store: store}
	report, err := r.ReviewScene(context.Background(), "ws", "proj-1", minIR, &spec)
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
	key := report.Images["contact-sheet"]
	if key != videoapp.ReviewEvidenceKey("ws", videoapp.EvidenceKindProject, "proj-1", "contact-sheet") {
		t.Fatalf("contact sheet key = %q, want the project's tenant-scoped evidence key", key)
	}
	sheet, derr := png.Decode(bytes.NewReader(store.objects[key]))
	if derr != nil {
		t.Fatalf("stored contact sheet is not a decodable PNG: %v", derr)
	}
	if sheet.Bounds().Dx() != 1080/captureShrink*contactSheetFrames {
		t.Fatalf("contact sheet = %v, want three native frames side by side", sheet.Bounds())
	}
	// The scene lane photographs the REAL projection of the IR.
	if html := snap.htmlOf(t, 0); !strings.Contains(html, "<html") || !strings.Contains(html, `"fps":30`) {
		t.Fatal("the scene lane must photograph the projected IR document")
	}

	// Unwired bridges: a FAIL on the report (advisory artifact, fail closed).
	failed, err := (&GoReviewer{}).ReviewScene(context.Background(), "ws", "proj-2", minIR, nil)
	if err != nil {
		t.Fatalf("an unwired scene lane is a FAIL report, not an error: %v", err)
	}
	if failed.Status != videoapp.ReviewFail {
		t.Fatalf("unwired scene evidence must FAIL the report, got %s", failed.Status)
	}
	if _, err := r.ReviewScene(context.Background(), "ws", "", minIR, nil); err == nil {
		t.Fatal("a scene review without a project id must be refused")
	}
}

// --- render lane ---------------------------------------------------------

// 成品评审：从 STORAGE KEY 物化后抽帧（首/中/尾）；可解码非空白 → PASS 且
// 证据入租户前缀；空白帧 FAIL；不可解码帧 FAIL；抽帧桥故障是 error。
func TestReviewRenderExtractability(t *testing.T) {
	outputKey := "video/ws/renders/render-1/output.mp4"
	store := newMemStore()
	store.objects[outputKey] = []byte("fake mp4 bytes")
	r := &GoReviewer{Frames: &fakeFrames{}, Store: store}
	report, err := r.ReviewRender(context.Background(), "ws", "render-1", outputKey, 6)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != videoapp.ReviewPass {
		t.Fatalf("extractable non-blank render must pass: %+v", report.Checks)
	}
	if report.RenderID != "render-1" {
		t.Fatal("render lineage missing")
	}
	if len(report.Images) != 3 {
		t.Fatalf("early/middle/late frames expected, got %v", report.Images)
	}
	for name, key := range report.Images {
		if !strings.HasPrefix(key, videoapp.ReviewEvidencePrefix("ws", videoapp.EvidenceKindRender, "render-1")) {
			t.Fatalf("frame %s landed at %s, outside the render's evidence prefix", name, key)
		}
		if _, ok := store.objects[key]; !ok {
			t.Fatalf("frame %s was not stored", name)
		}
	}

	blank, err := (&GoReviewer{Frames: &fakeFrames{blank: true}, Store: store}).
		ReviewRender(context.Background(), "ws", "render-3", outputKey, 6)
	if err != nil {
		t.Fatal(err)
	}
	if blank.Status != videoapp.ReviewFail || !hasCheck(blank, "BLANK_FRAME") {
		t.Fatalf("blank render must fail with BLANK_FRAME: %+v", blank.Checks)
	}

	garbled, err := (&GoReviewer{Frames: &fakeFrames{garble: true}, Store: store}).
		ReviewRender(context.Background(), "ws", "render-4", outputKey, 6)
	if err != nil {
		t.Fatal(err)
	}
	if garbled.Status != videoapp.ReviewFail || !hasCheck(garbled, "MP4_FRAME_UNDECODABLE") {
		t.Fatalf("undecodable frames must fail the render: %+v", garbled.Checks)
	}
	if len(garbled.Images) != 0 {
		t.Fatalf("undecodable bytes must never become evidence: %v", garbled.Images)
	}

	if _, err := (&GoReviewer{Frames: &fakeFrames{err: errors.New("ffmpeg exploded")}, Store: store}).
		ReviewRender(context.Background(), "ws", "render-5", outputKey, 6); err == nil {
		t.Fatal("a failing extraction bridge must be an error, not a verdict")
	}
	if _, err := (&GoReviewer{Store: store}).ReviewRender(context.Background(), "ws", "render-6", outputKey, 6); err == nil {
		t.Fatal("an unwired frame extractor must error")
	}
	if _, err := (&GoReviewer{Frames: &fakeFrames{}}).ReviewRender(context.Background(), "ws", "render-7", outputKey, 6); err == nil {
		t.Fatal("an unwired storage (nothing to materialize from) must error")
	}
	if _, err := (&GoReviewer{Frames: &fakeFrames{}, Store: store}).ReviewRender(context.Background(), "ws", "render-8", "", 6); err == nil {
		t.Fatal("a missing output key must error")
	}
}

func hasCheck(report *videoapp.ReviewReport, code string) bool {
	for _, c := range report.Checks {
		if c.Code == code {
			return true
		}
	}
	return false
}

// R-15 #5：短片的探针时刻去重、非负、落在片长内，且永远至少一个。
func TestRenderProbeTimesShortClips(t *testing.T) {
	for _, d := range []float64{0.05, 0.2, 0.5, 1, 1.4, 2, 3, 6, 600} {
		times, err := videoapp.RenderProbeTimes(d)
		if err != nil {
			t.Fatalf("duration %v: %v", d, err)
		}
		if len(times) == 0 || len(times) > 3 {
			t.Fatalf("duration %v: want 1-3 probe times, got %v", d, times)
		}
		for i, sec := range times {
			if sec < 0 || sec > d {
				t.Fatalf("duration %v: probe %v outside [0, duration]", d, times)
			}
			if i > 0 && sec <= times[i-1] {
				t.Fatalf("duration %v: probes %v are not strictly increasing", d, times)
			}
		}
	}
	// Non-positive durations fall back to a nominal length instead of
	// producing a negative probe.
	times, err := videoapp.RenderProbeTimes(0)
	if err != nil || len(times) != 3 || times[0] < 0 {
		t.Fatalf("zero duration: %v %v", times, err)
	}
}

// 探针帧号（场景/组件车道）：去重、非负、落在时长内。
func TestReviewProbeFramesShortClips(t *testing.T) {
	cases := map[int][]int{1: {0}, 2: {0, 1}, 3: {0, 1, 2}}
	for duration, want := range cases {
		got := videoapp.ReviewProbeFrames(duration, 3)
		if len(got) != len(want) {
			t.Fatalf("duration %d: got %v want %v", duration, got, want)
		}
		for i, f := range got {
			if f != want[i] || f < 0 || f >= duration {
				t.Fatalf("duration %d: probe %d out of range: %v", duration, f, got)
			}
		}
	}
	for _, f := range videoapp.ReviewProbeFrames(90, 8) {
		if f < 0 || f >= 90 {
			t.Fatalf("frame %d outside [0,90)", f)
		}
	}
	if videoapp.ReviewProbeFrames(0, 3) != nil || videoapp.ReviewProbeFrames(10, 0) != nil {
		t.Fatal("no duration or no count must yield no frames")
	}
}

// 存储桥（R-15 #4）：从 storage key 物化到临时文件，一次物化抽多帧，抽完即删；
// 时刻去重。
func TestStoredFrameExtractorMaterializesOnce(t *testing.T) {
	store := newMemStore()
	store.objects["video/ws/renders/r/output.mp4"] = []byte("fake mp4 bytes")
	frames := &fakeFrames{}
	got, err := (&videoapp.StoredFrameExtractor{Store: store, Extract: frames}).
		Frames(context.Background(), "video/ws/renders/r/output.mp4", []float64{2, 0, 2, 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Sec != 0 || got[1].Sec != 2 || got[2].Sec != 5 {
		t.Fatalf("frames = %+v, want deduped ascending 0/2/5", got)
	}
	if len(frames.paths) != 3 {
		t.Fatalf("extractor called %d times", len(frames.paths))
	}
	for i, path := range frames.paths {
		if path != frames.paths[0] {
			t.Fatal("every frame must read the SAME materialized copy")
		}
		if !frames.exists[i] {
			t.Fatal("the materialized file must exist while frames are extracted")
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("the materialized file must be removed afterwards: %v", err)
		}
	}
	if _, err := (&videoapp.StoredFrameExtractor{Extract: frames}).Frames(context.Background(), "k", []float64{1}); err == nil {
		t.Fatal("no storage must error")
	}
	if _, err := (&videoapp.StoredFrameExtractor{Store: store}).Frames(context.Background(), "k", []float64{1}); err == nil {
		t.Fatal("no extractor must error")
	}
	if got, err := (&videoapp.StoredFrameExtractor{Store: store, Extract: frames}).Frames(context.Background(), "k", []float64{-1}); err != nil || len(got) != 0 {
		t.Fatal("no valid probe time must extract nothing")
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
