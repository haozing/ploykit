package capx

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// validPresets is the x264 speed-preset whitelist for EncodeOptions.Preset.
var validPresets = map[string]bool{
	"ultrafast": true,
	"superfast": true,
	"veryfast":  true,
	"faster":    true,
	"fast":      true,
	"medium":    true,
	"slow":      true,
	"slower":    true,
	"veryslow":  true,
	"placebo":   true,
}

// EncodeOptions tunes the libx264 encode.
type EncodeOptions struct {
	// CRF is the x264 constant rate factor (0-51, lower = better quality).
	// Zero means the default (18) — visually lossless for motion graphics
	// at a sane bitrate.
	CRF int
	// Preset is the x264 speed preset (ultrafast..veryslow). Empty = the
	// default "medium".
	Preset string
}

// mp4Output is where one ffmpeg invocation writes its MP4, and with which
// container layout.
//
// The layout follows what the destination can do, not a single hard-coded
// choice:
//
//   - A FILE (an *os.File) gets an ordinary MP4 with +faststart. ffmpeg writes
//     the file by NAME, because +faststart moves the moov box to the front
//     after the last packet and needs to seek in its own output — writing to
//     stdout "-" fails outright ("muxer does not support non seekable output")
//     even when a shell has redirected stdout to a disk file.
//   - Anything else (a pipe, a bytes.Buffer, io.Discard) keeps the fragmented
//     layout, which needs no seeking and so is the only MP4 that can stream.
//
// Why the file layout matters beyond start-up order: an ordinary MP4 carries
// an edit list, and the edit list is how a player learns to skip two delays
// that every H.264/AAC stream has — the video's B-frame reorder (the first
// picture is presented 2 frames after its decode time) and the AAC encoder's
// 1024-sample priming. The fragmented layout carries no edit list, so both
// delays land ON the timeline: the first picture shows at 66.7 ms, the sound
// runs 21.3 ms late, and the two are 45.3 ms apart — right at the threshold
// where a viewer hears a beat land after its cut. Measured on a film whose
// flash and click are both at 1.000 s (platform/capx/encode_sync_test.go).
type mp4Output struct {
	// path is the file ffmpeg writes, or "-" for stdout.
	path string
	// movflags is the layout that goes with it.
	movflags string
}

const (
	// mp4Fragmented streams: empty moov at the head, media in fragments.
	mp4Fragmented = "frag_keyframe+empty_moov+default_base_moof"
	// mp4FastStart is an ordinary MP4 with the moov box moved to the front.
	mp4FastStart = "+faststart"
)

// mp4OutputFor picks the layout for w.
func mp4OutputFor(w io.Writer) mp4Output {
	if f, ok := w.(*os.File); ok && f != nil {
		return mp4Output{path: f.Name(), movflags: mp4FastStart}
	}
	return mp4Output{path: "-", movflags: mp4Fragmented}
}

// outputPath is what runFFMpeg needs to know: the path ffmpeg writes itself,
// or "" when the MP4 goes to stdout and is streamed into the caller's writer.
func (o mp4Output) outputPath() string {
	if o.path == "-" {
		return ""
	}
	return o.path
}

