// Package beat provides the optional audio beat analysis lane (remediation
// plan Task 14): a local energy-based estimator (energy-v1) and a remote
// analysis adapter. Both produce a TempoMap draft; the MANUAL map remains
// the author-truth default and never requires either.
//
// Estimation is honestly labelled: Estimated=true + AnalysisMode names the
// estimator + Confidence∈[0,1]. The review gate (Task 15) treats low
// confidence as WARN — an estimate is never passed off as audio truth.
package beat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/haozing/ploykit/platform/webx"
	videoapp "myproduct/internal/video/app"
)

// AnalysisProvider is the pluggable analysis port: audio input → TempoMap
// draft whose segment StartFrame values are VIDEO frames at `fps`.
//
// The fps parameter is load-bearing (delivery audit R-11, found by the real
// estimator's end-to-end test): energy-v1 detects onsets on a 22050 Hz
// sample grid and used to publish that grid's indices as StartFrame — the
// first segment "started" at sample 9728, which the app read as video frame
// 9728 and refused (beyond a 300-frame timeline). The adapter now converts;
// the remote provider receives the fps and must answer in it.
type AnalysisProvider interface {
	Analyze(ctx context.Context, audioKey string, fps int) (*videoapp.TempoMap, error)
}

// analysis constants (plan Task 14 Step 3).
const (
	sampleRate    = 22050
	windowSize    = 1024
	hopSize       = 512
	maxSeconds    = 600
	minBPM        = 60.0
	maxBPM        = 200.0
	remoteTimeout = 60 * time.Second
	maxResponse   = 1 << 20 // 1 MiB
)

// EnergyV1Analyzer is the local estimator: ffmpeg decodes the audio to
// mono/22050Hz/f32le PCM (fixed executable, argv only — no shell), a
// positive-energy-flux onset detector feeds a 60–200 BPM autocorrelation
// scorer, the first strong onset fixes the phase, and silence gaps split
// TempoSegments.
//
// Decoding is capped at maxSeconds. The cap used to be silent: a longer
// track yielded a map of its head with nothing saying so (delivery audit
// R-11). The map now carries the fact — Truncated + AnalyzedSeconds — and
// the review gate WARNs on it.
type EnergyV1Analyzer struct {
	FFMpegPath string
	// decodeSeconds caps the decoded span (0 = maxSeconds). Tests lower it.
	decodeSeconds int
}

// Analyze implements AnalysisProvider. audioKey is whatever ffmpeg accepts
// as an input — on the app side the service materializes the storage object
// to a temp file and passes that path (a storage key is not a path on any
// backend).
func (a *EnergyV1Analyzer) Analyze(ctx context.Context, audioKey string, fps int) (*videoapp.TempoMap, error) {
	if audioKey == "" {
		return nil, fmt.Errorf("beat: audio key is required")
	}
	if fps <= 0 {
		return nil, fmt.Errorf("beat: fps must be > 0 (the map's StartFrame values are video frames at this rate)")
	}
	if a.FFMpegPath == "" {
		return nil, fmt.Errorf("beat: ffmpeg path is required for energy-v1 analysis")
	}
	pcm, sourceSeconds, err := a.decodePCM(ctx, audioKey)
	if err != nil {
		return nil, err
	}
	limit := float64(a.decodeLimit())
	analyzed := float64(len(pcm)) / sampleRate
	// Truncated when the source is known to outlast the cap, or — with no
	// declared duration — when the decode stopped exactly at the cap (the
	// conservative reading: the tail is unknown, so say so).
	truncated := sourceSeconds > limit+0.05 || (sourceSeconds == 0 && analyzed >= limit-0.05)
	return a.analyzePCM(pcm, truncated, analyzed, fps)
}

func (a *EnergyV1Analyzer) decodeLimit() int {
	if a.decodeSeconds > 0 {
		return a.decodeSeconds
	}
	return maxSeconds
}

