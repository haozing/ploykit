package videoapp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// Standalone component preview (delivery audit R-02): the author-time
// evidence of a variant is photographed from a document that presents the
// variant ON ITS OWN — a canvas sized to the variant's viewport, the variant
// filling it, nothing else on the timeline. Before this, component pixels
// could only be seen "once the variant is embedded in some project", which
// meant a variant was published before anyone (human or Agent) ever saw it.

// PreviewElementID is the id of the node element a node-bundle preview
// carries (go-ir previews restore the snapshot's own elements).
const PreviewElementID = "preview"

// framePtr is the non-test pointer helper for AtFrame fields.
func framePtr(i int) *int { return &i }

// defaultPreviewBPM is the beat grid a preview falls back to when the variant
// carries no tempo identity (only beat-anchored motion reads it).
const defaultPreviewBPM = 120

// PreviewIR builds the standalone document that presents one PERSISTED
// variant: the artifact is read from storage (the manifest for the node lane,
// the verified snapshot for the go-ir lane) — the same truth embedding reads,
// so what the evidence shows is what a project would get.
func (v *ComponentVariant) PreviewIR(ctx context.Context, store storagex.Store) (*IR, error) {
	if store == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component preview: storage port not wired")
	}
	if v.WorkspaceID == "" || v.VariantHash == "" {
		return nil, fmt.Errorf("component preview: variant carries no identity")
	}
	switch v.ArtifactKind {
	case ArtifactKindNodeBundle:
		return v.previewNodeIR(ctx, store)
	case ArtifactKindGoIR:
		return v.previewGoIR(ctx, store)
	default:
		return nil, fmt.Errorf("component preview: variant %s has unknown artifact kind %q", v.VariantHash, v.ArtifactKind)
	}
}

// previewNodeIR presents a node-bundle variant: one node element filling a
// canvas sized to the variant's viewport, running the artifact's own frame
// count at its own frame rate.
func (v *ComponentVariant) previewNodeIR(ctx context.Context, store storagex.Store) (*IR, error) {
	manifest, err := loadManifestKey(ctx, store, v.ManifestKey)
	if err != nil {
		return nil, fmt.Errorf("component preview: variant %s manifest unreadable: %w", v.VariantHash, err)
	}
	if !nodeEventsMatchManifest(v.Events, manifest.Events) {
		return nil, fmt.Errorf("component preview: variant %s event snapshot disagrees with its manifest", v.VariantHash)
	}
	fps := manifest.FrameRate.Numerator
	if fps <= 0 || manifest.FrameRate.Denominator != 1 || manifest.FrameCount <= 0 {
		return nil, fmt.Errorf("component preview: variant %s manifest has an invalid frame rate or frame count", v.VariantHash)
	}
	ref := &NodeRef{
		ManifestKey:       v.ManifestKey,
		BundleKey:         v.BundleKey,
		BundleHash:        v.BundleHash,
		BundleBytesSHA256: v.BundleBytesSHA256,
		SourceID:          v.SourceID,
		VariantID:         v.ID,
		Events:            v.Events,
		AtFrame:           framePtr(0),
		FrameCount:        manifest.FrameCount,
		FPS:               fps,
		ViewportW:         v.Viewport.Width,
		ViewportH:         v.Viewport.Height,
	}
	// The variant's tenant bindings ride along: a preview that ignored them
	// would photograph a component missing its own images and fonts.
	if len(v.Assets) > 0 {
		ref.Assets = append([]NodeAssetBinding(nil), v.Assets...)
	}
	if len(v.Fonts) > 0 {
		ref.Fonts = append([]NodeFontBinding(nil), v.Fonts...)
	}
	return &IR{
		SchemaVersion: IRSchemaVersion,
		Meta: Meta{
			FPS: fps, Width: int(v.Viewport.Width), Height: int(v.Viewport.Height),
			DurationSec: float64(manifest.FrameCount) / float64(fps),
		},
		Beats: previewBeats(v, manifest.FrameCount, fps),
		Elements: []Element{{
			ID: PreviewElementID, Type: ElementNode,
			X: 0, Y: 0, W: v.Viewport.Width, H: v.Viewport.Height, Z: 1,
			Node: ref,
		}},
	}, nil
}