// EncodePNGStream encodes a PNG frame stream into an MP4 written to w.
//
// The frames come from the caller through the returned FrameFunc-style sink:
// this method returns an error only for the encode itself; the frames are
// pushed by the caller via FrameWriter, whose writer end must be supplied.
//
// Concretely, the caller passes frames through an intermediate pipe it owns
// and passes that pipe's READER to this method as frames — the reader must
// carry the length-prefixed protocol written with FrameWriter
// (8-byte LE length + PNG payload per frame). The protocol is decoded here
// and the raw PNG bytes are fed to ffmpeg on stdin via image2pipe, so there
// is no intermediate disk file:
//
//	ffmpeg -f image2pipe -framerate <fps> -i - -c:v libx264 \
//	    -pix_fmt yuv420p -crf <crf> -preset <preset> \
//	    -movflags <layout for w> -f mp4 <w's file, or - >
//
// A typical wiring pairs this with RenderFrames: the onFrame callback writes
// each captured PNG through a FrameWriter, and the reading end of that pipe
// is handed to EncodePNGStream — a fully streaming render-to-encode pipeline.
// The MP4 layout follows w (see mp4Output): a file gets +faststart and keeps
// its edit list, a pipe gets the fragmented layout.
//
// The ffmpeg process is killed when ctx is canceled. Stderr is captured and
// reported (tail) on failure; on success it is discarded.
func (r *Runtime) EncodePNGStream(ctx context.Context, w io.Writer, spec FrameSpec, frames io.Reader, opts EncodeOptions) error {
	if !r.Available() {
		return ErrNotConfigured
	}
	// Encode-specific validation: the image2pipe path consumes only spec.FPS
	// (the PNG stream carries its own pixel dimensions and the trunc-to-even
	// scale filter rounds odd sizes); Width/Height/DurationFrames belong to
	// the render path and FrameSpec.Validate.
	if spec.FPS <= 0 {
		return errors.New("capx: FrameSpec.FPS must be positive")
	}
	if frames == nil {
		return errors.New("capx: EncodePNGStream requires a frame stream (write frames with FrameWriter)")
	}
	if opts.CRF <= 0 {
		opts.CRF = DefaultEncodeCRF
	}
	if opts.Preset == "" {
		opts.Preset = DefaultEncodePreset
	}
	if opts.CRF > 51 {
		return fmt.Errorf("capx: EncodeOptions.CRF %d out of range [0, 51]", opts.CRF)
	}
	if !validPresets[opts.Preset] {
		return fmt.Errorf("capx: EncodeOptions.Preset %q is not an x264 preset", opts.Preset)
	}
	ffmpeg := r.encoderPath()
	out := mp4OutputFor(w)
	args := encodePNGStreamArgs(spec, opts, out)
	// Decode the length-prefixed protocol into a raw PNG byte stream for
	// ffmpeg's stdin.
	pr, pw := io.Pipe()
	decodeDone := make(chan struct{})
	go func() {
		defer close(decodeDone)
		err := decodeFrameStreamTo(frames, pw)
		_ = pw.CloseWithError(err) // EOF on success -> clean close
	}()
	defer func() {
		// Close the read end and join the decoder: when ffmpeg stops consuming
		// its stdin (failed or canceled encode), the decoder can be blocked in
		// pw.Write on the unbuffered pipe; pr.Close makes that write return
		// io.ErrClosedPipe so the goroutine exits.
		_ = pr.Close()
		<-decodeDone
	}()
	return runFFMpeg(ctx, ffmpeg, args, w, pr, out.outputPath())
}

// encodePNGStreamArgs builds the ffmpeg invocation for the PNG-stream encode.
// Extracted so tests can pin the flags that keep long encodes alive
// (freefilm P0-9: -nostats removes the \r progress stream whose un-drained
// volume deadlocked a 3600-frame render).
//
// The output size follows the spec's ENCODED dimensions (EncodedDimensions):
// with a non-trivial Scale the captured frames arrive at viewport×deviceScale
// (possibly odd after Chrome rounding), so an explicit scale filter pins the
// delivered MP4 to the encoded size; an unscaled spec keeps the
// trunc-to-even belt-and-braces filter (audit §4 P10) unchanged.
func encodePNGStreamArgs(spec FrameSpec, opts EncodeOptions, out mp4Output) []string {
	filter := "scale=trunc(iw/2)*2:trunc(ih/2)*2"
	if spec.Scale > 0 && spec.Scale != 1 {
		w, h := spec.EncodedDimensions()
		filter = fmt.Sprintf("scale=%d:%d", w, h)
	}
	return []string{
		"-y",
		"-f", "image2pipe",
		"-framerate", strconv.Itoa(spec.FPS),
		"-i", "-",
		"-c:v", "libx264",
		"-pix_fmt", "yuv420p",
		// libx264 yuv420p requires even width/height. The PNG stream is
		// authoritative for frame dimensions, so EncodePNGStream does not
		// reject odd FrameSpec sizes (the render path does); the unscaled
		// filter truncates odd PNG dimensions to even instead of failing
		// inside libx264 with a cryptic message. A scaled spec replaces it
		// with the exact encoded size (above).
		"-vf", filter,
		"-crf", strconv.Itoa(opts.CRF),
		"-preset", opts.Preset,
		"-movflags", out.movflags,
		"-f", "mp4",
		out.path,
	}
}

