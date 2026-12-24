package videoapp

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/haozing/ploykit/platform/webx"
)

// The optional beat-analysis lane's application service (remediation plan
// Task 14; delivery audit R-11). The adapters — the local energy-v1
// estimator and the remote provider — existed, but nothing called them:
// there was no app service, no endpoint and no composition-root wiring, so a
// TempoMap estimate could not be produced through any real interface.
//
// The lane is a DRAFT producer. AnalyzeTempo returns an estimated map
// labelled as such (Estimated=true, AnalysisMode named, Truncated recorded
// when the estimator saw only the head of a longer track); it becomes the
// project's beat document only through the explicit adopt step. The manual
// map needs none of this and stays the author-truth default.

// Audio track names as the IR spells them (IR.Audio.Voice / IR.Audio.BGM).
const (
	AudioTrackVoice = "voice"
	AudioTrackBGM   = "bgm"
)

// maxAnalysisAudioBytes bounds the copy materialized for the local
// estimator; a larger object is refused before it is read whole.
const maxAnalysisAudioBytes = 256 << 20

// TempoAnalyzer estimates a beat map from one stored audio object. The
// adapters/beat EnergyV1Analyzer and RemoteAnalyzer both satisfy it.
type TempoAnalyzer interface {
	AnalyzeStored(ctx context.Context, audio StoredAudio) (*TempoMap, error)
}

// StoredAudio is one stored audio object handed to an analyzer: its storage
// key always, and a local read-only copy when the host could materialize
// one ("" when it could not — the local estimator needs the path, because a
// storage key is not a path on any backend; a remote provider works from
// the key alone).
type StoredAudio struct {
	Key  string
	Path string
	// FPS is the video frame rate the returned map must be expressed in
	// (segment StartFrame values are video frames at this rate).
	FPS int
}

// TempoAnalysis is the outcome of one analysis run.
type TempoAnalysis struct {
	// Track is the analyzed audio track: "voice" | "bgm".
	Track string `json:"track"`
	// AudioKey is the storage key that was analyzed.
	AudioKey string `json:"audioKey"`
	// Tempo is the estimate (Estimated=true). A draft unless Adopted.
	Tempo *TempoMap `json:"tempo"`
	// Adopted: the estimate was written into the project's IR (IR.Tempo).
	Adopted bool `json:"adopted"`
	// Version is the project version after an adopt.
	Version int `json:"version,omitempty"`
	// SourceStatus after an adopt: a raw IR mutation flips a synced project
	// to custom (the SceneSpec is no longer the author truth) — the caller
	// is told, never left to discover it.
	SourceStatus SourceStatus `json:"sourceStatus,omitempty"`
}

// ErrBeatAnalysisUnavailable: the optional lane is not configured. The
// manual beat map keeps working (the code is in internal/video/doc.go).
var ErrBeatAnalysisUnavailable = webx.NewError(503, "E_BEAT_ANALYSIS_UNAVAILABLE",
	"no beat analyzer is configured (set CAPX_FFMPEG_PATH for the local estimator or VIDEO_BEAT_ANALYSIS_URL for a remote provider); the manual beat map needs neither")

// UseTempoAnalyzer installs the optional analyzer (composition-root wiring).
func (s *ProjectService) UseTempoAnalyzer(a TempoAnalyzer) *ProjectService {
	s.tempoAnalyzer = a
	return s
}