// previewGoIR presents a go-ir variant: its own snapshot, verbatim — the
// template's layout IS the preview (ids, effects and all).
func (v *ComponentVariant) previewGoIR(ctx context.Context, store storagex.Store) (*IR, error) {
	snapshot, err := loadGoIRSnapshot(ctx, store, v)
	if err != nil {
		return nil, fmt.Errorf("component preview: variant %s IR snapshot unreadable: %w", v.VariantHash, err)
	}
	if msg, terr := goIRSnapshotTwinDisagrees(v, snapshot); terr {
		return nil, fmt.Errorf("component preview: %s", msg)
	}
	var ir IR
	if err := json.Unmarshal(snapshot, &ir); err != nil {
		return nil, fmt.Errorf("component preview: variant %s IR snapshot is not an IR document: %w", v.VariantHash, err)
	}
	if len(ir.Elements) == 0 {
		return nil, fmt.Errorf("component preview: variant %s IR snapshot carries no elements", v.VariantHash)
	}
	// The snapshot is template truth in the variant's own canvas; fall back
	// to the row when it omits its geometry.
	if ir.Meta.FPS <= 0 {
		ir.Meta.FPS = v.FPS
	}
	if ir.Meta.Width <= 0 || ir.Meta.Height <= 0 {
		ir.Meta.Width, ir.Meta.Height = int(v.Viewport.Width), int(v.Viewport.Height)
	}
	if ir.Meta.DurationSec <= 0 {
		ir.Meta.DurationSec = float64(DurationFrames(&ir, ir.Meta.FPS)) / float64(ir.Meta.FPS)
	}
	if ir.SchemaVersion == 0 {
		ir.SchemaVersion = IRSchemaVersion
	}
	return &ir, nil
}

// previewBeats is the preview's beat grid: the variant's own tempo when it
// compiled against one, the default otherwise.
func previewBeats(v *ComponentVariant, frameCount, fps int) *BeatGrid {
	bpm := float64(defaultPreviewBPM)
	if tempo := variantTempo(v); tempo != nil && tempo.BPM > 0 {
		bpm = tempo.BPM
	}
	barsPerSec := bpm / 4 / 60
	bars := int(math.Ceil(float64(frameCount)/float64(fps)*barsPerSec)) + 1
	if bars < 1 {
		bars = 1
	}
	return &BeatGrid{BPM: bpm, Bars: bars}
}

// ReviewProbeFrames picks the frames a review photographs: `count` frames
// spread over [0, duration) — first, last and evenly spaced between — deduped
// and sorted, so a clip shorter than the count still yields distinct,
// non-negative frames (delivery audit R-15: the old first/middle/last triple
// repeated itself and went negative on clips under a few frames).
func ReviewProbeFrames(duration, count int) []int {
	if duration <= 0 || count <= 0 {
		return nil
	}
	frames := make([]int, 0, count)
	seen := map[int]bool{}
	for i := 0; i < count; i++ {
		f := 0
		if count > 1 {
			f = int(math.Round(float64(i) * float64(duration-1) / float64(count-1)))
		}
		if f > duration-1 {
			f = duration - 1
		}
		if !seen[f] {
			seen[f] = true
			frames = append(frames, f)
		}
	}
	sort.Ints(frames)
	return frames
}

// SnapshotHTML projects one IR into the self-contained document the capture
// bridges photograph: assets inlined as data URIs (the page never touches
// the network — byte-identical to the render pipeline's projection) and node
// packages loaded from store. It is the ONE projection step of every
// snapshot lane (project previews, component evidence); an IR that carries
// an image src cannot be projected without a storage port.
func SnapshotHTML(ctx context.Context, store storagex.Store, ir *IR) ([]byte, error) {
	if store == nil {
		for i := range ir.Elements {
			if ir.Elements[i].Type == ElementImage && ir.Elements[i].Src != "" {
				return nil, fmt.Errorf("snapshot unavailable: storage not wired for asset inlining (element %s carries an image src)", ir.Elements[i].ID)
			}
		}
	}
	resolver := DataURIResolver{
		Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
			if store == nil {
				return nil, storagex.Object{}, fmt.Errorf("storage not wired")
			}
			return store.Open(ctx, key)
		},
	}
	projector := NewProjector(resolver)
	if store != nil {
		projector = projector.WithNodes(&NodePackageLoader{Store: store})
	}
	html, err := projector.HTML(ctx, ir, "")
	if err != nil {
		return nil, fmt.Errorf("project: %w", err)
	}
	return html, nil
}