// withNoStats prepends -nostats to an ffmpeg invocation (freefilm P0-9).
// ffmpeg prints \r-separated progress lines to stderr with NO newline until
// exit; on long encodes that stream exceeds any pipe buffer, and once the
// drainer falls behind ffmpeg blocks forever writing its next progress
// update (a 3600-frame render deadlocked at the same output byte twice,
// 0 CPU). The engine never consumes progress — it only keeps a stderr tail
// for error context — so the stream is removed at the source, and the raw
// tail drain in runFFMpeg is the second line of defense.
func withNoStats(args []string) []string {
	return append([]string{"-nostats"}, args...)
}

// drainStderrTail reads r until EOF, keeping only the LAST keepTail bytes in
// errBuf (space-flattened). Raw-byte read on purpose: ffmpeg's stderr carries
// \r-separated progress lines with NO newline, which a Scanner reads as one
// unterminated token until its buffer cap — the early exit that let the
// stderr pipe fill and deadlock long encodes (freefilm P0-9).
func drainStderrTail(r io.Reader, errBuf *strings.Builder, keepTail int) {
	var tail []byte
	buf := make([]byte, 32*1024)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			tail = append(tail, buf[:n]...)
			if len(tail) > keepTail {
				tail = tail[len(tail)-keepTail:]
			}
		}
		if err != nil {
			if len(tail) == 0 {
				tail = []byte("(no stderr)")
			}
			errBuf.WriteString(strings.Join(strings.Fields(string(tail)), " "))
			return
		}
	}
}

// decodeFrameStreamTo reads the length-prefixed protocol from pr and writes
// raw PNG frames to dst.
func decodeFrameStreamTo(pr io.Reader, dst io.Writer) error {
	var header [8]byte
	for {
		if _, err := io.ReadFull(pr, header[:]); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		n := binary.LittleEndian.Uint64(header[:])
		if n == 0 || n > 64<<20 {
			return fmt.Errorf("capx: invalid frame length %d", n)
		}
		if _, err := io.CopyN(dst, pr, int64(n)); err != nil {
			return err
		}
	}
}

// FrameWriter turns per-frame PNG writes into the length-prefixed stream
// EncodePNGStream consumes on stdin. Not safe for concurrent use.
type FrameWriter struct {
	w   io.Writer
	buf [8]byte
}

// NewFrameWriter wraps w.
func NewFrameWriter(w io.Writer) *FrameWriter { return &FrameWriter{w: w} }

// WriteFrame writes one PNG frame (length prefix + payload).
func (f *FrameWriter) WriteFrame(png []byte) error {
	binary.LittleEndian.PutUint64(f.buf[:], uint64(len(png)))
	if _, err := f.w.Write(f.buf[:]); err != nil {
		return err
	}
	_, err := f.w.Write(png)
	return err
}

