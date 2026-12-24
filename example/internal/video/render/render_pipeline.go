//go:build capx

// capxPipeline is the full render pipeline (§4.9.2 steps 3-7), compiled only
// under the "capx" build tag. Together with snapshot.go and probe.go (and the
// product's capx_runtime.go) it is the complete set of files that import
// platform/capx, keeping the default build free of the chromedp dependency
// tree.
//
// Steps:
//  3. asset preload: image keys → data URIs (no network in the document,
//     §4.4.5); voice/bgm keys → temp files for ffmpeg (defer cleanup)
//  4. projector.HTML (data-URI resolver) → capx Renderer.RenderFrames (each
//     PNG frame is streamed straight into the encoder; every N frames the
//     worker persists progress + pushes the WS frame)
//  5. subtitles: videoapp.SRT(words); burn|soft|none per params (missing
//     libass degrades soft on the capx side with ErrNoLibass)
//  6. mux: voice + bgm (volume from IR/params override)
//  7. storage put output.mp4 (+ first-frame thumb.jpg), snapshot determinism:
//     same ir_snapshot + params ⇒ same bytes.
package render

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"

	videoapp "myproduct/internal/video/app"
)

// RenderRuntime is the assembled capability surface this package consumes
// (Task 17): the pipeline/snapshotter/extractor constructors take this
// interface instead of reading the CapxRuntime global. *capx.Runtime
// satisfies it directly; the narrow interface keeps the dependency surface
// visible and test doubles small.
type RenderRuntime interface {
	Renderer() (capx.Renderer, error)
	EncodePNGStream(ctx context.Context, w io.Writer, spec capx.FrameSpec, frames io.Reader, opts capx.EncodeOptions) error
	MuxAV(ctx context.Context, out io.Writer, videoPath, voicePath, bgmPath string, voiceVolume, bgmVolume float64) error
	BurnSubtitles(ctx context.Context, videoPath, srtPath string, w io.Writer) error
	SoftSubtitles(ctx context.Context, videoPath, srtPath string, w io.Writer) error
	ExtractFrameAt(ctx context.Context, videoPath string, sec float64, w io.Writer) error
}

// NewCapxPipeline builds the real capture/encode pipeline around an injected
// runtime (capx build only). A nil runtime still constructs — renders fail
// with ErrNotConfigured at Run time, mirroring the CapAvailable gate.
// staticCache carries the composition root's VIDEO_NODE_STATIC_CACHE
// decision (P1-08 wiring): the pipeline's projector embeds it in the boot
// script, so flipping the env actually disables the cache in rendered
// documents instead of only setting a window variable nobody reads.
func NewCapxPipeline(rt RenderRuntime, staticCache bool) pipeline {
	return capxPipeline{rt: rt, staticCache: staticCache}
}

// capxPipeline drives one render through capx + ffmpeg.
type capxPipeline struct {
	rt          RenderRuntime
	staticCache bool
}

// pickPipeline remains the no-option default: main wires the runtime via
// NewCapxPipeline + WithPipeline; nothing else constructs capxPipeline.
func pickPipeline(deps WorkerDeps) pipeline { return capxPipeline{} }

