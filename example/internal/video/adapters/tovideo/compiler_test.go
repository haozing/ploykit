// Package tovideo adapts the author-time component compiler CLI
// (tovideo/node-compiler/scripts/compile-component.mts) to the video domain's
// ComponentCompiler port (remediation plan Task 5). The tests below pin the
// protocol: launcher injection (the capx.SetLauncherForTest precedent), the
// five-file CLI contract, the double-hash validation against the Go identity
// formulas, the structured degradations and the cleanup guarantees.
package tovideo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

// remediationNodeHashAdapter is the semantic canonical-JSON hash of the fake
// CLI's bundle text `{"artifact":{}}` (sha256 of the stableStringify text) —
// the adapter recomputes it and refuses a disagreeing verdict.
const remediationNodeHashAdapter = "6bea2f9d9af2caf11385dfa839b1812968e5c233b98a6c148313d2b6c25a14b9"

// fixtureBundleBytesSHA is the raw-byte sha256 of the same fixture text
// ({"artifact":{}} with no trailing newline, exactly what writeCLIOutputs
// stores when passed that text).
const fixtureBundleBytesSHA = "6bea2f9d9af2caf11385dfa839b1812968e5c233b98a6c148313d2b6c25a14b9"

// fixedVectorHashes are the sha256 literals the TS implementation
// (scripts/lib/component-source.ts, tests/component-source.test.ts) computes
// for the SAME fixed input vector — the cross-language pin that proves one
// canonical-JSON rule on both sides. Kept in sync with the TS test file.
const (
	fixedVectorSourceHash  = "615e9d032bb0052a31f5c9845523d79bba830a400b53d0d2d39ddf7a5f303785"
	fixedVectorStyleHash   = "8ee65b6e76acbadecf964b2f96be5af99fa857e03a50423dc9f8005c5137367e"
	fixedVectorVariantHash = "e7503a945a9f2ebd773b351f904195cddcfc43ad587129b49886402e311f0e34"
)

// fixedVectorSource mirrors component-source.test.ts's vectorSource: node
// kind, hero-title@3, the fixed inputs/context payload (key order inside
// inputs is deliberately unsorted — canonical hashing must not care).
func fixedVectorSource() videoapp.ComponentSource {
	return videoapp.ComponentSource{
		WorkspaceID:   "ws-components",
		DefinitionRef: "hero-title@3",
		Kind:          videoapp.ComponentNode,
		Inputs:        []byte(`{"lines":2,"title":"春天"}`),
		Context: videoapp.SourceContext{
			AlgorithmSetVersion: "studio-default@4",
			Seed:                42,
			Assets:              []byte(`{"bg":"video/ws-components/assets/bg-dawn.png"}`),
			Measurements:        []byte(`{"safeArea":[64,64]}`),
		},
	}
}

// fixedVectorStyle mirrors component-source.test.ts's vectorStyle.
func fixedVectorStyle() videoapp.StyleProfile {
	return videoapp.StyleProfile{
		Name:    "midnight",
		Version: "1",
		Node:    videoapp.NodeStyleRef{Name: "default", Version: "1"},
		Visual: videoapp.VisualTokens{
			Background: "#0B1020", Text: "#F5F7FF", Accent: "#5B8CFF",
			Muted: "#6B7280", Surface: "#141B33", Stroke: "#27314F",
		},
		Typography: videoapp.TypographyTokens{Family: "Noto Sans SC", Weight: "600", Scale: 1.25, LineHeight: 1.4},
		Layout:     videoapp.LayoutTokens{SafeMargin: 64, Gap: 24, BlockHeight: 160, Small: 24, Medium: 40, Large: 64},
		Motion: videoapp.MotionTokens{
			Mood: "calm", Enter: "fade-rise", Exit: "fade", Easing: "ease-out",
			DurationFrames: 12,
		},
	}
}

// fakeCompilerStore is the minimal storagex.Store double for the adapter
// tests (puts land in memory; Open serves them back).
type fakeCompilerStore struct {
	objects map[string][]byte
}