// MuxAV muxes a video file with optional voice-over and background music into
// out. voicePath or bgmPath may be empty; bgmVolume scales the music track
// (before mixing). Video is stream-copied, audio is mixed with amix:
//
//	-i video -i voice -i bgm \
//	-filter_complex "[1:a]volume=<vv>[voice];[2:a]volume=<bv>[bgm];
//	                 [voice][bgm]amix=inputs=2:duration=first:normalize=0,apad[a]" \
//	-map 0:v -map "[a]" -c:v copy out.mp4
//
// Voice-only / bgm-only / silent variants drop the missing inputs from the
// graph. Design §3.4.
//
// voiceVolume is applied (it used to be ignored — IR validated the field but
// the mix never consumed it, so "voice_volume: 0" still produced audible
// narration; delivery audit P1). normalize=0 keeps the declared gains intact:
// ffmpeg's amix default divides by the input count, which silently halved
// both tracks.
func (r *Runtime) MuxAV(ctx context.Context, out io.Writer, videoPath, voicePath, bgmPath string, voiceVolume, bgmVolume float64) error {
	if !r.Available() {
		return ErrNotConfigured
	}
	if videoPath == "" {
		return errors.New("capx: MuxAV requires videoPath")
	}
	ffmpeg := r.encoderPath()

	args := []string{"-y", "-i", videoPath}
	var filter strings.Builder
	switch {
	case voicePath != "" && bgmPath != "":
		args = append(args, "-i", voicePath, "-i", bgmPath)
		fmt.Fprintf(&filter, "[1:a]volume=%s[voice];[2:a]volume=%s[bgm];[voice][bgm]amix=inputs=2:duration=first:normalize=0,apad[a]",
			strconv.FormatFloat(voiceVolume, 'f', -1, 64),
			strconv.FormatFloat(bgmVolume, 'f', -1, 64))
		args = append(args,
			"-filter_complex", filter.String(),
			"-map", "0:v", "-map", "[a]", "-c:v", "copy")
	case voicePath != "":
		args = append(args, "-i", voicePath)
		fmt.Fprintf(&filter, "[1:a]volume=%s,apad[a]",
			strconv.FormatFloat(voiceVolume, 'f', -1, 64))
		args = append(args,
			"-filter_complex", filter.String(),
			"-map", "0:v", "-map", "[a]", "-c:v", "copy")
	case bgmPath != "":
		args = append(args, "-i", bgmPath)
		fmt.Fprintf(&filter, "[1:a]volume=%s,apad[a]",
			strconv.FormatFloat(bgmVolume, 'f', -1, 64))
		args = append(args,
			"-filter_complex", filter.String(),
			"-map", "0:v", "-map", "[a]", "-c:v", "copy")
	default:
		args = append(args, "-map", "0:v", "-c:v", "copy")
	}
	// Cap the output at the VIDEO length. apad pads the mixed audio with
	// silence to infinity, so -shortest ends exactly when the video ends: a
	// 30s BGM under a 20s film no longer stretches the output (F-AUD-01), and
	// a 5s voice track no longer truncates the video (which bare -shortest
	// would do — the audio side is the one that must be padded, not cut).
	args = append(args, "-shortest")
	// The MP4 layout follows where out writes (see mp4Output).
	dest := mp4OutputFor(out)
	args = append(args, "-movflags", dest.movflags, "-f", "mp4", dest.path)

	return runFFMpeg(ctx, ffmpeg, args, out, nil, dest.outputPath())
}

// ErrNoLibass is returned by BurnSubtitles when the local ffmpeg build has no
// libass support (the subtitles filter is absent). Callers degrade to soft
// subtitle packaging (mov_text) and note it in render.error (design §3.4).
var ErrNoLibass = errors.New("capx: ffmpeg has no libass support (subtitles filter missing); degrade to soft subs (mov_text)")

// escapeFilterPath makes a filesystem path safe inside an ffmpeg filter
// argument (subtitles=...). The value crosses two parsers: the filtergraph
// parser splits filters/chains on `,` and `;`, parses `[` `]` labels, and
// honors `'` quoting and `\` escapes; then the filter's option parser splits
// options on `:` and honors the same quote/escape rules. Every reserved
// character is backslash-escaped at both levels — the backslash added for the
// option parser is itself escaped for the filtergraph parser — so a path with
// `'`, `,`, `;`, `[`, `]`, `:` or `\` stays one literal filename. Windows
// drive colons therefore come out double-escaped, which is the ffmpeg
// convention; slashes are normalized to `/` first.
func escapeFilterPath(path string) string {
	p := filepath.ToSlash(path)
	// Level 1: filter option parser (`:` separates options).
	p = escapeFilterSpecial(p, `\':`)
	// Level 2: filtergraph parser (`,` `;` separate filters, `[` `]` are
	// labels, `'` quotes, `\` escapes).
	p = escapeFilterSpecial(p, `\':,;[]`)
	return p
}

// escapeFilterSpecial backslash-escapes every byte of s listed in special.
func escapeFilterSpecial(s, special string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(special, s[i]) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// BurnSubtitles burns an SRT file into videoPath and writes the result to w.
// Requires an ffmpeg build with libass; otherwise returns ErrNoLibass so the
// caller can fall back. Video is stream-copied besides the subtitle filter:
//
//	ffmpeg -i video -vf subtitles=<srt> -c:v libx264 -crf <default> \
//	    -pix_fmt yuv420p -c:a copy out.mp4
func (r *Runtime) BurnSubtitles(ctx context.Context, videoPath, srtPath string, w io.Writer) error {
	if !r.Available() {
		return ErrNotConfigured
	}
	if videoPath == "" || srtPath == "" {
		return errors.New("capx: BurnSubtitles requires videoPath and srtPath")
	}
	ffmpeg := r.encoderPath()
	ok, err := ffmpegHasSubtitles(ctx, ffmpeg)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNoLibass
	}
	args := []string{
		"-y",
		"-i", videoPath,
		"-vf", "subtitles=" + escapeFilterPath(srtPath),
		"-c:v", "libx264",
		"-crf", strconv.Itoa(DefaultEncodeCRF),
		"-pix_fmt", "yuv420p",
		"-c:a", "copy",
		"-f", "mp4",
	}
	dest := mp4OutputFor(w)
	args = append(args, "-movflags", dest.movflags, dest.path)
	return runFFMpeg(ctx, ffmpeg, args, w, nil, dest.outputPath())
}