func (p capxPipeline) Run(ctx context.Context, w *Worker, row renderRow, ir *videoapp.IR,
	params videoapp.RenderParams, onFrame func(frame int)) (string, string, error) {

	if p.rt == nil {
		return "", "", ErrNotConfigured
	}
	if w.deps.Store == nil {
		return "", "", fmt.Errorf("video render: storage not wired")
	}
	renderer, err := p.rt.Renderer()
	if err != nil {
		return "", "", err
	}

	// 3. asset preload — images inline as data URIs, audio to temp files.
	resolver := videoapp.DataURIResolver{
		Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
			return w.deps.Store.Open(ctx, key)
		},
	}
	proj := videoapp.NewProjector(resolver).WithNodes(&videoapp.NodePackageLoader{
		Store:     w.deps.Store,
		Workspace: row.WorkspaceID,
	}).WithStaticCache(p.staticCache)
	html, err := proj.HTML(ctx, ir, "")
	if err != nil {
		return "", "", fmt.Errorf("project: %w", err)
	}

	// Output clock (remediation plan Task 3 / F-01): fps is a SAMPLING rate,
	// not a retimer. BuildSamplingPlan resolves the output fps (params.FPS,
	// inheriting ir.Meta.FPS on 0 — the normalize rule) and the output frame
	// count from the SINGLE DurationFrames formula. Only capx sampling and
	// encoding run on OutputFPS; the projected document below keeps speaking
	// SourceFPS (projector + node windows + beat grid are built from the IR),
	// so the film is the same 3 seconds whether it is sampled 72, 90 or 180
	// times.
	plan := videoapp.BuildSamplingPlan(ir, params.FPS)
	// The row value normally wins (it was persisted from the same formula at
	// submit); plan.OutputFrames is only the fallback.
	total := row.FramesTotal
	if total <= 0 {
		total = plan.OutputFrames
	}
	// Output geometry (remediation plan Task 2 / F-02): the same policy the
	// submit gate enforced, recomputed here to build the capture spec. The
	// CSS viewport stays the authored canvas in every mode; scale mode
	// resamples only the captured bitmap (FrameSpec.Scale), so layout and
	// node text never reflow. Inherit keeps Scale 0 (1:1) — params.Width/
	// Height are deliberately NOT put into the viewport anymore: the submit
	// gate now rejects inherit-with-override, and the pipeline trusts the
	// persisted row it was handed.
	dec, gerr := videoapp.ResolveGeometry(ir, params)
	if gerr != nil {
		return "", "", fmt.Errorf("render geometry: %w", gerr)
	}
	// The projected document lays out the IR's canvas. A requested output
	// size is a uniform scale of that whole canvas (capx FrameSpec.Scale),
	// never a smaller viewport — putting the override straight into Width/
	// Height cropped the top-left corner (delivery audit 53-16).
	spec := capx.FrameSpec{
		Width: dec.ViewportW, Height: dec.ViewportH, Scale: dec.Scale,
		FPS: plan.OutputFPS, DurationFrames: total,
	}
	if err := spec.Validate(); err != nil {
		return "", "", fmt.Errorf("frame spec: %w", err)
	}

	// 4-7. frames → ffmpeg stdin (image2pipe), progress per N frames; the
	// capture loop and EncodePNGStream are coupled through an os.Pipe.
	return w.encodeAndUpload(ctx, row, ir, params, spec,
		pngSource{html: html, renderer: renderer, rt: p.rt}, onFrame)
}

// pngSource bundles what the coupled capture→encode step needs (the runtime
// rides along so the encoder/subtitle/mux stages read the SAME injected
// instance — no global).
type pngSource struct {
	html     []byte
	renderer capx.Renderer
	rt       RenderRuntime
}

