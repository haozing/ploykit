package videohttp

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"net/http"
	"os/exec"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	videobeat "myproduct/internal/video/adapters/beat"
	videoapp "myproduct/internal/video/app"
)

// Tempo analysis over HTTP (delivery audit R-11).

// fakeTempoAnalyzer stands in for a provider at the HTTP boundary.
type fakeTempoAnalyzer struct{ calls int }

func (f *fakeTempoAnalyzer) AnalyzeStored(_ context.Context, audio videoapp.StoredAudio) (*videoapp.TempoMap, error) {
	f.calls++
	return &videoapp.TempoMap{
		Segments:     []videoapp.TempoSegment{{ID: "seg-1", StartFrame: 0, BPM: 120, BeatsPerBar: 4}},
		AnalysisMode: "fake",
		Estimated:    true,
		Confidence:   0.9,
	}, nil
}

// TestHandleAnalyzeTempo_UnwiredIs503: with no analyzer configured the route
// answers the structured degradation before touching the project.
func TestHandleAnalyzeTempo_UnwiredIs503(t *testing.T) {
	d := Deps{Svc: svc(true)}
	w := run(d.handleAnalyzeTempo, http.MethodPost, "/api/video/tempo/analyze",
		`{"project_id":"p1"}`, principal("ws1", false), nil)
	require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.Equal(t, "E_BEAT_ANALYSIS_UNAVAILABLE", errCode(t, w.Body.Bytes()))
}

// TestHandleAnalyzeTempo_Validation pins the wire contract: project_id is
// required, track is one of voice|bgm (default bgm), adopt needs
// expected_version — all refused before the analyzer runs.
func TestHandleAnalyzeTempo_Validation(t *testing.T) {
	analyzer := &fakeTempoAnalyzer{}
	d := Deps{Svc: svc(true).UseTempoAnalyzer(analyzer)}
	cases := []struct {
		name string
		body string
		code int
	}{
		{"missing project_id", `{"track":"bgm"}`, http.StatusBadRequest},
		{"bad track", `{"project_id":"p1","track":"drums"}`, http.StatusBadRequest},
		{"adopt without version", `{"project_id":"p1","adopt":true}`, http.StatusBadRequest},
	}
	for _, c := range cases {
		w := run(d.handleAnalyzeTempo, http.MethodPost, "/api/video/tempo/analyze", c.body, principal("ws1", false), nil)
		assert.Equal(t, c.code, w.Code, "%s: %s", c.name, w.Body.String())
	}
	require.Zero(t, analyzer.calls, "no request may reach the analyzer")
}

// clickWAV16 writes `seconds` of 120 BPM clicks as a 16-bit PCM WAV.
func clickWAV16(t *testing.T, seconds int) []byte {
	t.Helper()
	const rate = 22050
	n := seconds * rate
	data := make([]byte, 44+n*2)
	copy(data[0:], "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(36+n*2))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1) // PCM
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], rate)
	binary.LittleEndian.PutUint32(data[28:], rate*2)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], uint32(n*2))
	for start := 0; start < n; start += rate / 2 {
		for i := 0; i < rate*30/1000 && start+i < n; i++ {
			v := 0.9 * (1 - float64(i)/float64(rate*30/1000)) * math.Sin(2*math.Pi*1000*float64(i)/float64(rate))
			binary.LittleEndian.PutUint16(data[44+(start+i)*2:], uint16(int16(v*32767)))
		}
	}
	return data
}

type tempoAnalysisView struct {
	Track    string `json:"track"`
	AudioKey string `json:"audioKey"`
	Adopted  bool   `json:"adopted"`
	Version  int    `json:"version"`
	Tempo    struct {
		AnalysisMode string `json:"analysisMode"`
		Estimated    bool   `json:"estimated"`
		Truncated    bool   `json:"truncated"`
		Segments     []struct {
			BPM float64 `json:"bpm"`
		} `json:"segments"`
	} `json:"tempo"`
}

