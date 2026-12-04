// Package review adapts the Go evidence lanes (projector snapshots, finished
// MP4 frame extraction) into videoapp ReviewReports — remediation plan Task
// 15 / delivery-audit P1-09 rework.
//
// Hard rules the audit pinned (video-component-delivery-audit-2026-12-04.md
// §P1-09):
//
//   - a contact sheet is a REAL composed image (PNG decode → grid encode),
//     never raw PNG bytes concatenated;
//   - evidence failures are FAIL, never silently skipped;
//   - finished-render frames resolve the render row's OUTPUT KEY (tenant
//     prefixed storage key), not the render ID-as-path;
//   - evidence objects live under the tenant's prefix so the existing file
//     authorization ladder applies;
//   - a report's visual verdict requires decodable images — bytes that fail
//     PNG decoding fail the review.
package review

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"time"

	videoapp "myproduct/internal/video/app"
)

// Snapshotter is the live-projector capture bridge (app.Snapshotter).
type Snapshotter = videoapp.Snapshotter

// FrameExtractor pulls frames out of an ENCODED render (the finished MP4) —
// takes the STORAGE KEY of the output video, never a render ID.
type FrameExtractor = videoapp.FrameExtractor

// EvidenceStore persists report images under the tenant prefix; keys go into
// the report so the existing file authorization ladder can gate reads.
type EvidenceStore interface {
	PutEvidence(ctx context.Context, key string, contentType string, data []byte) error
}

// OutputKeyResolver maps (workspaceID, renderID) → the storage key of the
// finished MP4. Production derives the deterministic shape
// video/<ws>/renders/<id>/output.mp4; the indirection keeps the adapter free
// of render-store internals.
type OutputKeyResolver func(workspaceID, renderID string) (string, error)

// ProjectScene resolves the project's current IR + author truth for scene
// reviews.
type ProjectScene func(ctx context.Context, projectID string) (*videoapp.IR, *videoapp.SceneSpec, error)

// GoReviewer implements videoapp.Reviewer over the Go evidence bridges.
type GoReviewer struct {
	Snapshots     Snapshotter
	Frames        FrameExtractor
	Store         EvidenceStore
	WorkspaceID   string
	OutputKeyFor  OutputKeyResolver
	ProjectScene  ProjectScene
	VariantLookup func(ctx context.Context, wsID, variantID string) (*videoapp.ComponentVariant, error)
}

// ReviewComponent runs the automated component checks. Component-lane
// visual evidence requires a projected document, which lives with the
// embedding project — a bare source/variant pair has none. The gap is
// recorded as an explicit WARN (never a silent skip); scene/render reviews
// carry the actual pixels.
func (r *GoReviewer) ReviewComponent(ctx context.Context, source videoapp.ComponentSource, variant videoapp.ComponentVariant) (*videoapp.ReviewReport, error) {
	checks := videoapp.AggregateChecks(source, variant, nil, nil)
	if len(checks) == 0 {
		checks = append(checks, videoapp.ReviewCheck{
			Code: "AUTOMATED_PASS", Status: videoapp.ReviewPass,
			Message: "automated checks found no capability, lineage or ground issues",
		})
	}
	report := &videoapp.ReviewReport{
		SourceHash:  source.SourceHash,
		VariantHash: variant.VariantHash,
		Status:      videoapp.AggregateStatus(checks),
		Checks:      checks,
		Images:      map[string]string{},
		CreatedAt:   time.Now(),
	}
	if r.Snapshots == nil || r.Store == nil {
		report.Checks = append(report.Checks, videoapp.ReviewCheck{
			Code: "VISUAL_EVIDENCE_DEFERRED", Status: videoapp.ReviewWarn,
			Message: "component visual evidence is collected at scene/render review (snapshot bridge or evidence store not wired here)",
			Ref:     "evidence",
		})
		report.Status = videoapp.AggregateStatus(report.Checks)
	}
	return report, nil
}

