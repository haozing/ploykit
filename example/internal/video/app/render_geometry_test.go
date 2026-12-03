package videoapp

// Geometry policy tests (remediation plan Task 2, F-02): output-size
// overrides must not silently change the CSS canvas. Three modes, one gate:
//
//   inherit (zero value / "inherit") — the render keeps the project canvas;
//     an explicit size that differs from the IR meta is REJECTED (the old
//     behavior stuffed the requested size into the Chrome viewport and
//     captured the top-left corner of the composition).
//   scale — an aspect-preserving output resize: the CSS viewport stays the
//     authored canvas, the bitmap scales by min(targetW/metaW, targetH/metaH).
//   reflow — an aspect-RATIO change; impossible as a render-time parameter,
//     the caller must recompile through SceneSpec (RequiresScene=true).
//
// Every rejection is an E_VIDEO_RENDER_PARAMS_INVALID raised BEFORE the
// quota transaction (SubmitRender calls ResolveGeometry between
// normalize and BeginTx), so a bad geometry costs nothing.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
)

// TestResolveGeometryScaleKeepsCSSViewport is the plan Task 2 Step 1 fixture:
// a 0.5x output of a 1080x1920 project keeps the CSS viewport at the authored
// canvas and scales only the captured bitmap.
func TestResolveGeometryScaleKeepsCSSViewport(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	got, err := ResolveGeometry(ir, RenderParams{OutputMode: OutputScale, Width: 540, Height: 960})
	if err != nil {
		t.Fatal(err)
	}
	if got.ViewportW != 1080 || got.ViewportH != 1920 || got.Scale != 0.5 {
		t.Fatalf("unexpected geometry: %+v", got)
	}
	if got.BitmapW != 540 || got.BitmapH != 960 {
		t.Fatalf("bitmap fields = %dx%d, want 540x960", got.BitmapW, got.BitmapH)
	}
	if w, h := got.OutputDimensions(); w != 540 || h != 960 {
		t.Fatalf("bitmap=%dx%d", w, h)
	}
	if got.RequiresScene {
		t.Fatal("an aspect-preserving scale must not require a scene recompile")
	}
}

// TestResolveGeometryScaleDouble pins the 2x path (1080x1920 → 2160x3840):
// viewport unchanged, Scale=2, bitmap = the requested target.
func TestResolveGeometryScaleDouble(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	got, err := ResolveGeometry(ir, RenderParams{OutputMode: OutputScale, Width: 2160, Height: 3840})
	if err != nil {
		t.Fatal(err)
	}
	if got.ViewportW != 1080 || got.ViewportH != 1920 {
		t.Fatalf("viewport = %dx%d, want the authored 1080x1920", got.ViewportW, got.ViewportH)
	}
	if got.Scale != 2 {
		t.Fatalf("scale = %v, want 2", got.Scale)
	}
	if w, h := got.OutputDimensions(); w != 2160 || h != 3840 {
		t.Fatalf("bitmap=%dx%d, want 2160x3840", w, h)
	}
}

// TestResolveGeometryInheritAcceptsZeroAndEqual: inherit (the zero value and
// the explicit form) accepts an unset size and a size equal to the IR meta —
// the two shapes every pre-remediation caller produced.
func TestResolveGeometryInheritAcceptsZeroAndEqual(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	for _, tc := range []struct {
		name string
		p    RenderParams
	}{
		{"zero-value-mode-unset-size", RenderParams{}},
		{"explicit-inherit-unset-size", RenderParams{OutputMode: OutputInherit}},
		{"zero-value-mode-equal-size", RenderParams{Width: 1080, Height: 1920}},
		{"explicit-inherit-equal-size", RenderParams{OutputMode: OutputInherit, Width: 1080, Height: 1920}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveGeometry(ir, tc.p)
			if err != nil {
				t.Fatal(err)
			}
			if got.Mode != OutputInherit {
				t.Fatalf("mode = %q, want inherit", got.Mode)
			}
			if got.ViewportW != 1080 || got.ViewportH != 1920 {
				t.Fatalf("viewport = %dx%d, want 1080x1920", got.ViewportW, got.ViewportH)
			}
			if w, h := got.OutputDimensions(); w != 1080 || h != 1920 {
				t.Fatalf("bitmap=%dx%d, want 1080x1920", w, h)
			}
			if got.Scale != 0 {
				t.Fatalf("scale = %v, want 0 (1:1)", got.Scale)
			}
		})
	}
}

// TestResolveGeometryInheritRejectsSizeOverride anchors F-02: inherit with a
// size that differs from the IR meta used to shrink the Chrome viewport and
// deliver the top-left corner of the film. It is now a 400.
func TestResolveGeometryInheritRejectsSizeOverride(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	// Same aspect ratio, different size: not a scene problem — the caller
	// simply must declare output_mode=scale to get a real resample.
	got, err := ResolveGeometry(ir, RenderParams{Width: 540, Height: 960})
	if err == nil {
		t.Fatal("inherit with an overriding size must be rejected")
	}
	var we *webx.Error
	if !errorAsWebx(err, &we) || we.Code != "E_VIDEO_RENDER_PARAMS_INVALID" {
		t.Fatalf("err = %v, want E_VIDEO_RENDER_PARAMS_INVALID", err)
	}
	if !strings.Contains(we.Message, "output_mode") {
		t.Fatalf("message should point at output_mode=scale, got %q", we.Message)
	}
	if SceneReflowRequired(err) {
		t.Fatal("an aspect-preserving size override is served by scale, not by a scene recompile")
	}
	_ = got
}