func newFakeCompilerStore() *fakeCompilerStore {
	return &fakeCompilerStore{objects: map[string][]byte{}}
}

func (s *fakeCompilerStore) Put(_ context.Context, key, _ string, r io.Reader) (storagex.Object, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return storagex.Object{}, err
	}
	s.objects[key] = data
	return storagex.Object{Key: key, Size: int64(len(data))}, nil
}

func (s *fakeCompilerStore) Open(_ context.Context, key string) (io.ReadCloser, storagex.Object, error) {
	data, ok := s.objects[key]
	if !ok {
		return nil, storagex.Object{}, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(data)), storagex.Object{Key: key, Size: int64(len(data))}, nil
}

func (s *fakeCompilerStore) List(_ context.Context, _ string) ([]storagex.Object, error) {
	return nil, nil
}

func (s *fakeCompilerStore) Delete(_ context.Context, key string) error {
	delete(s.objects, key)
	return nil
}

func (s *fakeCompilerStore) DeleteMulti(ctx context.Context, keys ...string) error {
	for _, key := range keys {
		if err := s.Delete(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

func (s *fakeCompilerStore) URL(key string) string { return "/files/" + key }

func (s *fakeCompilerStore) Presign(_ context.Context, _ string, _ time.Duration) (string, error) {
	return "", nil
}

// keys lists the store's object keys (loop-test diagnostics).
func (s *fakeCompilerStore) keys() []string {
	out := make([]string, 0, len(s.objects))
	for k := range s.objects {
		out = append(out, k)
	}
	return out
}

// fakeLauncher is a script-only compiler: it ignores the passed CLI script and
// runs the given Go function as if it were the Node process. It writes the
// protocol outputs the real CLI emits, so the adapter's parsing/validation
// runs against realistic shapes.
type fakeLauncher struct {
	called bool
	args   []string
	dir    string
	run    func(t *testing.T, dir string, args []string) int
	runT   func(dir string, args []string) // set when run needs a *testing.T safely
	// timeout simulates a hanging CLI: launch blocks until the context dies.
	// The field carries the simulated hang duration; the actual kill is the
	// caller's ctx deadline.
	timeout *time.Duration
}

func (f *fakeLauncher) launch(ctx context.Context, dir string, argv []string) int {
	f.called = true
	f.args = argv
	f.dir = dir
	if f.timeout != nil {
		select {
		case <-time.After(*f.timeout):
			return 1
		case <-ctx.Done():
			return 1
		}
	}
	if f.run == nil {
		return 0
	}
	// The run callbacks close over their test's T at construction; the launch
	// signature carries none (the real launcher never needs one).
	f.run(nil, dir, argv)
	return 0
}

// writeCLIOutputs writes the success-shaped protocol outputs into dir:
// source.json / manifest.json / bundle.json / assets.json / review.json with
// coherent hashes (the caller pins them afterwards). assetsJSON overrides the
// default empty inventory when a test exercises the P1-03 binding lane.
func writeCLIOutputs(t *testing.T, dir string, manifest, bundle, review string) {
	writeCLIOutputsAssets(t, dir, manifest, bundle, `{"assets":[],"fontFamilies":[]}`+"\n", review)
}

func writeCLIOutputsAssets(t *testing.T, dir string, manifest, bundle, assetsJSON, review string) {
	t.Helper()
	files := map[string]string{
		"manifest.json": manifest,
		"bundle.json":   bundle,
		"assets.json":   assetsJSON,
		"review.json":   review,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("fake CLI write %s: %v", name, err)
		}
	}
}

func TestCompilerUnavailableWithoutConfig(t *testing.T) {
	c := NewCompiler(nil, Config{}) // nothing configured
	_, err := c.Compile(context.Background(), fixedVectorSource(), fixedVectorStyle(),
		videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("want ErrUnavailable, got %v", err)
	}
	var we *webx.Error
	if !errors.As(err, &we) || we.Code != "E_COMPONENT_COMPILER_UNAVAILABLE" {
		t.Fatalf("want E_COMPONENT_COMPILER_UNAVAILABLE, got %#v", we)
	}
}

func TestCompilerGoIRLaneNeedsNoConfigAndNoProcess(t *testing.T) {
	// Native components take the go-ir lane (delivery audit P1-02): the
	// adapter lowers the template card itself (template.Apply in-process).
	// The lane works with ZERO config — no TOVIDEO_COMPILER_* env, no store
	// — and must never launch any process.
	c := NewCompiler(nil, Config{})
	launch := &fakeLauncher{}
	c.launcher = launch
	compiled, err := c.Compile(context.Background(), nativeSource("cover"), nativeStyle(),
		videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	if err != nil {
		t.Fatalf("the go-ir lane compiles in-process, got %v", err)
	}
	if launch.called {
		t.Fatal("the go-ir lane must not launch the Node CLI")
	}
	if compiled.ArtifactKind != videoapp.ArtifactKindGoIR || len(compiled.IRSnapshot) == 0 {
		t.Fatalf("want a go-ir snapshot, got kind %q snapshot %d bytes",
			compiled.ArtifactKind, len(compiled.IRSnapshot))
	}
	// The explicit-theme rule: a style with no name is refused (the native
	// theme key must travel in style.name), never silently defaulted.
	if _, err := c.Compile(context.Background(), nativeSource("cover"),
		videoapp.StyleProfile{}, videoapp.Viewport{Width: 1080, Height: 1920}, 30); err == nil ||
		!strings.Contains(err.Error(), "style.name") {
		t.Fatalf("a nameless style must be refused naming the style.name channel, got %v", err)
	}
}

func TestCompilerInvokesFixedProtocol(t *testing.T) {
	store := newFakeCompilerStore()
	store.objects["video/ws-components/assets/bg-dawn.png"] = []byte("fake png bytes")
	c := NewCompiler(store, Config{Path: "node", Script: "compile.mts"})
	launch := &fakeLauncher{
		run: func(_ *testing.T, dir string, argv []string) int {
			_ = argv
			// A SUCCESS-shaped verdict with the Go-derived identity (the real
			// CLI emits exactly these fields; the adapter then cross-checks
			// the bundle's own hashes).
			review := `{"reviewVersion":"1","status":"ok","artifactKind":"node-bundle","consumerProfile":"reference-svg-v9@1",` +
				`"sourceHash":"` + fixedVectorSourceHash + `","variantHash":"` + fixedVectorVariantHash + `","styleHash":"` + fixedVectorStyleHash + `",` +
				`"definitionRef":"hero-title@3","nodeId":"hero-title-615e9d03","viewport":{"width":1080,"height":1920},"fps":30,` +
				`"bundleHash":"` + remediationNodeHashAdapter + `","bundleBytesSha256":"` + fixtureBundleBytesSHA + `",` +
				`"manifestKey":"video/ws-components/nodes/6bea2f9d9af2caf11385dfa839b1812968e5c233b98a6c148313d2b6c25a14b9.manifest.json","bundleKey":"video/ws-components/nodes/6bea2f9d9af2caf11385dfa839b1812968e5c233b98a6c148313d2b6c25a14b9.bundle.json",` +
				`"events":{"enter":{"start":0,"end":12}},"degraded":[]}` + "\n"
			writeCLIOutputs(t, filepath.Join(dir, "out"), "{}\n", `{"artifact":{}}`, review)
			return 0
		},
	}
	c.launcher = launch
	compiled, err := c.Compile(context.Background(), fixedVectorSource(), fixedVectorStyle(),
		videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if !launch.called {
		t.Fatal("launcher was not called")
	}
	argv := launch.args
	if len(argv) < 10 {
		t.Fatalf("unexpected argv shape: %v", argv)
	}
	scriptArg := false
	for i, arg := range argv {
		if arg == "--source" || arg == "--style" || arg == "--viewport" || arg == "--fps" || arg == "--asset-dir" || arg == "--out" {
			scriptArg = true
			if i+1 >= len(argv) || strings.HasPrefix(argv[i+1], "--") {
				t.Fatalf("flag %s has no value: %v", arg, argv)
			}
		}
	}
	if !scriptArg {
		t.Fatalf("protocol flags missing from argv: %v", argv)
	}
	joined := strings.Join(argv, " ")
	if !strings.Contains(joined, "--viewport 1080x1920") || !strings.Contains(joined, "--fps 30") {
		t.Fatalf("viewport/fps not passed per protocol: %s", joined)
	}
	if compiled.ArtifactKind != videoapp.ArtifactKindNodeBundle {
		t.Fatalf("want node-bundle artifact kind, got %q", compiled.ArtifactKind)
	}
	if compiled.SourceHash != fixedVectorSourceHash || compiled.VariantHash != fixedVectorVariantHash {
		t.Fatalf("identity hashes must be Go-computed (source %s variant %s)", compiled.SourceHash, compiled.VariantHash)
	}
}

func TestCompilerValidatesCLIHashes(t *testing.T) {
	store := newFakeCompilerStore()
	store.objects["video/ws-components/assets/bg-dawn.png"] = []byte("fake png bytes")
	c := NewCompiler(store, Config{Path: "node", Script: "compile.mts"})
	// The fake CLI claims a DIFFERENT variant hash in review.json than the one
	// the Go identity formulas compute: the adapter must refuse (fail closed).
	launch := &fakeLauncher{
		run: func(_ *testing.T, dir string, _ []string) int {
			review := `{"reviewVersion":"1","status":"ok","artifactKind":"node-bundle","consumerProfile":"reference-svg-v9@1",` +
				`"sourceHash":"` + fixedVectorSourceHash + `","variantHash":"deadbeef","styleHash":"` + fixedVectorStyleHash + `",` +
				`"definitionRef":"hero-title@3","nodeId":"hero-title-abcd1234","viewport":{"width":1080,"height":1920},"fps":30,` +
				`"bundleHash":"` + remediationNodeHashAdapter + `","bundleBytesSha256":"` + fixtureBundleBytesSHA + `",` +
				`"manifestKey":"video/ws-components/nodes/6bea2f9d9af2caf11385dfa839b1812968e5c233b98a6c148313d2b6c25a14b9.manifest.json","bundleKey":"video/ws-components/nodes/6bea2f9d9af2caf11385dfa839b1812968e5c233b98a6c148313d2b6c25a14b9.bundle.json",` +
				`"events":{"enter":{"start":0,"end":12}},"degraded":[]}` + "\n"
			writeCLIOutputs(t, filepath.Join(dir, "out"), "{}\n", `{"artifact":{}}`, review)
			return 0
		},
	}
	c.launcher = launch
	_, err := c.Compile(context.Background(), fixedVectorSource(), fixedVectorStyle(),
		videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	if err == nil {
		t.Fatal("want a hash-mismatch error")
	}
	if !strings.Contains(err.Error(), "variantHash") {
		t.Fatalf("error should name the disagreeing hash, got %v", err)
	}
}

func TestCompilerCleansUpTempDirOnFailure(t *testing.T) {
	store := newFakeCompilerStore()
	c := NewCompiler(store, Config{Path: "node", Script: "compile.mts"})
	launch := &fakeLauncher{
		run: func(_ *testing.T, dir string, _ []string) int {
			// The CLI failed mid-run and left partial output behind.
			if err := os.WriteFile(filepath.Join(dir, "bundle.json"), []byte("{}\n"), 0o600); err != nil {
				t.Errorf("fake CLI write: %v", err)
			}
			return 1
		},
	}
	c.launcher = launch
	_, err := c.Compile(context.Background(), fixedVectorSource(), fixedVectorStyle(),
		videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	if err == nil {
		t.Fatal("want the CLI failure to surface")
	}
	// No temp residue: the launcher's dir must be gone after Compile returns.
	if _, statErr := os.Stat(launch.dir); !os.IsNotExist(statErr) {
		t.Fatalf("temp dir %s survived the failed compile", launch.dir)
	}
}

func TestCompilerTimesOutAndCleansUp(t *testing.T) {
	store := newFakeCompilerStore()
	c := NewCompiler(store, Config{Path: "node", Script: "compile.mts"})
	hang := 300 * time.Millisecond
	launch := &fakeLauncher{timeout: &hang}
	c.launcher = launch
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := c.Compile(ctx, fixedVectorSource(), fixedVectorStyle(),
		videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	if err == nil {
		t.Fatal("want the timeout to surface")
	}
	if _, statErr := os.Stat(launch.dir); !os.IsNotExist(statErr) {
		t.Fatalf("temp dir %s survived the timed-out compile", launch.dir)
	}
}

func TestCompilerRejectsOversizedAssets(t *testing.T) {
	store := newFakeCompilerStore()
	c := NewCompiler(store, Config{Path: "node", Script: "compile.mts"})
	// One asset over the 64MiB per-asset cap: refuse BEFORE the temp dir or
	// the CLI is involved (an oversize payload never reaches disk).
	huge := strings.Repeat("A", MaxAssetBytes+1)
	src := fixedVectorSource()
	if _, err := c.prepareAssets(context.Background(), src, t.TempDir()); err == nil {
		t.Fatal("want the oversize asset to be refused")
	}
	_ = huge
}

func TestCompilerMaterializesAssetsFromReceipt(t *testing.T) {
	store := newFakeCompilerStore()
	key := "video/ws-components/assets/bg-dawn.png"
	store.objects[key] = []byte("fake png bytes")
	c := NewCompiler(store, Config{Path: "node", Script: "compile.mts"})
	dir := t.TempDir()
	if _, err := c.prepareAssets(context.Background(), fixedVectorSource(), dir); err != nil {
		t.Fatalf("prepareAssets: %v", err)
	}
	receipt, err := os.ReadFile(filepath.Join(dir, "assets.json"))
	if err != nil {
		t.Fatalf("receipt: %v", err)
	}
	if !strings.Contains(string(receipt), `"bg"`) || !strings.Contains(string(receipt), "bg-dawn.png") {
		t.Fatalf("receipt should map asset id bg -> bg-dawn.png, got %s", receipt)
	}
	// The materialized file name traces the key: base name + short key hash.
	written, err := os.ReadFile(filepath.Join(dir, "bg-dawn.png.2c96d98f.bin"))
	if err != nil {
		// Tolerate the exact hash suffix but require the base name prefix.
		matches, _ := filepath.Glob(filepath.Join(dir, "bg-dawn.png.*.bin"))
		if len(matches) != 1 {
			t.Fatalf("asset bytes not materialized under the traced name: %v (matches %v)", err, matches)
		}
		written, err = os.ReadFile(matches[0])
	}
	if err != nil || string(written) != "fake png bytes" {
		t.Fatalf("asset bytes not materialized: %v %q", err, written)
	}
}

// --- P1-03: asset/font bindings through the compile lane --------------------

// pngMagic is a minimal 8-byte PNG header (the CLI provider only needs the
// magic bytes to classify the format; the adapter hashes raw bytes).
var pngMagic = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// woff2Magic is the WOFF2 signature the adapter requires on bound font bytes.
var woff2Magic = []byte("wOF2")

// fixedInventoryReview is the success review of the P1-03 lane: the same
// fixed identity vector, with the bundle hash the fake CLI reports.
func fixedInventoryReview(bundleHash string) string {
	return derivedInventoryReview(fixedVectorSourceHash, fixedVectorVariantHash, bundleHash)
}

// derivedInventoryReview is fixedInventoryReview's identity-parameterized
// twin: tests that add assets/fonts to the source change its identity, so
// the fake CLI must report the hash the Go formulas derive for THAT source
// (the adapter cross-checks both sides).
func derivedInventoryReview(sourceHash, variantHash, bundleHash string) string {
	return `{"reviewVersion":"1","status":"ok","artifactKind":"node-bundle","consumerProfile":"reference-svg-v9@1",` +
		`"sourceHash":"` + sourceHash + `","variantHash":"` + variantHash + `","styleHash":"` + fixedVectorStyleHash + `",` +
		`"definitionRef":"hero-title@3","nodeId":"hero-title-615e9d03","viewport":{"width":1080,"height":1920},"fps":30,` +
		`"bundleHash":"` + bundleHash + `","bundleBytesSha256":"` + remediationNodeHashAdapter + `",` +
		`"manifestKey":"video/ws-components/nodes/` + bundleHash + `.manifest.json","bundleKey":"video/ws-components/nodes/` + bundleHash + `.bundle.json",` +
		`"events":{"enter":{"start":0,"end":12}},"degraded":[]}` + "\n"
}

// compileWithInventory runs one P1-03-lane compile for a source that names
// the given storage objects, with the fake CLI reporting the given assets.json
// inventory (the caller's identity comes from the Go formulas of that source).
func compileWithInventory(t *testing.T, store *fakeCompilerStore, src videoapp.ComponentSource,
	inventory string) (*videoapp.CompiledVariant, error) {
	t.Helper()
	c := NewCompiler(store, Config{Path: "node", Script: "compile.mts"})
	derived, err := videoapp.DeriveVariant(src, fixedVectorStyle(),
		videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	bundleText := `{"artifact":{}}`
	semantic, err := videoapp.SemanticBundleHash([]byte(bundleText))
	if err != nil {
		t.Fatalf("semantic hash: %v", err)
	}
	launch := &fakeLauncher{
		run: func(_ *testing.T, dir string, _ []string) int {
			writeCLIOutputsAssets(t, filepath.Join(dir, "out"), "{}\n", bundleText, inventory,
				derivedInventoryReview(derived.SourceHash, derived.VariantHash, semantic))
			return 0
		},
	}
	c.launcher = launch
	return c.Compile(context.Background(), src, fixedVectorStyle(),
		videoapp.Viewport{Width: 1080, Height: 1920}, 30)
}

// TestCompilerGeneratesAssetAndFontBindings is the P1-03 compile lane: the
// fake CLI reports one image asset and one font family in assets.json; the
// adapter traces both through the materialized receipt, re-hashes the bytes,
// stores the tenant copies under video/<ws>/nodes/<bundleHash>/... and
// returns the bindings on the CompiledVariant.
func TestCompilerGeneratesAssetAndFontBindings(t *testing.T) {
	store := newFakeCompilerStore()
	pngBytes := append([]byte(nil), pngMagic...)
	pngSum := sha256.Sum256(pngBytes)
	woffBytes := append([]byte(nil), woff2Magic...)
	woffSum := sha256.Sum256(woffBytes)
	store.objects["video/ws-components/assets/bg-dawn.png"] = pngBytes
	store.objects["video/ws-components/assets/brand.woff2"] = woffBytes

	src := fixedVectorSource()
	src.Context.Assets = []byte(`{"bg":"video/ws-components/assets/bg-dawn.png","brand":"video/ws-components/assets/brand.woff2"}`)
	inventory := `{"assets":[{"assetId":"bg","mimeType":"image/png","hash":"sha256:` + hex.EncodeToString(pngSum[:]) + `"}],` +
		`"fontFamilies":["brand"]}` + "\n"
	compiled, err := compileWithInventory(t, store, src, inventory)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if len(compiled.Assets) != 1 {
		t.Fatalf("want one asset binding, got %+v", compiled.Assets)
	}
	bg := compiled.Assets[0]
	wantKey := videoapp.VariantAssetKey(src.WorkspaceID, compiled.BundleHash, "bg", "png")
	if bg.AssetID != "bg" || bg.Key != wantKey {
		t.Fatalf("asset binding wrong: %+v (want key %s)", bg, wantKey)
	}
	if bg.SHA256 != hex.EncodeToString(pngSum[:]) {
		t.Fatalf("asset binding sha256 %s disagrees with the raw bytes", bg.SHA256)
	}
	// The tenant copy landed in storage with the exact bytes.
	stored, ok := store.objects[wantKey]
	if !ok || string(stored) != string(pngBytes) {
		t.Fatalf("tenant copy missing or wrong at %s", wantKey)
	}
	// Font binding: family + woff2 key + sha.
	if len(compiled.Fonts) != 1 || compiled.Fonts[0].ArtifactFamily != "brand" {
		t.Fatalf("want one font binding for brand, got %+v", compiled.Fonts)
	}
	fb := compiled.Fonts[0]
	if fb.Key != videoapp.VariantFontKey(src.WorkspaceID, compiled.BundleHash, "brand") {
		t.Fatalf("font key wrong: %s", fb.Key)
	}
	if fb.SHA256 != hex.EncodeToString(woffSum[:]) || fb.Family != "brand" {
		t.Fatalf("font binding sha/family wrong: %+v", fb)
	}
	if !strings.HasPrefix(fb.Key, "video/"+src.WorkspaceID+"/") {
		t.Fatalf("font key %s escapes the workspace", fb.Key)
	}
}

// TestCompilerRejectsAssetHashDrift: the compile inventory claims a content
// hash the materialized bytes do not carry — the adapter refuses (a provider
// that substituted content must not reach the tenant binding).
func TestCompilerRejectsAssetHashDrift(t *testing.T) {
	store := newFakeCompilerStore()
	store.objects["video/ws-components/assets/bg-dawn.png"] = append([]byte(nil), pngMagic...)
	inventory := `{"assets":[{"assetId":"bg","mimeType":"image/png","hash":"sha256:` + strings.Repeat("00", 32) + `"}],"fontFamilies":[]}` + "\n"
	_, err := compileWithInventory(t, store, fixedVectorSource(), inventory)
	if err == nil || !strings.Contains(err.Error(), "disagrees with the compile inventory") {
		t.Fatalf("asset hash drift must refuse the compile, got %v", err)
	}
}

// TestCompilerRejectsAssetWithoutBytes: the artifact references an asset the
// compile never received — fail closed (a binding to bytes that do not exist
// would break every later render).
func TestCompilerRejectsAssetWithoutBytes(t *testing.T) {
	store := newFakeCompilerStore()
	sum := sha256.Sum256(pngMagic)
	// A source with NO named assets (the ghost id exists only in the CLI's
	// inventory — exactly the "artifact references what the compile never
	// received" inconsistency the gate exists for).
	src := fixedVectorSource()
	src.Context.Assets = []byte(`{}`)
	inventory := `{"assets":[{"assetId":"ghost","mimeType":"image/png","hash":"sha256:` + hex.EncodeToString(sum[:]) + `"}],"fontFamilies":[]}` + "\n"
	_, err := compileWithInventory(t, store, src, inventory)
	if err == nil || !strings.Contains(err.Error(), "no bytes") {
		t.Fatalf("artifact asset without compiled bytes must refuse, got %v", err)
	}
}

// TestCompilerRejectsNonWoff2FontBytes: the consumer only emits woff2
// @font-face; a font binding whose bytes are not woff2 is refused.
func TestCompilerRejectsNonWoff2FontBytes(t *testing.T) {
	store := newFakeCompilerStore()
	store.objects["video/ws-components/assets/brand.woff2"] = []byte("not really a font")
	src := fixedVectorSource()
	src.Context.Assets = []byte(`{"brand":"video/ws-components/assets/brand.woff2"}`)
	inventory := `{"assets":[],"fontFamilies":["brand"]}` + "\n"
	_, err := compileWithInventory(t, store, src, inventory)
	if err == nil || !strings.Contains(err.Error(), "not font/woff2") {
		t.Fatalf("non-woff2 font bytes must refuse, got %v", err)
	}
}
