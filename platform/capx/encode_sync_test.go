package capx_test

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
)

// A/V sync, pinned with a film whose answer is known before the test runs.
//
// The question is not "does the encode look right" but "do the PICTURE and
// the SOUND of the delivered file start at the same instant". The film built
// here has a flash and a click at exactly the same moment; any player must
// show one and play the other together. Where they land is read back from the
// delivered file by ffmpeg itself — the binary the host encodes with — never
// from the frames that went in.

// syncFilm is the known-answer input.
//
//	frames   2 s at 30 fps: black for the first second, white after
//	audio    48 kHz stereo WAV: silence, a 4 ms 1 kHz click at 1.000 s, silence
const (
	syncFPS     = 30
	syncSeconds = 2
	syncRate    = 48000
	syncSide    = 64
	// The one instant both tracks are about: frame 30 and sample 48000.
	syncFlashFrame = syncFPS
	syncClickSec   = 1.0
)

// syncFrames renders the picture: one PNG per frame.
func syncFrames(t *testing.T) [][]byte {
	t.Helper()
	frames := make([][]byte, 0, syncFPS*syncSeconds)
	for i := 0; i < syncFPS*syncSeconds; i++ {
		img := image.NewRGBA(image.Rect(0, 0, syncSide, syncSide))
		c := color.Black
		if i >= syncFlashFrame {
			c = color.White
		}
		for y := 0; y < syncSide; y++ {
			for x := 0; x < syncSide; x++ {
				img.Set(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatalf("encode fixture PNG: %v", err)
		}
		frames = append(frames, buf.Bytes())
	}
	return frames
}

// syncWAV writes the sound. The click's position is a fact of the file: it
// is written sample by sample, with silence on both sides.
//
// The click starts at its PEAK (a cosine, not a sine): sample 48000 itself is
// loud, so "the first loud sample" is exactly the sample the click is written
// to. A sine would start at zero and the judge would report 48001 — which is
// what happened the first time this calibration ran, and it was the fixture's
// arithmetic that was imprecise, not the judge.
func syncWAV(t *testing.T, dir string) string {
	t.Helper()
	const clickSamples = syncRate / 250 // 4 ms = four periods of 1 kHz
	samples := make([]int16, syncRate*syncSeconds)
	for i := 0; i < clickSamples; i++ {
		samples[syncRate+i] = int16(0.9 * 32767 * math.Cos(2*math.Pi*1000*float64(i)/syncRate))
	}
	data := make([]byte, 0, len(samples)*4)
	for _, s := range samples {
		data = binary.LittleEndian.AppendUint16(data, uint16(s)) // left
		data = binary.LittleEndian.AppendUint16(data, uint16(s)) // right
	}
	h := []byte{'R', 'I', 'F', 'F'}
	h = binary.LittleEndian.AppendUint32(h, uint32(36+len(data)))
	h = append(h, 'W', 'A', 'V', 'E', 'f', 'm', 't', ' ')
	h = binary.LittleEndian.AppendUint32(h, 16)
	h = binary.LittleEndian.AppendUint16(h, 1) // PCM
	h = binary.LittleEndian.AppendUint16(h, 2) // stereo
	h = binary.LittleEndian.AppendUint32(h, syncRate)
	h = binary.LittleEndian.AppendUint32(h, syncRate*4)
	h = binary.LittleEndian.AppendUint16(h, 4)  // block align
	h = binary.LittleEndian.AppendUint16(h, 16) // bits
	h = append(h, 'd', 'a', 't', 'a')
	h = binary.LittleEndian.AppendUint32(h, uint32(len(data)))
	path := filepath.Join(dir, "click.wav")
	if err := os.WriteFile(path, append(h, data...), 0o644); err != nil {
		t.Fatalf("write click WAV: %v", err)
	}
	return path
}

// syncFramesReader wraps the frames in the length-prefixed protocol.
func syncFramesReader(frames [][]byte) *bytes.Reader {
	var buf bytes.Buffer
	fw := capx.NewFrameWriter(&buf)
	for _, f := range frames {
		_ = fw.WriteFrame(f)
	}
	return bytes.NewReader(buf.Bytes())
}

// firstWhiteFrame decodes the delivered file's video and returns the index of
// the first frame that no longer looks like the film's first (black) frame.
//
// Each frame is scaled to a single pixel, so the value compared is the
// frame's mean brightness. "Different from the opening frame by more than
// half the range" — not an absolute level — is what makes this independent of
// how the encoder maps black and white onto video levels.
//
// Decoding in presentation order is the point: this is the order a viewer
// sees, so whatever the container says about reorder delays is already
// applied by the time frames arrive here.
func firstWhiteFrame(t *testing.T, ffmpeg, film string) int {
	t.Helper()
	cmd := exec.Command(ffmpeg, "-v", "error", "-i", film, "-vf", "scale=1:1", "-pix_fmt", "gray", "-f", "rawvideo", "-")
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("decode video of %s: %v: %s", film, err, strings.TrimSpace(stderr.String()))
	}
	frames := out.Bytes()
	if len(frames) == 0 {
		t.Fatalf("no frames decoded from %s", film)
	}
	opening := int(frames[0])
	for i, b := range frames {
		d := int(b) - opening
		if d > 64 || d < -64 {
			return i
		}
	}
	t.Fatalf("no frame of %s differs from its opening frame (%d frames decoded)", film, len(frames))
	return -1
}

// firstLoudSample decodes the delivered file's audio and returns the index of
// the first sample whose magnitude exceeds 0.1, in samples at syncRate.
func firstLoudSample(t *testing.T, ffmpeg, film string) int {
	t.Helper()
	cmd := exec.Command(ffmpeg, "-v", "error", "-i", film, "-vn", "-ac", "1", "-ar", strconv.Itoa(syncRate), "-f", "s16le", "-")
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("decode audio of %s: %v: %s", film, err, strings.TrimSpace(stderr.String()))
	}
	pcm := out.Bytes()
	for i := 0; i+1 < len(pcm); i += 2 {
		v := int16(binary.LittleEndian.Uint16(pcm[i : i+2]))
		if v > 3276 || v < -3276 {
			return i / 2
		}
	}
	t.Fatalf("no sound in %s (%d samples decoded)", film, len(pcm)/2)
	return -1
}

