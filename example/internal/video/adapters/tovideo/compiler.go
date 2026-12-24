// Package tovideo adapts the author-time component compiler CLI
// (tovideo/node-compiler/scripts/compile-component.mts) to the video domain's
// ComponentCompiler port (remediation plan Task 5).
//
// Process shape: the Go adapter NEVER builds a shell string. It execs the
// fixed TOVIDEO_COMPILER_PATH with the fixed TOVIDEO_COMPILER_SCRIPT and the
// protocol argv, inside a temp dir the adapter owns:
//
//	<compilerPath> <compilerScript> --source <file> --style <file>
//	  --viewport <WxH> --fps <n> --asset-dir <dir> --out <dir>
//
// Success writes source.json / manifest.json / bundle.json / assets.json /
// review.json into --out; the adapter validates the double hash (sourceHash /
// variantHash recomputed on the Go side must match review.json), materializes
// the workspace assets named by the source into --asset-dir (per-asset cap
// 64MiB), and returns a CompiledVariant for ComponentService.CreateVariant to
// persist. Degradations:
//
//   - TOVIDEO_COMPILER_* unset → ErrUnavailable (503
//     E_COMPONENT_COMPILER_UNAVAILABLE): dynamic node/free-scene variant
//     creation is unavailable; prebuilt NodePackage import stays untouched.
//   - kind=native (go-ir lane) → NEVER a CLI and never unavailable: the
//     adapter lowers the template card itself (native.go, template.Apply —
//     the real IR generator) and returns the canonical snapshot + variant
//     manifest. Delivery audit P1-02 closed the former pending-lane refusal.
//
// Lifecycle: 5-minute compile budget; on cancellation the child process is
// killed (CommandContext) and the temp dir is always removed (best effort, so
// a failed compile never leaves residue).
package tovideo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

// ErrUnavailable is the structured degradation: the dynamic compiler is not
// configured (or its lane is not yet implemented). Callers surface it as 503
// E_COMPONENT_COMPILER_UNAVAILABLE; prebuilt NodePackage import is unaffected.
var ErrUnavailable = webx.NewError(503, "E_COMPONENT_COMPILER_UNAVAILABLE",
	"component compiler is not configured")

// compileTimeout is the author-time compile budget (plan Task 5: 5 minutes).
// Exemption rule awareness: the CLI runs OUTSIDE any request-timeout budget —
// this context deadline is the only floor and the only ceiling.
const compileTimeout = 5 * time.Minute

// MaxAssetBytes is the per-asset materialization cap (64MiB, plan Task 5) —
// one oversized asset refuses the compile before any temp file or CLI run.
const MaxAssetBytes = 64 << 20

// The CompiledVariant shape and the ComponentCompiler port live in the
// domain (videoapp, component_service.go — plan Task 5 Interfaces: the port
// is the domain's, adapters satisfy it). This file only implements it.

// Config is the fixed compiler wiring from the environment.
type Config struct {
	// Path is TOVIDEO_COMPILER_PATH (the executable, e.g. node or tsx).
	Path string
	// Script is TOVIDEO_COMPILER_SCRIPT (compile-component.mts absolute path).
	Script string
	// NOTE: no workspace segment here — the per-compile workspace comes from
	// the ComponentSource (its own tenant scope); the storage keys derive
	// from that workspace + the verified bundle hash (videoapp.NodeBundleKeys).
}

// launcher is the process seam (the capx.SetLauncherForTest precedent): the
// production implementation execs the CLI, tests inject fakes.
type launcher interface {
	// launch runs the CLI in dir with argv, returning its exit code. The
	// context deadline kills the process (production) or simulates the hang
	// (tests).
	launch(ctx context.Context, dir string, argv []string) int
}

// execLauncher is the production launcher: exec.CommandContext, argv only, no
// shell. Exit codes: 0 = ok; 2 = usage/identity refusal; 3 = capability
// refusal; anything else = compile failure. The structured stderr JSON is
// surfaced in the returned error's detail.
type execLauncher struct{}

func (execLauncher) launch(ctx context.Context, dir string, argv []string) int {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard // structured failure JSON lands in review.json; the
	// adapter's error carries the validated verdict, not raw stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		return 1
	}
	return 0
}

