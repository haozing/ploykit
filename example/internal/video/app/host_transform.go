package videoapp

import (
	"fmt"
	"math"
)

// Restricted host-side transforms (remediation plan Task 8): translate /
// opacity / uniform scale tweens applied by the host to a WHOLE mounted node
// (component-level 运镜). The bundle interior is never touched — a child
// artifact keeps its own timeline; the host transform rides on the mount
// container only.
//
// Contracts the plan pins:
//   - opacity ∈ [0,1]; uniform scale ∈ [0.1,8] (non-zero finite — a zero
//     scale is a degenerate component, not a transform); translate finite;
//   - durationFrames > 0; exactly one of atFrame/atBeat per tween;
//   - easing reuses the IR whitelist (validEasings) with GSAP-identical
//     formulas — the JS consumer runs THE SAME formulas and samples itself,
//     so arbitrary seek order is pixel-identical by construction;
//   - before the window the tween holds From, after it holds To (GSAP
//     absolute-seek semantics);
//   - the HostProfile gates which axes a host allows; undeclared capability
//     ⇒ write-time rejection (not a silent clip);
//   - Scale is display-only: it never re-lays-out node text (the viewport is
//     untouched — CSS scale on the mount container).
//
// Timebase: atFrame is a HOST frame (the same absolute clock as element
// windows). atBeat anchors are author-form; ResolveHostTransform converts
// them to absolute frames (the projector does this before writing the
// payload — the consumer stays pure replay, never resolving beats).

// HostProfile declares which transform axes the host allows. It is a Go host
// configuration — deliberately NOT an Artifact v9 requirement and it does not
// change reference-svg-v9@1 (the plan is explicit about this).
type HostProfile struct {
	AllowTranslate    bool
	AllowOpacity      bool
	AllowUniformScale bool
}

// DefaultHostProfile allows every axis; hosts narrow it explicitly.
var DefaultHostProfile = HostProfile{AllowTranslate: true, AllowOpacity: true, AllowUniformScale: true}

const (
	hostMinOpacity = 0.0
	hostMaxOpacity = 1.0
	hostMinScale   = 0.1
	hostMaxScale   = 8.0
)

// HostFrameState is one frame's sampled host state. Opacity/Scale default to
// the identity (1); translate defaults to 0.
type HostFrameState struct {
	Opacity    float64
	Scale      float64
	TranslateX float64
	TranslateY float64
}

// sampleHostTransform is the deterministic per-frame sampler (pure function:
// same inputs → same state, every seek order identical). Beat anchors are
// NOT handled here — a transform still carrying atBeat samples as identity
// for that axis; resolution is ResolveHostTransform's job (projector contract).
func sampleHostTransform(t *HostTransform, frame int) HostFrameState {
	state := HostFrameState{Opacity: 1, Scale: 1}
	if t == nil {
		return state
	}
	if t.Opacity != nil && t.Opacity.AtFrame != nil {
		state.Opacity = sampleHostScalar(t.Opacity, frame)
	}
	if t.Scale != nil && t.Scale.AtFrame != nil {
		state.Scale = sampleHostScalar(t.Scale, frame)
	}
	if t.Translate != nil && t.Translate.AtFrame != nil {
		state.TranslateX = sampleHostPointAxis(t.Translate.From.X, t.Translate.To.X, t.Translate.AtFrame, t.Translate.DurationFrames, t.Translate.Easing, frame)
		state.TranslateY = sampleHostPointAxis(t.Translate.From.Y, t.Translate.To.Y, t.Translate.AtFrame, t.Translate.DurationFrames, t.Translate.Easing, frame)
	}
	return state
}

func sampleHostScalar(tw *ScalarTween, frame int) float64 {
	return sampleHostPointAxis(tw.From, tw.To, tw.AtFrame, tw.DurationFrames, tw.Easing, frame)
}

func sampleHostPointAxis(from, to float64, atFrame *int, duration int, easing string, frame int) float64 {
	start := 0
	if atFrame != nil {
		start = *atFrame
	}
	if frame <= start {
		return from // hold first before (and at) the window start
	}
	if frame >= start+duration {
		return to // hold last after (and at) the window end
	}
	p := hostEasingCurve(easing, float64(frame-start)/float64(duration))
	return from + (to-from)*p
}

// hostEasingCurve implements the IR easing whitelist with GSAP-identical
// formulas. Unknown names (which validation rejects anyway) degrade to
// linear rather than panicking.
func hostEasingCurve(easing string, t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	switch easing {
	case "power1.out":
		return 1 - (1-t)*(1-t)
	case "power2.out":
		return 1 - (1-t)*(1-t)*(1-t)
	case "power3.out":
		return 1 - (1-t)*(1-t)*(1-t)*(1-t)
	case "power2.inOut":
		if t < 0.5 {
			return 4 * t * t * t
		}
		return 1 - math.Pow(-2*t+2, 3)/2
	case "expo.out":
		return 1 - math.Pow(2, -10*t)
	case "back.out":
		const c1 = 1.70158
		const c3 = c1 + 1
		return 1 + c3*math.Pow(t-1, 3) + c1*math.Pow(t-1, 2)
	}
	return t
}

