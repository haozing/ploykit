package beat

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

func writeFile(path string, b []byte) error {
	return os.WriteFile(path, b, 0o644)
}

// ffmpegPath 供本包测试定位 ffmpeg（PATH 上的真身）。
func ffmpegPath(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not on PATH; skipping energy-v1 analysis tests")
	}
	return p
}

// clickTrack 生成 N 秒、给定 BPM 的合成点击音 WAV（16-bit PCM mono
// 22050Hz）：每拍一个 30ms 衰减脉冲。phaseShift 拍移动相位（半拍 = 切分
// 节奏仍应检出同一 BPM）。
func clickTrack(t *testing.T, dir string, seconds int, bpm float64) string {
	t.Helper()
	samplesPerBeat := int(60 / bpm * sampleRate)
	total := seconds * sampleRate
	pcm := make([]float32, total)
	pulseLen := sampleRate * 30 / 1000
	for beatStart := 0; beatStart < total; beatStart += samplesPerBeat {
		for i := 0; i < pulseLen && beatStart+i < total; i++ {
			env := 1.0 - float64(i)/float64(pulseLen)
			pcm[beatStart+i] = float32(0.9 * env * math.Sin(2*math.Pi*1000*float64(i)/sampleRate))
		}
	}
	// 轻微噪声底，避免完美静音段让检测器空转。
	rng := rand.New(rand.NewSource(42))
	for i := range pcm {
		pcm[i] += float32(rng.NormFloat64()) * 0.001
	}
	return writeWAV(t, dir, pcm)
}

// writeWAV 把 f32le PCM 打包成 RIFF/WAVE 文件（energy-v1 解码回读同一格式）。
func writeWAV(t *testing.T, dir string, pcm []float32) string {
	t.Helper()
	dataLen := len(pcm) * 4
	b := make([]byte, 44+dataLen)
	copy(b[0:], "RIFF")
	le32(b[4:], uint32(36+dataLen))
	copy(b[8:], "WAVEfmt ")
	le32(b[16:], 16)
	le16(b[20:], 3) // IEEE float
	le16(b[22:], 1) // mono
	le32(b[24:], sampleRate)
	le32(b[28:], sampleRate*4)
	le16(b[32:], 4)
	le16(b[34:], 32)
	copy(b[36:], "data")
	le32(b[40:], uint32(dataLen))
	for i, v := range pcm {
		le32(b[44+i*4:], math.Float32bits(v))
	}
	path := filepath.Join(dir, "track.wav")
	if err := writeFile(path, b); err != nil {
		t.Fatalf("write wav: %v", err)
	}
	return path
}

func le16(b []byte, v uint16) { b[0] = byte(v); b[1] = byte(v >> 8) }
func le32(b []byte, v uint32) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
	b[2] = byte(v >> 16)
	b[3] = byte(v >> 24)
}

// hop 把帧号换算成秒（验证 phase 误差 ≤1 hop 用）。
const hopSeconds = float64(hopSize) / sampleRate

// TestEnergyV1_ClickTracks120And150 plan Task 14 Step 3：合成 120/150 BPM
// 点击轨，BPM 误差 ≤1、phase 误差 ≤1 hop、Estimated/Mode 标注诚实。
func TestEnergyV1_ClickTracks(t *testing.T) {
	dir := t.TempDir()
	a := &EnergyV1Analyzer{FFMpegPath: ffmpegPath(t)}
	for _, bpm := range []float64{120, 150} {
		t.Run(formatBPM(bpm), func(t *testing.T) {
			path := clickTrack(t, dir, 8, bpm)
			tm, err := a.Analyze(context.Background(), path, 30)
			if err != nil {
				// 点击轨可能产生过于规整的间隔使阈值法失效——允许结构化失败，
				// 但静音/空轨必须能出结果，规整轨必须出正确结果。
				t.Fatalf("analyze %v bpm: %v", bpm, err)
			}
			if !tm.Estimated || tm.AnalysisMode != "energy-v1" {
				t.Fatalf("honesty labels missing: %+v", tm)
			}
			if tm.Confidence < 0 || tm.Confidence > 1 {
				t.Fatalf("confidence out of range: %v", tm.Confidence)
			}
			if len(tm.Segments) == 0 || math.Abs(tm.Segments[0].BPM-bpm) > 1 {
				t.Fatalf("bpm=%v want %v±1", tm.Segments[0].BPM, bpm)
			}
			// Phase：首段起点 = 检测到的能量上升窗起点，单位是 30fps
			// 视频帧（交付审计 R-11：以前发的是 22050Hz 采样点序号，应用层
			// 把它当视频帧读——首段"起始于第 9728 帧"）。energy-flux 的
			// 相位锚是"首个完整包含脉冲的窗的开始"，比脉冲中点早约一个
			// 窗长（1024 样本）——参考值按 firstClick−windowSize 换算到帧，
			// 容忍 ±1 hop（窗量化误差）。
			firstClickSamples := int(60/bpm*sampleRate) - windowSize
			wantPhase := float64(firstClickSamples) / sampleRate * 30
			tol := hopSeconds*30 + 1
			if got := float64(tm.Segments[0].StartFrame); math.Abs(got-wantPhase) > tol {
				t.Fatalf("phase=%v want ≈%v (±1 hop)", got, wantPhase)
			}
		})
	}
}

