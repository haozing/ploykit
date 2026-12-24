// Package review adapts the Go evidence lanes (projector snapshots, finished
// MP4 frame extraction) into videoapp review reports — remediation plan Task
// 15, reworked after delivery audits P1-09, R-02 and R-15.
//
// Hard rules the audits pinned:
//
//   - a contact sheet is a REAL composed image (PNG decode → grid encode),
//     never raw PNG bytes concatenated;
//   - evidence objects live under the SUBJECT's tenant-scoped review prefix
//     (video/<ws>/review/<kind>/<id>/) — the layout AssetService.CanAccessKey
//     authorizes and videoapp.VerifyEvidence enforces;
//   - a report's visual evidence requires decodable images — bytes that fail
//     PNG decoding never become evidence;
//   - the reviewer is ONE instance for every tenant: each method takes the
//     workspace explicitly and carries no tenant state (the old instance
//     field WorkspaceID wrote evidence under whichever tenant constructed it);
//   - component evidence is AUTHOR-time: the variant is photographed from its
//     own standalone preview (videoapp.PreviewIR), never deferred to "once it
//     is embedded in a project" — and the document photographed is the real
//     projection (videoapp.SnapshotHTML); the old scene lane photographed an
//     EMPTY document;
//   - for components, an infrastructure failure (capture bridge error,
//     unreadable artifact, storage outage) is an ERROR, not a verdict: the
//     caller keeps the row draft and retries. Rejecting a variant because a
//     browser crashed would be a permanent state change on a transient cause.
//     Scene and render reports are advisory artifacts: their evidence
//     failures stay FAIL checks on the report (fail closed, never skipped).
package review

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"sort"
	"time"

	"github.com/haozing/ploykit/platform/storagex"

	videoapp "myproduct/internal/video/app"
)

// Snapshotter is the live-projector capture bridge (app.Snapshotter).
type Snapshotter = videoapp.Snapshotter

// FrameExtractor pulls frames out of an ENCODED render FILE on disk; the
// storage-key adaptation (materialize → extract) is videoapp's
// StoredFrameExtractor.
type FrameExtractor = videoapp.FrameExtractor

// Evidence composite geometry.
const (
	// contactSheetFrames key frames, laid out side by side at native size.
	contactSheetFrames = 3
	// motionStripFrames frames spread over the whole clip, each downscaled
	// to 1/motionStripScale — the one image that shows whether anything
	// MOVES (a static component and a broken animation look identical on a
	// contact sheet).
	motionStripFrames = 8
	motionStripScale  = 4
	// stripGap is the background gap between strip tiles (pixels).
	stripGap = 4
	// evidenceCaptureTimeout caps one evidence capture (a snapshot that
	// outlives its caller keeps a pool Chrome busy for minutes; the direct
	// seeks of a contact sheet + strip take seconds).
	evidenceCaptureTimeout = 2 * time.Minute
)

// GoReviewer implements videoapp.EvidenceReviewer over the Go evidence
// bridges. One instance serves every workspace of a process.
type GoReviewer struct {
	// Snapshots photographs projected documents (nil = component and scene
	// evidence cannot be produced).
	Snapshots Snapshotter
	// Store reads the artifacts a preview projects and writes the evidence.
	Store storagex.Store
	// Frames extracts frames out of a materialized encoded file (nil = render
	// evidence cannot be produced).
	Frames FrameExtractor
}

// The port contract is compile-time checked: a signature drift between the
// app port and this adapter is a build break, not a production surprise
// (delivery audit R-15 #1 — the old interface and adapter disagreed silently
// because nothing ever wired the adapter).
var _ videoapp.EvidenceReviewer = (*GoReviewer)(nil)

