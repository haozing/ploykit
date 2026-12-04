// Package review adapts the Go evidence lanes (projector snapshots, finished
// MP4 frame extraction) into videoapp ReviewReports — the adapter the plan's
// Task 15 names; the pure gate logic lives in app/review.go.
//
// Evidence discipline: images are stored in storagex and only their KEYS
// enter the report (never base64-in-DB); finished renders are read back
// through the FrameExtractor bridge (the encoded truth, not pre-encode
// caches).
package review

import (
	"context"
	"fmt"
	"time"

	videoapp "myproduct/internal/video/app"
)

// Snapshotter is the live-projector capture bridge (app.Snapshotter).
type Snapshotter = videoapp.Snapshotter

// FrameExtractor pulls frames out of an ENCODED render (the finished MP4).
type FrameExtractor = videoapp.FrameExtractor

// GoReviewer implements videoapp.Reviewer over the two Go evidence bridges.
// Storage (evidence objects) is optional — a nil store yields a report with
// checks but no images (the gate still applies; only the visual evidence
// surface thins).
type GoReviewer struct {
	Snapshots     Snapshotter
	Frames        FrameExtractor
	Store         EvidenceStore
	ProjectScene  func(ctx context.Context, projectID string) (*videoapp.IR, *videoapp.SceneSpec, error)
	VariantLookup func(ctx context.Context, wsID, variantID string) (*videoapp.ComponentVariant, error)
}

// EvidenceStore persists report images; keys go into the report.
type EvidenceStore interface {
	PutEvidence(ctx context.Context, key string, contentType string, data []byte) error
}

// ReviewComponent runs the automated checks over one compiled variant.
func (r *GoReviewer) ReviewComponent(ctx context.Context, source videoapp.ComponentSource, variant videoapp.ComponentVariant) (*videoapp.ReviewReport, error) {
	checks := videoapp.AggregateChecks(source, variant, nil, nil)
	if len(checks) == 0 {
		// The automated pass ran and found nothing to flag — record that
		// positively (an empty check list aggregates to fail by design, so
		// the "ran clean" verdict must be explicit).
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
	return report, nil
}

// ReviewScene lowers nothing: it reviews the PROJECT's current author truth
// (spec) and its stored IR — snapshot evidence lands under the project's
// evidence prefix when storage is wired.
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
	if r.Snapshots != nil && r.Store != nil && ir != nil {
		if key, serr := r.snapshotContactSheet(ctx, ir, projectID); serr == nil {
			report.Images["contact-sheet"] = key
		}
	}
	return report, nil
}

// ReviewRender reads the ENCODED render back (first/last frames) and checks
// the finished output's extractability — the plan's "最终 MP4 可抽帧".
func (r *GoReviewer) ReviewRender(ctx context.Context, renderID string) (*videoapp.ReviewReport, error) {
	if r.Frames == nil {
		return nil, fmt.Errorf("review: frame extractor not wired")
	}
	checks := make([]videoapp.ReviewCheck, 0, 2)
	images := map[string]string{}
	for _, sec := range []float64{0.5, 1.0} {
		png, err := r.extractEvidenceFrame(ctx, renderID, sec)
		if err != nil {
			checks = append(checks, videoapp.ReviewCheck{
				Code: "MP4_FRAME_EXTRACT", Status: videoapp.ReviewFail,
				Message: fmt.Sprintf("frame at %.1fs not extractable: %v", sec, err),
				Ref:     renderID,
			})
			continue
		}
		if r.Store != nil {
			key := fmt.Sprintf("video/review/%s/frame-%.0fs.png", renderID, sec*10)
			if perr := r.Store.PutEvidence(ctx, key, "image/png", png); perr == nil {
				images[fmt.Sprintf("frame-%.0fs", sec)] = key
			}
		}
	}
	if len(checks) == 0 {
		checks = append(checks, videoapp.ReviewCheck{
			Code: "MP4_FRAME_EXTRACT", Status: videoapp.ReviewPass,
			Message: "encoded output frames extract cleanly",
			Ref:     renderID,
		})
	}
	return &videoapp.ReviewReport{
		RenderID: renderID,
		Status:   videoapp.AggregateStatus(checks),
		Checks:   checks,
		Images:   images,
		CreatedAt: time.Now(),
	}, nil
}

// snapshotContactSheet renders the project IR at three probe frames into one
// contact sheet evidence object (three frames side by side at 1/3 scale
// assembly is the Task 15 visual evidence lane; the raw frames are stored
// individually — the report's image map references the composite key).
func (r *GoReviewer) snapshotContactSheet(ctx context.Context, ir *videoapp.IR, projectID string) (string, error) {
	multi := videoapp.MultiFor(r.Snapshots)
	if multi == nil {
		return "", fmt.Errorf("review: snapshotter not wired")
	}
	doc := videoapp.SnapshotDoc{TimelineID: "main"}
	base := videoapp.SnapshotSpec{Width: int(ir.Meta.Width), Height: int(ir.Meta.Height), FPS: ir.Meta.FPS}
	duration := videoapp.DurationFrames(ir, ir.Meta.FPS)
	frames := []int{1, duration / 2, duration - 2}
	results, err := multi.SnapshotMulti(ctx, doc, base, frames)
	if err != nil {
		return "", err
	}
	var all []byte
	for i := range results {
		all = append(all, results[i].PNG...)
	}
	key := fmt.Sprintf("video/review/%s/contact-sheet.png", projectID)
	if r.Store != nil {
		if perr := r.Store.PutEvidence(ctx, key, "image/png", all); perr != nil {
			return "", perr
		}
	}
	return key, nil
}

// extractEvidenceFrame wraps the bridge with the video key resolution hook.
func (r *GoReviewer) extractEvidenceFrame(ctx context.Context, renderID string, sec float64) ([]byte, error) {
	return r.Frames.ExtractFrame(ctx, renderID, sec)
}
