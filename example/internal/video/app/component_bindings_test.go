package videoapp

// Delivery-audit 2026-12-04 P1-03 test suite (§9.2 资产清单): asset/font
// bindings must flow through the whole variant lifecycle — compile → variant
// row (1014) → Replace rebind (verified) / zero-binding clear → SceneSpec
// lowering → import face. The DB-gated pieces (migration 1014 up/down/up,
// PGStore roundtrip) live in the components package (pg_store_bindings_test.go)
// and the app package's service_db lane; this file covers the pure-function
// and fake-store surface.
//
// Run filter: TestAsset|TestFont|TestReplace.*Binding|TestMigration1014.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
)

// --- fixtures ---------------------------------------------------------------

// bindingPNG is a minimal PNG-header byte payload (the sha gates only hash;
// no decoder runs in these paths).
var bindingPNG = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x01}

// bindingWOFF is the WOFF2 signature payload.
var bindingWOFF = []byte("wOF2fontbytes")

// bindingSHA is the sha256 hex helper for the fixtures.
func bindingSHA(data []byte) string { return nodeSHA256Hex(data) }

// variantWithBindings derives a published node-bundle variant of the fixture
// source carrying the given bindings (the P1-03 row shape).
func variantWithBindings(id string, assets []NodeAssetBinding, fonts []NodeFontBinding) ComponentVariant {
	v := publishedNodeVariant(id)
	v.Assets = assets
	v.Fonts = fonts
	// Tempo identity: the SceneSpec lowering gate requires the variant's
	// compiled Motion.Tempo to match the bound segment; the fixture carries
	// the standard 120BPM/4 seg so the bind check passes.
	v.Style.Motion.Tempo = &TempoSegment{ID: "seg-1", StartFrame: 0, BPM: 120, BeatsPerBar: 4}
	return v
}

// assetBindingA/B are two DISTINCT image bindings (different bytes, keys and
// hashes) — the swap test needs the old image provably unreferenced.
func assetBindingA() NodeAssetBinding {
	return NodeAssetBinding{AssetID: "bg", Key: "video/ws-components/nodes/bind-a/assets/bg.png", SHA256: bindingSHA(bindingPNG)}
}

func assetBindingB() NodeAssetBinding {
	other := append([]byte(nil), bindingPNG...)
	other = append(other, 0xFF) // different bytes → different sha
	return NodeAssetBinding{AssetID: "bg", Key: "video/ws-components/nodes/bind-b/assets/bg.png", SHA256: bindingSHA(other)}
}

func fontBindingBrand() NodeFontBinding {
	return NodeFontBinding{ArtifactFamily: "Brand Font", Key: "video/ws-components/nodes/bind-a/fonts/Brand_Font.woff2",
		Family: "Brand_Font", SHA256: bindingSHA(bindingWOFF)}
}

// --- §9.2: 不同图片/字体的替换（新绑定生效、旧图不再被引用） --------------------

// TestReplaceBindingSwapsToNewVariantBindings is the §9.2 headline: swapping
// a node element onto a variant with DIFFERENT asset/font bindings rebinds
// the NodeRef to the new lists — the old image is no longer referenced by the
// swapped element.
func TestReplaceBindingSwapsToNewVariantBindings(t *testing.T) {
	oldV := variantWithBindings("bindold", []NodeAssetBinding{assetBindingA()}, []NodeFontBinding{fontBindingBrand()})
	newV := variantWithBindings("bindnew", []NodeAssetBinding{assetBindingB()}, []NodeFontBinding{fontBindingBrand()})
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	svc, repo, store, _ := newComponentServiceWithVariants(pr, oldV, newV)
	storeVariants(repo, oldV, newV)
	store.putManifest(oldV.ManifestKey, oldV.WorkspaceID, oldV.BundleHash, 120, 30, oldV.Viewport, oldV.Events)
	store.putManifest(newV.ManifestKey, newV.WorkspaceID, newV.BundleHash, 90, 30, newV.Viewport, newV.Events)
	// The new variant's binding bytes must exist in storage and hash-match
	// (the verification gate reads them before the swap).
	other := append([]byte(nil), bindingPNG...)
	other = append(other, 0xFF)
	store.objects[assetBindingB().Key] = other
	store.objects[fontBindingBrand().Key] = append([]byte(nil), bindingWOFF...)
	owner := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}

	if _, err := svc.Replace(ctxBackground(), owner, "project", "hero", newV.ID, intp(4)); err != nil {
		t.Fatalf("replace: %v", err)
	}
	got := projectNodeRef(pr, "hero")
	if got == nil {
		t.Fatal("hero vanished")
	}
	if len(got.Assets) != 1 || got.Assets[0].Key != assetBindingB().Key {
		t.Fatalf("new asset binding must be active, got %+v", got.Assets)
	}
	if got.Assets[0].Key == assetBindingA().Key {
		t.Fatal("the OLD image key is still referenced after the swap")
	}
	if len(got.Fonts) != 1 || got.Fonts[0].ArtifactFamily != "Brand Font" || got.Fonts[0].Key != fontBindingBrand().Key {
		t.Fatalf("font binding must carry over to the same key, got %+v", got.Fonts)
	}
}