// ReviewComponent photographs one persisted variant on its own: the
// automated checks plus a contact sheet, a motion strip and the key frames of
// the standalone preview. The returned Status is the AUTOMATED verdict with
// the evidence facts layered on (a near-uniform capture is a WARN somebody
// must look at); the human/Agent conclusion is added by
// ComponentService.SubmitVisualReview.
func (r *GoReviewer) ReviewComponent(ctx context.Context, workspaceID string, v *videoapp.ComponentVariant) (*videoapp.ReviewReport, error) {
	if v == nil || workspaceID == "" || v.WorkspaceID != workspaceID {
		return nil, fmt.Errorf("review: component review asked for workspace %q on a variant of workspace %q", workspaceID, workspaceOf(v))
	}
	// Lineage from the row: the review is of the stored compile, not of a
	// caller's idea of it.
	source := videoapp.ComponentSource{SourceHash: v.SourceHash}
	checks := videoapp.AggregateChecks(source, *v, nil, nil)
	report := &videoapp.ReviewReport{
		SourceHash:  v.SourceHash,
		VariantHash: v.VariantHash,
		Status:      videoapp.AggregateStatus(checks),
		Checks:      checks,
		Images:      map[string]string{},
		ImageHashes: map[string]string{},
		CreatedAt:   time.Now(),
	}
	if r.Snapshots == nil || r.Store == nil {
		report.Checks = append(report.Checks, videoapp.ReviewCheck{
			Code: "VISUAL_EVIDENCE_UNAVAILABLE", Status: videoapp.ReviewWarn,
			Message: "capture bridge or storage is not wired: no evidence can be produced here, so the variant stays draft until it is (refresh the evidence where the capture bridge is available)",
			Ref:     "evidence",
		})
		report.Status = videoapp.AggregateStatus(report.Checks)
		return report, nil
	}
	images, hashes, blank, err := r.componentEvidence(ctx, workspaceID, v)
	if err != nil {
		return nil, fmt.Errorf("component evidence: %w", err)
	}
	report.Images, report.ImageHashes = images, hashes
	report.EvidenceDigest = videoapp.EvidenceDigestOf(images, hashes)
	if blank {
		report.Checks = append(report.Checks, videoapp.ReviewCheck{
			Code: "VISUAL_EVIDENCE_BLANK", Status: videoapp.ReviewWarn,
			Message: "every probe frame is near-uniform — the component may render nothing; look at the contact sheet before publishing",
			Ref:     "evidence",
		})
	}
	report.Status = videoapp.AggregateStatus(report.Checks)
	return report, nil
}

// ReviewScene photographs the project's lowered IR (its author truth when
// the caller passes a spec) into a REAL contact sheet. Any evidence failure
// is a FAIL on the report — no silent skips.
func (r *GoReviewer) ReviewScene(ctx context.Context, workspaceID, projectID string, ir *videoapp.IR, spec *videoapp.SceneSpec) (*videoapp.ReviewReport, error) {
	if workspaceID == "" || projectID == "" {
		return nil, fmt.Errorf("review: scene review needs a workspace and a project id")
	}
	var checks []videoapp.ReviewCheck
	lineage := ""
	if spec != nil {
		checks = videoapp.AggregateChecks(videoapp.ComponentSource{}, videoapp.ComponentVariant{}, ir, spec)
		lineage = spec.SourceHash
	} else if ir != nil {
		checks = videoapp.AggregateChecks(videoapp.ComponentSource{}, videoapp.ComponentVariant{}, ir, nil)
	}
	if len(checks) == 0 {
		checks = append(checks, videoapp.ReviewCheck{
			Code: "AUTOMATED_PASS", Status: videoapp.ReviewPass,
			Message: "automated checks found no ground or estimate issues",
		})
	}
	report := &videoapp.ReviewReport{
		SourceHash:  lineage,
		Status:      videoapp.AggregateStatus(checks),
		Checks:      checks,
		Images:      map[string]string{},
		ImageHashes: map[string]string{},
		CreatedAt:   time.Now(),
	}

	// Evidence lane: REQUIRED. Missing bridges, an IR-less project or any
	// capture/compose/store error is a FAIL on the report (fail closed).
	sheet, err := r.captureSheet(ctx, videoapp.ReviewEvidencePrefix(workspaceID, videoapp.EvidenceKindProject, projectID),
		"contact-sheet", ir, workspaceID+"/"+videoapp.EvidenceKindProject+"/"+projectID)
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
	report.ImageHashes["contact-sheet"] = sheet.sum
	report.EvidenceDigest = videoapp.EvidenceDigestOf(report.Images, report.ImageHashes)
	return report, nil
}

