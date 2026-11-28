package videoapp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Frame-count rounding (2026-11-25, found while building the arrangement
// layer). An author who asks for exactly N frames writes durationSec = N/fps.
// In float64 that quotient can land a hair ABOVE the true value (125/30 =
// 4.166666666666667), and a bare Ceil turned it into N+1 frames: one blank
// frame appended to the clip, and — because the projected timeline used the
// same bare ceil — no visible symptom except a tail that should not exist.
//
// DurationFrames is the single definition every consumer derives from
// (service persistence, worker, pipeline, and timeline-builder.js). The
// builder's snapToInteger must use the same tolerance; the cross-check below
// pins the JS side to the same numbers.

// The N/30 quotients that the pre-fix bare Ceil rounded up by one, for N in
// 1..720. Derived by re-evaluating the OLD formula (int(math.Ceil(N/30*30)))
// over the whole range, not from memory: 14 of 720 at 30 fps. The same probe
// gave 34/720 at 25 and 50 fps, 14/720 at 60 fps and 0 at 24 fps — the effect
// depends on which divisors the float quotient rounds upward for.
var floatNoiseFrameCounts = []int{31, 62, 124, 125, 248, 249, 250, 481, 483, 485, 496, 498, 500, 511}

func TestDurationFrames_ExactFrameCountsAreNotInflatedByFloatNoise(t *testing.T) {
	const fps = 30
	for _, frames := range floatNoiseFrameCounts {
		dur := float64(frames) / float64(fps)
		got := DurationFrames(&IR{Meta: Meta{FPS: fps, DurationSec: dur}}, fps)
		require.Equalf(t, frames, got,
			"%d frames = durationSec %.17g must stay %d frames", frames, dur, frames)
	}
}

// Sweep every frame count in a wide range: N/fps must always come back as N,
// for the common frame rates. This is the invariant, not the specific list.
func TestDurationFrames_EveryWholeFrameCountRoundTrips(t *testing.T) {
	for _, fps := range []int{24, 25, 30, 50, 60} {
		for frames := 1; frames <= 600; frames++ {
			dur := float64(frames) / float64(fps)
			got := DurationFrames(&IR{Meta: Meta{FPS: fps, DurationSec: dur}}, fps)
			require.Equalf(t, frames, got, "fps=%d frames=%d durationSec=%.17g", fps, frames, dur)
		}
	}
}

// The snap must not turn Ceil into Round: a real fraction still rounds UP,
// including one that is only just beyond the tolerance.
func TestDurationFrames_GenuineFractionsStillRoundUp(t *testing.T) {
	const fps = 30
	cases := []struct {
		name string
		dur  float64
		want int
	}{
		{"one and a bit frames", 1.01 * 1.0 / float64(fps), 2},
		{"half a frame extra", 10.5 / float64(fps), 11},
		{"just past an integer", (120.000001) / float64(fps), 121},
		{"fractional seconds", 8.04, 242}, // delivery-audit P8 reference case
		{"tiny positive", 1e-6, 1},
		{"zero duration clamps to one frame", 0, 1},
	}
	for _, c := range cases {
		got := DurationFrames(&IR{Meta: Meta{FPS: fps, DurationSec: c.dur}}, fps)
		require.Equalf(t, c.want, got, "%s: durationSec=%.17g", c.name, c.dur)
	}
}

// A duration just BELOW a whole frame is genuinely one frame short and must
// round up to that frame: the snap is symmetric in distance, so this checks
// the snap did not accidentally swallow the "needs one more frame" case.
func TestDurationFrames_JustBelowWholeRoundsUp(t *testing.T) {
	const fps = 30
	dur := (float64(150) - 0.5) / float64(fps) // 149.5 frames
	require.Equal(t, 150, DurationFrames(&IR{Meta: Meta{FPS: fps, DurationSec: dur}}, fps))
}

// The voice track still extends the timeline, and the same snapping applies
// to the extended duration.
func TestDurationFrames_VoiceExtensionIsSnappedToo(t *testing.T) {
	const fps = 30
	voice := float64(250) / float64(fps) // a known float-noise quotient
	ir := &IR{
		Meta:  Meta{FPS: fps, DurationSec: 1.0},
		Audio: &Audio{Voice: &AudioTrack{DurationSec: voice}},
	}
	require.Equal(t, 250, DurationFrames(ir, fps))
}

func TestSnapAndCeil_MatchesJavascriptReference(t *testing.T) {
	// Reference form of timeline-builder.js snapToInteger, evaluated here in
	// Go so the two implementations are checked against one formula. If the JS
	// is edited without this test, the parity test in testdata (which runs the
	// real builder in V8) is the second line of defence.
	snapJS := func(value float64) float64 {
		const tolerance = 1e-9
		nearest := math.Round(value)
		if math.Abs(value-nearest) <= tolerance*math.Max(1, math.Abs(value)) {
			return nearest
		}
		return value
	}
	for _, value := range []float64{
		4.166666666666667, 1.0333333333333334, 2.0666666666666669, 8.3333333333333339,
		241.2, 0.000001, 1.0000000001, 99.9999999999, 12345.6789,
	} {
		require.Equal(t, math.Ceil(snapJS(value)), snapAndCeil(value), "value=%v", value)
	}
	_ = fmt.Sprint("parity reference evaluated")
}

// Host/timeline parity: the REAL snapToInteger is extracted from
// timeline-builder.js and evaluated in V8, then must reproduce Go's
// DurationFrames for the same inputs. Go computes the expected frame counts
// with DurationFrames itself and hands them to the runner, so this pins the
// two implementations to each other rather than to a re-typed formula.
func TestDurationFrames_TimelineBuilderAgreesWithGo(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not available")
	}
	runner := filepath.Join("..", "testdata", "duration_frames_parity_runner.mjs")
	require.FileExists(t, runner)

	// Cover the float-noise counts, their neighbours, every fps the host
	// accepts, and genuine fractions. Neighbours matter: the fix must not
	// turn a real N+1 into N.
	type vector struct {
		Frames      int     `json:"frames"`
		DurationSec float64 `json:"durationSec"`
		FPS         int     `json:"fps"`
	}
	var vectors []vector
	for _, fps := range []int{24, 25, 30, 50, 60} {
		for frames := 1; frames <= 720; frames++ {
			vectors = append(vectors, vector{frames, float64(frames) / float64(fps), fps})
		}
	}
	// Genuine fractions: expect the same value from both sides, whatever it is.
	for _, fps := range []int{24, 25, 30, 50, 60} {
		for _, dur := range []float64{8.04, 1.0033333, 0.000001, 3.3333334, 12.34} {
			want := DurationFrames(&IR{Meta: Meta{FPS: fps, DurationSec: dur}}, fps)
			vectors = append(vectors, vector{want, dur, fps})
		}
	}
	for _, dur := range []float64{4.166666666666667, 1.0333333333333334, 2.0666666666666669, 8.3333333333333339} {
		want := DurationFrames(&IR{Meta: Meta{FPS: 30, DurationSec: dur}}, 30)
		vectors = append(vectors, vector{want, dur, 30})
	}

	payload, err := json.Marshal(map[string]any{"tolerance": frameSnapTolerance, "vectors": vectors})
	require.NoError(t, err)

	cmd := exec.Command(node, runner)
	cmd.Dir = mustGetwd(t)
	cmd.Stdin = bytes.NewReader(payload)
	out, runErr := cmd.CombinedOutput()
	require.NoError(t, runErr, "parity runner failed:\n%s", out)

	var report struct {
		OK               bool  `json:"ok"`
		ToleranceMatches bool  `json:"toleranceMatches"`
		Checked          int   `json:"checked"`
		Mismatches       []any `json:"mismatches"`
	}
	require.NoError(t, json.Unmarshal(out, &report), "runner output was not JSON:\n%s", out)
	require.True(t, report.ToleranceMatches, "builder FRAME_SNAP != Go frameSnapTolerance")
	require.True(t, report.OK, "timeline-builder.js disagrees with Go DurationFrames: %v", report.Mismatches)
	require.Equal(t, len(vectors), report.Checked)
	t.Logf("host/timeline parity: %d vectors agree, tolerance %g on both sides", report.Checked, frameSnapTolerance)
}