// topLevelBoxes lists the top-level box types of an MP4 in file order: the
// layout is readable without decoding ("moov" before "mdat" is faststart;
// "moof" boxes mean fragmented).
func topLevelBoxes(t *testing.T, film string) []string {
	t.Helper()
	raw, err := os.ReadFile(film)
	if err != nil {
		t.Fatalf("read %s: %v", film, err)
	}
	var boxes []string
	for pos := 0; pos+8 <= len(raw); {
		size := int(binary.BigEndian.Uint32(raw[pos : pos+4]))
		if size < 8 || pos+size > len(raw) {
			break
		}
		boxes = append(boxes, string(raw[pos+4:pos+8]))
		pos += size
	}
	if len(boxes) == 0 {
		t.Fatalf("%s is not an MP4 (no top-level box)", film)
	}
	return boxes
}

func hasBox(boxes []string, want string) bool {
	for _, b := range boxes {
		if b == want {
			return true
		}
	}
	return false
}

func boxOrder(boxes []string) string { return strings.Join(boxes, " ") }

// TestSyncJudge_KnowsTheAnswer calibrates the judge before it is trusted.
//
// The fixture's two facts — the flash is on frame 30, the click is at sample
// 48000 — are true by construction. The judges (firstWhiteFrame,
// firstLoudSample) must find exactly that in a file that capx did NOT touch.
// If this fails, nothing the other tests in this file say about sync counts.
func TestSyncJudge_KnowsTheAnswer(t *testing.T) {
	r := newChromeRuntime(t)
	dir := t.TempDir()
	frames := syncFrames(t)
	wav := syncWAV(t, dir)
	ffmpeg := ffmpegTestPath(t)

	// Picture: encode ONLY the frames (no audio), to a file, no mux. The
	// judge must then see the flash at the frame it was drawn on.
	video := filepath.Join(dir, "calib-video.mp4")
	f, err := os.Create(video)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	spec := capx.FrameSpec{Width: syncSide, Height: syncSide, FPS: syncFPS, DurationFrames: syncFPS * syncSeconds}
	if err := r.EncodePNGStream(t.Context(), f, spec, syncFramesReader(frames), capx.EncodeOptions{Preset: "ultrafast"}); err != nil {
		f.Close()
		t.Fatalf("EncodePNGStream: %v", err)
	}
	f.Close()
	if got := firstWhiteFrame(t, ffmpeg, video); got != syncFlashFrame {
		t.Fatalf("judge calibration: the flash is drawn on frame %d, the video judge reports frame %d", syncFlashFrame, got)
	}

	// Sound: the WAV itself, untouched. The judge must find the click at the
	// sample it was written to.
	if got := firstLoudSample(t, ffmpeg, wav); got != syncRate {
		t.Fatalf("judge calibration: the click is written at sample %d, the audio judge reports sample %d", syncRate, got)
	}
}