// ReviewRender extracts early/middle/late frames from the ENCODED output at
// its storage key, verifies they decode and are not blank, and stores them
// as tenant-scoped evidence.
func (r *GoReviewer) ReviewRender(ctx context.Context, workspaceID, renderID, outputKey string, durationSec float64) (*videoapp.ReviewReport, error) {
	if workspaceID == "" || renderID == "" || outputKey == "" {
		return nil, fmt.Errorf("review: render review needs a workspace, a render id and the output key")
	}
	if r.Frames == nil {
		return nil, fmt.Errorf("review: frame extractor not wired")
	}
	probeTimes, err := videoapp.RenderProbeTimes(durationSec)
	if err != nil {
		return nil, err
	}
	frames, err := (&videoapp.StoredFrameExtractor{Store: r.Store, Extract: r.Frames}).Frames(ctx, outputKey, probeTimes)
	if err != nil {
		return nil, fmt.Errorf("review: extract frames of %s: %w", outputKey, err)
	}
	report := &videoapp.ReviewReport{
		RenderID:    renderID,
		Checks:      []videoapp.ReviewCheck{},
		Images:      map[string]string{},
		ImageHashes: map[string]string{},
		CreatedAt:   time.Now(),
	}
	prefix := videoapp.ReviewEvidencePrefix(workspaceID, videoapp.EvidenceKindRender, renderID)
	for i, frame := range frames {
		ref := fmt.Sprintf("frame-%02d", i)
		img, derr := png.Decode(bytes.NewReader(frame.PNG))
		if derr != nil {
			report.Checks = append(report.Checks, videoapp.ReviewCheck{
				Code: "MP4_FRAME_UNDECODABLE", Status: videoapp.ReviewFail,
				Message: fmt.Sprintf("frame at %.2fs is not a valid PNG: %v", frame.Sec, derr),
				Ref:     outputKey,
			})
			continue
		}
		if blankFrame(img) {
			report.Checks = append(report.Checks, videoapp.ReviewCheck{
				Code: "BLANK_FRAME", Status: videoapp.ReviewFail,
				Message: fmt.Sprintf("frame at %.2fs is near-uniform — likely a blank render", frame.Sec),
				Ref:     outputKey,
			})
			continue
		}
		sum, perr := r.putEvidence(ctx, prefix+ref+".png", frame.PNG)
		if perr != nil {
			report.Checks = append(report.Checks, videoapp.ReviewCheck{
				Code: "EVIDENCE_STORE_FAILED", Status: videoapp.ReviewFail,
				Message: fmt.Sprintf("evidence write failed: %v", perr),
				Ref:     prefix + ref + ".png",
			})
			continue
		}
		report.Images[ref] = prefix + ref + ".png"
		report.ImageHashes[ref] = sum
	}
	if len(report.Checks) == 0 {
		report.Checks = append(report.Checks, videoapp.ReviewCheck{
			Code: "MP4_FRAME_EXTRACT", Status: videoapp.ReviewPass,
			Message: "encoded output early/middle/late frames extract, decode and are non-blank",
			Ref:     outputKey,
		})
	}
	report.Status = videoapp.AggregateStatus(report.Checks)
	report.EvidenceDigest = videoapp.EvidenceDigestOf(report.Images, report.ImageHashes)
	return report, nil
}

func workspaceOf(v *videoapp.ComponentVariant) string {
	if v == nil {
		return ""
	}
	return v.WorkspaceID
}

