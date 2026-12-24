package videoapp

// Standalone component preview (delivery audit R-02): the author-time
// evidence is photographed from a document that presents the variant on its
// own. These tests pin the document builder for both artifact lanes and the
// projection every capture lane shares.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/require"
)

// TestPreviewIRNodeBundleFillsTheCanvas: a node-bundle variant previews as one
// node element filling a canvas sized to the variant's viewport, running the
// artifact's own frame count at its own frame rate, with the row's tenant
// bindings riding along.
func TestPreviewIRNodeBundleFillsTheCanvas(t *testing.T) {
	f := newPortraitFixture(t, compiledNodeOptions{events: map[string]NodeEventWindow{"enter": {Start: 0, End: 12}}})
	draft, err := f.create(t)
	require.NoError(t, err)

	ir, err := draft.PreviewIR(context.Background(), f.store)
	require.NoError(t, err)
	require.Len(t, ir.Elements, 1)
	el := ir.Elements[0]
	require.Equal(t, ElementNode, el.Type)
	require.Equal(t, PreviewElementID, el.ID)
	require.Equal(t, float64(1080), el.W)
	require.Equal(t, float64(1920), el.H)
	require.Equal(t, 0.0, el.X)
	require.Equal(t, 0.0, el.Y)
	node := el.Node
	require.NotNil(t, node)
	require.Equal(t, draft.ManifestKey, node.ManifestKey)
	require.Equal(t, draft.BundleKey, node.BundleKey)
	require.Equal(t, draft.BundleHash, node.BundleHash)
	require.Equal(t, draft.BundleBytesSHA256, node.BundleBytesSHA256)
	require.Equal(t, draft.ID, node.VariantID)
	require.Equal(t, 90, node.FrameCount, "frame count is the artifact manifest's truth")
	require.Equal(t, 30, node.FPS)
	require.Equal(t, NodeEventWindow{Start: 0, End: 12}, node.Events["enter"])
	require.Equal(t, 30, ir.Meta.FPS)
	require.Equal(t, 1080, ir.Meta.Width)
	require.Equal(t, 1920, ir.Meta.Height)
	require.InDelta(t, 3.0, ir.Meta.DurationSec, 1e-9)
	require.NotNil(t, ir.Beats)
}

// TestPreviewIRNodeBundleRefusesForgedEvents: the preview projects the same
// truth embedding reads — a row whose event snapshot disagrees with its
// manifest has no preview.
func TestPreviewIRNodeBundleRefusesForgedEvents(t *testing.T) {
	f := newPortraitFixture(t, compiledNodeOptions{})
	draft, err := f.create(t)
	require.NoError(t, err)
	forged := *draft
	forged.Events = map[string]NodeEventWindow{"private": {Start: 80, End: 88}}
	_, err = forged.PreviewIR(context.Background(), f.store)
	require.Error(t, err)
	require.Contains(t, err.Error(), "event snapshot disagrees")
}

// TestPreviewIRGoIRIsTheSnapshotVerbatim: a go-ir variant previews as its own
// snapshot — the template's layout IS the preview (ids, effects and all).
func TestPreviewIRGoIRIsTheSnapshotVerbatim(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	src := validComponentSource()
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	derived := variantFor(src, style, vp, 30)
	compiled := compiledGoIRFor(derived, goIRFixtureSnapshot)
	svc := NewComponentService(newFakeSourceRepo(), &fakeComponentCompiler{compiled: compiled}, store, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}
	draft, err := svc.CreateVariant(context.Background(), p, src, style, vp, 30)
	require.NoError(t, err)

	ir, err := draft.PreviewIR(context.Background(), store)
	require.NoError(t, err)
	var want IR
	require.NoError(t, json.Unmarshal(goIRFixtureSnapshot, &want))
	require.Equal(t, want.Meta, ir.Meta)
	require.Equal(t, want.Elements, ir.Elements)
	for i := range ir.Elements {
		require.NotEqual(t, ElementNode, ir.Elements[i].Type, "a go-ir preview restores native elements, never a NodeRef")
	}

	// A substituted snapshot (the twin disagrees) has no preview.
	tampered := *draft
	tampered.BundleHash = remediationNodeHash
	_, err = tampered.PreviewIR(context.Background(), store)
	require.Error(t, err)
	require.Contains(t, err.Error(), "disagrees with the row")
}

