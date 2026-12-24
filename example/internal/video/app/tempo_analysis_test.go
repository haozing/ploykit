package videoapp

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"os"
	"testing"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Delivery audit R-11: the optional beat-analysis lane's application service.
// The adapters existed with no caller; these tests pin the service that now
// sits in front of them — its gates before any database work, the draft /
// adopt split, and the materialized copy the local estimator depends on.

// fakeTempoAnalyzer stands in for a provider: it records what it was handed
// (the copy is gone by the time the call returns, so it reads it) and returns
// a fixed estimate.
type fakeTempoAnalyzer struct {
	got      StoredAudio
	content  []byte
	estimate TempoMap
	err      error
	calls    int
}

func (f *fakeTempoAnalyzer) AnalyzeStored(_ context.Context, audio StoredAudio) (*TempoMap, error) {
	f.calls++
	f.got = audio
	if f.err != nil {
		return nil, f.err
	}
	if audio.Path != "" {
		b, rerr := os.ReadFile(audio.Path)
		if rerr != nil {
			return nil, rerr
		}
		f.content = b
	}
	out := f.estimate
	return &out, nil
}

func estimateMap() TempoMap {
	return TempoMap{
		Segments:     []TempoSegment{{ID: "seg-1", StartFrame: 0, BPM: 120, BeatsPerBar: 4}},
		AnalysisMode: "energy-v1",
		Estimated:    true,
		Confidence:   0.9,
	}
}

// TestAnalyzeTempo_GatesBeforeDatabaseWork: argument and configuration gates
// fire on a nil-pool service — nothing here reaches SQL.
func TestAnalyzeTempo_GatesBeforeDatabaseWork(t *testing.T) {
	svc := NewProjectService(nil, Ports{}, nil)
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws1", Source: webx.SourceSession}
	ctx := context.Background()

	_, err := svc.AnalyzeTempo(ctx, p, "p1", "drums", false, nil)
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status)
	assert.Equal(t, "E_VIDEO_IR_INVALID", we.Code)

	_, err = svc.AnalyzeTempo(ctx, p, "p1", AudioTrackBGM, false, nil)
	require.ErrorIs(t, err, ErrBeatAnalysisUnavailable, "no analyzer wired is the structured 503, not a crash")

	fake := &fakeTempoAnalyzer{estimate: estimateMap()}
	svc.UseTempoAnalyzer(fake)
	_, err = svc.AnalyzeTempo(ctx, p, "p1", AudioTrackBGM, true, nil)
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status, "adopting without expected_version is refused before the analyzer runs")
	require.Zero(t, fake.calls)
}

// clickWAV writes `seconds` of 120 BPM clicks as an IEEE-float WAV — the
// shape the local estimator decodes.
func clickWAV(t *testing.T, seconds int) []byte {
	t.Helper()
	const rate = 22050
	n := seconds * rate
	pcm := make([]float32, n)
	for start := 0; start < n; start += rate / 2 {
		for i := 0; i < rate*30/1000 && start+i < n; i++ {
			pcm[start+i] = float32(0.9 * (1 - float64(i)/float64(rate*30/1000)) * math.Sin(2*math.Pi*1000*float64(i)/float64(rate)))
		}
	}
	data := make([]byte, 44+n*4)
	copy(data[0:], "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(36+n*4))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 3)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], rate)
	binary.LittleEndian.PutUint32(data[28:], rate*4)
	binary.LittleEndian.PutUint16(data[32:], 4)
	binary.LittleEndian.PutUint16(data[34:], 32)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], uint32(n*4))
	for i, v := range pcm {
		binary.LittleEndian.PutUint32(data[44+i*4:], math.Float32bits(v))
	}
	return data
}