// ffmpegDurationRe matches the source duration line ffmpeg prints on stderr
// ("  Duration: 00:03:45.23, start: …"); "Duration: N/A" does not match.
var ffmpegDurationRe = regexp.MustCompile(`Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)`)

// ffmpegDuration reads the source duration out of ffmpeg's stderr; ok=false
// when ffmpeg printed none.
func ffmpegDuration(stderr string) (seconds float64, ok bool) {
	m := ffmpegDurationRe.FindStringSubmatch(stderr)
	if m == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	sec, _ := strconv.ParseFloat(m[3], 64)
	return float64(h)*3600 + float64(min)*60 + sec, true
}

// decodePCM runs ffmpeg (argv slice, never a shell string) and reads at most
// decodeLimit seconds of mono f32le samples. sourceSeconds is the duration
// ffmpeg reported for the input (0 = not reported).
func (a *EnergyV1Analyzer) decodePCM(ctx context.Context, audioKey string) (pcm []float32, sourceSeconds float64, err error) {
	cmd := exec.CommandContext(ctx, a.FFMpegPath,
		"-hide_banner", "-nostats",
		"-t", fmt.Sprintf("%d", a.decodeLimit()),
		"-i", audioKey,
		"-vn", "-ac", "1", "-ar", fmt.Sprintf("%d", sampleRate),
		"-f", "f32le", "-acodec", "pcm_f32le", "pipe:1",
	)
	var out bytes.Buffer
	cmd.Stdout = &out
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := lastFFmpegLine(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, 0, fmt.Errorf("beat: ffmpeg decode failed: %s", msg)
	}
	sourceSeconds, _ = ffmpegDuration(stderr.String())
	b := out.Bytes()
	n := len(b) / 4
	if n == 0 {
		return nil, 0, fmt.Errorf("beat: audio decoded to zero samples (empty or silent input)")
	}
	pcm = make([]float32, n)
	buf := b
	for i := range pcm {
		bits := uint32(buf[i*4]) | uint32(buf[i*4+1])<<8 | uint32(buf[i*4+2])<<16 | uint32(buf[i*4+3])<<24
		pcm[i] = math.Float32frombits(bits)
		if math.IsNaN(float64(pcm[i])) || math.IsInf(float64(pcm[i]), 0) {
			pcm[i] = 0
		}
	}
	return pcm, sourceSeconds, nil
}

// lastFFmpegLine keeps ffmpeg's error out of its informational stderr (the
// duration probe needs the info log; an error is printed last, unindented).
func lastFFmpegLine(stderr string) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// analyzePCM runs the estimator over decoded samples.
func (a *EnergyV1Analyzer) analyzePCM(pcm []float32, truncated bool, analyzedSeconds float64, fps int) (*videoapp.TempoMap, error) {
	frames, flux := energyFlux(pcm)
	if len(frames) < 4 {
		return nil, fmt.Errorf("beat: audio too short for tempo estimation (%d windows)", len(frames))
	}
	onsets := pickOnsets(flux)
	if len(onsets) == 0 {
		return nil, fmt.Errorf("beat: no onsets detected (audio may be silence)")
	}
	bpm, score := autocorrelateBPM(onsets, len(frames))
	phase := onsets[0] // first strong onset fixes the downbeat
	segments := splitSegments(onsets, flux, phase, bpm, fps)
	confidence := estimateConfidence(score, len(onsets))

	return &videoapp.TempoMap{
		Segments:        segments,
		AnalysisMode:    "energy-v1",
		Estimated:       true,
		Confidence:      confidence,
		Truncated:       truncated,
		AnalyzedSeconds: math.Round(analyzedSeconds*100) / 100,
	}, nil
}