// TestE2E_TempoAnalyze_RealEstimator drives the production wiring end to end
// over real HTTP and PostgreSQL: stored audio → materialized copy → the real
// energy-v1 estimator through ffmpeg → draft → adopt into the project's IR.
// DB-gated (TEST_DATABASE_URL) and skipped without ffmpeg on PATH.
func TestE2E_TempoAnalyze_RealEstimator(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not on PATH; skipping the real-estimator e2e test")
	}
	s := newE2EStack(t)
	s.svc.UseTempoAnalyzer(&videobeat.EnergyV1Analyzer{FFMpegPath: ffmpeg})

	code, body, _ := s.do(t, http.MethodPost, "/api/video/projects", `{"title":"节拍分析"}`, s.wsID, nil)
	require.Equal(t, http.StatusCreated, code, string(body))
	var created struct {
		ID string `json:"id"`
	}
	decodeInto(t, body, &created)
	analyze := func(payload string) (int, []byte) {
		code, body, _ := s.do(t, http.MethodPost, "/api/video/tempo/analyze", payload, s.wsID, nil)
		return code, body
	}

	// No audio on the track yet: a field error through the route.
	code, body = analyze(fmt.Sprintf(`{"project_id":%q}`, created.ID))
	require.Equal(t, http.StatusBadRequest, code, string(body))

	key := "video/" + s.wsID + "/assets/bgm.wav"
	_, err = s.store.Put(context.Background(), key, "audio/wav", bytes.NewReader(clickWAV16(t, 8)))
	require.NoError(t, err)
	_, _, err = s.svc.Mutate(context.Background(), &webx.Principal{UserID: s.userID, WorkspaceID: s.wsID, Source: webx.SourceSession},
		created.ID, nil, func(ir *videoapp.IR) error {
			ir.Audio = &videoapp.Audio{BGM: &videoapp.AudioTrack{Key: key, DurationSec: 8}}
			return nil
		})
	require.NoError(t, err)

	// Draft: the real estimator heard the clicks.
	code, body = analyze(fmt.Sprintf(`{"project_id":%q,"track":"bgm"}`, created.ID))
	require.Equal(t, http.StatusOK, code, string(body))
	var draft tempoAnalysisView
	decodeInto(t, body, &draft)
	assert.False(t, draft.Adopted)
	assert.Equal(t, "bgm", draft.Track)
	assert.Equal(t, key, draft.AudioKey)
	assert.True(t, draft.Tempo.Estimated)
	assert.Equal(t, "energy-v1", draft.Tempo.AnalysisMode)
	assert.False(t, draft.Tempo.Truncated, "an 8s track is whole under the 600s cap")
	require.NotEmpty(t, draft.Tempo.Segments)
	assert.InDelta(t, 120, draft.Tempo.Segments[0].BPM, 1.0, "120 BPM clicks")

	// Adopt is version-gated, then lands in the project's IR.
	pr, err := s.svc.Get(context.Background(), &webx.Principal{UserID: s.userID, WorkspaceID: s.wsID, Source: webx.SourceSession}, created.ID)
	require.NoError(t, err)
	stale := pr.Version - 1
	code, _ = analyze(fmt.Sprintf(`{"project_id":%q,"track":"bgm","adopt":true,"expected_version":%d}`, created.ID, stale))
	assert.Equal(t, http.StatusConflict, code)
	code, body = analyze(fmt.Sprintf(`{"project_id":%q,"track":"bgm","adopt":true,"expected_version":%d}`, created.ID, pr.Version))
	require.Equal(t, http.StatusOK, code, string(body))
	var adopted tempoAnalysisView
	decodeInto(t, body, &adopted)
	assert.True(t, adopted.Adopted)
	assert.Equal(t, pr.Version+1, adopted.Version)
	assert.NotEmpty(t, adopted.Track)

	// Unwired hosts answer the structured degradation, never a crash.
	bare := newE2EStack(t)
	code, body, _ = bare.do(t, http.MethodPost, "/api/video/tempo/analyze",
		fmt.Sprintf(`{"project_id":%q}`, created.ID), bare.wsID, nil)
	assert.Equal(t, http.StatusServiceUnavailable, code, string(body))
	assert.Equal(t, "E_BEAT_ANALYSIS_UNAVAILABLE", errCode(t, body))

}