// Compiler is the tovideo CLI adapter of ComponentCompiler.
type Compiler struct {
	store    storagex.Store
	cfg      Config
	launcher launcher
}

// NewCompiler builds the adapter. store may be nil for kinds that need no
// assets; cfg zero values degrade every Compile to ErrUnavailable.
func NewCompiler(store storagex.Store, cfg Config) *Compiler {
	return &Compiler{store: store, cfg: cfg, launcher: execLauncher{}}
}

// cliReview is the subset of review.json the adapter validates.
type cliReview struct {
	ReviewVersion   string                              `json:"reviewVersion"`
	Status          string                              `json:"status"`
	SourceHash      string                              `json:"sourceHash"`
	VariantHash     string                              `json:"variantHash"`
	StyleHash       string                              `json:"styleHash"`
	NodeID          string                              `json:"nodeId"`
	BundleHash      string                              `json:"bundleHash"`
	BundleBytesSHA  string                              `json:"bundleBytesSha256"`
	ManifestKey     string                              `json:"manifestKey"`
	BundleKey       string                              `json:"bundleKey"`
	Events          map[string]videoapp.NodeEventWindow `json:"events"`
	Degraded        []string                            `json:"degraded"`
	ConsumerProfile string                              `json:"consumerProfile"`
	Failure         *cliFailure                         `json:"failure"`
	Reasons         []json.RawMessage                   `json:"reasons"`
}

type cliFailure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Compile runs the CLI protocol end to end for one variant identity. The
// go-ir lane (kind=native) never reaches the CLI: compileNative lowers the
// template card INSIDE this process (native.go) and returns the snapshot +
// variant manifest directly.
func (c *Compiler) Compile(ctx context.Context, source videoapp.ComponentSource,
	style videoapp.StyleProfile, viewport videoapp.Viewport, fps int) (*videoapp.CompiledVariant, error) {
	// The go-ir lane NEVER calls the Node CLI: native templates lower to a
	// canonical IR snapshot inside the Go host (delivery audit P1-02:
	// template.Apply is the real IR generator — the adapter imports the
	// template package, which app itself cannot). Zero env dependency, zero
	// processes.
	if source.Kind == videoapp.ComponentNative {
		return c.compileNativeVariant(ctx, source, style, viewport, fps)
	}
	// Structured degradation 1: nothing configured.
	if c.cfg.Path == "" || c.cfg.Script == "" {
		return nil, fmt.Errorf("%w (TOVIDEO_COMPILER_PATH / TOVIDEO_COMPILER_SCRIPT unset)", ErrUnavailable)
	}

	// Identity is computed HERE, on the Go side, before the CLI runs: the CLI
	// never gets to define identity, only to agree with it.
	derived, err := videoapp.DeriveVariant(source, style, viewport, fps)
	if err != nil {
		return nil, fmt.Errorf("tovideo adapter: derive variant identity: %w", err)
	}

	// Temp workspace: assets in/, protocol outputs in out/.
	tmpRoot, err := os.MkdirTemp("", "tovideo-compile-*")
	if err != nil {
		return nil, fmt.Errorf("tovideo adapter: temp dir: %w", err)
	}
	defer os.RemoveAll(tmpRoot) // cancellation/failure cleanup is unconditional
	assetDir := filepath.Join(tmpRoot, "assets")
	outDir := filepath.Join(tmpRoot, "out")
	if err := os.MkdirAll(assetDir, 0o700); err != nil {
		return nil, fmt.Errorf("tovideo adapter: asset dir: %w", err)
	}
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return nil, fmt.Errorf("tovideo adapter: out dir: %w", err)
	}

	receipt, err := c.prepareAssets(ctx, source, assetDir)
	if err != nil {
		return nil, err
	}
	sourcePath, stylePath, err := writeIdentityInputs(tmpRoot, source, style)
	if err != nil {
		return nil, err
	}

	argv := []string{
		c.cfg.Path, c.cfg.Script,
		"--source", sourcePath,
		"--style", stylePath,
		"--viewport", fmt.Sprintf("%dx%d", int(viewport.Width), int(viewport.Height)),
		"--fps", fmt.Sprintf("%d", fps),
		"--asset-dir", assetDir,
		"--out", outDir,
	}
	compileCtx, cancel := context.WithTimeout(ctx, compileTimeout)
	defer cancel()
	if code := c.launcher.launch(compileCtx, tmpRoot, argv); code != 0 {
		verdict := readVerdict(outDir)
		if verdict != "" {
			return nil, fmt.Errorf("%w: compile-component exited %d: %s", ErrUnavailable, code, verdict)
		}
		return nil, fmt.Errorf("%w: compile-component exited %d without a review verdict", ErrUnavailable, code)
	}

	return c.collectOutputs(ctx, outDir, assetDir, receipt, derived)
}