// evidenceSheet is one composed, stored evidence image.
type evidenceSheet struct {
	key string
	sum string
	png []byte
}

// putEvidence stores one PNG under the tenant's review prefix.
func (r *GoReviewer) putEvidence(ctx context.Context, key string, pngBytes []byte) (string, error) {
	if r.Store == nil {
		return "", fmt.Errorf("evidence store not wired")
	}
	if _, err := r.Store.Put(ctx, key, "image/png", bytes.NewReader(pngBytes)); err != nil {
		return "", fmt.Errorf("store evidence: %w", err)
	}
	sum := sha256.Sum256(pngBytes)
	return hex.EncodeToString(sum[:]), nil
}

// componentEvidence photographs the variant's standalone preview in ONE
// multi-frame pass and lays the captures out three ways: the key frames
// (early / middle / late) as a contact sheet at native size, the whole span
// as a downscaled motion strip, and the key frames themselves at full
// resolution. blank reports that every key frame is near-uniform.
func (r *GoReviewer) componentEvidence(ctx context.Context, workspaceID string, v *videoapp.ComponentVariant) (images, hashes map[string]string, blank bool, err error) {
	ir, err := v.PreviewIR(ctx, r.Store)
	if err != nil {
		return nil, nil, false, err
	}
	duration := videoapp.DurationFrames(ir, ir.Meta.FPS)
	if duration <= 0 || ir.Meta.FPS <= 0 || ir.Meta.Width <= 0 || ir.Meta.Height <= 0 {
		return nil, nil, false, fmt.Errorf("variant %s preview has no renderable timeline (%dx%d @%d, %d frames)",
			v.VariantHash, ir.Meta.Width, ir.Meta.Height, ir.Meta.FPS, duration)
	}
	multi := videoapp.MultiFor(r.Snapshots)
	if multi == nil {
		return nil, nil, false, fmt.Errorf("snapshotter has no multi-frame path")
	}
	keyFrames := videoapp.ReviewProbeFrames(duration, contactSheetFrames)
	stripFrames := videoapp.ReviewProbeFrames(duration, motionStripFrames)
	wanted := append(append([]int(nil), keyFrames...), stripFrames...)
	sort.Ints(wanted)
	frames := wanted[:0]
	for i, f := range wanted {
		if i == 0 || f != wanted[i-1] {
			frames = append(frames, f)
		}
	}
	html, err := videoapp.SnapshotHTML(ctx, r.Store, ir)
	if err != nil {
		return nil, nil, false, err
	}
	cctx, cancel := context.WithTimeout(ctx, evidenceCaptureTimeout)
	defer cancel()
	results, err := multi.SnapshotMulti(cctx, videoapp.SnapshotDoc{
		HTML:       html,
		TimelineID: "main",
		// Unforgeable tenant-scoped cache identity: the same variant in the
		// same workspace replays to the same pixels.
		CacheScope: workspaceID + "/" + videoapp.EvidenceKindVariant + "/" + v.VariantHash,
	}, videoapp.SnapshotSpec{
		Width: ir.Meta.Width, Height: ir.Meta.Height,
		FPS: ir.Meta.FPS, DurationFrames: duration,
	}, frames)
	if err != nil {
		return nil, nil, false, err
	}
	if len(results) != len(frames) {
		return nil, nil, false, fmt.Errorf("multi capture returned %d frames, want %d", len(results), len(frames))
	}
	// Decode every capture FIRST (a corrupt frame fails the whole evidence
	// set — nothing partial is stored).
	raw := map[int][]byte{}
	decoded := map[int]image.Image{}
	for i := range results {
		img, derr := png.Decode(bytes.NewReader(results[i].PNG))
		if derr != nil {
			return nil, nil, false, fmt.Errorf("capture of frame %d is not a valid PNG: %w", frames[i], derr)
		}
		raw[frames[i]] = results[i].PNG
		decoded[frames[i]] = img
	}
	keyImgs := pickFrames(decoded, keyFrames)
	stripImgs := pickFrames(decoded, stripFrames)

	sheet := composeRow(keyImgs, 1, 0)
	strip := composeRow(stripImgs, motionStripScale, stripGap)
	prefix := videoapp.ReviewEvidencePrefix(workspaceID, videoapp.EvidenceKindVariant, v.VariantHash)
	images, hashes = map[string]string{}, map[string]string{}
	for _, item := range []struct {
		name string
		png  []byte
	}{{"contact-sheet", sheet}, {"motion-strip", strip}} {
		sum, perr := r.putEvidence(ctx, prefix+item.name+".png", item.png)
		if perr != nil {
			return nil, nil, false, perr
		}
		images[item.name], hashes[item.name] = prefix+item.name+".png", sum
	}
	for i, f := range keyFrames {
		name := fmt.Sprintf("key-%02d", i)
		sum, perr := r.putEvidence(ctx, prefix+name+".png", raw[f])
		if perr != nil {
			return nil, nil, false, perr
		}
		images[name], hashes[name] = prefix+name+".png", sum
	}
	blank = true
	for _, img := range keyImgs {
		if !blankFrame(img) {
			blank = false
		}
	}
	return images, hashes, blank, nil
}

