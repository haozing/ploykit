// Native go-ir compiler tests (delivery audit P1-02): the native lane lowers
// template.Get + template.Apply INSIDE the Go adapter — no Node CLI, no
// TOVIDEO_COMPILER_* env — and returns a canonical IR snapshot plus the
// .variant.json manifest. The loop test pins the full chain: native source →
// ComponentService.CreateVariant (real adapter) → published go-ir variant →
// SceneSpec component instance → LowerScene restores native elements that
// equal a direct template.Apply element-by-element.
package tovideo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
	"myproduct/internal/video/app/template"
)

// nativeCoverInputs mirrors the component-library native/ shape
// ({kind:"native",templateKey,card,fps} — tovideo/component-library/native/cover.json).
func nativeCoverInputs(templateKey string) json.RawMessage {
	raw, err := json.Marshal(map[string]any{
		"kind":        "native",
		"templateKey": templateKey,
		"card": map[string]any{
			"role":  templateKey,
			"title": "春天来了",
			"body":  "副标题说明文字",
		},
		"fps": 30,
	})
	if err != nil {
		panic(err)
	}
	return raw
}

// nativeSource is the §22.1 fixture shape switched to a real native card.
func nativeSource(templateKey string) videoapp.ComponentSource {
	return videoapp.ComponentSource{
		WorkspaceID:   "ws-components",
		DefinitionRef: templateKey + "@1",
		Kind:          videoapp.ComponentNative,
		Inputs:        nativeCoverInputs(templateKey),
		Context: videoapp.SourceContext{
			AlgorithmSetVersion: "as-2026-12",
			Seed:                7,
		},
	}
}

// nativeStyle carries the native theme key in Style.Name (Task 9: explicit
// mapping, never guessed — the same channel the builtin layouts read).
func nativeStyle() videoapp.StyleProfile {
	return videoapp.StyleProfile{Name: "midnight", Version: "1"}
}

// nativeCoverCard is the SAME card the inputs carry — the parity assertion
// compares the lowered IR against a direct template.Apply of it.
func nativeCoverCard() template.Card {
	return template.Card{Role: "cover", Title: "春天来了", Body: "副标题说明文字"}
}

// fakeLoopRepo is the SourceRepository double for the loop test (the app
// package's fake is not importable from here; the semantics mirror it:
// content-addressed upserts, first row wins, guarded draft→published).
type fakeLoopRepo struct {
	sources  map[string]*videoapp.ComponentSource  // key: ws|sourceHash
	variants map[string]*videoapp.ComponentVariant // key: ws|variantHash
}

func newFakeLoopRepo() *fakeLoopRepo {
	return &fakeLoopRepo{
		sources:  map[string]*videoapp.ComponentSource{},
		variants: map[string]*videoapp.ComponentVariant{},
	}
}

func (r *fakeLoopRepo) PutSource(_ context.Context, s *videoapp.ComponentSource) error {
	if s.SourceHash == "" {
		if err := s.ComputeSourceHash(); err != nil {
			return err
		}
	}
	key := s.WorkspaceID + "|" + s.SourceHash
	if existing, ok := r.sources[key]; ok {
		s.ID = existing.ID
		return nil
	}
	if s.ID == "" {
		s.ID = "src-" + s.SourceHash[:12]
	}
	stored := *s
	r.sources[key] = &stored
	return nil
}

func (r *fakeLoopRepo) Source(_ context.Context, wsID, hash string) (*videoapp.ComponentSource, error) {
	if s, ok := r.sources[wsID+"|"+hash]; ok {
		out := *s
		return &out, nil
	}
	return nil, videoapp.ErrNotFound
}

func (r *fakeLoopRepo) PutVariant(_ context.Context, v *videoapp.ComponentVariant) error {
	key := v.WorkspaceID + "|" + v.VariantHash
	if existing, ok := r.variants[key]; ok {
		v.ID = existing.ID
		v.Status = existing.Status
		return nil
	}
	if v.ID == "" {
		v.ID = "var-" + v.VariantHash[:12]
	}
	stored := *v
	r.variants[key] = &stored
	return nil
}