// TestResolveGeometryRejectsAspectOverride is the plan Task 2 Step 1 fixture:
// 1080x1920 submitted with 1920x1080 (no mode → inherit) is refused — the
// aspect change requires a SceneSpec recompile, never a viewport crop.
func TestResolveGeometryRejectsAspectOverride(t *testing.T) {
	_, err := ResolveGeometry(validIRWithNode(1080, 1920, 30), RenderParams{Width: 1920, Height: 1080})
	if err == nil {
		t.Fatal("expected reflow-required error")
	}
	if !SceneReflowRequired(err) {
		t.Fatalf("err = %v, want RequiresScene", err)
	}
}

// TestResolveGeometryScaleRejectsAspectChange: even an explicit scale mode
// cannot change the aspect ratio — the decision error must say RequiresScene.
func TestResolveGeometryScaleRejectsAspectChange(t *testing.T) {
	_, err := ResolveGeometry(validIRWithNode(1080, 1920, 30),
		RenderParams{OutputMode: OutputScale, Width: 1920, Height: 1080})
	if err == nil {
		t.Fatal("scale with a different aspect ratio must be rejected")
	}
	if !SceneReflowRequired(err) {
		t.Fatalf("err = %v, want RequiresScene", err)
	}
	var we *webx.Error
	if !errorAsWebx(err, &we) || we.Code != "E_VIDEO_RENDER_PARAMS_INVALID" {
		t.Fatalf("err = %v, want E_VIDEO_RENDER_PARAMS_INVALID", err)
	}
}

// TestResolveGeometryScaleRejectsOddTarget: libx264/yuv420p needs even
// dimensions; 531x944 keeps the exact 0.5625 aspect (9·59 / 16·59) but its
// width is odd, so it is rejected as a plain parameter error (fixable by
// resubmitting even dims — no scene recompile implied).
func TestResolveGeometryScaleRejectsOddTarget(t *testing.T) {
	_, err := ResolveGeometry(validIRWithNode(1080, 1920, 30),
		RenderParams{OutputMode: OutputScale, Width: 531, Height: 944})
	if err == nil {
		t.Fatal("odd output dimensions must be rejected")
	}
	var we *webx.Error
	if !errorAsWebx(err, &we) || we.Code != "E_VIDEO_RENDER_PARAMS_INVALID" {
		t.Fatalf("err = %v, want E_VIDEO_RENDER_PARAMS_INVALID", err)
	}
	if SceneReflowRequired(err) {
		t.Fatal("an odd size is resubmittable, not a scene-recompile situation")
	}
}

// TestResolveGeometryReflowModeIsNotARenderParam: output_mode=reflow must
// never run as a simple render — the caller has to go through the SceneSpec
// recompile (RecomposeScene) instead.
func TestResolveGeometryReflowModeIsNotARenderParam(t *testing.T) {
	dec, err := ResolveGeometry(validIRWithNode(1080, 1920, 30), RenderParams{OutputMode: OutputReflow})
	if err == nil {
		t.Fatal("reflow must not resolve to a render-time geometry")
	}
	if !SceneReflowRequired(err) {
		t.Fatalf("err = %v, want RequiresScene", err)
	}
	if dec.Mode != "" {
		t.Fatalf("decision = %+v, want the zero decision on rejection", dec)
	}
}

// TestRenderParamsValidateOutputMode: unknown modes fail the pure range gate
// (before any pool touch); the known set passes it.
func TestRenderParamsValidateOutputMode(t *testing.T) {
	for _, mode := range []OutputMode{"", OutputInherit, OutputScale, OutputReflow} {
		if err := (&RenderParams{OutputMode: mode}).validate(); err != nil {
			t.Fatalf("mode %q: unexpected validation error %v", mode, err)
		}
	}
	err := (&RenderParams{OutputMode: OutputMode("crop")}).validate()
	if err == nil {
		t.Fatal("unknown output mode must fail validate")
	}
	var we *webx.Error
	if !errorAsWebx(err, &we) || we.Code != "E_VIDEO_RENDER_PARAMS_INVALID" {
		t.Fatalf("err = %v, want E_VIDEO_RENDER_PARAMS_INVALID", err)
	}
}

// TestRenderParamsOutputModeJSONBackCompat pins the wire contract: legacy
// payloads without output_mode decode to the zero value (inherit semantics),
// and the zero value does not add the key when re-encoded (omitempty), so
// old params JSON stays byte-stable.
func TestRenderParamsOutputModeJSONBackCompat(t *testing.T) {
	var legacy RenderParams
	if err := json.Unmarshal([]byte(`{"fps":30,"width":1080,"height":1920}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.OutputMode != "" {
		t.Fatalf("legacy payload decoded OutputMode=%q, want \"\" (inherit)", legacy.OutputMode)
	}
	out, err := json.Marshal(RenderParams{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "output_mode") {
		t.Fatalf("zero value must be omitted, got %s", out)
	}
	out, err = json.Marshal(RenderParams{OutputMode: OutputScale, Width: 540, Height: 960})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"output_mode":"scale"`) {
		t.Fatalf("explicit scale must serialize, got %s", out)
	}
}