// ValidateHostTransform is the fail-closed write gate. Profile gates come
// first (undeclared capability = the author's bug, not a silent clip), then
// per-tween shape constraints. Anchor resolution is NOT done here (see
// ResolveHostTransform) — the XOR check is.
func ValidateHostTransform(t *HostTransform, profile HostProfile) error {
	if t == nil {
		return nil
	}
	if t.Opacity != nil {
		if !profile.AllowOpacity {
			return ve("host.opacity", "host profile does not allow opacity transforms")
		}
		if err := validateHostScalar("host.opacity", t.Opacity, hostMinOpacity, hostMaxOpacity); err != nil {
			return err
		}
	}
	if t.Scale != nil {
		if !profile.AllowUniformScale {
			return ve("host.scale", "host profile does not allow uniform scale transforms")
		}
		if err := validateHostScalar("host.scale", t.Scale, hostMinScale, hostMaxScale); err != nil {
			return err
		}
	}
	if t.Translate != nil {
		if !profile.AllowTranslate {
			return ve("host.translate", "host profile does not allow translate transforms")
		}
		if err := validateHostAnchor("host.translate", t.Translate.AtFrame, t.Translate.AtBeat, t.Translate.DurationFrames, t.Translate.Easing); err != nil {
			return err
		}
		for _, v := range []struct {
			name string
			val  float64
		}{{"host.translate.from.x", t.Translate.From.X}, {"host.translate.from.y", t.Translate.From.Y},
			{"host.translate.to.x", t.Translate.To.X}, {"host.translate.to.y", t.Translate.To.Y}} {
			if math.IsNaN(v.val) || math.IsInf(v.val, 0) {
				return ve(v.name, fmt.Sprintf("%v must be a finite px value", v.val))
			}
		}
	}
	return nil
}

func validateHostScalar(field string, tw *ScalarTween, min, max float64) error {
	if err := validateHostAnchor(field, tw.AtFrame, tw.AtBeat, tw.DurationFrames, tw.Easing); err != nil {
		return err
	}
	for _, v := range []struct {
		name string
		val  float64
	}{{field + ".from", tw.From}, {field + ".to", tw.To}} {
		if math.IsNaN(v.val) || math.IsInf(v.val, 0) || v.val < min || v.val > max {
			return ve(v.name, fmt.Sprintf("%v must be a finite value in [%g, %g]", v.val, min, max))
		}
	}
	return nil
}

func validateHostAnchor(field string, atFrame *int, atBeat *BeatRef, duration int, easing string) error {
	if (atFrame == nil) == (atBeat == nil) {
		return ve(field, "exactly one of atFrame/atBeat is required")
	}
	if duration <= 0 {
		return ve(field+".durationFrames", fmt.Sprintf("%d must be > 0", duration))
	}
	if easing != "" && !validEasings[easing] {
		return ve(field+".easing", fmt.Sprintf("easing %q is not in the IR whitelist", easing))
	}
	return nil
}

// ResolveHostTransform returns a defensive copy with every atBeat anchor
// converted to an absolute host frame (same clock as element windows).
// Fail-closed: a beat anchor without a grid, or an unresolvable ref, is a
// field-level error. The input is never mutated.
func ResolveHostTransform(t *HostTransform, ir *IR) (*HostTransform, error) {
	if t == nil {
		return nil, nil
	}
	out := &HostTransform{}
	var err error
	if out.Opacity, err = resolveHostScalar("host.opacity", t.Opacity, ir); err != nil {
		return nil, err
	}
	if out.Scale, err = resolveHostScalar("host.scale", t.Scale, ir); err != nil {
		return nil, err
	}
	if t.Translate != nil {
		cp := *t.Translate
		if cp.AtBeat != nil {
			frame, rerr := hostBeatFrame("host.translate.atBeat", cp.AtBeat, ir)
			if rerr != nil {
				return nil, rerr
			}
			cp.AtBeat = nil
			cp.AtFrame = &frame
		}
		if cp.AtFrame == nil {
			return nil, ve("host.translate", "exactly one of atFrame/atBeat is required")
		}
		out.Translate = &cp
	}
	return out, nil
}

func resolveHostScalar(field string, tw *ScalarTween, ir *IR) (*ScalarTween, error) {
	if tw == nil {
		return nil, nil
	}
	cp := *tw
	if cp.AtBeat != nil {
		frame, err := hostBeatFrame(field+".atBeat", cp.AtBeat, ir)
		if err != nil {
			return nil, err
		}
		cp.AtBeat = nil
		cp.AtFrame = &frame
	}
	if cp.AtFrame == nil {
		return nil, ve(field, "exactly one of atFrame/atBeat is required")
	}
	return &cp, nil
}

// hostBeatFrame resolves one host-transform beat anchor through BeatFrame —
// the SINGLE resolution entry, which already prefers IR.Tempo over the legacy
// grid (delivery audit P1-05: this used to hard-require ir.Beats != nil, so a
// Tempo-only IR's host atBeat was rejected even though resolution itself
// supported Tempo). Fail-closed without either beat document.
func hostBeatFrame(field string, ref *BeatRef, ir *IR) (int, error) {
	if ir == nil || (ir.Beats == nil && ir.Tempo == nil) {
		return 0, ve(field, "beat anchor used without a beats grid or tempo map")
	}
	frame, err := BeatFrame(ir, ref)
	if err != nil {
		return 0, ve(field, err.Error())
	}
	return frame, nil
}