// TestPreviewIRRefusesUnknownLaneAndMissingIdentity: nothing to present.
func TestPreviewIRRefusesUnknownLaneAndMissingIdentity(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	unknown := &ComponentVariant{WorkspaceID: "ws", VariantHash: remediationNodeHash, ArtifactKind: "hologram"}
	_, err := unknown.PreviewIR(context.Background(), store)
	require.Error(t, err)
	noIdentity := &ComponentVariant{ArtifactKind: ArtifactKindNodeBundle}
	_, err = noIdentity.PreviewIR(context.Background(), store)
	require.Error(t, err)
	_, err = unknown.PreviewIR(context.Background(), nil)
	require.Error(t, err)
}

// TestSnapshotHTMLProjectsThePreview: the shared projection yields the
// self-contained document the capture bridges photograph — it carries the IR.
func TestSnapshotHTMLProjectsThePreview(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	src := validComponentSource()
	derived := variantFor(src, midnightStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	compiled := compiledGoIRFor(derived, goIRFixtureSnapshot)
	svc := NewComponentService(newFakeSourceRepo(), &fakeComponentCompiler{compiled: compiled}, store, &recordingAuditor{})
	draft, err := svc.CreateVariant(context.Background(), &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}, src, midnightStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	ir, err := draft.PreviewIR(context.Background(), store)
	require.NoError(t, err)

	html, err := SnapshotHTML(context.Background(), store, ir)
	require.NoError(t, err)
	doc := string(html)
	require.True(t, strings.Contains(doc, "<html"), "a document, not a fragment")
	require.True(t, strings.Contains(doc, "application/json"), "the IR rides in its data block")
	require.Contains(t, doc, "tpl_cover_01_bg", "the projected document carries the preview's elements")

	// An image-carrying IR cannot be projected without a storage port.
	withImage := *ir
	withImage.Elements = append([]Element(nil), ir.Elements...)
	withImage.Elements = append(withImage.Elements, Element{ID: "pic", Type: ElementImage, Src: "video/ws/assets/x.png"})
	_, err = SnapshotHTML(context.Background(), nil, &withImage)
	require.Error(t, err)
	require.Contains(t, err.Error(), "storage not wired")
}

// TestEvidenceOwnerAndDigest: the evidence key layout round-trips through its
// parser and the digest is deterministic and substitution-sensitive.
func TestEvidenceOwnerAndDigest(t *testing.T) {
	key := ReviewEvidenceKey("ws-a", EvidenceKindVariant, "hash-1", "contact-sheet")
	require.Equal(t, "video/ws-a/review/variants/hash-1/contact-sheet.png", key)
	ws, kind, id, ok := EvidenceOwner(key)
	require.True(t, ok)
	require.Equal(t, "ws-a", ws)
	require.Equal(t, EvidenceKindVariant, kind)
	require.Equal(t, "hash-1", id)

	for _, bad := range []string{
		"video/ws-a/renders/r/output.mp4",
		"video/ws-a/review/variants/hash-1",
		"video/ws-a/review/variants/hash-1/sheet.txt",
		"ws-a/review/variants/hash-1/sheet.png",
		"video//review/variants/hash-1/sheet.png",
		"video/ws-a/assets/sha.png",
	} {
		_, _, _, ok := EvidenceOwner(bad)
		require.False(t, ok, "%q must not parse as evidence", bad)
	}

	images := map[string]string{"b": "video/ws/review/variants/h/b.png", "a": "video/ws/review/variants/h/a.png"}
	hashes := map[string]string{"a": strings.Repeat("11", 32), "b": strings.Repeat("22", 32)}
	require.Equal(t, EvidenceDigestOf(images, hashes), EvidenceDigestOf(images, hashes), "deterministic")
	changed := map[string]string{"a": hashes["a"], "b": strings.Repeat("33", 32)}
	require.NotEqual(t, EvidenceDigestOf(images, hashes), EvidenceDigestOf(images, changed), "a substituted image changes the digest")
	rekeyed := map[string]string{"a": images["a"], "b": "video/ws/review/variants/h/c.png"}
	require.NotEqual(t, EvidenceDigestOf(images, hashes), EvidenceDigestOf(rekeyed, hashes), "a re-keyed image changes the digest")
}

// TestReviewAllowsPublish pins the structural gate on its own: each missing
// piece refuses, the complete report passes.
func TestReviewAllowsPublish(t *testing.T) {
	images := map[string]string{"contact-sheet": ReviewEvidenceKey("ws", EvidenceKindVariant, "h", "contact-sheet")}
	hashes := map[string]string{"contact-sheet": strings.Repeat("aa", 32)}
	digest := EvidenceDigestOf(images, hashes)
	pass := &VisualVerdict{Decision: ReviewPass, Note: "fine", EvidenceDigest: digest}
	base := ReviewReport{Status: ReviewPass, Checks: []ReviewCheck{{Code: "AUTOMATED_PASS", Status: ReviewPass}}, Images: images, ImageHashes: hashes, EvidenceDigest: digest, Visual: pass}
	require.NoError(t, ReviewAllowsPublish(mustMarshalReview(&base)))

	warn := base
	warn.Status = ReviewWarn
	require.NoError(t, ReviewAllowsPublish(mustMarshalReview(&warn)), "an automated warn is publishable (with a reason, checked by the service)")

	cases := map[string]func(r *ReviewReport){
		"automated fail": func(r *ReviewReport) { r.Status = ReviewFail },
		"no status":      func(r *ReviewReport) { r.Status = "" },
		"no images":      func(r *ReviewReport) { r.Images = nil },
		"nil image map":  func(r *ReviewReport) { r.Images = map[string]string{} },
		"no conclusion":  func(r *ReviewReport) { r.Visual = nil },
		"failing conclusion": func(r *ReviewReport) {
			r.Visual = &VisualVerdict{Decision: ReviewFail, Note: "x", EvidenceDigest: digest}
		},
		"warn is not a pass": func(r *ReviewReport) { r.Visual = &VisualVerdict{Decision: ReviewWarn, EvidenceDigest: digest} },
		"no digest":          func(r *ReviewReport) { r.EvidenceDigest = "" },
		"digest mismatch": func(r *ReviewReport) {
			r.Visual = &VisualVerdict{Decision: ReviewPass, EvidenceDigest: strings.Repeat("bb", 32)}
		},
		"conclusion unbound": func(r *ReviewReport) { r.Visual = &VisualVerdict{Decision: ReviewPass} },
	}
	for name, mutate := range cases {
		r := ReviewReport{Status: base.Status, Checks: base.Checks, Images: base.Images, ImageHashes: base.ImageHashes, EvidenceDigest: base.EvidenceDigest, Visual: base.Visual}
		mutate(&r)
		require.Error(t, ReviewAllowsPublish(mustMarshalReview(&r)), name)
	}
	require.Error(t, ReviewAllowsPublish(nil), "no report")
	require.Error(t, ReviewAllowsPublish(json.RawMessage(`{"status":`)), "undecodable report")
	require.False(t, ReviewHasVisual(nil))
	require.False(t, ReviewHasVisual(mustMarshalReview(&ReviewReport{Status: ReviewPass})))
	require.True(t, ReviewHasVisual(mustMarshalReview(&base)))
}