// TestReplaceBindingZeroBindingClears: a variant whose row carries ZERO
// bindings clears the NodeRef's lists — the incumbent's asset/font
// references must NOT survive a swap to a variant that names no external
// surface.
func TestReplaceBindingZeroBindingClears(t *testing.T) {
	oldV := variantWithBindings("bindzero-old", []NodeAssetBinding{assetBindingA()}, []NodeFontBinding{fontBindingBrand()})
	newV := variantWithBindings("bindzero-new", nil, nil) // zero-binding variant
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	svc, repo, store, _ := newComponentServiceWithVariants(pr, oldV, newV)
	storeVariants(repo, oldV, newV)
	store.putManifest(oldV.ManifestKey, oldV.WorkspaceID, oldV.BundleHash, 120, 30, oldV.Viewport, oldV.Events)
	store.putManifest(newV.ManifestKey, newV.WorkspaceID, newV.BundleHash, 90, 30, newV.Viewport, newV.Events)
	owner := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}

	if _, err := svc.Replace(ctxBackground(), owner, "project", "hero", newV.ID, intp(4)); err != nil {
		t.Fatalf("replace: %v", err)
	}
	got := projectNodeRef(pr, "hero")
	if len(got.Assets) != 0 || len(got.Fonts) != 0 {
		t.Fatalf("zero-binding variant must clear the NodeRef lists, got assets=%+v fonts=%+v", got.Assets, got.Fonts)
	}
}

// TestReplaceBindingRejectsSHAMismatch is the integrity gate: a variant row
// whose binding sha256 does not match the stored bytes must fail the swap
// with a structured error (and leave the project untouched).
func TestReplaceBindingRejectsSHAMismatch(t *testing.T) {
	bad := variantWithBindings("bindbad", []NodeAssetBinding{assetBindingA()}, nil)
	bad.Assets[0].SHA256 = strings.Repeat("ab", 32) // not the bytes' hash
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	svc, repo, store, _ := newComponentServiceWithVariants(pr, bad)
	storeVariants(repo, bad)
	store.putManifest(bad.ManifestKey, bad.WorkspaceID, bad.BundleHash, 90, 30, bad.Viewport, bad.Events)
	store.objects[assetBindingA().Key] = append([]byte(nil), bindingPNG...) // bytes exist but hash differs
	owner := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}

	_, err := svc.Replace(ctxBackground(), owner, "project", "hero", bad.ID, intp(4))
	if err == nil || !strings.Contains(err.Error(), "bindings fail verification") {
		t.Fatalf("sha mismatch must refuse the swap, got %v", err)
	}
	if pr.mutated != 0 || pr.version != 4 {
		t.Fatalf("refused swap must not touch the project (mutated=%d version=%d)", pr.mutated, pr.version)
	}
	if got := projectNodeRef(pr, "hero"); got.VariantID != "" {
		t.Fatalf("incumbent must keep its pre-replace shape, got %+v", got)
	}
}

