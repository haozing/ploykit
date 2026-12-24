// Internal tests for the ffmpeg plumbing (freefilm P0-9 regression pins).
// Sits in package capx (NOT capx_test) so it can drive the internal
// runFFMpegCmd / drainStderrTail / encodePNGStreamArgs / escapeFilterPath
// directly.
package capx

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestDrainStderrTail_FloodWithoutNewline pins the P0-9 mechanism: ffmpeg's
// stderr carries \r-separated progress with NO newline; a 200KB flood must be
// consumed to EOF (the old Scanner exited at its 64KB token cap and let the
// pipe fill, deadlocking a 3600-frame render), keeping only the requested
// tail.
func TestDrainStderrTail_FloodWithoutNewline(t *testing.T) {
	pr, pw := io.Pipe()
	const total = 200 * 1024
	go func() {
		chunk := make([]byte, 0, 1024)
		for i := 0; i < 90; i++ { // a progress-ish line without any \n
			chunk = append(chunk, "frame=12345 fps=25 q=28.0 size=9423kB \r"...)
		}
		var written int
		for written < total {
			n := len(chunk)
			if written+n > total {
				n = total - written
			}
			if _, err := pw.Write(chunk[:n]); err != nil {
				break
			}
			written += n
		}
		pw.Close()
	}()

	errBuf := &strings.Builder{}
	done := make(chan struct{})
	go func() {
		drainStderrTail(pr, errBuf, 8*1024)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("drainStderrTail deadlocked on a \\r-separated stderr flood")
	}
	tail := errBuf.String()
	if len(tail) == 0 || len(tail) > 8*1024 {
		t.Fatalf("tail length = %d, want 1..8192", len(tail))
	}
	if !strings.Contains(tail, "size=9423kB") {
		t.Errorf("tail lost the final progress content: %.80s", tail)
	}
	if strings.Contains(tail, "\r") {
		t.Errorf("tail should be space-flattened, got a raw \\r")
	}
}

// TestEncodePNGStreamArgs_IncludeNoStats pins that -nostats is applied to the
// final PNG-stream encode invocation: runFFMpeg prepends it via withNoStats
// right before exec, so the flag must survive on the combined argument list
// (without it, ffmpeg's \r progress stream can deadlock a long encode on a
// full stderr pipe).
func TestEncodePNGStreamArgs_IncludeNoStats(t *testing.T) {
	spec := FrameSpec{Width: 320, Height: 180, FPS: 30, DurationFrames: 90}
	out := mp4OutputFor(&limitedWriter{limit: 1 << 20})
	args := encodePNGStreamArgs(spec, EncodeOptions{CRF: 18, Preset: "medium"}, out)
	final := withNoStats(args)
	if len(final) == 0 || final[0] != "-nostats" {
		t.Fatalf("final args[0] = %v, want -nostats", final)
	}
	// The builder must not carry a per-call -stats flag that would fight it.
	for _, a := range final[1:] {
		if a == "-stats" {
			t.Fatal("encode args carry -stats, which fights -nostats")
		}
	}
}

// TestRunFFMpegCmd_HelperProcess is the subprocess body for
// TestRunFFMpegCmd_StderrTailComplete; it is not a test when invoked directly.
func TestRunFFMpegCmd_HelperProcess(t *testing.T) {
	if os.Getenv("CAPX_FFMPEG_HELPER") != "1" {
		return
	}
	mode := os.Getenv("CAPX_FFMPEG_HELPER_MODE")
	if mode == "flood" || mode == "flood-ok" {
		// Write far more than any OS pipe buffer, \r-separated the way ffmpeg
		// emits progress, ending with a recognizable tail marker.
		chunk := strings.Repeat("frame=12345 fps=25 q=28.0 size=9423kB \r", 64)
		for i := 0; i < 64; i++ {
			_, _ = io.WriteString(os.Stderr, chunk)
		}
		_, _ = io.WriteString(os.Stderr, "TAIL-MARKER-4242\n")
	}
	if mode == "flood-ok" {
		os.Exit(0)
	}
	os.Exit(1)
}