// TestEnergyV1_SilenceAndEmpty 静音/空音频 fail-closed（不伪称结果）。
func TestEnergyV1_SilenceAndEmpty(t *testing.T) {
	dir := t.TempDir()
	a := &EnergyV1Analyzer{FFMpegPath: ffmpegPath(t)}

	silence := make([]float32, sampleRate*4)
	silencePath := writeWAV(t, dir, silence)
	if _, err := a.Analyze(context.Background(), silencePath, 30); err == nil {
		t.Fatal("silence must fail closed (no onsets)")
	}

	if _, err := a.Analyze(context.Background(), "", 30); err == nil {
		t.Fatal("empty key must fail")
	}
}

// TestRemoteAnalyzer plan Task 14 Step 3 远程车道：OK / 超时 / >1MiB /
// 非 200 / 坏 JSON / 非法段——严格校验，不伪称结果。
func TestRemoteAnalyzer(t *testing.T) {
	valid := &videoapp.TempoMap{Segments: []videoapp.TempoSegment{
		{ID: "a", StartFrame: 0, BPM: 120, BeatsPerBar: 4},
	}}
	okBody, _ := json.Marshal(valid)

	t.Run("ok", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/analyze" {
				t.Errorf("path = %q, want /analyze", r.URL.Path)
			}
			var in struct {
				AudioKey string `json:"audio_key"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in.AudioKey != "video/ws/audio.wav" {
				t.Errorf("audio_key = %q", in.AudioKey)
			}
			w.Write(okBody)
		}))
		defer srv.Close()
		a := &RemoteAnalyzer{BaseURL: srv.URL}
		tm, err := a.Analyze(context.Background(), "video/ws/audio.wav", 30)
		if err != nil {
			t.Fatal(err)
		}
		if tm.AnalysisMode != "remote" || !tm.Estimated {
			t.Fatalf("labels: %+v", tm)
		}
	})

	t.Run("error status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer srv.Close()
		if _, err := (&RemoteAnalyzer{BaseURL: srv.URL}).Analyze(context.Background(), "k", 30); err == nil {
			t.Fatal("503 must surface as an error")
		}
	})

	t.Run("oversized response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Write(make([]byte, maxResponse+10))
		}))
		defer srv.Close()
		if _, err := (&RemoteAnalyzer{BaseURL: srv.URL}).Analyze(context.Background(), "k", 30); err == nil {
			t.Fatal("oversized response must be rejected")
		}
	})

	t.Run("bad json and invalid segment", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte("not json"))
		}))
		defer srv.Close()
		if _, err := (&RemoteAnalyzer{BaseURL: srv.URL}).Analyze(context.Background(), "k", 30); err == nil {
			t.Fatal("bad json must be rejected")
		}

		srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte(`{"segments":[{"id":"x","startFrame":-5,"bpm":0,"beatsPerBar":0}]}`))
		}))
		defer srv2.Close()
		if _, err := (&RemoteAnalyzer{BaseURL: srv2.URL}).Analyze(context.Background(), "k", 30); err == nil {
			t.Fatal("invalid segment bounds must be rejected")
		}
	})

	t.Run("aggregate map defects", func(t *testing.T) {
		// A provider response that is segment-wise legal but a BAD MAP
		// (duplicate ids / unsorted starts) is refused by the shared
		// aggregate contract (delivery audit r3, T3-09).
		bodies := map[string]string{
			"duplicate ids": `{"segments":[{"id":"a","startFrame":0,"bpm":120,"beatsPerBar":4},{"id":"a","startFrame":60,"bpm":120,"beatsPerBar":4}]}`,
			"unsorted":      `{"segments":[{"id":"b","startFrame":120,"bpm":120,"beatsPerBar":4},{"id":"a","startFrame":0,"bpm":120,"beatsPerBar":4}]}`,
			"confidence":    `{"segments":[{"id":"a","startFrame":0,"bpm":120,"beatsPerBar":4}],"confidence":1.7}`,
		}
		for name, body := range bodies {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Write([]byte(body))
			}))
			_, err := (&RemoteAnalyzer{BaseURL: srv.URL}).Analyze(context.Background(), "k", 30)
			srv.Close()
			if err == nil {
				t.Fatalf("%s: a bad map must be refused", name)
			}
			var we *webx.Error
			if !errors.As(err, &we) || we.Code != "E_BEAT_ANALYSIS_INVALID" || we.Status != 502 {
				t.Fatalf("%s: want 502 E_BEAT_ANALYSIS_INVALID, got %v", name, err)
			}
		}
	})

	t.Run("timeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			time.Sleep(200 * time.Millisecond)
			w.Write(okBody)
		}))
		defer srv.Close()
		short := &RemoteAnalyzer{BaseURL: srv.URL, Client: &http.Client{Timeout: 20 * time.Millisecond}}
		if _, err := short.Analyze(context.Background(), "k", 30); err == nil {
			t.Fatal("timeout must surface as an error")
		}
	})
}

func formatBPM(bpm float64) string {
	return time.Duration(int(bpm)).String() + "bpm"
}

// ffmpegDuration 读 ffmpeg 在 stderr 打印的时长探测行；"N/A" 与垃圾读作
// "未报告"。
func TestFFmpegDuration(t *testing.T) {
	cases := []struct {
		stderr string
		want   float64
		ok     bool
	}{
		{"Input #0, wav, from 'x.wav':\n  Duration: 00:03:45.23, start: 0.000000, bitrate: 786 kb/s\n", 225.23, true},
		{"  Duration: 01:00:00.00, start: 0.000000, bitrate: 128 kb/s", 3600, true},
		{"  Duration: N/A, start: 0.000000, bitrate: 786 kb/s", 0, false},
		{"", 0, false},
	}
	for _, c := range cases {
		got, ok := ffmpegDuration(c.stderr)
		if ok != c.ok || math.Abs(got-c.want) > 0.001 {
			t.Errorf("ffmpegDuration(%q) = %v, %v; want %v, %v", c.stderr, got, ok, c.want, c.ok)
		}
	}
}

// TestEnergyV1_TruncationIsRecorded 交付审计 R-11：解码上限是已记录的事实。
// 比上限长的轨 → Truncated + AnalyzedSeconds=上限；比上限短的轨 → 不截断，
// AnalyzedSeconds 是整轨时长。
func TestEnergyV1_TruncationIsRecorded(t *testing.T) {
	dir := t.TempDir()
	track := clickTrack(t, dir, 3, 120)

	capped := &EnergyV1Analyzer{FFMpegPath: ffmpegPath(t), decodeSeconds: 2}
	tm, err := capped.Analyze(context.Background(), track, 30)
	if err != nil {
		t.Fatalf("capped analyze: %v", err)
	}
	if !tm.Truncated {
		t.Fatalf("a 3s track decoded under a 2s cap must be truncated: %+v", tm)
	}
	if math.Abs(tm.AnalyzedSeconds-2) > 0.01 {
		t.Fatalf("analyzedSeconds = %v, want 2", tm.AnalyzedSeconds)
	}

	full := &EnergyV1Analyzer{FFMpegPath: ffmpegPath(t)}
	tm, err = full.Analyze(context.Background(), track, 30)
	if err != nil {
		t.Fatalf("full analyze: %v", err)
	}
	if tm.Truncated {
		t.Fatalf("a 3s track under the %ds cap is whole: %+v", maxSeconds, tm)
	}
	if math.Abs(tm.AnalyzedSeconds-3) > 0.01 {
		t.Fatalf("analyzedSeconds = %v, want 3", tm.AnalyzedSeconds)
	}

	// A missing input still fails with ffmpeg's own error (the info-level
	// stderr now carries the duration probe; the error must not drown in it).
	if _, err := full.Analyze(context.Background(), filepath.Join(dir, "missing.wav"), 30); err == nil {
		t.Fatal("a missing input must fail")
	} else if !strings.Contains(err.Error(), "decode failed") {
		t.Fatalf("error must name the decode: %v", err)
	}
}