// compileNativeVariant is the go-ir lane's Compile body (native.go holds the
// lowering itself): derive the identity on the Go side, lower the template
// card to a canonical IR snapshot, hash it (bundleHash = semantic canonical
// JSON hash, BundleSHA256 = raw bytes) and return the pair the service
// persists at the GoIRVariantKeys shapes.
func (c *Compiler) compileNativeVariant(ctx context.Context, source videoapp.ComponentSource,
	style videoapp.StyleProfile, viewport videoapp.Viewport, fps int) (*videoapp.CompiledVariant, error) {
	derived, err := videoapp.DeriveVariant(source, style, viewport, fps)
	if err != nil {
		return nil, fmt.Errorf("tovideo adapter: derive variant identity: %w", err)
	}
	snapshot, themeKey, err := compileNative(ctx, source, style, viewport, fps)
	if err != nil {
		return nil, err
	}
	semantic, err := videoapp.SemanticBundleHash(snapshot)
	if err != nil {
		return nil, fmt.Errorf("tovideo adapter: IR snapshot is not valid JSON: %w", err)
	}
	// The raw sha is an input of the sidecar (the hash twin a consumer
	// verifies the snapshot against) — it must exist BEFORE the manifest is
	// built. It used to be computed afterwards, so every native sidecar
	// shipped with an empty bundleBytesSha256 (delivery audit R-06; the
	// publish lane's read-back verification now refuses such a pair).
	rawSHA := nodeSHA256Adapter(snapshot)
	manifestBytes, err := nativeVariantManifest(derived, semantic, rawSHA, themeKey)
	if err != nil {
		return nil, err
	}
	return &videoapp.CompiledVariant{
		SourceHash:    derived.SourceHash,
		VariantHash:   derived.VariantHash,
		ArtifactKind:  derived.ArtifactKind,
		BundleHash:    semantic,
		BundleSHA256:  rawSHA,
		BundleBytes:   snapshot, // go-ir: the "bundle" IS the snapshot (import lane parity)
		ManifestBytes: manifestBytes,
		IRSnapshot:    snapshot,
		Events:        map[string]videoapp.NodeEventWindow{},
		Degraded:      []string{},
		Review:        nil, // Task 15's review lane fills the verdict at persist time
	}, nil
}