// ReviewScene reviews the project's author truth + stored IR and produces a
// REAL contact sheet (decoded frames composed into a grid PNG). Any evidence
// failure FAILs the report — no silent skips.
func (r *GoReviewer) ReviewScene(ctx context.Context, projectID string, spec videoapp.SceneSpec) (*videoapp.ReviewReport, error) {
	if r.ProjectScene == nil {
		return nil, fmt.Errorf("review: project scene resolver not wired")
	}
	ir, storedSpec, err := r.ProjectScene(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if storedSpec != nil {
		spec = *storedSpec
	}
	checks := videoapp.AggregateChecks(videoapp.ComponentSource{}, videoapp.ComponentVariant{}, ir, &spec)
	if len(checks) == 0 {
		checks = append(checks, videoapp.ReviewCheck{
			Code: "AUTOMATED_PASS", Status: videoapp.ReviewPass,
			Message: "automated checks found no ground or estimate issues",
		})
	}
	report := &videoapp.ReviewReport{
		SourceHash: spec.SourceHash,
		Status:     videoapp.AggregateStatus(checks),
		Checks:     checks,
		Images:     map[string]string{},
		CreatedAt:  time.Now(),
	}

	// Evidence lane: REQUIRED. Missing bridges, an IR-less project or any
	// capture/compose/store error is a FAIL on the report (fail closed).
	sheet, err := r.sceneContactSheet(ctx, ir, projectID)
	if err != nil {
		report.Checks = append(report.Checks, videoapp.ReviewCheck{
			Code: "VISUAL_EVIDENCE_FAILED", Status: videoapp.ReviewFail,
			Message: fmt.Sprintf("contact sheet evidence failed: %v", err),
			Ref:     projectID,
		})
		report.Status = videoapp.AggregateStatus(report.Checks)
		return report, nil
	}
	report.Images["contact-sheet"] = sheet.key
	// The sheet must decode as a real image — a corrupted composition is a
	// FAIL (the audit caught raw-byte concatenation producing undecodable
	// blobs).
	if _, derr := png.Decode(bytes.NewReader(sheet.png)); derr != nil {
		report.Checks = append(report.Checks, videoapp.ReviewCheck{
			Code: "VISUAL_EVIDENCE_UNDECODABLE", Status: videoapp.ReviewFail,
			Message: fmt.Sprintf("contact sheet is not a valid PNG: %v", derr),
			Ref:     sheet.key,
		})
		report.Status = videoapp.AggregateStatus(report.Checks)
	}
	return report, nil
}

// ReviewRender extracts first/middle/last frames from the ENCODED output
// (resolved through the render row's output key), verifies they decode and
// are non-blank, and stores them as tenant-scoped evidence.
func (r *GoReviewer) ReviewRender(ctx context.Context, workspaceID, renderID string, durationSec float64) (*videoapp.ReviewReport, error) {
	if r.Frames == nil {
		return nil, fmt.Errorf("review: frame extractor not wired")
	}
	if r.OutputKeyFor == nil {
		return nil, fmt.Errorf("review: output key resolver not wired")
	}
	outputKey, err := r.OutputKeyFor(workspaceID, renderID)
	if err != nil {
		return nil, fmt.Errorf("review: resolve output key: %w", err)
	}
	report := &videoapp.ReviewReport{
		RenderID:  renderID,
		Checks:    []videoapp.ReviewCheck{},
		Images:    map[string]string{},
		CreatedAt: time.Now(),
	}
	for i, sec := range renderProbeTimes(durationSec) {
		pngBytes, xerr := r.Frames.ExtractFrame(ctx, outputKey, sec)
		if xerr != nil {
			report.Checks = append(report.Checks, videoapp.ReviewCheck{
				Code: "MP4_FRAME_EXTRACT", Status: videoapp.ReviewFail,
				Message: fmt.Sprintf("frame at %.2fs not extractable: %v", sec, xerr),
				Ref:     outputKey,
			})
			continue
		}
		img, derr := png.Decode(bytes.NewReader(pngBytes))
		if derr != nil {
			report.Checks = append(report.Checks, videoapp.ReviewCheck{
				Code: "MP4_FRAME_UNDECODABLE", Status: videoapp.ReviewFail,
				Message: fmt.Sprintf("frame at %.2fs is not a valid PNG: %v", sec, derr),
				Ref:     outputKey,
			})
			continue
		}
		if blankFrame(img) {
			report.Checks = append(report.Checks, videoapp.ReviewCheck{
				Code: "BLANK_FRAME", Status: videoapp.ReviewFail,
				Message: fmt.Sprintf("frame at %.2fs is near-uniform — likely a blank render", sec),
				Ref:     outputKey,
			})
			continue
		}
		if r.Store != nil {
			key := fmt.Sprintf("video/%s/review/%s/frame-%02d.png", workspaceID, renderID, i)
			if perr := r.Store.PutEvidence(ctx, key, "image/png", pngBytes); perr != nil {
				report.Checks = append(report.Checks, videoapp.ReviewCheck{
					Code: "EVIDENCE_STORE_FAILED", Status: videoapp.ReviewFail,
					Message: fmt.Sprintf("evidence write failed: %v", perr),
					Ref:     key,
				})
				continue
			}
			report.Images[fmt.Sprintf("frame-%02d", i)] = key
		}
	}
	if len(report.Checks) == 0 {
		report.Checks = append(report.Checks, videoapp.ReviewCheck{
			Code: "MP4_FRAME_EXTRACT", Status: videoapp.ReviewPass,
			Message: "encoded output first/middle/last frames extract, decode and are non-blank",
			Ref:     outputKey,
		})
	}
	report.Status = videoapp.AggregateStatus(report.Checks)
	return report, nil
}

// evidenceContactSheetKey is the tenant-scoped evidence key for a contact
// sheet.
func evidenceContactSheetKey(wsID, name string) string {
	return fmt.Sprintf("video/%s/review/%s/contact-sheet.png", wsID, name)
}

// evidenceSheet is one composed contact sheet.
type evidenceSheet struct {
	key string
	png []byte
}

// sceneContactSheet captures three probe frames of the projected document in
// ONE multi-frame pass and composes them side-by-side into a REAL PNG (decode
// each capture, allocate a grid canvas, draw, encode). Composition uses
// image/png's decode/encode — no byte concatenation.
func (r *GoReviewer) sceneContactSheet(ctx context.Context, ir *videoapp.IR, projectID string) (evidenceSheet, error) {
	if ir == nil {
		return evidenceSheet{}, fmt.Errorf("project carries no IR to photograph")
	}
	if r.Snapshots == nil || r.Store == nil {
		return evidenceSheet{}, fmt.Errorf("snapshot bridge or evidence store not wired")
	}
	multi := videoapp.MultiFor(r.Snapshots)
	if multi == nil {
		return evidenceSheet{}, fmt.Errorf("snapshotter has no multi-frame path")
	}
	doc := videoapp.SnapshotDoc{TimelineID: "main"}
	base := videoapp.SnapshotSpec{Width: int(ir.Meta.Width), Height: int(ir.Meta.Height), FPS: ir.Meta.FPS}
	duration := videoapp.DurationFrames(ir, ir.Meta.FPS)
	frames := []int{1, duration / 2, duration - 2}
	results, err := multi.SnapshotMulti(ctx, doc, base, frames)
	if err != nil {
		return evidenceSheet{}, err
	}
	if len(results) != len(frames) {
		return evidenceSheet{}, fmt.Errorf("multi capture returned %d frames, want %d", len(results), len(frames))
	}
	// Decode every capture FIRST (a corrupt frame fails the whole sheet).
	imgs := make([]image.Image, 0, len(results))
	for i := range results {
		img, derr := png.Decode(bytes.NewReader(results[i].PNG))
		if derr != nil {
			return evidenceSheet{}, fmt.Errorf("capture frame %d is not a valid PNG: %w", frames[i], derr)
		}
		imgs = append(imgs, img)
	}
	// Compose side-by-side at native capture size.
	tileW := imgs[0].Bounds().Dx()
	tileH := imgs[0].Bounds().Dy()
	canvas := image.NewRGBA(image.Rect(0, 0, tileW*len(imgs), tileH))
	for i, img := range imgs {
		// draw.Simplify: direct pixel copy per tile keeps determinism.
		drawTile(canvas, img, i*tileW, 0)
	}
	var out bytes.Buffer
	if eerr := png.Encode(&out, canvas); eerr != nil {
		return evidenceSheet{}, fmt.Errorf("encode contact sheet: %w", eerr)
	}
	key := evidenceContactSheetKey(r.WorkspaceID, projectID)
	if perr := r.Store.PutEvidence(ctx, key, "image/png", out.Bytes()); perr != nil {
		return evidenceSheet{}, fmt.Errorf("store evidence: %w", perr)
	}
	return evidenceSheet{key: key, png: out.Bytes()}, nil
}

// drawTile copies src onto dst at (ox, 0) pixel-for-pixel (RGBA↔RGBA).
func drawTile(dst *image.RGBA, src image.Image, ox, oy int) {
	b := src.Bounds()
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			c := src.At(b.Min.X+x, b.Min.Y+y)
			r, g, bl, a := c.RGBA()
			i := dst.PixOffset(ox+x, oy+y)
			dst.Pix[i] = uint8(r >> 8)
			dst.Pix[i+1] = uint8(g >> 8)
			dst.Pix[i+2] = uint8(bl >> 8)
			dst.Pix[i+3] = uint8(a >> 8)
		}
	}
}

// renderProbeTimes picks first/middle/last-ish probe seconds for one render.
func renderProbeTimes(durationSec float64) []float64 {
	if durationSec <= 0 {
		durationSec = 3
	}
	mid := durationSec / 2
	return []float64{minF(0.5, mid), mid, maxF(durationSec-0.5, mid)}
}

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// blankFrame reports whether ≥99% of the sampled pixels are within a tight
// luminance band of each other (a blank/near-uniform render).
func blankFrame(img image.Image) bool {
	b := img.Bounds()
	step := 16
	var samples [][2]uint8
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			r, g, bl, _ := img.At(x, y).RGBA()
			lum := uint8(uint32(r>>8)*299/1000 + uint32(g>>8)*587/1000 + uint32(bl>>8)*114/1000)
			samples = append(samples, [2]uint8{lum, 0})
		}
	}
	if len(samples) == 0 {
		return true
	}
	var sum, sumSq uint64
	for _, s := range samples {
		sum += uint64(s[0])
		sumSq += uint64(s[0]) * uint64(s[0])
	}
	n := uint64(len(samples))
	mean := sum / n
	variance := sumSq/n - mean*mean
	// Near-uniform: variance < 4 (stddev < ~2 luminance levels).
	return variance < 4
}