// captureSheet projects ir, photographs contactSheetFrames probe frames of
// it in one pass and composes them side by side at native size.
func (r *GoReviewer) captureSheet(ctx context.Context, prefix, name string, ir *videoapp.IR, cacheScope string) (evidenceSheet, error) {
	if ir == nil {
		return evidenceSheet{}, fmt.Errorf("project carries no IR to photograph")
	}
	if r.Snapshots == nil || r.Store == nil {
		return evidenceSheet{}, fmt.Errorf("snapshot bridge or evidence store not wired")
	}
	duration := videoapp.DurationFrames(ir, ir.Meta.FPS)
	if duration <= 0 || ir.Meta.FPS <= 0 || ir.Meta.Width <= 0 || ir.Meta.Height <= 0 {
		return evidenceSheet{}, fmt.Errorf("project IR has no renderable timeline")
	}
	multi := videoapp.MultiFor(r.Snapshots)
	if multi == nil {
		return evidenceSheet{}, fmt.Errorf("snapshotter has no multi-frame path")
	}
	html, err := videoapp.SnapshotHTML(ctx, r.Store, ir)
	if err != nil {
		return evidenceSheet{}, err
	}
	frames := videoapp.ReviewProbeFrames(duration, contactSheetFrames)
	cctx, cancel := context.WithTimeout(ctx, evidenceCaptureTimeout)
	defer cancel()
	results, err := multi.SnapshotMulti(cctx, videoapp.SnapshotDoc{HTML: html, TimelineID: "main", CacheScope: cacheScope},
		videoapp.SnapshotSpec{Width: ir.Meta.Width, Height: ir.Meta.Height, FPS: ir.Meta.FPS, DurationFrames: duration}, frames)
	if err != nil {
		return evidenceSheet{}, err
	}
	if len(results) != len(frames) {
		return evidenceSheet{}, fmt.Errorf("multi capture returned %d frames, want %d", len(results), len(frames))
	}
	imgs := make([]image.Image, 0, len(results))
	for i := range results {
		img, derr := png.Decode(bytes.NewReader(results[i].PNG))
		if derr != nil {
			return evidenceSheet{}, fmt.Errorf("capture frame %d is not a valid PNG: %w", frames[i], derr)
		}
		imgs = append(imgs, img)
	}
	pngBytes := composeRow(imgs, 1, 0)
	// The sheet must decode as a real image — a corrupted composition never
	// becomes evidence.
	if _, derr := png.Decode(bytes.NewReader(pngBytes)); derr != nil {
		return evidenceSheet{}, fmt.Errorf("composed contact sheet is not a valid PNG: %w", derr)
	}
	key := prefix + name + ".png"
	sum, err := r.putEvidence(ctx, key, pngBytes)
	if err != nil {
		return evidenceSheet{}, err
	}
	return evidenceSheet{key: key, sum: sum, png: pngBytes}, nil
}