// TestMuxAV_FileIsInSync is the fix, pinned.
//
// encode → mux, both to FILES — which is what the render pipeline does
// (render_pipeline.go: os.Create for the video stage and for the mux stage).
// The flash and the click were made for the same instant; in the delivered
// file they must still be the same instant.
func TestMuxAV_FileIsInSync(t *testing.T) {
	r := newChromeRuntime(t)
	dir := t.TempDir()
	ffmpeg := ffmpegTestPath(t)
	wav := syncWAV(t, dir)
	spec := capx.FrameSpec{Width: syncSide, Height: syncSide, FPS: syncFPS, DurationFrames: syncFPS * syncSeconds}

	video := filepath.Join(dir, "video.mp4")
	writeFile(t, video, func(w *os.File) error {
		return r.EncodePNGStream(t.Context(), w, spec, syncFramesReader(syncFrames(t)), capx.EncodeOptions{Preset: "ultrafast"})
	})
	film := filepath.Join(dir, "film.mp4")
	writeFile(t, film, func(w *os.File) error {
		return r.MuxAV(t.Context(), w, video, "", wav, 1.0, 1.0)
	})

	flash := firstWhiteFrame(t, ffmpeg, film)
	click := firstLoudSample(t, ffmpeg, film)
	flashAt := float64(flash) / syncFPS
	clickAt := float64(click) / syncRate
	t.Logf("flash on frame %d (%.4f s), click at sample %d (%.4f s): sound is %.2f ms from the picture", flash, flashAt, click, clickAt, (clickAt-flashAt)*1000)

	if flash != syncFlashFrame {
		t.Errorf("the flash is drawn on frame %d, the delivered file shows it on frame %d (%.2f ms late)", syncFlashFrame, flash, (flashAt-syncClickSec)*1000)
	}
	// The click must land where it was written, within one video frame's
	// worth of samples — the picture can only change on a frame boundary, so
	// finer than that is not something a viewer can see.
	const tolerance = syncRate / syncFPS // one frame = 1600 samples = 33.3 ms
	if d := click - syncRate; d > tolerance || d < -tolerance {
		t.Errorf("the click is written at sample %d, the delivered file plays it at sample %d (%+.2f ms)", syncRate, click, float64(d)/syncRate*1000)
	}
	// And the file is a faststart MP4: the index up front, so a browser can
	// start playing before the whole file has arrived.
	boxes := topLevelBoxes(t, film)
	if hasBox(boxes, "moof") || !hasBox(boxes, "moov") || !hasBox(boxes, "mdat") {
		t.Errorf("a file must be an ordinary (non-fragmented) MP4 with a moov box; got %s", boxOrder(boxes))
	}
	if strings.Index(boxOrder(boxes), "moov") > strings.Index(boxOrder(boxes), "mdat") {
		t.Errorf("moov must come before mdat (faststart); got %s", boxOrder(boxes))
	}
}