// energyFlux computes windowed RMS and the positive half-wave rectified
// energy difference (onset strength function) over hop positions.
func energyFlux(pcm []float32) ([]int, []float64) {
	n := (len(pcm)-windowSize)/hopSize + 1
	if n <= 0 {
		return nil, nil
	}
	rms := make([]float64, n)
	for w := 0; w < n; w++ {
		start := w * hopSize
		var sum float64
		for i := 0; i < windowSize; i++ {
			v := float64(pcm[start+i])
			sum += v * v
		}
		rms[w] = math.Sqrt(sum / windowSize)
	}
	flux := make([]float64, n)
	frames := make([]int, n)
	for w := 1; w < n; w++ {
		d := rms[w] - rms[w-1]
		if d > 0 {
			flux[w] = d
		}
		frames[w] = w
	}
	frames = frames[1:]
	flux = flux[1:]
	return frames, flux
}

// pickOnsets thresholds the flux at median + 2×MAD and collapses adjacent
// detections into single onset positions (window indexes).
func pickOnsets(flux []float64) []int {
	if len(flux) == 0 {
		return nil
	}
	sorted := append([]float64(nil), flux...)
	sort.Float64s(sorted)
	median := sorted[len(sorted)/2]
	dev := make([]float64, len(sorted))
	for i, v := range sorted {
		dev[i] = math.Abs(v - median)
	}
	sort.Float64s(dev)
	mad := dev[len(dev)/2]
	threshold := median + 2*mad
	// The median/MAD floor alone is too permissive on near-silent fronts
	// (noise passes and drags the phase to window 2). Require candidates to
	// also clear 25% of the peak flux — real clicks clear it easily, noise
	// does not.
	peak := 0.0
	for _, v := range flux {
		if v > peak {
			peak = v
		}
	}
	floor := peak * 0.25
	var onsets []int
	last := -10
	for i := 1; i < len(flux)-1; i++ {
		v := flux[i]
		if v <= threshold || v <= floor || i-last <= 2 {
			continue
		}
		// Snap to the LOCAL MAXIMUM: the threshold crossing rides the attack
		// ramp (1-2 windows before the peak), and the phase anchor must be
		// the peak, not the ramp.
		peak := i
		for j := i + 1; j < len(flux) && flux[j] >= flux[j-1] && j-last > 2; j++ {
			peak = j
		}
		onsets = append(onsets, peak)
		last = peak
	}
	return onsets
}

// autocorrelateBPM scores onset-interval autocorrelation over 60–200 BPM and
// returns the best candidate with its normalized score.
func autocorrelateBPM(onsets []int, totalFrames int) (float64, float64) {
	if len(onsets) < 2 {
		return 120, 0 // unscored fallback: the caller marks low confidence
	}
	intervals := make([]int, 0, len(onsets)-1)
	for i := 1; i < len(onsets); i++ {
		intervals = append(intervals, onsets[i]-onsets[i-1])
	}
	scored := make([]struct {
		bpm   float64
		score float64
	}, 0, 1401)
	for bpm := 60.0; bpm <= 200.0; bpm += 0.1 {
		hop := 60.0 / bpm * sampleRate / hopSize // windows per beat
		var score float64
		for _, iv := range intervals {
			beats := float64(iv) / hop
			score += math.Exp(-0.5 * math.Pow(beats-math.Round(beats), 2))
		}
		score /= float64(len(intervals))
		scored = append(scored, struct {
			bpm   float64
			score float64
		}{bpm, score})
	}
	// Octave disambiguation: a click track scores every metrical octave of
	// its true tempo almost equally (each interval lands on a beat at any
	// divisor). Two-step fix:
	//  1) among near-best (≥97%) candidates pick the ONE whose beat grid
	//     matches the most-common onset interval best (smallest residual);
	//  2) fold candidates below 80 BPM up by ×2 until they reach the beat
	//     level (80 = the lower bound of typical perceptual beat tempo).
	sort.Slice(scored, func(i, j int) bool { return scored[i].score > scored[j].score })
	bestScore := scored[0].score
	mode := mostCommonInterval(intervals)
	best, bestResidual := 120.0, math.MaxFloat64
	for _, c := range scored {
		if c.score < bestScore*0.97 {
			continue
		}
		hop := 60.0 / c.bpm * sampleRate / hopSize
		residual := math.Abs(float64(mode)/hop - math.Round(float64(mode)/hop))
		if residual < bestResidual {
			best, bestResidual = c.bpm, residual
		}
	}
	// Local refinement: the coarse hop-quantized search lands ±3 BPM off
	// (a 120 BPM beat is 22 windows; a 0.5 BPM step slides the grid ~0.5
	// window per beat — enough to win on the wrong candidate). Refine at
	// 0.05 BPM over ±3 around the coarse winner, scoring the FULL interval
	// set (not just the mode).
	refined, refinedScore := best, -1.0
	for b := best - 3; b <= best+3; b += 0.05 {
		if b < minBPM || b > maxBPM {
			continue
		}
		hop := 60.0 / b * sampleRate / hopSize
		var score float64
		for _, iv := range intervals {
			beats := float64(iv) / hop
			score += math.Exp(-0.5 * math.Pow(beats-math.Round(beats), 2))
		}
		score /= float64(len(intervals))
		if score > refinedScore {
			refined, refinedScore = b, score
		}
	}
	best = refined
	for best < 80 {
		best *= 2
	}
	return best, bestScore
}