// SoftSubtitles packages an SRT file as an embedded mov_text subtitle track
// inside the MP4 written to w. The video stream is copied without re-encoding
// (the deliverable keeps the already-encoded picture; players show the track
// as toggleable captions instead of burned-in pixels):
//
//	ffmpeg -i video -i srt -map 0:v -map 0:a? -map 1:s \
//	    -c:v copy -c:a copy -c:s mov_text -f mp4 -
//
// The explicit -map list replaces ffmpeg's default stream selection, so the
// audio stream has to be mapped by name or it is dropped — and a film with
// voice or music comes out silent. The trailing "?" makes that map optional:
// a silent input (no audio stream) is not an error and simply yields a
// video + subtitle deliverable. Audio is stream-copied, never re-encoded.
//
// This is the no-libass degradation target for BurnSubtitles (design §3.4)
// and the native implementation of subtitle_mode=soft.
func (r *Runtime) SoftSubtitles(ctx context.Context, videoPath, srtPath string, w io.Writer) error {
	if !r.Available() {
		return ErrNotConfigured
	}
	if videoPath == "" || srtPath == "" {
		return errors.New("capx: SoftSubtitles requires videoPath and srtPath")
	}
	ffmpeg := r.encoderPath()
	args := []string{
		"-y",
		"-i", videoPath,
		"-i", srtPath,
		"-map", "0:v",
		"-map", "0:a?",
		"-map", "1:s",
		"-c:v", "copy",
		"-c:a", "copy",
		"-c:s", "mov_text",
		"-f", "mp4",
	}
	dest := mp4OutputFor(w)
	args = append(args, "-movflags", dest.movflags, dest.path)
	return runFFMpeg(ctx, ffmpeg, args, w, nil, dest.outputPath())
}

// ExtractThumbnail writes a single JPEG frame taken early in videoPath to w:
//
//	ffmpeg -i video -ss 00:00:01 -frames:v 1 -q:v 2 -f image2 -
func (r *Runtime) ExtractThumbnail(ctx context.Context, videoPath string, w io.Writer) error {
	if !r.Available() {
		return ErrNotConfigured
	}
	if videoPath == "" {
		return errors.New("capx: ExtractThumbnail requires videoPath")
	}
	ffmpeg := r.encoderPath()
	args := []string{
		"-y",
		"-i", videoPath,
		"-ss", "00:00:01",
		"-frames:v", "1",
		"-q:v", "2",
		"-f", "image2",
		"-",
	}
	return runFFMpegPipe(ctx, ffmpeg, args, w)
}

// ExtractFrameAt writes the single video frame at sec seconds into w as PNG:
//
//	ffmpeg -ss <sec> -i video -frames:v 1 -c:v png -f image2 -
//
// sec may be fractional; input seeking (-ss before -i) is fast and
// frame-accurate on every supported ffmpeg release. The output codec is PNG
// so callers get a lossless frame with a deterministic content type —
// ExtractThumbnail above keeps its legacy fixed-1s JPEG behavior untouched.
// The PNG bytes are streamed to w (stdout pipe); nothing touches disk. A sec
// past the end of the stream makes ffmpeg produce zero frames: the call
// succeeds with an empty write, and callers should treat that as "no frame
// at that time". The ffmpeg process is killed when ctx is canceled.
func (r *Runtime) ExtractFrameAt(ctx context.Context, videoPath string, sec float64, w io.Writer) error {
	if !r.Available() {
		return ErrNotConfigured
	}
	if videoPath == "" {
		return errors.New("capx: ExtractFrameAt requires videoPath")
	}
	if sec < 0 {
		return errors.New("capx: ExtractFrameAt requires sec >= 0")
	}
	ffmpeg := r.encoderPath()
	args := []string{
		"-y",
		"-ss", strconv.FormatFloat(sec, 'f', -1, 64),
		"-i", videoPath,
		"-frames:v", "1",
		"-c:v", "png",
		"-f", "image2",
		"-",
	}
	return runFFMpegPipe(ctx, ffmpeg, args, w)
}