// TestReplaceBindingRejectsMissingObject: the binding names a key that is
// not in storage — refuse (fail closed), same shape as the sha gate.
func TestReplaceBindingRejectsMissingObject(t *testing.T) {
	missing := variantWithBindings("bindmiss", []NodeAssetBinding{assetBindingA()}, nil)
	pr := &fakeMutatingProject{ir: fakeProjectIR(), version: 4}
	svc, repo, store, _ := newComponentServiceWithVariants(pr, missing)
	storeVariants(repo, missing)
	store.putManifest(missing.ManifestKey, missing.WorkspaceID, missing.BundleHash, 90, 30, missing.Viewport, missing.Events)
	// NOTE: store.objects has no entry for the binding key.
	owner := &webx.Principal{UserID: "u1", WorkspaceID: "ws-components"}

	_, err := svc.Replace(ctxBackground(), owner, "project", "hero", missing.ID, intp(4))
	if err == nil || !strings.Contains(err.Error(), "bindings fail verification") {
		t.Fatalf("missing binding object must refuse the swap, got %v", err)
	}
	if pr.mutated != 0 {
		t.Fatal("refused swap must not mutate")
	}
}

// --- §9.2: SceneSpec 新嵌入带绑定 ---------------------------------------------

// TestAssetBindingsFlowThroughSceneSpecLowering is the lowering face: a
// SceneSpec embed whose variant row carries bindings lowers to a NodeRef
// with the SAME bindings.
func TestAssetBindingsFlowThroughSceneSpecLowering(t *testing.T) {
	v := variantWithBindings("bindspec", []NodeAssetBinding{assetBindingA()}, []NodeFontBinding{fontBindingBrand()})
	repo := newFakeSourceRepo()
	store := &fakeManifestStore{objects: map[string][]byte{}}
	storeVariants(repo, v)
	store.putManifest(v.ManifestKey, v.WorkspaceID, v.BundleHash, 90, 30, v.Viewport, v.Events)

	spec := &SceneSpec{
		Meta:     Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 6},
		Script:   "绑定流转：单个组件实例嵌入。",
		Beats:    &TempoMap{Segments: []TempoSegment{{ID: "seg-1", StartFrame: 0, BPM: 120, BeatsPerBar: 4}}},
		Elements: []SceneElement{},
		Components: []ComponentInstance{{
			ID: "comp-1", VariantID: v.ID,
			X: 0, Y: 0, Z: 1,
			AtFrame: intp(0),
		}},
	}
	ir, err := lowerSceneDefault(ctxBackground(), *spec, repo, "ws-components", store)
	if err != nil {
		t.Fatalf("lower: %v", err)
	}
	if len(ir.Elements) != 1 || ir.Elements[0].Node == nil {
		t.Fatalf("want one lowered node element, got %+v", ir.Elements)
	}
	got := ir.Elements[0].Node
	if len(got.Assets) != 1 || got.Assets[0].Key != assetBindingA().Key || got.Assets[0].AssetID != "bg" {
		t.Fatalf("lowered NodeRef must carry the variant's asset bindings, got %+v", got.Assets)
	}
	if len(got.Fonts) != 1 || got.Fonts[0].ArtifactFamily != "Brand Font" {
		t.Fatalf("lowered NodeRef must carry the variant's font bindings, got %+v", got.Fonts)
	}
}

// TestAssetBindingsValidateOnVariantRow pins the row-boundary gates: a
// malformed binding (bad sha, foreign key, duplicate id) must fail
// ComponentVariant.Validate so a poisoned row never persists.
func TestAssetBindingsValidateOnVariantRow(t *testing.T) {
	mk := func() *ComponentVariant {
		v := variantWithBindings("bindval", []NodeAssetBinding{assetBindingA()}, []NodeFontBinding{fontBindingBrand()})
		return &v
	}
	cases := []struct {
		name   string
		mutate func(v *ComponentVariant)
		want   string
	}{
		{"bad sha", func(v *ComponentVariant) { v.Assets[0].SHA256 = "short" }, "sha256"},
		{"foreign key", func(v *ComponentVariant) { v.Assets[0].Key = "video/ws-other/nodes/x/assets/bg.png" }, "tenant"},
		{"dup asset id", func(v *ComponentVariant) {
			v.Assets = append(v.Assets, v.Assets[0])
		}, "more than once"},
		{"bad font sha", func(v *ComponentVariant) { v.Fonts[0].SHA256 = strings.Repeat("zz", 32) }, "sha256"},
		{"foreign font key", func(v *ComponentVariant) { v.Fonts[0].Key = "video/ws-other/fonts/x.woff2" }, "tenant"},
		{"empty family", func(v *ComponentVariant) { v.Fonts[0].Family = "" }, "family"},
	}
	for _, tc := range cases {
		v := mk()
		tc.mutate(v)
		err := v.Validate()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: want validation error containing %q, got %v", tc.name, tc.want, err)
		}
	}
	// The clean fixture validates.
	if err := mk().Validate(); err != nil {
		t.Fatalf("clean binding fixture must validate, got %v", err)
	}
}