// mostCommonInterval returns the modal onset interval (rounded to 1 window).
func mostCommonInterval(intervals []int) int {
	if len(intervals) == 0 {
		return 1
	}
	counts := map[int]int{}
	best, bestN := intervals[0], 0
	for _, iv := range intervals {
		counts[iv]++
		if counts[iv] > bestN {
			best, bestN = iv, counts[iv]
		}
	}
	return best
}

// splitSegments cuts the timeline at silence/long-gap boundaries (>= 2s of
// onset silence) so each TempoSegment carries one tempo regime. StartFrame
// values are VIDEO frames at fps (see AnalysisProvider): the onset's sample
// index lands on the first click (±1 hop).
func splitSegments(onsets []int, flux []float64, phaseWindow int, bpm float64, fps int) []videoapp.TempoSegment {
	last := -1
	segments := []videoapp.TempoSegment{{
		ID: "seg-1", StartFrame: bumpFrame(samplesToVideoFrame(phaseWindow*hopSize, fps), &last), BPM: bpm, BeatsPerBar: 4,
	}}
	gapWindows := 2 * sampleRate / hopSize // 2 seconds of silence
	silence := 0
	segIndex := 1
	for i := 1; i < len(onsets); i++ {
		gap := onsets[i] - onsets[i-1]
		if gap >= gapWindows {
			silence++
		} else {
			silence = 0
		}
		// Two consecutive 2s+ gaps = a section boundary.
		if silence >= 2 {
			segments = append(segments, videoapp.TempoSegment{
				ID:          fmt.Sprintf("seg-%d", segIndex+1),
				StartFrame:  bumpFrame(samplesToVideoFrame(onsets[i]*hopSize, fps), &last),
				BPM:         bpm,
				BeatsPerBar: 4,
			})
			segIndex++
			silence = 0
		}
	}
	return segments
}

// samplesToVideoFrame converts a 22050 Hz sample index to a video frame at fps.
func samplesToVideoFrame(samples, fps int) int {
	return int(math.Round(float64(samples) / sampleRate * float64(fps)))
}

// bumpFrame keeps starts strictly increasing after the conversion: two
// onsets inside one video frame would collide (the app refuses overlapping
// segments), so the later one moves one frame on.
func bumpFrame(frame int, last *int) int {
	if frame <= *last {
		frame = *last + 1
	}
	*last = frame
	return frame
}

// estimateConfidence folds the autocorrelation score and onset density into
// a [0,1] self-assessment (never a guarantee — Estimated stays true).
func estimateConfidence(score float64, onsets int) float64 {
	base := math.Max(0, math.Min(1, score))
	density := math.Min(1, float64(onsets)/32)
	return math.Round(base*0.7+density*0.3*100) / 100
}

