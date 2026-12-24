package videoapp

// Render output geometry (remediation plan Task 2, audit F-02).
//
// Before this gate a RenderParams size override went straight into the Chrome
// viewport: a 540-wide request for a 1080x1920 film captured the top-left
// CORNER of the composition, magnified — layout and node text reflowed to the
// smaller canvas while the author's design stayed at full size. Three modes
// now separate the two concerns the old override conflated:
//
//	inherit (zero value) — keep the project canvas exactly; a contradicting
//	  explicit size is a 400, not a silent crop.
//	scale — aspect-preserving output resample: the CSS viewport stays the
//	  authored canvas (nothing reflows, node text keeps its line breaks) and
//	  the captured bitmap scales by min(targetW/metaW, targetH/metaH).
//	reflow — an aspect-RATIO change. Layout must be recomputed by the author
//	  layer (SceneSpec → RecomposeScene), so as a render parameter it is
//	  rejected with RequiresScene=true.
//
// ResolveGeometry runs between params.normalize and the quota transaction in
// SubmitRender, so every rejection costs nothing — no quota spend, no render
// row, no river job.

import (
	"errors"
	"math"

	"github.com/haozing/ploykit/platform/webx"
)

// OutputMode selects how a render's requested size relates to the IR canvas.
// The zero value is inherit: callers that never send output_mode behave
// exactly as before (size = the project canvas).
type OutputMode string

const (
	// OutputInherit keeps the IR canvas; an overriding width/height is
	// rejected (the old crop-on-override behavior).
	OutputInherit OutputMode = "inherit"
	// OutputScale resamples the output to an aspect-preserving size.
	OutputScale OutputMode = "scale"
	// OutputReflow is not executable as a render parameter: an aspect change
	// must go through SceneSpec recompilation (RecomposeScene).
	OutputReflow OutputMode = "reflow"
)

// geometryAspectTolerance is the absolute epsilon under which a requested
// target aspect ratio counts as equal to the IR's (plan Task 2: ≤1e-9).
const geometryAspectTolerance = 1e-9

// GeometryDecision is the resolved output geometry for one render: the CSS
// viewport Chrome must open (always the authored canvas for scale mode) and
// the bitmap the encoder must produce.
type GeometryDecision struct {
	Mode OutputMode
	// ViewportW/ViewportH are the CSS pixel dimensions of the capture
	// viewport (deviceScaleFactor 1 layout — identical for inherit and scale).
	ViewportW, ViewportH int
	// BitmapW/BitmapH are the encoded output dimensions. Inherit: the canvas
	// itself. Scale: the requested target.
	BitmapW, BitmapH int
	// Scale is the bitmap scale factor applied at capture (0 = 1:1, the
	// inherit shape). capx.FrameSpec.Scale carries the same semantics.
	Scale float64
	// RequiresScene is true on decisions that cannot run as renders. It is
	// only ever true on the ERROR companion (ResolveGeometry returns the zero
	// decision with a *GeometryError); the field lives here so callers can
	// branch on decision-shaped data without re-parsing error strings.
	RequiresScene bool
}

// OutputDimensions returns the encoded output size (what ffmpeg writes, what
// the player shows).
func (d GeometryDecision) OutputDimensions() (width, height int) {
	return d.BitmapW, d.BitmapH
}

// GeometryError is a render-parameter rejection raised by ResolveGeometry.
// It wraps a *webx.Error (400 E_VIDEO_RENDER_PARAMS_INVALID) so REST/MCP
// surfaces serialize it unchanged (WriteErr unwraps), and adds the
// RequiresScene fact for callers that can offer a SceneSpec recompile
// instead. The webx error is held in a private field rather than embedded:
// embedding would name the field "Error" and shadow the error method.
type GeometryError struct {
	we *webx.Error
	// RequiresScene is true when no parameter combination can serve the
	// request: the aspect ratio changed and layout must be recomputed through
	// SceneSpec (RecomposeScene).
	RequiresScene bool
}

func (e *GeometryError) Error() string { return e.we.Error() }

// Unwrap exposes the wrapped webx error to errors.As/Is.
func (e *GeometryError) Unwrap() error { return e.we }