// TestIntegration_AnalyzeTempo: draft vs adopt against the real service SQL.
func TestIntegration_AnalyzeTempo(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	store, err := storagex.NewLocal(t.TempDir())
	require.NoError(t, err)
	e.svc.ports.Store = store

	wav := clickWAV(t, 3)
	key := "video/" + e.wsID + "/assets/bgm.wav"
	_, err = store.Put(ctx, key, "audio/wav", bytes.NewReader(wav))
	require.NoError(t, err)

	pr, err := e.svc.Create(ctx, e.principal(e.wsID), "节拍分析")
	require.NoError(t, err)

	fake := &fakeTempoAnalyzer{estimate: estimateMap()}
	e.svc.UseTempoAnalyzer(fake)

	// No audio on the track yet: a field error, and the analyzer is idle.
	_, err = e.svc.AnalyzeTempo(ctx, e.principal(e.wsID), pr.ID, AudioTrackBGM, false, nil)
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status)
	require.Zero(t, fake.calls)

	_, _, err = e.svc.Mutate(ctx, e.principal(e.wsID), pr.ID, nil, func(ir *IR) error {
		ir.Audio = &Audio{BGM: &AudioTrack{Key: key, DurationSec: 3}}
		return nil
	})
	require.NoError(t, err)

	// Draft: the analyzer gets the key AND a materialized copy with the
	// exact stored bytes; the project is untouched.
	out, err := e.svc.AnalyzeTempo(ctx, e.principal(e.wsID), pr.ID, AudioTrackBGM, false, nil)
	require.NoError(t, err)
	assert.False(t, out.Adopted)
	assert.Equal(t, key, out.AudioKey)
	assert.Equal(t, AudioTrackBGM, out.Track)
	assert.True(t, out.Tempo.Estimated)
	require.Equal(t, key, fake.got.Key)
	assert.Equal(t, 30, fake.got.FPS, "the map must come back in the project's video frames")
	assert.NotEmpty(t, fake.got.Path, "the local estimator needs a real file")
	assert.Equal(t, wav, fake.content, "the materialized copy is the stored object, byte for byte")
	_, statErr := os.Stat(fake.got.Path)
	assert.True(t, os.IsNotExist(statErr), "the copy is removed when the call returns")
	got, err := e.svc.Get(ctx, e.principal(e.wsID), pr.ID)
	require.NoError(t, err)
	assert.Nil(t, got.IR.Tempo, "a draft is never written")

	// Adopt: version-gated like every IR mutation.
	_, err = e.svc.AnalyzeTempo(ctx, e.principal(e.wsID), pr.ID, AudioTrackBGM, true, nil)
	require.ErrorAs(t, err, &we)
	assert.Equal(t, 400, we.Status)
	stale := got.Version - 1
	_, err = e.svc.AnalyzeTempo(ctx, e.principal(e.wsID), pr.ID, AudioTrackBGM, true, &stale)
	assert.Error(t, err, "a stale expected_version conflicts")

	out, err = e.svc.AnalyzeTempo(ctx, e.principal(e.wsID), pr.ID, AudioTrackBGM, true, &got.Version)
	require.NoError(t, err)
	assert.True(t, out.Adopted)
	assert.Equal(t, got.Version+1, out.Version)
	assert.Equal(t, SourceLegacy, out.SourceStatus, "a raw IR mutation leaves a legacy project legacy (synced would flip to custom)")
	got, err = e.svc.Get(ctx, e.principal(e.wsID), pr.ID)
	require.NoError(t, err)
	require.NotNil(t, got.IR.Tempo)
	assert.True(t, got.IR.Tempo.Estimated)
	assert.Equal(t, "energy-v1", got.IR.Tempo.AnalysisMode)
	assert.InDelta(t, 120, got.IR.Tempo.Segments[0].BPM, 0.001)
	assert.Nil(t, got.IR.Beats, "the legacy grid is not invented")

	// A provider that returns an unlabelled or empty map cannot pass itself
	// off as truth or as a result.
	lying := *fake
	lying.estimate = TempoMap{Segments: estimateMap().Segments}
	*fake = lying
	out, err = e.svc.AnalyzeTempo(ctx, e.principal(e.wsID), pr.ID, AudioTrackBGM, false, nil)
	require.NoError(t, err)
	assert.True(t, out.Tempo.Estimated, "Estimated is forced on whatever the provider returned")
	assert.Equal(t, "unknown", out.Tempo.AnalysisMode)
	empty := *fake
	empty.estimate = TempoMap{}
	*fake = empty
	_, err = e.svc.AnalyzeTempo(ctx, e.principal(e.wsID), pr.ID, AudioTrackBGM, false, nil)
	require.Error(t, err, "an estimate without segments is an error, not a beat map")

	// The truncation fact survives the service and reaches the review gate.
	trunc := *fake
	trunc.estimate = estimateMap()
	trunc.estimate.Truncated = true
	trunc.estimate.AnalyzedSeconds = 600
	*fake = trunc
	out, err = e.svc.AnalyzeTempo(ctx, e.principal(e.wsID), pr.ID, AudioTrackBGM, false, nil)
	require.NoError(t, err)
	spec := &SceneSpec{Beats: out.Tempo}
	codes := map[string]bool{}
	for _, c := range CheckTempoEstimate(spec) {
		codes[c.Code] = true
	}
	assert.True(t, codes["TEMPO_ESTIMATE_TRUNCATED"], "a truncated analysis is a recorded WARN: %+v", codes)
}