// TestEncodePNGStream_PipeStaysFragmented is the other half of the rule: what
// is NOT a file keeps the streaming layout.
//
// A pipe cannot be seeked in, so an ordinary MP4 cannot be finished there;
// the fragmented layout is the only MP4 that can stream. This test pins that
// the choice follows the destination — a bytes.Buffer is not a file.
func TestEncodePNGStream_PipeStaysFragmented(t *testing.T) {
	r := newChromeRuntime(t)
	dir := t.TempDir()
	var out bytes.Buffer
	spec := capx.FrameSpec{Width: syncSide, Height: syncSide, FPS: syncFPS, DurationFrames: syncFPS * syncSeconds}
	if err := r.EncodePNGStream(t.Context(), &out, spec, syncFramesReader(syncFrames(t)), capx.EncodeOptions{Preset: "ultrafast"}); err != nil {
		t.Fatalf("EncodePNGStream to a buffer: %v", err)
	}
	if out.Len() == 0 {
		t.Fatal("no output")
	}
	path := filepath.Join(dir, "from-buffer.mp4")
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	boxes := topLevelBoxes(t, path)
	if !hasBox(boxes, "moof") || hasBox(boxes, "mdat") && strings.Index(boxOrder(boxes), "moov") > strings.Index(boxOrder(boxes), "moof") {
		t.Errorf("output to a non-file must stay fragmented (moof boxes after a small moov); got %s", boxOrder(boxes))
	}
}