// RemoteAnalyzer posts the audio key to VIDEO_BEAT_ANALYSIS_URL/analyze and
// strictly validates the response (60s timeout, 1MiB cap, segment checks).
type RemoteAnalyzer struct {
	BaseURL string
	Client  *http.Client
}

// Analyze implements AnalysisProvider.
func (r *RemoteAnalyzer) Analyze(ctx context.Context, audioKey string, fps int) (*videoapp.TempoMap, error) {
	if r.BaseURL == "" || audioKey == "" {
		return nil, fmt.Errorf("beat: remote analyzer needs a base URL and an audio key")
	}
	if fps <= 0 {
		return nil, fmt.Errorf("beat: fps must be > 0 (the service must answer StartFrame in video frames at this rate)")
	}
	client := r.Client
	if client == nil {
		client = &http.Client{Timeout: remoteTimeout}
	}
	body, _ := json.Marshal(map[string]any{"audio_key": audioKey, "fps": fps})
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(r.BaseURL, "/")+"/analyze", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("beat: remote request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		// Task 20 error contract: an unavailable OPTIONAL provider is a
		// structured degradation (E_BEAT_ANALYSIS_UNAVAILABLE) — the manual
		// TempoMap path keeps working and the caller must not pretend the
		// remote result existed.
		return nil, webx.NewError(503, "E_BEAT_ANALYSIS_UNAVAILABLE",
			"beat analysis service unreachable: "+err.Error())
	}
	defer resp.Body.Close()
	limited := io.LimitReader(resp.Body, maxResponse+1)
	payload, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("beat: remote response read: %w", err)
	}
	if len(payload) > maxResponse {
		return nil, fmt.Errorf("beat: remote response exceeds 1 MiB")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, webx.NewError(503, "E_BEAT_ANALYSIS_UNAVAILABLE",
			fmt.Sprintf("beat analysis service returned %d", resp.StatusCode))
	}
	var tm videoapp.TempoMap
	if err := json.Unmarshal(payload, &tm); err != nil {
		return nil, fmt.Errorf("beat: remote response is not a TempoMap: %w", err)
	}
	tm.AnalysisMode = "remote"
	tm.Estimated = true
	// The provider and the app service share ONE map contract (delivery audit
	// r3, T3-09): duplicate ids, unsorted/overlapping segments, out-of-range
	// confidence and the label rules are refused here, before the map is
	// handed to the service at all.
	if verr := tm.ValidateAggregate(); verr != nil {
		return nil, webx.NewError(502, "E_BEAT_ANALYSIS_INVALID",
			"beat analysis service returned an invalid map: "+verr.Error())
	}
	return &tm, nil
}

// --- the app port (videoapp.TempoAnalyzer) ----------------------------------

var (
	_ videoapp.TempoAnalyzer = (*EnergyV1Analyzer)(nil)
	_ videoapp.TempoAnalyzer = (*RemoteAnalyzer)(nil)
)

// AnalyzeStored adapts the local estimator to the app's port: it needs the
// materialized local copy — a storage key is not a path on any backend — and
// answers StartFrame in video frames at the project's fps.
func (a *EnergyV1Analyzer) AnalyzeStored(ctx context.Context, audio videoapp.StoredAudio) (*videoapp.TempoMap, error) {
	if audio.Path == "" {
		return nil, webx.NewError(503, "E_BEAT_ANALYSIS_UNAVAILABLE",
			"the local beat estimator needs the audio materialized to a file (storage is not wired)")
	}
	return a.Analyze(ctx, audio.Path, audio.FPS)
}

// AnalyzeStored adapts the remote provider to the app's port: the service
// receives the storage key, fetches the object itself and must answer
// StartFrame in video frames at the given fps.
func (r *RemoteAnalyzer) AnalyzeStored(ctx context.Context, audio videoapp.StoredAudio) (*videoapp.TempoMap, error) {
	return r.Analyze(ctx, audio.Key, audio.FPS)
}