// TestIntegration_AnalyzeTempo_ForeignKeyRefused: a track key outside the
// caller's workspace never reaches storage (defense in depth behind the
// write-time reference gate).
func TestIntegration_AnalyzeTempo_ForeignKeyRefused(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	store, err := storagex.NewLocal(t.TempDir())
	require.NoError(t, err)
	e.svc.ports.Store = store
	fake := &fakeTempoAnalyzer{estimate: estimateMap()}
	e.svc.UseTempoAnalyzer(fake)

	pr, err := e.svc.Create(ctx, e.principal(e.wsID), "越权键")
	require.NoError(t, err)
	foreign := "video/" + e.wsForeign + "/assets/x.wav"
	_, err = store.Put(ctx, foreign, "audio/wav", bytes.NewReader(clickWAV(t, 1)))
	require.NoError(t, err)
	_, _, err = e.svc.Mutate(ctx, e.principal(e.wsID), pr.ID, nil, func(ir *IR) error {
		ir.Audio = &Audio{Voice: &AudioTrack{Key: foreign, DurationSec: 1}}
		return nil
	})
	require.Error(t, err, "the write-time gate already refuses a foreign key")
}

// TestIntegration_AnalyzeTempoRejectsInvalidMap: the DRAFT contract is the
// map contract (delivery audit r3, T3-09). Duplicate ids, unsorted or
// overlapping segments and out-of-range confidence are refused with a named
// 502 BEFORE a draft is returned — the provider never smuggles a map the IR
// gate would reject at adopt.
func TestIntegration_AnalyzeTempoRejectsInvalidMap(t *testing.T) {
	e := newVideoEnv(t)
	ctx := context.Background()
	store, err := storagex.NewLocal(t.TempDir())
	require.NoError(t, err)
	e.svc.ports.Store = store
	wav := clickWAV(t, 3)
	key := "video/" + e.wsID + "/assets/bgm.wav"
	_, err = store.Put(ctx, key, "audio/wav", bytes.NewReader(wav))
	require.NoError(t, err)
	pr, err := e.svc.Create(ctx, e.principal(e.wsID), "非法节拍草稿")
	require.NoError(t, err)
	_, _, err = e.svc.Mutate(ctx, e.principal(e.wsID), pr.ID, nil, func(ir *IR) error {
		ir.Audio = &Audio{BGM: &AudioTrack{Key: key, DurationSec: 3}}
		return nil
	})
	require.NoError(t, err)

	base := TempoSegment{ID: "a", StartFrame: 0, BPM: 120, BeatsPerBar: 4}
	duplicate := TempoSegment{ID: "a", StartFrame: 60, BPM: 120, BeatsPerBar: 4}
	cases := map[string]TempoMap{
		"duplicate ids": {Segments: []TempoSegment{base, duplicate}, Estimated: true, AnalysisMode: "energy-v1", Confidence: 0.9},
		"unsorted":      {Segments: []TempoSegment{{ID: "b", StartFrame: 120, BPM: 120, BeatsPerBar: 4}, base}, Estimated: true, AnalysisMode: "energy-v1", Confidence: 0.9},
		"overlap":       {Segments: []TempoSegment{base, {ID: "b", StartFrame: 0, BPM: 150, BeatsPerBar: 4}}, Estimated: true, AnalysisMode: "energy-v1", Confidence: 0.9},
		"confidence":    {Segments: []TempoSegment{base}, Estimated: true, AnalysisMode: "energy-v1", Confidence: 1.5},
	}
	for name, tm := range cases {
		t.Run(name, func(t *testing.T) {
			e.svc.UseTempoAnalyzer(&fakeTempoAnalyzer{estimate: tm})
			_, err := e.svc.AnalyzeTempo(ctx, e.principal(e.wsID), pr.ID, AudioTrackBGM, false, nil)
			require.Error(t, err)
			var we *webx.Error
			require.ErrorAs(t, err, &we)
			assert.Equal(t, 502, we.Status)
			assert.Equal(t, "E_BEAT_ANALYSIS_INVALID", we.Code)
		})
	}

	// A map that is aggregate-valid but starts past the project's timeline is
	// refused at ADOPT with its field path (the shared validation re-runs with
	// the project's frame domain).
	_, _, err = e.svc.Mutate(ctx, e.principal(e.wsID), pr.ID, nil, func(ir *IR) error {
		ir.Meta = Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 3}
		return nil
	})
	require.NoError(t, err)
	got, err := e.svc.Get(ctx, e.principal(e.wsID), pr.ID)
	require.NoError(t, err)
	beyond := estimateMap()
	beyond.Segments = []TempoSegment{{ID: "late", StartFrame: 500, BPM: 120, BeatsPerBar: 4}}
	e.svc.UseTempoAnalyzer(&fakeTempoAnalyzer{estimate: beyond})
	_, err = e.svc.AnalyzeTempo(ctx, e.principal(e.wsID), pr.ID, AudioTrackBGM, true, &got.Version)
	require.Error(t, err)
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, "E_VIDEO_IR_INVALID", we.Code)
	assert.Contains(t, we.Message, "startFrame")
	assert.Contains(t, we.Message, "beyond durationFrames")
}