// TestMuxAV_PipeIsLate documents what the streaming layout costs, so that the
// number is on record rather than a surprise.
//
// The same film, muxed into a bytes.Buffer: no edit list can be written, so
// the AAC encoder's 1024-sample priming is not declared and the sound starts
// that much later than the picture. 1024 samples = 21.33 ms at 48 kHz.
func TestMuxAV_PipeIsLate(t *testing.T) {
	r := newChromeRuntime(t)
	dir := t.TempDir()
	ffmpeg := ffmpegTestPath(t)
	wav := syncWAV(t, dir)
	spec := capx.FrameSpec{Width: syncSide, Height: syncSide, FPS: syncFPS, DurationFrames: syncFPS * syncSeconds}

	video := filepath.Join(dir, "video.mp4")
	writeFile(t, video, func(w *os.File) error {
		return r.EncodePNGStream(t.Context(), w, spec, syncFramesReader(syncFrames(t)), capx.EncodeOptions{Preset: "ultrafast"})
	})
	var out bytes.Buffer
	if err := r.MuxAV(t.Context(), &out, video, "", wav, 1.0, 1.0); err != nil {
		t.Fatalf("MuxAV to a buffer: %v", err)
	}
	film := filepath.Join(dir, "film.mp4")
	if err := os.WriteFile(film, out.Bytes(), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	click := firstLoudSample(t, ffmpeg, film)
	late := click - syncRate
	t.Logf("click at sample %d: %d samples (%.2f ms) later than written", click, late, float64(late)/syncRate*1000)
	// The delay is the encoder's priming: 1024 samples, not "about 21 ms".
	// The judge reads a LOSSY decode, so the click's first sample over the
	// threshold may be a neighbour of the one it was written to (the file
	// layout reports 47999 for the same click that is written to 48000) —
	// a few samples of slack is the judge's resolution, not the file's.
	if late < 1024-8 || late > 1024+8 {
		t.Errorf("the streaming layout must show the AAC priming as a delay of 1024 samples; got %d (%.2f ms)", late, float64(late)/syncRate*1000)
	}
	// And for contrast, on record: the same film to a file is not late. This
	// is what tells "1024" apart from "the click is simply drawn late".
	filmFile := filepath.Join(dir, "film-file.mp4")
	writeFile(t, filmFile, func(w *os.File) error {
		return r.MuxAV(t.Context(), w, video, "", wav, 1.0, 1.0)
	})
	if d := firstLoudSample(t, ffmpeg, filmFile) - syncRate; d > 8 || d < -8 {
		t.Errorf("to a file the click must not be late; got %d samples (%.2f ms)", d, float64(d)/syncRate*1000)
	}
}

// writeFile creates path, runs fn with the file, and closes it.
func writeFile(t *testing.T, path string, fn func(*os.File) error) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	if err := fn(f); err != nil {
		f.Close()
		t.Fatalf("write %s: %v", path, err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close %s: %v", path, err)
	}
}

// TestEncodeToFile_CallersHandleIsUsable pins the ownership rule the render
// pipeline relies on: the caller creates the file, hands it to capx, closes
// it, and then opens the path again to read or to feed the next stage.
//
// When w is a file, ffmpeg writes that path BY NAME (faststart needs to seek
// in its output, which stdout cannot). So the caller's handle is never
// written through. The pipeline's sequence — os.Create, MuxAV, Close,
// os.Open — must therefore work unchanged.
func TestEncodeToFile_CallersHandleIsUsable(t *testing.T) {
	r := newChromeRuntime(t)
	dir := t.TempDir()
	wav := syncWAV(t, dir)
	spec := capx.FrameSpec{Width: syncSide, Height: syncSide, FPS: syncFPS, DurationFrames: syncFPS * syncSeconds}

	// Stage 1: the render pipeline's video stage. os.Create, encode, Close.
	video := filepath.Join(dir, "video.mp4")
	writeFile(t, video, func(w *os.File) error {
		return r.EncodePNGStream(t.Context(), w, spec, syncFramesReader(syncFrames(t)), capx.EncodeOptions{Preset: "ultrafast"})
	})

	// Stage 2: mux, reading stage 1's file by path — exactly as the pipeline does.
	film := filepath.Join(dir, "film.mp4")
	writeFile(t, film, func(w *os.File) error {
		return r.MuxAV(t.Context(), w, video, "", wav, 1.0, 1.0)
	})

	// Stage 3: the thumbnail. The pipeline re-opens the final file and asks
	// for the frame at 0 s; it must get the film's real first frame, not an
	// empty one.
	var thumb bytes.Buffer
	if err := r.ExtractFrameAt(t.Context(), film, 0, &thumb); err != nil {
		t.Fatalf("ExtractFrameAt(0): %v", err)
	}
	img, err := png.Decode(bytes.NewReader(thumb.Bytes()))
	if err != nil {
		t.Fatalf("the thumbnail is not a PNG (%d bytes): %v", thumb.Len(), err)
	}
	r0, g0, b0, _ := img.At(0, 0).RGBA()
	if r0 != g0 || g0 != b0 {
		t.Errorf("frame 0 must be a grey frame (the fixture is black and white), got r=%d g=%d b=%d", r0>>8, g0>>8, b0>>8)
	}
	// The film's first frame is BLACK (the flash is at frame 30): the
	// thumbnail of frame 0 is a real, black frame — not the flash, not empty.
	if r0>>8 > 64 {
		t.Errorf("frame 0 is black in the fixture; the thumbnail shows level %d", r0>>8)
	}
	if thumb.Len() < 100 {
		t.Errorf("the thumbnail must be a real frame, got %d bytes", thumb.Len())
	}

	// Stage 4: the file the caller reads back is complete: its boxes parse.
	boxes := topLevelBoxes(t, film)
	// A faststart file ends with mdat; nothing follows it.
	if boxes[len(boxes)-1] != "mdat" {
		t.Errorf("a faststart file ends with its media; got %s", boxOrder(boxes))
	}
}