// pickFrames returns the decoded captures for the wanted frame numbers.
func pickFrames(decoded map[int]image.Image, wanted []int) []image.Image {
	out := make([]image.Image, 0, len(wanted))
	for _, f := range wanted {
		if img, ok := decoded[f]; ok {
			out = append(out, img)
		}
	}
	return out
}

// composeRow lays images out side by side into ONE PNG: each tile is
// downscaled by factor (1 = native) and separated by gap background pixels.
// Composition is image/png decode → canvas draw → encode, never byte
// concatenation.
func composeRow(imgs []image.Image, factor, gap int) []byte {
	if len(imgs) == 0 {
		return nil
	}
	if factor < 1 {
		factor = 1
	}
	tiles := make([]image.Image, 0, len(imgs))
	for _, img := range imgs {
		if factor > 1 {
			img = downscale(img, factor)
		}
		tiles = append(tiles, img)
	}
	tileW := tiles[0].Bounds().Dx()
	tileH := tiles[0].Bounds().Dy()
	canvas := image.NewRGBA(image.Rect(0, 0, tileW*len(tiles)+gap*(len(tiles)-1), tileH))
	// Gaps read as neutral dark grey so tile borders are unmistakable.
	background := color.RGBA{0x20, 0x20, 0x20, 0xff}
	for i := 0; i+3 < len(canvas.Pix); i += 4 {
		canvas.Pix[i], canvas.Pix[i+1], canvas.Pix[i+2], canvas.Pix[i+3] = background.R, background.G, background.B, background.A
	}
	for i, tile := range tiles {
		drawTile(canvas, tile, i*(tileW+gap), 0)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, canvas); err != nil {
		return nil
	}
	return out.Bytes()
}

// downscale shrinks img by an integer factor with a box average (each output
// pixel is the mean of its factor×factor source block).
func downscale(img image.Image, factor int) image.Image {
	b := img.Bounds()
	w, h := b.Dx()/factor, b.Dy()/factor
	if w < 1 || h < 1 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	n := uint64(factor * factor)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var r, g, bl, a uint64
			for dy := 0; dy < factor; dy++ {
				for dx := 0; dx < factor; dx++ {
					cr, cg, cb, ca := img.At(b.Min.X+x*factor+dx, b.Min.Y+y*factor+dy).RGBA()
					r, g, bl, a = r+uint64(cr>>8), g+uint64(cg>>8), bl+uint64(cb>>8), a+uint64(ca>>8)
				}
			}
			i := out.PixOffset(x, y)
			out.Pix[i] = uint8(r / n)
			out.Pix[i+1] = uint8(g / n)
			out.Pix[i+2] = uint8(bl / n)
			out.Pix[i+3] = uint8(a / n)
		}
	}
	return out
}

// drawTile copies src onto dst at (ox, oy) pixel-for-pixel.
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

// blankFrame reports whether ≥99% of the sampled pixels are within a tight
// luminance band of one another (a blank/near-uniform frame).
func blankFrame(img image.Image) bool {
	b := img.Bounds()
	step := 16
	var lums []uint8
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			r, g, bl, _ := img.At(x, y).RGBA()
			lum := uint8(uint32(r>>8)*299/1000 + uint32(g>>8)*587/1000 + uint32(bl>>8)*114/1000)
			lums = append(lums, lum)
		}
	}
	if len(lums) == 0 {
		return true
	}
	var sum, sumSq uint64
	for _, l := range lums {
		sum += uint64(l)
		sumSq += uint64(l) * uint64(l)
	}
	n := uint64(len(lums))
	mean := sum / n
	variance := sumSq/n - mean*mean
	// Near-uniform: variance < 4 (stddev < ~2 luminance levels).
	return variance < 4
}