func (r *fakeLoopRepo) ReviewAndPublish(_ context.Context, wsID, variantHash string,
	status string, review json.RawMessage, overrideReason string) (*videoapp.ComponentVariant, error) {
	stored, ok := r.variants[wsID+"|"+variantHash]
	if !ok {
		return nil, videoapp.ErrNotFound
	}
	switch status {
	case videoapp.VariantStatusDraft:
		if len(review) > 0 && stored.Status == videoapp.VariantStatusDraft {
			stored.Review = append(json.RawMessage(nil), review...) // the draft refresh lane
		}
		out := *stored
		return &out, nil
	case videoapp.VariantStatusPublished, videoapp.VariantStatusRejected:
	default:
		return nil, errors.New("fakeLoopRepo: unknown review status " + status)
	}
	if stored.Status == videoapp.VariantStatusDraft {
		stored.Status = status
		stored.Review = review
		stored.ReviewOverrideReason = overrideReason
	} else if stored.Status != status {
		return nil, errors.New("fakeLoopRepo: variant already " + stored.Status)
	}
	out := *stored
	return &out, nil
}

func (r *fakeLoopRepo) Variant(_ context.Context, wsID, id string) (*videoapp.ComponentVariant, error) {
	for key, v := range r.variants {
		if strings.HasPrefix(key, wsID+"|") && v.ID == id {
			out := *v
			return &out, nil
		}
	}
	return nil, videoapp.ErrNotFound
}

func (r *fakeLoopRepo) VariantByHash(_ context.Context, wsID, hash string) (*videoapp.ComponentVariant, error) {
	if v, ok := r.variants[wsID+"|"+hash]; ok {
		out := *v
		return &out, nil
	}
	return nil, videoapp.ErrNotFound
}

// TestNativeCompileProducesGoIRSnapshot: the native lane works with ZERO
// config (no TOVIDEO_COMPILER_*, no store) and never launches any process —
// template.Apply inside the Go adapter IS the compiler.
func TestNativeCompileProducesGoIRSnapshot(t *testing.T) {
	c := NewCompiler(nil, Config{}) // nothing configured — the native lane needs no env
	compiled, err := c.Compile(context.Background(), nativeSource("cover"), nativeStyle(),
		videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	if err != nil {
		t.Fatalf("native compile: %v", err)
	}
	if compiled.ArtifactKind != videoapp.ArtifactKindGoIR {
		t.Fatalf("artifact kind = %q, want go-ir", compiled.ArtifactKind)
	}
	if len(compiled.IRSnapshot) == 0 {
		t.Fatal("the go-ir lane must return a canonical IR snapshot")
	}
	var doc videoapp.IR
	if err := json.Unmarshal(compiled.IRSnapshot, &doc); err != nil {
		t.Fatalf("IR snapshot unreadable: %v", err)
	}
	if doc.Meta.Width != 1080 || doc.Meta.Height != 1920 || doc.Meta.FPS != 30 {
		t.Fatalf("snapshot meta = %+v, want 1080x1920@30", doc.Meta)
	}
	if len(doc.Elements) < 2 {
		t.Fatalf("a cover card lowers to bg+title+…, got %d elements", len(doc.Elements))
	}
	// Integrity: bundleHash = the snapshot's semantic (canonical JSON) hash,
	// bundleBytesSha256 = its raw-byte sha256 — the same twin the import
	// lane re-verifies for go-ir artifacts.
	semantic, err := videoapp.SemanticBundleHash(compiled.IRSnapshot)
	if err != nil {
		t.Fatalf("snapshot semantic hash: %v", err)
	}
	if compiled.BundleHash != semantic {
		t.Fatalf("bundleHash %s != canonical snapshot hash %s", compiled.BundleHash, semantic)
	}
	sum := sha256.Sum256(compiled.IRSnapshot)
	if compiled.BundleSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("bundleBytesSha256 %s is not the snapshot's raw sha256", compiled.BundleSHA256)
	}
	// Manifest: the .variant.json document names the artifact kind, identity
	// and the resolved native theme (the explicit style mapping).
	var manifest videoapp.ComponentVariantManifest
	if err := json.Unmarshal(compiled.ManifestBytes, &manifest); err != nil {
		t.Fatalf("variant manifest unreadable: %v", err)
	}
	if manifest.ArtifactKind != videoapp.ArtifactKindGoIR ||
		manifest.SourceHash != compiled.SourceHash || manifest.VariantHash != compiled.VariantHash ||
		manifest.BundleHash != compiled.BundleHash {
		t.Fatalf("manifest identity mismatch: %+v", manifest)
	}
	if manifest.Theme != "midnight" {
		t.Fatalf("manifest theme = %q, want the style.name mapping (midnight)", manifest.Theme)
	}
	irKey, manifestKey := videoapp.GoIRVariantKeys("ws-components", compiled.VariantHash)
	if compiled.ManifestBytes == nil || manifest.ManifestVersion != videoapp.ManifestVersionV1 {
		t.Fatalf("manifest must be a v1 document, got %s", compiled.ManifestBytes)
	}
	_ = irKey
	_ = manifestKey
}