// ffmpegHasSubtitles reports whether the ffmpeg build exposes the subtitles
// filter (i.e. was compiled with libass).
func ffmpegHasSubtitles(ctx context.Context, ffmpeg string) (bool, error) {
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-filters")
	out, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("capx: ffmpeg -filters: %w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == "subtitles" {
			return true, nil
		}
	}
	return false, nil
}

// runFFMpegPipe starts ffmpeg with args, streams its stdout into w (no
// stdin), and waits. On failure the collected stderr tail is included in the
// error; ctx cancellation kills the process.
func runFFMpegPipe(ctx context.Context, ffmpeg string, args []string, w io.Writer) error {
	return runFFMpeg(ctx, ffmpeg, args, w, nil, "")
}

// runFFMpeg is the shared exec plumbing for all ffmpeg invocations. When
// stdin is non-nil it is fed to the process on a goroutine (the writer is
// closed when done, signaling EOF); ctx cancellation kills the process.
//
// outputPath is where ffmpeg writes its MP4 (see mp4Output): "" means stdout
// "-" and the bytes are streamed into w; a real path means ffmpeg writes w's
// own file by name and nothing is copied (w is only the signal for WHICH
// layout and file).
func runFFMpeg(ctx context.Context, ffmpeg string, args []string, w io.Writer, stdin io.Reader, outputPath string) error {
	return runFFMpegCmd(ctx, exec.CommandContext(ctx, ffmpeg, withNoStats(args)...), w, stdin, outputPath)
}

// runFFMpegCmd is runFFMpeg's exec plumbing over a prepared command (split out
// so tests can drive it with a helper subprocess).
func runFFMpegCmd(ctx context.Context, cmd *exec.Cmd, w io.Writer, stdin io.Reader, outputPath string) error {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("capx: ffmpeg stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("capx: ffmpeg stderr pipe: %w", err)
	}
	// Feed stdin concurrently with output draining; the copy goroutine
	// closes the pipe when done so image2pipe sees EOF.
	var cmdStdin io.WriteCloser
	if stdin != nil {
		cmdStdin, err = cmd.StdinPipe()
		if err != nil {
			return fmt.Errorf("capx: ffmpeg stdin pipe: %w", err)
		}
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("capx: start ffmpeg: %w", err)
	}
	if cmdStdin != nil {
		go func() {
			_, _ = io.Copy(cmdStdin, stdin)
			_ = cmdStdin.Close()
		}()
	}

	// Collect stderr in the background; only the tail matters for errors.
	// Raw-byte drain (NOT a Scanner): ffmpeg's stderr carries \r-separated
	// progress with no newline, which a Scanner reads as one unterminated
	// token until its 64KB cap — the early exit that let this pipe fill and
	// deadlock long encodes (see -nostats above). Keep only the last 8KB:
	// error context lives at the end, and the volume is unbounded.
	//
	// stderrDone is both the EOF signal and the synchronization for errBuf:
	// os/exec's StderrPipe contract forbids Wait before all reads from the
	// pipe have completed (Wait closes the pipe), so the drain must be
	// joined BEFORE cmd.Wait, and errBuf is only read after that join.
	errBuf := &strings.Builder{}
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		drainStderrTail(stderrPipe, errBuf, 8*1024)
	}()

	var copyErr error
	if outputPath == "" {
		if _, err := io.Copy(w, stdout); err != nil {
			// Copy errors can be downstream write failures; kill ffmpeg so the
			// stderr drain reaches EOF and the wait below returns promptly.
			copyErr = err
			_ = cmd.Process.Kill()
		}
	}
	<-stderrDone
	waitErr := cmd.Wait()
	if cmdStdin != nil {
		// Wait already closes the pipe; Close is idempotent and also makes
		// sure the stdin copy goroutine cannot hold the descriptor open.
		_ = cmdStdin.Close()
	}
	if copyErr != nil {
		return fmt.Errorf("capx: writing output: %w", copyErr)
	}
	if waitErr != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("capx: ffmpeg canceled: %w (stderr tail: %s)", ctx.Err(), errBuf.String())
		}
		return fmt.Errorf("capx: ffmpeg failed: %w (stderr tail: %s)", waitErr, errBuf.String())
	}
	return nil
}
