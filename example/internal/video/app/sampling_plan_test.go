package videoapp

// SamplingPlan contract tests (remediation plan Task 3, audit F-01): fps is a
// SAMPLING rate, not a retimer. The plan fixes the node's internal clock
// (SourceFPS + its own frame semantics); the output clock only decides how
// often capx samples and encodes. The plan-mandated case is
// TestNodeDurationIsStableAcrossOutputFPS; the others pin the inheritance
// rule (outputFPS<=0 inherits ir.Meta.FPS, same as RenderParams.normalize)
// and the effective-duration rule (voice-extended films keep the SAME single
// DurationFrames calendar — no second frame formula may appear here).

import (
	"math"
	"testing"
)

// TestNodeDurationIsStableAcrossOutputFPS is the plan Task 3 Step 1 test,
// verbatim in shape: the same 90-frame 30fps (3s) node sampled at 24/30/60
// keeps SourceFPS=30, a 3-second duration, and ceil(3 × outputFPS) output
// frames (72/90/180). Nothing about the node retimes.
func TestNodeDurationIsStableAcrossOutputFPS(t *testing.T) {
	for _, fps := range []int{24, 30, 60} {
		got := BuildSamplingPlan(nodeIRWithFrames(90, 30), fps)
		if got.SourceFPS != 30 || got.OutputFPS != fps {
			t.Fatalf("fps=%d plan=%+v", fps, got)
		}
		if got.DurationSec != 3 {
			t.Fatalf("fps=%d duration=%v", fps, got.DurationSec)
		}
		if got.OutputFrames != int(math.Ceil(3*float64(fps))) {
			t.Fatalf("fps=%d frames=%d", fps, got.OutputFrames)
		}
	}
}

// TestBuildSamplingPlanInheritsMetaFPSOnZero: outputFPS<=0 inherits
// ir.Meta.FPS — the same rule as RenderParams.normalize — and the frame count
// comes from the single DurationFrames formula.
func TestBuildSamplingPlanInheritsMetaFPSOnZeroOrNegative(t *testing.T) {
	ir := nodeIRWithFrames(90, 30)
	for _, in := range []int{0, -5} {
		got := BuildSamplingPlan(ir, in)
		if got.SourceFPS != 30 || got.OutputFPS != 30 {
			t.Fatalf("in=%d plan=%+v", in, got)
		}
		if got.OutputFrames != DurationFrames(ir, 0) {
			t.Fatalf("in=%d frames=%d, want DurationFrames=%d", in, got.OutputFrames, DurationFrames(ir, 0))
		}
	}
}

// TestBuildSamplingPlanSourceFPSIsUntouchable: resampling never rewrites the
// source clock — Projector/NodeRef/BeatGrid keep speaking ir.Meta.FPS.
func TestBuildSamplingPlanKeepsSourceFPSOnResample(t *testing.T) {
	ir := nodeIRWithFrames(90, 30)
	got := BuildSamplingPlan(ir, 60)
	if got.SourceFPS != ir.Meta.FPS {
		t.Fatalf("source fps moved: %+v", got)
	}
}

// TestBuildSamplingPlanUsesEffectiveDuration: a voice track running past meta
// extends the sampled film — the SAME effective duration DurationFrames uses,
// so the pipeline fallback and the persisted frames_total can never disagree.
func TestBuildSamplingPlanUsesEffectiveDuration(t *testing.T) {
	ir := nodeIRWithFrames(90, 30)
	voice := 4.5 // past the 3s meta duration
	ir.Audio = &Audio{Voice: &AudioTrack{DurationSec: voice}}
	got := BuildSamplingPlan(ir, 24)
	if got.DurationSec != voice {
		t.Fatalf("duration=%v, want voice-extended %v", got.DurationSec, voice)
	}
	if got.OutputFrames != DurationFrames(ir, 24) {
		t.Fatalf("frames=%d, want %d", got.OutputFrames, DurationFrames(ir, 24))
	}
}

// TestBuildSamplingPlanSnapToleranceMatchesDurationFrames: the frame formula
// is the single snapAndCeil calendar — 125/30 must not grow a phantom frame
// (the same float-noise case Task 1 pinned for NewOutputTiming).
func TestBuildSamplingPlanSnapToleranceMatchesDurationFrames(t *testing.T) {
	ir := nodeIRWithFrames(125, 30)
	got := BuildSamplingPlan(ir, 30)
	if got.DurationSec != 125.0/30.0 {
		t.Fatalf("duration=%v", got.DurationSec)
	}
	if got.OutputFrames != 125 {
		t.Fatalf("frames=%d, want 125 (snap tolerance must absorb the float noise)", got.OutputFrames)
	}
}
