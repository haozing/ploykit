package videoapp

// TimeContract is the remediation plan's single statement of the composition's
// two legal time-window models (plan Task 1). It is a DTO over an existing
// timeline: ordinary elements keep the INCLUSIVE host window
// [StartFrame+1, EndFrame] (see the Element doc); node elements keep the
// HALF-OPEN window [S, S+N) derived from atFrame/atBeat + frameCount (see
// resolveNodeWindow / NodeWindow). The two models must never be implicitly
// converted into each other — any mapping between them goes through explicit
// helpers added by later remediation tasks, never through silent arithmetic.
//
// This type does not change runtime behavior; it names the contract the
// remediation tasks build against.
type TimeContract struct {
	SourceFPS       int
	SamplingFPS     int
	DurationFrames  int
	OrdinaryWindows map[string][2]int // [start+1,end] — end inclusive
	NodeWindows     map[string][2]int // [start,end) — end exclusive
}

// OutputTiming describes one render's output clock. FPS here is a SAMPLING
// rate, not a retimer: changing SamplingFPS/OutputFPS changes how often capx
// samples and encodes, never the IR's or a node's internal time semantics
// (retiming requires a SceneSpec recompile, per the remediation plan).
type OutputTiming struct {
	SourceFPS    int
	SamplingFPS  int
	OutputFPS    int
	DurationSec  float64
	OutputFrames int
}

// NewOutputTiming derives the output clock of one render. The frame formula
// is the single-source ceil(durationSec × samplingFPS) with the SAME snap
// tolerance as DurationFrames (snapAndCeil / frameSnapTolerance), so float
// noise (e.g. 125/30 landing a hair above 125) cannot append a phantom
// frame — and a genuine fraction still rounds up. OutputFPS equals the
// sampling rate: output frames are the sampled frames, not a resampled
// source clock.
func NewOutputTiming(sourceFPS, samplingFPS int, durationSec float64) OutputTiming {
	return OutputTiming{
		SourceFPS:    sourceFPS,
		SamplingFPS:  samplingFPS,
		OutputFPS:    samplingFPS,
		DurationSec:  durationSec,
		OutputFrames: int(snapAndCeil(durationSec * float64(samplingFPS))),
	}
}

// NonGoals is the remediation scope matrix's explicit refusal list. A
// capability named here must be REFUSED BY NAME when requested (an explicit
// rejection, not a silent fallback or an implicit extension pretending to be
// an image node): live-action footage, professional color/audio workstations
// and arbitrary user JavaScript stay outside this product's host.
var NonGoals = []string{
	"live-action footage timeline",
	"professional color grading / audio workstation",
	"arbitrary JavaScript component execution",
}