// TestRunFFMpegCmd_StderrTailComplete pins the stderr drain contract: the
// final stderr bytes survive (never "(no stderr)" and never truncated), and
// the drain is joined before cmd.Wait closes the pipe. Before the fix Wait ran
// before the drain goroutine finished, racing on errBuf and dropping the
// buffered tail. Meaningful under `go test -race`.
func TestRunFFMpegCmd_StderrTailComplete(t *testing.T) {
	if os.Getenv("CAPX_FFMPEG_HELPER") == "1" {
		t.Skip("helper subprocess body")
	}
	runHelper := func(mode string) error {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRunFFMpegCmd_HelperProcess$")
		cmd.Env = append(os.Environ(), "CAPX_FFMPEG_HELPER=1", "CAPX_FFMPEG_HELPER_MODE="+mode)
		return runFFMpegCmd(context.Background(), cmd, io.Discard, nil, "")
	}

	err := runHelper("flood")
	if err == nil {
		t.Fatal("expected failure from helper process")
	}
	if strings.Contains(err.Error(), "(no stderr)") {
		t.Fatalf("stderr tail was lost: %v", err)
	}
	if !strings.Contains(err.Error(), "TAIL-MARKER-4242") {
		t.Fatalf("stderr tail lost its final bytes: %v", err)
	}

	// The success path must also drain the flood and return nil.
	if err := runHelper("flood-ok"); err != nil {
		t.Fatalf("success path with stderr flood: %v", err)
	}
}

// TestEncodePNGStream_EarlyFailureDoesNotLeakDecoder pins the pipe lifecycle:
// when ffmpeg exits before consuming its stdin (invalid invocation, immediate
// failure), the internal decoder goroutine must not stay blocked writing into
// the never-closed io.Pipe read end forever. Before the fix every failed
// encode leaked one goroutine blocked in pw.Write.
func TestEncodePNGStream_EarlyFailureDoesNotLeakDecoder(t *testing.T) {
	rt := stubRuntime(t, 1)
	// The test binary itself stands in for ffmpeg: invoked with ffmpeg flags
	// it fails flag parsing immediately and exits non-zero, like an ffmpeg
	// that rejects its arguments before reading stdin.
	rt.ffmpegPath = os.Args[0]

	payload := bytes.Repeat([]byte("P"), 1<<20) // larger than any pipe buffer
	var stream bytes.Buffer
	if err := NewFrameWriter(&stream).WriteFrame(payload); err != nil {
		t.Fatalf("write frame: %v", err)
	}

	before := runtime.NumGoroutine()
	for i := 0; i < 5; i++ {
		var out bytes.Buffer
		err := rt.EncodePNGStream(context.Background(), &out,
			FrameSpec{Width: 64, Height: 64, FPS: 10, DurationFrames: 1},
			bytes.NewReader(stream.Bytes()), EncodeOptions{})
		if err == nil {
			t.Fatal("EncodePNGStream with a failing ffmpeg succeeded")
		}
	}
	// The decoder goroutine is joined before EncodePNGStream returns; give
	// the stdin-copy goroutines a moment to notice the closed pipe.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && runtime.NumGoroutine() > before+2 {
		time.Sleep(10 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before+2 {
		t.Fatalf("goroutines leaked: before=%d after=%d (want no growth after 5 failed encodes)", before, after)
	}
}

// TestEncodePNGStream_Validation pins the encode-specific validation: only
// FPS is required (geometry/duration belong to the render path), and invalid
// x264 options fail fast before ffmpeg is spawned.
func TestEncodePNGStream_Validation(t *testing.T) {
	rt := stubRuntime(t, 1)
	var stream bytes.Buffer
	if err := NewFrameWriter(&stream).WriteFrame([]byte("not-a-png")); err != nil {
		t.Fatalf("write frame: %v", err)
	}
	spec := FrameSpec{Width: 64, Height: 64, FPS: 10, DurationFrames: 1}
	cases := []struct {
		name    string
		spec    FrameSpec
		frames  io.Reader
		opts    EncodeOptions
		wantSub string
	}{
		{"zero fps", FrameSpec{Width: 64, Height: 64, FPS: 0, DurationFrames: 1},
			bytes.NewReader(stream.Bytes()), EncodeOptions{}, "FPS must be positive"},
		{"nil frames", spec, nil, EncodeOptions{}, "requires a frame stream"},
		{"bad preset", spec, bytes.NewReader(stream.Bytes()), EncodeOptions{Preset: "bogus"}, "not an x264 preset"},
		{"crf out of range", spec, bytes.NewReader(stream.Bytes()), EncodeOptions{CRF: 52}, "CRF"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := rt.EncodePNGStream(context.Background(), io.Discard, tc.spec, tc.frames, tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("got %v, want error containing %q", err, tc.wantSub)
			}
		})
	}
}