// encodeAndUpload runs the capture loop with its stdin plumbed into
// EncodePNGStream, then subtitles → mux → storage put.
func (w *Worker) encodeAndUpload(ctx context.Context, row renderRow, ir *videoapp.IR,
	params videoapp.RenderParams, spec capx.FrameSpec, src pngSource, onFrame func(frame int)) (string, string, error) {

	// Per-attempt private work directory: fixed per-render filenames in the
	// shared TmpDir let overlapping attempts (river rescue / multi-instance)
	// truncate each other's intermediates and leaked partial files on error.
	workDir, err := os.MkdirTemp(w.deps.TmpDir, "video-render-"+row.ID+"-*")
	if err != nil {
		return "", "", fmt.Errorf("stage work dir: %w", err)
	}
	defer func() {
		if rerr := os.RemoveAll(workDir); rerr != nil {
			w.deps.Log.Warn("video render work dir cleanup failed", "render_id", row.ID, "dir", workDir, "err", rerr)
		}
	}()

	// 5. subtitles sidecar (burn/soft need an .srt on disk for ffmpeg).
	srtPath := ""
	if params.SubtitleMode == "burn" || params.SubtitleMode == "soft" {
		srt := videoapp.SRT(ir.Words)
		if srt != "" {
			// FAIL-CLOSED: a subtitle track declared burn/soft that cannot be
			// staged must fail the render instead of silently delivering an
			// unsubtitled film as success (the same rule as audio below).
			f, err := os.CreateTemp(workDir, "video-srt-*.srt")
			if err != nil {
				return "", "", fmt.Errorf("stage subtitles: %w", err)
			}
			_, werr := f.WriteString(srt)
			cerr := f.Close()
			if werr != nil || cerr != nil {
				os.Remove(f.Name())
				if werr != nil {
					return "", "", fmt.Errorf("stage subtitles: %w", werr)
				}
				return "", "", fmt.Errorf("stage subtitles: %w", cerr)
			}
			srtPath = f.Name()
		}
	}

	// audio temp files (voice/bgm), cleaned when the pipeline returns.
	//
	// FAIL-CLOSED: an audio track declared in the IR that cannot be loaded is
	// a hard error, not a silent downgrade. The old code discarded the error
	// and rendered a successful MP4 with no voice/BGM while charging quota
	// (delivery audit P1: "无声出片当成功"). Image assets already fail closed
	// in the projector; audio now matches.
	voicePath, bgmPath := "", ""
	voiceVolume, bgmVolume := videoapp.ResolveAudioVolumes(ir)
	if ir.Audio != nil {
		if ir.Audio.Voice != nil && ir.Audio.Voice.Key != "" {
			f, ferr := w.tempFile(ctx, ir.Audio.Voice.Key, workDir)
			if ferr != nil {
				return "", "", fmt.Errorf("stage audio voice %q: %w", ir.Audio.Voice.Key, ferr)
			}
			voicePath = f
		}
		if ir.Audio.BGM != nil && ir.Audio.BGM.Key != "" {
			f, ferr := w.tempFile(ctx, ir.Audio.BGM.Key, workDir)
			if ferr != nil {
				return "", "", fmt.Errorf("stage audio bgm %q: %w", ir.Audio.BGM.Key, ferr)
			}
			bgmPath = f
		}
	}
	if params.BGMVolume != nil {
		bgmVolume = *params.BGMVolume
	}

	videoPath := filepath.Join(workDir, fmt.Sprintf("video-frames-%s.mp4", row.ID))
	videoOut, err := os.Create(videoPath)
	if err != nil {
		return "", "", fmt.Errorf("stage video create: %w", err)
	}

	// capture → encoder via os.Pipe: RenderFrames writes length-prefixed PNG
	// frames (capx.NewFrameWriter), the encoder goroutine drains them into the
	// h264 file (EncodePNGStream consumes the framed reader).
	pr, pw, err := os.Pipe()
	if err != nil {
		videoOut.Close()
		return "", "", fmt.Errorf("pipe: %w", err)
	}
	fw := capx.NewFrameWriter(pw)
	encodeDone := make(chan error, 1)
	go func() {
		// river only recovers panics inside its own executor goroutine, so a
		// panic here would kill the whole API+worker process (taking every
		// in-flight render, WS session and lease with it). Convert it to an
		// error instead.
		defer func() {
			if rec := recover(); rec != nil {
				pr.Close()
				videoOut.Close()
				encodeDone <- fmt.Errorf("encoder panic: %v", rec)
			}
		}()
		err := src.rt.EncodePNGStream(ctx, videoOut, spec, pr, capx.EncodeOptions{})
		pr.Close()
		videoOut.Close()
		encodeDone <- err
	}()

	renderErr := src.renderer.RenderFrames(ctx,
		capx.Doc{HTML: string(src.html), TimelineID: "main"}, spec,
		func(_ context.Context, f capx.Frame) error {
			if err := fw.WriteFrame(f.PNG); err != nil {
				return err
			}
			onFrame(f.Index + 1)
			return nil
		})
	if cErr := pw.Close(); cErr != nil && renderErr == nil {
		renderErr = cErr
	}
	if rerr := <-encodeDone; rerr != nil && renderErr == nil {
		renderErr = fmt.Errorf("encode: %w", rerr)
	}
	if renderErr != nil {
		if renderErr.Error() != ErrNotConfigured.Error() {
			renderErr = fmt.Errorf("render frames: %w", renderErr)
		}
		return "", "", renderErr
	}
	videoOut.Close()

	// 6. mux voice/bgm when present.
	finalPath := videoPath
	if voicePath != "" || bgmPath != "" {
		muxPath := filepath.Join(workDir, fmt.Sprintf("video-mux-%s.mp4", row.ID))
		mf, err := os.Create(muxPath)
		if err != nil {
			return "", "", err
		}
		if merr := src.rt.MuxAV(ctx, mf, videoPath, voicePath, bgmPath, voiceVolume, bgmVolume); merr != nil {
			mf.Close()
			return "", "", fmt.Errorf("mux: %w", merr)
		}
		mf.Close()
		finalPath = muxPath
	}

	// 5b. subtitles: burn (libass) or soft (mov_text track). ErrNoLibass on
	// the burn path degrades to soft automatically so a deployment without
	// libass delivers soft-subtitled video instead of failing every burn
	// render (design §3.4 / F-C06-01). The degradation fact is returned as a
	// non-fatal note for the worker to surface via logs + WS state.
	origFinal := finalPath
	finalPath, subNote, err := w.finishSubtitles(ctx, src, row, params, workDir, finalPath, srtPath)
	if err != nil {
		return "", "", err
	}
	_ = origFinal // intermediates live in workDir and are removed by RemoveAll

	// 7. storage put output.mp4 + first-frame thumb.jpg.
	vf, err := os.Open(finalPath)
	if err != nil {
		return "", "", err
	}
	defer vf.Close()
	outputKey := fmt.Sprintf("video/%s/renders/%s/output.mp4", row.WorkspaceID, row.ID)
	if _, err := w.deps.Store.Put(ctx, outputKey, "video/mp4", vf); err != nil {
		return "", "", fmt.Errorf("put output: %w", err)
	}
	if subNote != "" {
		// Degradation facts are log/WS-level notes only: the succeeded row's
		// error column stays empty (its semantics remain "failure detail" —
		// the UI renders error only on failed/interrupted rows).
		w.deps.Log.Warn("video render: subtitle degraded, delivered as soft subs",
			"render_id", row.ID, "note", subNote)
	}

	thumbKey := fmt.Sprintf("video/%s/renders/%s/thumb.png", row.WorkspaceID, row.ID)
	if thumb, terr := firstThumb(ctx, src.rt, finalPath); terr == nil && thumb != nil {
		if _, err := w.deps.Store.Put(ctx, thumbKey, "image/png", bytes.NewReader(thumb)); err != nil {
			w.deps.Log.Warn("thumb put failed (non-fatal)", "render_id", row.ID, "err", err)
		}
	}
	return outputKey, subNote, nil
}