// TestCompiledVariantBindingsReachVariantRow pins the CreateVariant face:
// the compile lane's bindings land on the persisted row (the fake compiler
// returns them; the row re-read from the repo carries them). Since R-01 the
// publish lane also reads the bound objects back before the row may leave
// draft — the fixture therefore lands them in the store.
func TestCompiledVariantBindingsReachVariantRow(t *testing.T) {
	repo := newFakeSourceRepo()
	src := nodeComponentSource()
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	identity := variantFor(src, style, vp, 30)
	compiled := compiledNodeFor(identity, 90, compiledNodeOptions{
		events: map[string]NodeEventWindow{"enter": {Start: 0, End: 12}},
		assets: []NodeAssetBinding{assetBindingA()},
		fonts:  []NodeFontBinding{fontBindingBrand()},
	})
	compiler := &fakeComponentCompiler{compiled: compiled}
	store := &fakeManifestStore{objects: map[string][]byte{}}
	store.putObject(assetBindingA().Key, bindingPNG)
	store.putObject(fontBindingBrand().Key, bindingWOFF)
	svc := newComponentService(repo, compiler, store, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}
	out, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	if err != nil {
		t.Fatalf("CreateVariant: %v", err)
	}
	if out.Status != VariantStatusDraft {
		t.Fatalf("a clean compile with verified bindings leaves a draft (nobody has looked at it), got %q", out.Status)
	}
	if len(out.Assets) != 1 || out.Assets[0].AssetID != "bg" {
		t.Fatalf("response must carry the compile bindings, got %+v", out.Assets)
	}
	stored, err := repo.VariantByHash(ctxBackground(), src.WorkspaceID, identity.VariantHash)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Assets) != 1 || len(stored.Fonts) != 1 {
		t.Fatalf("persisted row must carry the bindings, got assets=%d fonts=%d", len(stored.Assets), len(stored.Fonts))
	}
}

// TestCompiledVariantBindingsValidateBeforePersist: the compile lane cannot
// smuggle a malformed binding past CreateVariant — the service validates the
// binding shape against the tenant boundary before anything persists (no row
// AND no object).
func TestCompiledVariantBindingsValidateBeforePersist(t *testing.T) {
	repo := newFakeSourceRepo()
	src := nodeComponentSource()
	style := midnightStyle()
	vp := Viewport{Width: 1080, Height: 1920}
	identity := variantFor(src, style, vp, 30)
	foreign := assetBindingA()
	foreign.Key = "video/ws-other/nodes/x/assets/bg.png"
	compiled := compiledNodeFor(identity, 90, compiledNodeOptions{assets: []NodeAssetBinding{foreign}})
	compiler := &fakeComponentCompiler{compiled: compiled}
	store := &fakeManifestStore{objects: map[string][]byte{}}
	svc := newComponentService(repo, compiler, store, &recordingAuditor{})
	p := &webx.Principal{UserID: "u1", WorkspaceID: src.WorkspaceID}
	_, err := svc.CreateVariant(ctxBackground(), p, src, style, vp, 30)
	if err == nil || !strings.Contains(err.Error(), "tenant") {
		t.Fatalf("foreign binding key must refuse before persist, got %v", err)
	}
	if len(repo.variants) != 0 {
		t.Fatalf("no row may exist after the binding refusal, got %d", len(repo.variants))
	}
	if n := len(store.objects); n != 0 {
		t.Fatalf("no object may be written after the binding refusal, got %d", n)
	}
}