// TestNativeCompileIsDeterministic: same source × style × viewport × fps
// compiles to byte-identical snapshot + identity (canonical JSON rule).
func TestNativeCompileIsDeterministic(t *testing.T) {
	c := NewCompiler(nil, Config{})
	a, err := c.Compile(context.Background(), nativeSource("quote"), nativeStyle(),
		videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	if err != nil {
		t.Fatalf("first compile: %v", err)
	}
	b, err := c.Compile(context.Background(), nativeSource("quote"), nativeStyle(),
		videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	if err != nil {
		t.Fatalf("second compile: %v", err)
	}
	if a.BundleHash != b.BundleHash || a.VariantHash != b.VariantHash {
		t.Fatalf("compile is not deterministic: %s vs %s", a.BundleHash, b.BundleHash)
	}
	if string(a.IRSnapshot) != string(b.IRSnapshot) {
		t.Fatal("snapshot bytes drifted between identical compiles")
	}
}

// TestNativeCompileClosesTheLoop: native source → CreateVariant (real
// adapter, published variant) → SceneSpec component instance → LowerScene —
// the restored native elements must equal a DIRECT template.Apply of the same
// card, element by element.
// stampReviewed marks every stored variant as published with a passing
// visual conclusion bound to evidence (the structural shape the embed gates
// read).
func stampReviewed(repo *fakeLoopRepo) {
	for _, row := range repo.variants {
		images := map[string]string{"contact-sheet": videoapp.ReviewEvidenceKey(row.WorkspaceID, videoapp.EvidenceKindVariant, row.VariantHash, "contact-sheet")}
		hashes := map[string]string{"contact-sheet": strings.Repeat("aa", 32)}
		digest := videoapp.EvidenceDigestOf(images, hashes)
		review, err := json.Marshal(videoapp.ReviewReport{
			SourceHash: row.SourceHash, VariantHash: row.VariantHash, Status: videoapp.ReviewPass,
			Checks:         []videoapp.ReviewCheck{{Code: "AUTOMATED_PASS", Status: videoapp.ReviewPass}},
			Images:         images,
			ImageHashes:    hashes,
			EvidenceDigest: digest,
			Visual:         &videoapp.VisualVerdict{Decision: videoapp.ReviewPass, Note: "fixture: reviewed", Reviewer: videoapp.VisualReviewerHuman, Actor: "u1", EvidenceDigest: digest},
		})
		if err != nil {
			panic("stampReviewed: " + err.Error())
		}
		row.Status = videoapp.VariantStatusPublished
		row.Review = review
	}
}

func TestNativeCompileClosesTheLoop(t *testing.T) {
	ctx := context.Background()
	store := newFakeCompilerStore()
	repo := newFakeLoopRepo()
	c := NewCompiler(store, Config{})
	svc := videoapp.NewComponentService(repo, c, store, nil)
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}

	src := nativeSource("cover")
	vp := videoapp.Viewport{Width: 1080, Height: 1920}
	variant, err := svc.CreateVariant(ctx, p, src, nativeStyle(), vp, 30)
	if err != nil {
		t.Fatalf("CreateVariant: %v", err)
	}
	if variant.ArtifactKind != videoapp.ArtifactKindGoIR {
		t.Fatalf("variant lane = %q, want go-ir", variant.ArtifactKind)
	}
	if variant.Status != videoapp.VariantStatusDraft {
		t.Fatalf("a clean native compile leaves the row draft — nobody has looked at it yet (delivery audit R-02), status = %q", variant.Status)
	}
	if len(variant.Review) == 0 {
		t.Fatal("the draft must carry its automated report")
	}
	// Storage truth: the IR snapshot + the .variant.json manifest land at the
	// GoIRVariantKeys shapes, the row carries the snapshot hash twin.
	irKey, manifestKey := videoapp.GoIRVariantKeys(src.WorkspaceID, variant.VariantHash)
	if variant.BundleKey != irKey || variant.ManifestKey != manifestKey {
		t.Fatalf("variant keys %s/%s disagree with the go-ir shapes %s/%s",
			variant.BundleKey, variant.ManifestKey, irKey, manifestKey)
	}
	if variant.BundleHash == "" || variant.BundleBytesSHA256 == "" {
		t.Fatal("the row must carry the snapshot hash twin (bundleHash + bytes sha)")
	}
	snap, ok := store.objects[irKey]
	if !ok {
		t.Fatalf("IR snapshot not stored at %s (stored: %v)", irKey, store.keys())
	}
	if _, ok := store.objects[manifestKey]; !ok {
		t.Fatalf(".variant.json manifest not stored at %s (stored: %v)", manifestKey, store.keys())
	}
	if string(snap) != string(variant.IRSnapshot) {
		t.Fatal("stored snapshot differs from the row's IRSnapshot")
	}
	// The sidecar names the row's FULL hash twin. It used to ship with an
	// empty bundleBytesSha256 — the raw sha was computed after the manifest
	// was built (delivery audit R-06); the publish lane's read-back
	// verification now refuses such a pair, and this pins the document
	// itself.
	var sidecar videoapp.ComponentVariantManifest
	if err := json.Unmarshal(store.objects[manifestKey], &sidecar); err != nil {
		t.Fatalf(".variant.json is not a ComponentVariantManifest: %v", err)
	}
	if sidecar.ArtifactKind != videoapp.ArtifactKindGoIR || sidecar.VariantHash != variant.VariantHash ||
		sidecar.BundleHash != variant.BundleHash || sidecar.BundleBytesSHA256 != variant.BundleBytesSHA256 ||
		sidecar.BundleBytesSHA256 == "" {
		t.Fatalf("sidecar %+v disagrees with the row's identity twin (%s / %s)",
			sidecar, variant.BundleHash, variant.BundleBytesSHA256)
	}
	if sidecar.Theme != "midnight" || sidecar.Viewport != vp || sidecar.FPS != 30 {
		t.Fatalf("sidecar must name the theme, viewport and fps the snapshot renders under: %+v", sidecar)
	}

	// Lowering embeds only a visually REVIEWED variant (delivery audit R-02).
	// This test is about the artifact loop, so the stored row is stamped as
	// reviewed in the fake repository (the real review lane is
	// ComponentService.SubmitVisualReview's, tested in the app package).
	stampReviewed(repo)

	// Lowering: the published go-ir variant embeds into a SceneSpec
	// ComponentInstance; LowerScene must restore the template's native
	// elements — geometry from the instance placement, windows from the
	// artifact.
	spec := videoapp.SceneSpec{
		SchemaVersion: videoapp.SceneSpecSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 3},
		Components: []videoapp.ComponentInstance{{
			ID: "hero", VariantID: variant.ID,
			X: 120, Y: 240, Z: 3,
		}},
	}
	ir, err := videoapp.LowerScene(ctx, spec, videoapp.NewElementRegistry(), videoapp.NewLayoutRegistry(),
		repo, src.WorkspaceID, store)
	if err != nil {
		t.Fatalf("LowerScene: %v", err)
	}
	if len(ir.Elements) == 0 {
		t.Fatal("lowering restored no elements from the go-ir variant")
	}
	for i := range ir.Elements {
		el := &ir.Elements[i]
		if el.Type == videoapp.ElementNode {
			t.Fatalf("element %s lowered as a NodeRef — go-ir variants must restore NATIVE elements", el.ID)
		}
	}

	// Parity: direct template.Apply of the SAME card under the SAME theme.
	// Restoration namespaces every element id under the instance id
	// ("hero_" + template id) so two embeds of one template never collide;
	// geometry/windows/content must still be byte-for-byte the template's.
	tpl, _ := template.Get("cover")
	th, _ := template.GetTheme("midnight")
	want, err := template.Apply(tpl, th, nativeCoverCard(), 1, 1, [2]int{0, 89})
	if err != nil {
		t.Fatalf("direct template.Apply: %v", err)
	}
	if len(want) != len(ir.Elements) {
		t.Fatalf("element count %d != direct Apply's %d", len(ir.Elements), len(want))
	}
	for i := range want {
		got := ir.Elements[i]
		exp := want[i]
		if got.ID != "hero_"+exp.ID || got.Type != exp.Type || got.Role != exp.Role {
			t.Fatalf("element[%d] identity = %s/%s/%s, want %s/%s/%s",
				i, got.ID, got.Type, got.Role, "hero_"+exp.ID, exp.Type, exp.Role)
		}
		// Placement re-anchor: the instance translate (+120,+240) and z-base
		// (+3) ride on top of the template geometry.
		if got.X != exp.X+120 || got.Y != exp.Y+240 || got.W != exp.W || got.H != exp.H || got.Z != exp.Z+3 {
			t.Fatalf("element %s geometry = %v/%v/%v/%v/%d, want %v/%v/%v/%v/%d",
				exp.ID, got.X, got.Y, got.W, got.H, got.Z, exp.X+120, exp.Y+240, exp.W, exp.H, exp.Z+3)
		}
		if got.Text != exp.Text || got.Color != exp.Color || got.FontSize != exp.FontSize {
			t.Fatalf("element %s content drifted: %+v vs %+v", exp.ID, got, exp)
		}
		if got.StartFrame == nil || got.EndFrame == nil ||
			*got.StartFrame != *exp.StartFrame || *got.EndFrame != *exp.EndFrame {
			t.Fatalf("element %s window drifted: %d/%d vs %d/%d",
				exp.ID, *got.StartFrame, *got.EndFrame, *exp.StartFrame, *exp.EndFrame)
		}
	}
}

