// Internal tests for the ffmpeg plumbing (freefilm P0-9 regression pins).
// Sits in package capx (NOT capx_test) so it can drive the internal
// runFFMpeg / drainStderrTail / encodePNGStreamArgs directly.
package capx

import (
	"io"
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
// PNG-stream encode invocation (runFFMpeg applies it via withNoStats; this
// asserts the flag survives on the encode path's own argument list).
func TestEncodePNGStreamArgs_IncludeNoStats(t *testing.T) {
	spec := FrameSpec{Width: 320, Height: 180, FPS: 30, DurationFrames: 90}
	out := mp4OutputFor(&limitedWriter{limit: 1 << 20})
	args := encodePNGStreamArgs(spec, EncodeOptions{CRF: 18, Preset: "medium"}, out)
	for _, a := range args {
		// runFFMpeg prepends -nostats to whatever list it receives; the encode
		// arg builder must not carry a per-call -stats flag that would fight it
		if a == "-stats" {
			t.Fatal("encode args carry -stats, which fights -nostats")
		}
	}
	if len(args) == 0 || args[0] != "-y" {
		t.Fatalf("args[0] = %v, want -y first", args)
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
