package videoapp

// SamplingPlan — the output clock of one render (remediation plan Task 3,
// audit F-01: "FPS 语义不清").
//
// The audit's finding was that params.fps read like a retiming knob: callers
// (and docs) could believe fps=60 plays a 30fps composition "faster" or
// doubles its animation speed. It never did — and this type now says so
// structurally: fps is a SAMPLING rate. The composition's time semantics live
// entirely in the IR (SourceFPS + the two window models of TimeContract);
// OutputFPS only decides how often capx seeks that one timeline and how many
// frames the encoder receives. Same wall-clock, denser or sparser samples.
//
// Therefore the Projector, NodeRef windows and BeatGrid keep consuming
// SourceFPS (the document is built from ir.Meta.FPS and never sees
// OutputFPS); retiming is NOT reachable through fps — an aspect-style change
// of pacing must go through a SceneSpec recompile (same rule as
// render_geometry.go's reflow).
type SamplingPlan struct {
	// SourceFPS is the composition's own clock (ir.Meta.FPS). It is carried
	// here so pipeline/doc consumers have both clocks in one value and can
	// never confuse them.
	SourceFPS int
	// OutputFPS is the sampling/encoding rate: capx seeks frame i at
	// i/OutputFPS and ffmpeg timestamps the frames at OutputFPS.
	OutputFPS int
	// DurationSec is the effective timeline duration (meta.durationSec,
	// voice-extended when the narration runs past meta) — the same duration
	// DurationFrames folds into the frame count. Resampling leaves it
	// unchanged: the film is 3 seconds at 24, 30 and 60 fps alike.
	DurationSec float64
	// OutputFrames = the single-source DurationFrames formula
	// snapAndCeil(DurationSec × OutputFPS) — 3s sampled at 24/30/60 yields
	// 72/90/180 frames of the SAME 3 seconds.
	OutputFrames int
}

// BuildSamplingPlan resolves the output clock for one render.
//
// outputFPS<=0 inherits ir.Meta.FPS — the same rule as
// RenderParams.normalize, so a zero params.fps and a zero-filled pipeline
// fallback cannot disagree. The frame count is delegated to DurationFrames —
// the SINGLE source of the frame formula (delivery audit P8) — which carries
// the snapAndCeil tolerance Task 1 pinned for NewOutputTiming and the >=1
// floor the worker fallback always had. Voice extension is part of the
// effective duration, exactly as persisted frames_total computes it.
func BuildSamplingPlan(ir *IR, outputFPS int) SamplingPlan {
	if outputFPS <= 0 {
		outputFPS = ir.Meta.FPS
	}
	d := ir.Meta.DurationSec
	if ir.Audio != nil && ir.Audio.Voice != nil && ir.Audio.Voice.DurationSec > d {
		d = ir.Audio.Voice.DurationSec
	}
	return SamplingPlan{
		SourceFPS:    ir.Meta.FPS,
		OutputFPS:    outputFPS,
		DurationSec:  d,
		OutputFrames: DurationFrames(ir, outputFPS),
	}
}