// prepareAssets materializes the assets named by the source's context into
// dir and writes the receipt the CLI reads (assets.json: id → file name).
// Every asset must live under the source's own workspace prefix (tenant
// boundary) and within MaxAssetBytes (one oversize asset refuses the compile
// before anything reaches disk). Returns the receipt so collectOutputs can
// trace the artifact's asset inventory back to the materialized bytes
// (delivery audit P1-03: the compiled variant carries tenant bindings, and
// those bytes come from this temp dir).
func (c *Compiler) prepareAssets(ctx context.Context, source videoapp.ComponentSource, dir string) (map[string]string, error) {
	var named map[string]any
	if len(source.Context.Assets) > 0 {
		if err := json.Unmarshal(source.Context.Assets, &named); err != nil {
			return nil, fmt.Errorf("tovideo adapter: context.assets: %w", err)
		}
	}
	receipt := map[string]string{}
	for assetID, ref := range named {
		key, ok := ref.(string)
		if !ok || key == "" {
			return nil, fmt.Errorf("tovideo adapter: asset %q must map to a storage key string", assetID)
		}
		if !strings.HasPrefix(key, "video/"+source.WorkspaceID+"/") {
			return nil, fmt.Errorf("tovideo adapter: asset %q key %s escapes workspace %s (tenant boundary)", assetID, key, source.WorkspaceID)
		}
		if c.store == nil {
			return nil, fmt.Errorf("tovideo adapter: source names asset %q but no storage is wired", assetID)
		}
		rc, obj, err := c.store.Open(ctx, key)
		if err != nil {
			return nil, fmt.Errorf("tovideo adapter: asset %q (%s): %w", assetID, key, err)
		}
		data, err := io.ReadAll(io.LimitReader(rc, MaxAssetBytes+1))
		closeErr := rc.Close()
		if err != nil {
			return nil, fmt.Errorf("tovideo adapter: asset %q: %w", assetID, err)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("tovideo adapter: asset %q close: %w", assetID, closeErr)
		}
		if len(data) > MaxAssetBytes {
			return nil, fmt.Errorf("tovideo adapter: asset %q (%d bytes) exceeds the %d-byte per-asset cap", assetID, len(data), MaxAssetBytes)
		}
		if obj.Size > MaxAssetBytes {
			return nil, fmt.Errorf("tovideo adapter: asset %q (%d bytes) exceeds the %d-byte per-asset cap", assetID, obj.Size, MaxAssetBytes)
		}
		// The materialized file name keeps the asset key's own base name plus
		// a short key-hash suffix: deterministic, traceable back to the key,
		// and collision-free across tenants whose assets share a base name.
		name := fmt.Sprintf("%s.%s.bin", assetBaseName(key), sha256Short([]byte(key)))
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			return nil, fmt.Errorf("tovideo adapter: asset %q write: %w", assetID, err)
		}
		receipt[assetID] = name
	}
	receiptBytes, err := json.Marshal(receipt)
	if err != nil {
		return nil, fmt.Errorf("tovideo adapter: asset receipt: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets.json"), receiptBytes, 0o600); err != nil {
		return nil, fmt.Errorf("tovideo adapter: asset receipt write: %w", err)
	}
	return receipt, nil
}

func writeIdentityInputs(dir string, source videoapp.ComponentSource, style videoapp.StyleProfile) (string, string, error) {
	sourceBytes, err := json.Marshal(map[string]any{
		"workspaceId":   source.WorkspaceID,
		"definitionRef": source.DefinitionRef,
		"kind":          string(source.Kind),
		"inputs":        json.RawMessage(orEmptyObject(source.Inputs)),
		"context": map[string]any{
			"algorithmSetVersion": source.Context.AlgorithmSetVersion,
			"seed":                source.Context.Seed,
			"assets":              json.RawMessage(orEmptyObject(source.Context.Assets)),
			"measurements":        json.RawMessage(orEmptyObject(source.Context.Measurements)),
		},
	})
	if err != nil {
		return "", "", fmt.Errorf("tovideo adapter: source document: %w", err)
	}
	styleBytes, err := json.Marshal(style)
	if err != nil {
		return "", "", fmt.Errorf("tovideo adapter: style document: %w", err)
	}
	sourcePath := filepath.Join(dir, "source.json")
	stylePath := filepath.Join(dir, "style.json")
	if err := os.WriteFile(sourcePath, sourceBytes, 0o600); err != nil {
		return "", "", fmt.Errorf("tovideo adapter: source write: %w", err)
	}
	if err := os.WriteFile(stylePath, styleBytes, 0o600); err != nil {
		return "", "", fmt.Errorf("tovideo adapter: style write: %w", err)
	}
	return sourcePath, stylePath, nil
}

// cliAssetInventory is the subset of the CLI's assets.json the adapter reads
// (compile-component.mts writes {assets: [{assetId, mimeType, hash}],
// fontFamilies: [...]} from the manifest's compiled inventory). hash is the
// provider's content hash in "sha256:<hex>" form (assets-local-svg), not the
// bare hex the bindings carry.
type cliAssetInventory struct {
	Assets []struct {
		AssetID  string `json:"assetId"`
		MIMEType string `json:"mimeType"`
		Hash     string `json:"hash"`
	} `json:"assets"`
	FontFamilies []string `json:"fontFamilies"`
}