// SceneReflowRequired reports whether err came from a geometry decision that
// needs a SceneSpec recompile (aspect-ratio change, explicit reflow mode).
func SceneReflowRequired(err error) bool {
	var ge *GeometryError
	return errors.As(err, &ge) && ge.RequiresScene
}

func geometryInvalid(field, msg string) *GeometryError {
	return &GeometryError{we: webx.NewError(400, "E_VIDEO_RENDER_PARAMS_INVALID", fieldMsg(field, msg))}
}

func geometryReflowRequired(field, msg string) *GeometryError {
	return &GeometryError{
		we:            webx.NewError(400, "E_VIDEO_RENDER_PARAMS_INVALID", fieldMsg(field, msg)),
		RequiresScene: true,
	}
}

// ResolveGeometry decides the output geometry for one render (plan Task 2):
//
//   - inherit: accepts an unset size or one equal to the IR meta; anything
//     else is rejected (same aspect → a scale request missing its mode;
//     different aspect → a scene recompile).
//   - scale: requires the target aspect to equal the IR's (absolute error
//     ≤1e-9) and the target dimensions to be even; the CSS viewport stays the
//     authored canvas and Scale=min(targetW/metaW, targetH/metaH).
//   - reflow: never resolvable as a render parameter — RequiresScene=true.
//
// The params are the raw request values (zeros allowed = inherit the canvas).
func ResolveGeometry(ir *IR, p RenderParams) (GeometryDecision, error) {
	mw, mh := ir.Meta.Width, ir.Meta.Height

	switch p.OutputMode {
	case OutputReflow:
		return GeometryDecision{}, geometryReflowRequired("params.output_mode",
			"reflow requires a SceneSpec recompile (RecomposeScene); it cannot run as a render parameter")

	case OutputScale:
		if p.Width <= 0 || p.Height <= 0 {
			return GeometryDecision{}, geometryInvalid("params.output_mode",
				"output_mode=scale requires both width and height")
		}
		if !sameAspect(p.Width, p.Height, mw, mh) {
			return GeometryDecision{}, geometryReflowRequired("params.output_mode",
				"an aspect-ratio change requires a SceneSpec recompile (RecomposeScene); output_mode=scale only resamples the same aspect")
		}
		if p.Width%2 != 0 || p.Height%2 != 0 {
			return GeometryDecision{}, geometryInvalid("params.width",
				"output dimensions must be even for libx264/yuv420p")
		}
		scale := math.Min(float64(p.Width)/float64(mw), float64(p.Height)/float64(mh))
		return GeometryDecision{
			Mode:      OutputScale,
			ViewportW: mw, ViewportH: mh,
			BitmapW: p.Width, BitmapH: p.Height,
			Scale: scale,
		}, nil

	default: // "" and OutputInherit
		mode := p.OutputMode
		if mode == "" {
			mode = OutputInherit
		}
		switch {
		case p.Width == 0 && p.Height == 0:
			// Unset size: the canvas itself (the pre-remediation default).
		case p.Width == 0 || p.Height == 0:
			return GeometryDecision{}, geometryInvalid("params.width",
				"width and height must be given together (0 = inherit the canvas)")
		case p.Width == mw && p.Height == mh:
			// Explicit canvas size: accepted, identical outcome.
		case sameAspect(p.Width, p.Height, mw, mh):
			return GeometryDecision{}, geometryInvalid("params.width",
				"output_mode=inherit keeps the project canvas; pass output_mode=scale to resample")
		default:
			return GeometryDecision{}, geometryReflowRequired("params.width",
				"an aspect-ratio change requires a SceneSpec recompile (RecomposeScene)")
		}
		return GeometryDecision{
			Mode:      mode,
			ViewportW: mw, ViewportH: mh,
			BitmapW: mw, BitmapH: mh,
		}, nil
	}
}

// sameAspect reports whether w×h has the same aspect ratio as mw×mh within
// geometryAspectTolerance (absolute error of the ratio quotient).
func sameAspect(w, h, mw, mh int) bool {
	return math.Abs(float64(w)/float64(h)-float64(mw)/float64(mh)) <= geometryAspectTolerance
}