// AnalyzeTempo runs the analyzer over one of the project's audio tracks and
// returns the estimated map. With adopt the estimate is written into the
// project's IR through the ordinary Mutate transaction (expectedVersion is
// then mandatory — a blind overwrite would clobber concurrent edits).
func (s *ProjectService) AnalyzeTempo(ctx context.Context, p *webx.Principal, projectID, track string, adopt bool, expectedVersion *int) (*TempoAnalysis, error) {
	if track != AudioTrackVoice && track != AudioTrackBGM {
		return nil, webx.NewError(400, "E_VIDEO_IR_INVALID", fieldMsg("track", "track must be \"voice\" or \"bgm\""))
	}
	if s.tempoAnalyzer == nil {
		return nil, ErrBeatAnalysisUnavailable
	}
	if adopt && expectedVersion == nil {
		return nil, webx.NewError(400, "E_VIDEO_IR_INVALID", fieldMsg("expected_version", "expected_version is required when adopting the estimate into the project"))
	}
	// Get is the ownership gate (uuid shape → workspace predicate →
	// membership) and already carries the IR.
	pr, err := s.Get(ctx, p, projectID)
	if err != nil {
		return nil, err
	}
	var key string
	if pr.IR.Audio != nil {
		switch track {
		case AudioTrackVoice:
			if pr.IR.Audio.Voice != nil {
				key = pr.IR.Audio.Voice.Key
			}
		case AudioTrackBGM:
			if pr.IR.Audio.BGM != nil {
				key = pr.IR.Audio.BGM.Key
			}
		}
	}
	if key == "" {
		return nil, webx.NewError(400, "E_VIDEO_IR_INVALID", fieldMsg("track",
			fmt.Sprintf("the project has no %s audio to analyze", track)))
	}
	// Tenant gate on the read (defense in depth: the key came from the
	// project's own IR, which the write path already scoped).
	if !strings.HasPrefix(key, "video/"+p.WorkspaceID+"/") {
		return nil, webx.NewError(400, "E_VIDEO_IR_INVALID", fieldMsg("track",
			"audio key must live under video/<this workspace>/"))
	}
	fps := pr.IR.Meta.FPS
	if fps <= 0 {
		fps = 30 // in-memory IRs predate stamping; the analyzer needs a rate
	}
	audio := StoredAudio{Key: key, FPS: fps}
	if s.ports.Store != nil {
		path, release, merr := s.materializeAudio(ctx, key)
		if merr != nil {
			return nil, merr
		}
		defer release()
		audio.Path = path
	}
	tm, aerr := s.tempoAnalyzer.AnalyzeStored(ctx, audio)
	if aerr != nil {
		return nil, aerr
	}
	if tm == nil || len(tm.Segments) == 0 {
		return nil, fmt.Errorf("beat analysis of %s returned no segments", key)
	}
	// An estimate is never passed off as author truth, whatever the
	// provider returned.
	tm.Estimated = true
	if tm.AnalysisMode == "" {
		tm.AnalysisMode = "unknown"
	}
	// The draft contract is the same map contract the IR gate enforces
	// (delivery audit r3, T3-09): a malformed provider/estimator answer is
	// refused HERE, with a named 502, instead of being returned as a usable
	// draft and exploding at adopt.
	if verr := tm.ValidateAggregate(); verr != nil {
		return nil, webx.NewError(502, "E_BEAT_ANALYSIS_INVALID",
			"beat analysis returned an invalid map: "+verr.Error())
	}
	out := &TempoAnalysis{Track: track, AudioKey: key, Tempo: tm}
	if !adopt {
		return out, nil
	}
	version, _, err := s.Mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
		// Re-validate the SAME aggregate with the project's frame domain
		// before the write: a segment starting past the timeline is refused
		// with its field path here, not later inside IR.Validate.
		if verr := tm.validate(DurationFrames(ir, ir.Meta.FPS)); verr != nil {
			return irInvalid(verr)
		}
		// IR.Tempo takes precedence over the legacy IR.Beats grid, which is
		// left untouched (it stays valid history of the manual map).
		ir.Tempo = tm
		return nil
	})
	if err != nil {
		return nil, err
	}
	out.Adopted = true
	out.Version = version
	if st, serr := s.GetSourceState(ctx, p, projectID); serr == nil {
		out.SourceStatus = st.Status
	}
	return out, nil
}

// materializeAudio copies one stored audio object to a temp file for the
// local estimator (ffmpeg needs a real path) and returns its name with the
// removal function. The copy is bounded: an object larger than the analysis
// limit is refused as it streams, never read whole.
func (s *ProjectService) materializeAudio(ctx context.Context, key string) (string, func(), error) {
	src, _, err := s.ports.Store.Open(ctx, key)
	if err != nil {
		return "", nil, fmt.Errorf("open audio %s: %w", key, err)
	}
	defer src.Close()
	// ffmpeg probes the format from the bytes; the extension only helps it
	// pick the right demuxer first. storagex keys are already charset-safe.
	ext := strings.ToLower(filepath.Ext(key))
	if len(ext) > 8 || !strings.HasPrefix(ext, ".") {
		ext = ""
	}
	tmp, err := os.CreateTemp("", "video-audio-*"+ext)
	if err != nil {
		return "", nil, fmt.Errorf("materialize audio: %w", err)
	}
	name := tmp.Name()
	n, err := io.Copy(tmp, io.LimitReader(src, maxAnalysisAudioBytes+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(name)
		return "", nil, fmt.Errorf("materialize audio: %w", err)
	}
	if n > maxAnalysisAudioBytes {
		os.Remove(name)
		return "", nil, webx.NewError(400, "E_VIDEO_IR_INVALID", fieldMsg("track",
			fmt.Sprintf("audio object exceeds the %d MiB analysis limit", maxAnalysisAudioBytes>>20)))
	}
	return name, func() { os.Remove(name) }, nil
}