// TestEscapeFilterPath pins the two-level ffmpeg filtergraph escaping:
// reserved characters are escaped for the option parser and again for the
// filtergraph parser, while path separators are normalized.
func TestEscapeFilterPath(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"plain", "subs.srt", "subs.srt"},
		{"windows drive colon", "C:/tmp/subs.srt", `C\\\:/tmp/subs.srt`},
		{"filtergraph specials", `dir/my,voice's[1];x.srt`, `dir/my\,voice\\\'s\[1\]\;x.srt`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := escapeFilterPath(tc.in); got != tc.want {
				t.Errorf("escapeFilterPath(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestEncodedDimensions pins the encode-size derivation (remediation plan
// Task 2, F-02 wiring): Scale 0 and 1 both mean 1:1; a fractional scale
// shrinks the encoded bitmap to even dimensions (libx264/yuv420p), rounding
// a odd product UP so the picture never loses its last row/column.
func TestEncodedDimensions(t *testing.T) {
	cases := []struct {
		name string
		spec FrameSpec
		w, h int
	}{
		{"zero-scale-is-1:1", FrameSpec{Width: 320, Height: 180}, 320, 180},
		{"unit-scale-is-1:1", FrameSpec{Width: 320, Height: 180, Scale: 1}, 320, 180},
		{"half", FrameSpec{Width: 1080, Height: 1920, Scale: 0.5}, 540, 960},
		{"double", FrameSpec{Width: 1080, Height: 1920, Scale: 2}, 2160, 3840},
		// 1080*0.505 = 545.4 → int 545 (odd) → rounds up to 546;
		// 1920*0.505 = 969.6 → int 969 (odd) → rounds up to 970.
		{"odd-product-rounds-up-even", FrameSpec{Width: 1080, Height: 1920, Scale: 0.505}, 546, 970},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, h := tc.spec.EncodedDimensions()
			if w != tc.w || h != tc.h {
				t.Fatalf("EncodedDimensions() = %dx%d, want %dx%d", w, h, tc.w, tc.h)
			}
			if w%2 != 0 || h%2 != 0 {
				t.Fatalf("encoded %dx%d is odd; libx264/yuv420p would fail", w, h)
			}
		})
	}
}

// TestEncodePNGStreamArgs_ScaleUsesEncodedDimensions pins the encoder wiring:
// with a non-trivial Scale the invocation must resize the incoming bitmap to
// the ENCODED dimensions (the captured frames arrive at viewport×deviceScale,
// possibly odd after Chrome rounding), while an unscaled spec keeps the
// belt-and-braces trunc-to-even filter unchanged.
func TestEncodePNGStreamArgs_ScaleUsesEncodedDimensions(t *testing.T) {
	vfFor := func(spec FrameSpec) string {
		out := mp4OutputFor(&limitedWriter{limit: 1 << 20})
		args := encodePNGStreamArgs(spec, EncodeOptions{CRF: 18, Preset: "medium"}, out)
		for i, a := range args {
			if a == "-vf" && i+1 < len(args) {
				return args[i+1]
			}
		}
		t.Fatal("encode args carry no -vf filter")
		return ""
	}

	const truncEven = "scale=trunc(iw/2)*2:trunc(ih/2)*2"
	if got := vfFor(FrameSpec{Width: 1080, Height: 1920, FPS: 30, DurationFrames: 90}); got != truncEven {
		t.Fatalf("unscaled -vf = %q, want %q", got, truncEven)
	}
	if got := vfFor(FrameSpec{Width: 1080, Height: 1920, FPS: 30, DurationFrames: 90, Scale: 1}); got != truncEven {
		t.Fatalf("scale=1 -vf = %q, want %q", got, truncEven)
	}
	if got := vfFor(FrameSpec{Width: 1080, Height: 1920, FPS: 30, DurationFrames: 90, Scale: 0.5}); got != "scale=540:960" {
		t.Fatalf("scale=0.5 -vf = %q, want scale=540:960", got)
	}
	if got := vfFor(FrameSpec{Width: 1080, Height: 1920, FPS: 30, DurationFrames: 90, Scale: 2}); got != "scale=2160:3840" {
		t.Fatalf("scale=2 -vf = %q, want scale=2160:3840", got)
	}
}

// limitedWriter is the smallest io.Writer that mp4OutputFor classifies as a
// pipe (fragmented layout) — enough for the args test.
type limitedWriter struct{ limit int }

func (w *limitedWriter) Write(p []byte) (int, error) { return len(p), nil }