// collectOutputs validates the CLI's five-file output against the Go-derived
// identity and builds the CompiledVariant. The double hash (sourceHash AND
// variantHash recomputed here) is the trust boundary: a CLI that disagrees
// with the identity formulas is refused, never persisted.
//
// P1-03: collectOutputs also parses assets.json and materializes the
// artifact's asset copies into tenant storage under
// video/<ws>/nodes/<bundleHash>/assets/<assetId>.<ext> (bytes from the
// receipt-traced temp dir), then generates the CompiledVariant's binding
// lists — the tenant truth Replace/SceneSpec lowering copy into NodeRefs.
func (c *Compiler) collectOutputs(ctx context.Context, outDir, assetDir string, receipt map[string]string, derived videoapp.ComponentVariant) (*videoapp.CompiledVariant, error) {
	reviewBytes, err := os.ReadFile(filepath.Join(outDir, "review.json"))
	if err != nil {
		return nil, fmt.Errorf("tovideo adapter: CLI produced no review.json: %w", err)
	}
	var review cliReview
	if err := json.Unmarshal(reviewBytes, &review); err != nil {
		return nil, fmt.Errorf("tovideo adapter: review.json: %w", err)
	}
	if review.Status == "" {
		// The success-shaped fixture writes "{}" as review.json: an EMPTY
		// status is not the structured "rejected" verdict the failure path
		// emits, so treat it as an unparseable verdict rather than a
		// rejection (a missing status can never mean "ok").
		return nil, fmt.Errorf("tovideo adapter: review.json carries no status verdict")
	}
	if review.Status != "ok" {
		detail := review.Status
		if review.Failure != nil {
			detail = fmt.Sprintf("%s: %s (%s)", review.Status, review.Failure.Code, review.Failure.Message)
		}
		return nil, fmt.Errorf("%w: CLI rejected the compile (%s)", ErrUnavailable, detail)
	}
	if review.SourceHash != derived.SourceHash {
		return nil, fmt.Errorf("tovideo adapter: CLI sourceHash %s disagrees with the Go identity %s (refusing: the source identity belongs to the Go side)", review.SourceHash, derived.SourceHash)
	}
	if review.VariantHash != derived.VariantHash {
		return nil, fmt.Errorf("tovideo adapter: CLI variantHash %s disagrees with the Go identity %s (refusing: variant identity belongs to the Go side)", review.VariantHash, derived.VariantHash)
	}

	bundleBytes, err := os.ReadFile(filepath.Join(outDir, "bundle.json"))
	if err != nil {
		return nil, fmt.Errorf("tovideo adapter: CLI produced no bundle.json: %w", err)
	}
	manifestBytes, err := os.ReadFile(filepath.Join(outDir, "manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("tovideo adapter: CLI produced no manifest.json: %w", err)
	}
	if len(bundleBytes) > maxNodeBundleBytesAdapter {
		return nil, fmt.Errorf("tovideo adapter: bundle %d bytes exceeds the %d-byte cap", len(bundleBytes), maxNodeBundleBytesAdapter)
	}
	// The bundle's semantic hash must match what the CLI reported: the Go
	// consumer recomputes it at ingest anyway, but refusing here keeps the
	// failure at the adapter (before any storage write).
	semantic, err := videoapp.SemanticBundleHash(bundleBytes)
	if err != nil {
		return nil, fmt.Errorf("tovideo adapter: bundle is not valid JSON: %w", err)
	}
	if review.BundleHash != "" && semantic != review.BundleHash {
		return nil, fmt.Errorf("tovideo adapter: bundle semantic hash %s disagrees with the CLI's %s", semantic, review.BundleHash)
	}
	bundleSHA := nodeSHA256Adapter(bundleBytes)
	if review.BundleBytesSHA != "" && bundleSHA != review.BundleBytesSHA {
		return nil, fmt.Errorf("tovideo adapter: bundle sha256 %s disagrees with the CLI's %s", bundleSHA, review.BundleBytesSHA)
	}

	// The storage keys come from the DERIVED identity + the verified bundle
	// hash (node-bundle lane: video/<ws>/nodes/<bundleHash>.{manifest,bundle}).
	manifestKey, bundleKey := videoapp.NodeBundleKeys(derived.WorkspaceID, semantic)
	if review.ManifestKey != "" && review.ManifestKey != manifestKey {
		return nil, fmt.Errorf("tovideo adapter: CLI manifestKey %s disagrees with %s", review.ManifestKey, manifestKey)
	}
	if review.BundleKey != "" && review.BundleKey != bundleKey {
		return nil, fmt.Errorf("tovideo adapter: CLI bundleKey %s disagrees with %s", review.BundleKey, bundleKey)
	}

	events := review.Events
	if events == nil {
		events = map[string]videoapp.NodeEventWindow{}
	}

	// P1-03: the compiled asset inventory becomes tenant bindings. The
	// inventory names what the ARTIFACT references; the receipt names what
	// was materialized for the compile. An artifact asset without a
	// materialized copy is a compile inconsistency (the provider could not
	// have produced a ready record without the file) — refuse, fail closed.
	assets, fonts, err := c.materializeBindings(ctx, outDir, assetDir, receipt, semantic, derived)
	if err != nil {
		return nil, err
	}
	return &videoapp.CompiledVariant{
		SourceHash:    derived.SourceHash,
		VariantHash:   derived.VariantHash,
		ArtifactKind:  derived.ArtifactKind,
		BundleHash:    semantic,
		BundleSHA256:  bundleSHA,
		BundleBytes:   bundleBytes,
		ManifestBytes: manifestBytes,
		Events:        events,
		Degraded:      review.Degraded,
		Assets:        assets,
		Fonts:         fonts,
		Review:        reviewBytes,
	}, nil
}

// materializeBindings turns the CLI's assets.json inventory into the
// variant's tenant binding lists (delivery audit P1-03):
//
//   - every inventory asset is traced through the prepareAssets receipt to
//     its materialized bytes, re-hashed locally (the recorded "sha256:<hex>"
//     must agree — a provider that substituted content cannot sneak bytes
//     into the tenant binding), then copied into tenant storage at
//     video/<ws>/nodes/<bundleHash>/assets/<assetId>.<ext> (content-stable,
//     replay-idempotent: the same compile writes the same keys);
//   - every inventory font family is matched against a materialized FONT
//     asset (font/woff2) the source named; a font whose bytes the compile
//     never received cannot be bound, so it is refused (fail closed — a
//     binding to bytes that do not exist would break every later render).
//
// The generated bindings satisfy the full NodeRef contract: video/-prefixed
// tenant keys, bare lowercase sha256 hex, unique ids/families.
func (c *Compiler) materializeBindings(ctx context.Context, outDir, assetDir string, receipt map[string]string,
	bundleHash string, derived videoapp.ComponentVariant) ([]videoapp.NodeAssetBinding, []videoapp.NodeFontBinding, error) {
	invBytes, err := os.ReadFile(filepath.Join(outDir, "assets.json"))
	if err != nil {
		return nil, nil, fmt.Errorf("tovideo adapter: CLI produced no assets.json: %w", err)
	}
	var inv cliAssetInventory
	if err := json.Unmarshal(invBytes, &inv); err != nil {
		return nil, nil, fmt.Errorf("tovideo adapter: assets.json: %w", err)
	}
	if c.store == nil && (len(inv.Assets) > 0 || len(inv.FontFamilies) > 0) {
		return nil, nil, fmt.Errorf("tovideo adapter: the artifact names %d asset(s) and %d font(s) but no storage is wired",
			len(inv.Assets), len(inv.FontFamilies))
	}

	assets := make([]videoapp.NodeAssetBinding, 0, len(inv.Assets))
	boundFamilies := map[string]bool{}
	for _, entry := range inv.Assets {
		fileName, ok := receipt[entry.AssetID]
		if !ok {
			return nil, nil, fmt.Errorf("tovideo adapter: artifact references asset %q but the compile received no bytes for it (receipt misses the id; fail closed)",
				entry.AssetID)
		}
		data, err := os.ReadFile(filepath.Join(assetDir, fileName))
		if err != nil {
			return nil, nil, fmt.Errorf("tovideo adapter: asset %q materialized copy: %w", entry.AssetID, err)
		}
		// Re-hash the bytes we hold, never the sender's field. The provider's
		// hash is "sha256:<hex>" over the same bytes (SVG: over the UTF-8
		// text; raster: over the raw bytes — identical to hashing the file
		// content this adapter wrote into the receipt).
		if got := nodeSHA256Adapter(data); "sha256:"+got != entry.Hash {
			return nil, nil, fmt.Errorf("tovideo adapter: asset %q bytes hash %s disagrees with the compile inventory %s",
				entry.AssetID, got, entry.Hash)
		}
		key := videoapp.VariantAssetKey(derived.WorkspaceID, bundleHash, entry.AssetID, extForMIME(entry.MIMEType))
		if _, err := c.store.Put(ctx, key, entry.MIMEType, bytes.NewReader(data)); err != nil {
			return nil, nil, fmt.Errorf("tovideo adapter: store asset %q: %w", entry.AssetID, err)
		}
		assets = append(assets, videoapp.NodeAssetBinding{
			AssetID: entry.AssetID, Key: key, SHA256: nodeSHA256Adapter(data),
		})
	}

	fonts := make([]videoapp.NodeFontBinding, 0, len(inv.FontFamilies))
	// The materialized FONT candidates: receipt ids whose source storage
	// object carries font/woff2. The id→family mapping is the convention the
	// authoring layer uses (asset id == artifact family). Families bound more
	// than once fail below (unique-binding contract).
	for _, family := range inv.FontFamilies {
		fileName, ok := receipt[family]
		if !ok {
			return nil, nil, fmt.Errorf("tovideo adapter: artifact references font family %q but the compile received no font bytes under that id (fail closed)",
				family)
		}
		data, err := os.ReadFile(filepath.Join(assetDir, fileName))
		if err != nil {
			return nil, nil, fmt.Errorf("tovideo adapter: font %q materialized copy: %w", family, err)
		}
		if len(data) < 4 || string(data[:4]) != "wOF2" {
			return nil, nil, fmt.Errorf("tovideo adapter: font %q materialized bytes are not font/woff2 (the consumer only emits woff2 @font-face)",
				family)
		}
		if boundFamilies[family] {
			return nil, nil, fmt.Errorf("tovideo adapter: font family %q is bound more than once", family)
		}
		boundFamilies[family] = true
		key := videoapp.VariantFontKey(derived.WorkspaceID, bundleHash, family)
		if _, err := c.store.Put(ctx, key, "font/woff2", bytes.NewReader(data)); err != nil {
			return nil, nil, fmt.Errorf("tovideo adapter: store font %q: %w", family, err)
		}
		fonts = append(fonts, videoapp.NodeFontBinding{
			ArtifactFamily: family,
			Key:            key,
			Family:         family,
			SHA256:         nodeSHA256Adapter(data),
		})
	}
	return assets, fonts, nil
}

// extForMIME maps a compiled asset's declared MIME type to its storage
// extension (unknown types fall back to .bin — same ladder as the import
// lane's assetExtFor, without the byte-sniffing: the CLI already validated
// the format from magic bytes).
func extForMIME(contentType string) string {
	switch contentType {
	case "image/png":
		return "png"
	case "image/jpeg":
		return "jpg"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	case "image/svg+xml":
		return "svg"
	case "audio/mpeg":
		return "mp3"
	case "audio/mp4":
		return "m4a"
	case "audio/wav", "audio/x-wav":
		return "wav"
	case "font/woff2":
		return "woff2"
	}
	return "bin"
}

// readVerdict extracts the CLI's failure verdict for the error message.
func readVerdict(outDir string) string {
	reviewBytes, err := os.ReadFile(filepath.Join(outDir, "review.json"))
	if err != nil {
		return ""
	}
	var review cliReview
	if err := json.Unmarshal(reviewBytes, &review); err != nil {
		return ""
	}
	if review.Failure != nil {
		return fmt.Sprintf("%s: %s", review.Failure.Code, review.Failure.Message)
	}
	return review.Status
}

func orEmptyObject(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`{}`)
	}
	return raw
}

// maxNodeBundleBytesAdapter mirrors videoapp's node bundle cap (16MiB): the
// adapter refuses a bigger CLI output before storage.
const maxNodeBundleBytesAdapter = 16 << 20

// assetBaseName extracts the last path segment of a storage key for the
// materialized file name (hex-encoded to stay filesystem-safe).
func assetBaseName(key string) string {
	base := key
	if idx := strings.LastIndexByte(key, '/'); idx >= 0 {
		base = key[idx+1:]
	}
	var safe strings.Builder
	for _, r := range base {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			safe.WriteRune(r)
		} else {
			safe.WriteByte('_')
		}
	}
	if safe.Len() == 0 {
		return "asset"
	}
	return safe.String()
}

func sha256Short(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:4])
}

// nodeSHA256Adapter is the lowercase hex sha256 of raw bytes (the byte-level
// integrity twin of the semantic bundle hash; videoapp keeps the equivalent
// helper private, so the adapter owns this tiny copy).
func nodeSHA256Adapter(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