// finishSubtitles applies the subtitle stage to finalPath (steps 5b). burn
// re-encodes with libass; soft embeds a mov_text track over a stream copy.
// burn falling back to soft on ErrNoLibass is the documented degradation
// (F-C06-01): the returned note ("" = no degradation) flows to the worker for
// logging/WS, so the fact is observable without abusing the error column.
// The returned file is the caller's to remove — this function only cleans up
// its own intermediates (the burned output abandoned by a degrade).
func (w *Worker) finishSubtitles(ctx context.Context, src pngSource, row renderRow, params videoapp.RenderParams,
	workDir, finalPath, srtPath string) (path, note string, err error) {

	if srtPath == "" || (params.SubtitleMode != "burn" && params.SubtitleMode != "soft") {
		return finalPath, "", nil
	}
	// burn first (the requested mode), degrading to soft only on ErrNoLibass.
	if params.SubtitleMode == "burn" {
		burnPath := filepath.Join(workDir, fmt.Sprintf("video-burn-%s.mp4", row.ID))
		bf, ferr := os.Create(burnPath)
		if ferr != nil {
			return "", "", ferr
		}
		berr := src.rt.BurnSubtitles(ctx, finalPath, srtPath, bf)
		bf.Close()
		if berr == nil {
			return burnPath, "", nil
		}
		if !errors.Is(berr, capx.ErrNoLibass) {
			os.Remove(burnPath)
			return "", "", fmt.Errorf("burn subtitles: %w", berr)
		}
		// No libass on this deployment: degrade to soft (mov_text) so the
		// render still delivers captions instead of failing terminally. The
		// abandoned burned output (empty or partial) is an intermediate here.
		defer os.Remove(burnPath)
		note = "subtitle degraded: burn→soft (no libass)"
	}
	softPath := filepath.Join(workDir, fmt.Sprintf("video-soft-%s.mp4", row.ID))
	sf, ferr := os.Create(softPath)
	if ferr != nil {
		return "", "", ferr
	}
	serr := src.rt.SoftSubtitles(ctx, finalPath, srtPath, sf)
	sf.Close()
	if serr != nil {
		os.Remove(softPath)
		return "", "", fmt.Errorf("soft subtitles: %w", serr)
	}
	return softPath, note, nil
}

// tempFile materializes one storage object into dir (the attempt's private
// work directory; cleaned up with the directory).
func (w *Worker) tempFile(ctx context.Context, key, dir string) (string, error) {
	body, _, err := w.deps.Store.Open(ctx, key)
	if err != nil {
		return "", err
	}
	defer body.Close()
	f, err := os.CreateTemp(dir, "video-audio-*")
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(f, body); err != nil {
		name := f.Name()
		f.Close()
		os.Remove(name)
		return "", err
	}
	return f.Name(), f.Close()
}

// firstThumb extracts the deliverable's first frame (sec 0) as PNG via the
// parameterized capx.ExtractFrameAt — the encoded frame, not a re-render,
// so the thumb is pixel-faithful to what the player will show (burned subs
// included when mode=burn). deriveURLs promises /thumb.png next to
// output.mp4; the stub-era jpg name never landed, so the key aligns with
// deriveURLs and the promise stops being a permanent 404. Best-effort: a
// failed extraction is a logged warning (the render stays succeeded), the
// caller treats nil as "no thumb".
func firstThumb(ctx context.Context, rt RenderRuntime, finalPath string) ([]byte, error) {
	return NewRuntimeFrameExtractor(rt).ExtractFrame(ctx, finalPath, 0)
}

func copyFile(dst string, r io.Reader) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// NewRuntimeFrameExtractor builds the 成品抽帧 bridge over an injected
// runtime (capx build; Task 17: instance injection, no frameExtractor var).
func NewRuntimeFrameExtractor(rt RenderRuntime) FrameExtractor {
	return runtimeFrameExtractor{rt: rt}
}