// TestNativeCompileRefusesDefinitionTemplateMismatch (delivery audit R-07):
// the catalog identity (definitionRef) must name the template the inputs
// render — a source that says quote@1 but carries a cover card is refused,
// never compiled as one component while the catalog advertises another.
func TestNativeCompileRefusesDefinitionTemplateMismatch(t *testing.T) {
	store := newFakeCompilerStore()
	vp := videoapp.Viewport{Width: 1080, Height: 1920}

	mismatch := nativeSource("cover")
	mismatch.DefinitionRef = "quote@1"
	_, err := NewCompiler(store, Config{}).Compile(context.Background(), mismatch, nativeStyle(), vp, 30)
	if err == nil || !strings.Contains(err.Error(), "must agree") {
		t.Fatalf("a definitionRef that names another template must be refused, got %v", err)
	}

	malformed := nativeSource("cover")
	malformed.DefinitionRef = "cover"
	_, err = NewCompiler(store, Config{}).Compile(context.Background(), malformed, nativeStyle(), vp, 30)
	if err == nil || !strings.Contains(err.Error(), "<templateKey>@<version>") {
		t.Fatalf("a definitionRef without a version must be refused, got %v", err)
	}

	// Landscape is the template's swapped canvas (delivery audit r3, T3-06):
	// the compile reflows instead of refusing. A viewport that is neither the
	// template canvas nor its swap stays an explicit refusal.
	if _, err = NewCompiler(store, Config{}).Compile(context.Background(), nativeSource("cover"), nativeStyle(),
		videoapp.Viewport{Width: 1920, Height: 1080}, 30); err != nil {
		t.Fatalf("a landscape native compile must reflow, got %v", err)
	}
	_, err = NewCompiler(store, Config{}).Compile(context.Background(), nativeSource("cover"), nativeStyle(),
		videoapp.Viewport{Width: 1080, Height: 1080}, 30)
	if err == nil || !strings.Contains(err.Error(), "neither the template") {
		t.Fatalf("a square native compile must be refused explicitly, got %v", err)
	}
}