// TestImportCarriesBindingsToVariantRow pins the import face (b-import v2
// envelope): a package whose variant row declares bindings re-derives them
// under the fresh caller-scoped keys — the imported variant embeds without
// dangling sender-tenant refs.
func TestImportCarriesBindingsToVariantRow(t *testing.T) {
	repo := newFakeSourceRepo()
	store := &fakeManifestStore{objects: map[string][]byte{}}
	importer := NewComponentImporter(repo, store)
	in := validComponentBundle("ws-src")
	// Give the fixture variant a binding that names the package's inline
	// asset (the sender's key is ignored; the fresh key is derived).
	sum := sha256Hex([]byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`))
	in.Variants[0].Assets = []NodeAssetBinding{{
		AssetID: "a-1",
		Key:     "video/ws-src/imports/assets/" + sum + ".svg",
		SHA256:  sum,
	}}
	ctx := context.Background()
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}

	out, err := importer.ImportBundle(ctx, p, in)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(out.Variants) != 1 {
		t.Fatalf("want one variant, got %d", len(out.Variants))
	}
	v := out.Variants[0]
	if len(v.Assets) != 1 {
		t.Fatalf("imported variant must carry the rebound asset binding, got %+v", v.Assets)
	}
	binding := v.Assets[0]
	if binding.AssetID != "a-1" {
		t.Fatalf("binding must keep the artifact id, got %+v", binding)
	}
	if !strings.HasPrefix(binding.Key, "video/ws-b/imports/assets/") {
		t.Fatalf("binding key must be re-derived under the caller's tenant, got %s", binding.Key)
	}
	if binding.SHA256 != sum {
		t.Fatalf("binding sha must be content-truth, got %s", binding.SHA256)
	}
}

// TestImportRejectsBindingForMissingInlineAsset: a variant row that binds an
// asset the package does not carry inline is a dangling ref — fail closed.
func TestImportRejectsBindingForMissingInlineAsset(t *testing.T) {
	repo := newFakeSourceRepo()
	store := &fakeManifestStore{objects: map[string][]byte{}}
	importer := NewComponentImporter(repo, store)
	in := validComponentBundle("ws-src")
	in.Variants[0].Assets = []NodeAssetBinding{{
		AssetID: "ghost", Key: "video/ws-src/imports/assets/x.svg",
		SHA256: strings.Repeat("11", 32),
	}}
	ctx := context.Background()
	p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-b", Source: webx.SourceSession}
	_, err := importer.ImportBundle(ctx, p, in)
	if err == nil || !strings.Contains(err.Error(), "no inline bytes") {
		t.Fatalf("binding without inline bytes must refuse, got %v", err)
	}
}

// TestVariantBindingJSONStability pins the wire shape: omitempty on both
// lists keeps a zero-binding variant's JSON free of the fields (pre-1014
// consumers see no change), and a bound variant serializes the full contract.
func TestVariantBindingJSONStability(t *testing.T) {
	zero := variantWithBindings("bindjson0", nil, nil)
	raw, err := json.Marshal(zero)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"assets"`) || strings.Contains(string(raw), `"fonts"`) {
		t.Fatalf("zero-binding variant must omit the fields, got %s", raw)
	}
	bound := variantWithBindings("bindjson1", []NodeAssetBinding{assetBindingA()}, []NodeFontBinding{fontBindingBrand()})
	raw, err = json.Marshal(bound)
	if err != nil {
		t.Fatal(err)
	}
	var probe struct {
		Assets []NodeAssetBinding `json:"assets"`
		Fonts  []NodeFontBinding  `json:"fonts"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		t.Fatal(err)
	}
	if len(probe.Assets) != 1 || probe.Assets[0].AssetID != "bg" {
		t.Fatalf("bound variant must serialize its asset binding, got %s", raw)
	}
	if len(probe.Fonts) != 1 || probe.Fonts[0].ArtifactFamily != "Brand Font" {
		t.Fatalf("bound variant must serialize its font binding, got %s", raw)
	}
	// errors import kept: the suite's error probes flow through errors.As.
	var target error = ErrVariantNotFound
	if !errors.Is(target, ErrVariantNotFound) {
		t.Fatal("unreachable")
	}
}
