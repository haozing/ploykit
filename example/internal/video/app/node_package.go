package videoapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/haozing/ploykit/platform/storagex"
)

const (
	maxNodeManifestBytes = 1 << 20
	maxNodeBundleBytes   = 16 << 20
	maxNodeAssetBytes    = 64 << 20
	maxNodeBundleDepth   = 16
)

// LoadedNodePackage is the verified, in-memory package handed to the
// projector. Nothing here is executed; the bundle is data only.
type LoadedNodePackage struct {
	Manifest    nodePackageManifestV9
	Bundle      nodeBundleV9
	BundleBytes []byte
	// Degraded lists capabilities the package requires and the host accepted
	// only through a documented fallback (today: "line-boil", rendered as the
	// static rough path). Empty when nothing was degraded. It is reported so
	// the fallback is a recorded decision, never a silent one.
	Degraded []string
}

// NodePackageLoader loads and validates one node package from a tenant
// workspace. All keys must live under video/<workspace>/; every byte read is
// hash-checked before it is decoded.
type NodePackageLoader struct {
	Store     storagex.Store
	Workspace string
}

func nodeSHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func workspaceOfKey(key string) (string, error) {
	if !strings.HasPrefix(key, "video/") {
		return "", fmt.Errorf("key %q must start with video/<workspace>/", key)
	}
	rest := strings.TrimPrefix(key, "video/")
	slash := strings.Index(rest, "/")
	if slash <= 0 {
		return "", fmt.Errorf("key %q has no workspace segment", key)
	}
	return rest[:slash], nil
}

func (l *NodePackageLoader) validateWorkspace(ref *NodeRef) (string, error) {
	workspace := l.Workspace
	if workspace == "" {
		// Fail closed: the expected workspace is a trust anchor supplied by
		// the caller, never derived from the untrusted ref being verified
		// (deriving it from the ref's own key turned the check into a
		// self-consistency test that accepted any tenant's bundle).
		return "", fmt.Errorf("node loader workspace is required")
	}
	if !strings.Contains(ref.BundleKey, "/nodes/") || !strings.Contains(ref.ManifestKey, "/nodes/") {
		return "", fmt.Errorf("node keys must live under video/<workspace>/nodes/")
	}
	keys := []string{ref.ManifestKey, ref.BundleKey}
	for _, binding := range ref.Assets {
		keys = append(keys, binding.Key)
	}
	for _, binding := range ref.Fonts {
		keys = append(keys, binding.Key)
	}
	for _, key := range keys {
		if !storagex.ValidKey(key) {
			return "", fmt.Errorf("unsafe storage key %q", key)
		}
		actual, err := workspaceOfKey(key)
		if err != nil {
			return "", err
		}
		if actual != workspace {
			return "", fmt.Errorf("cross-workspace key %q (want %q)", key, workspace)
		}
	}
	return workspace, nil
}

func (l *NodePackageLoader) readObject(ctx context.Context, key string, limit int) ([]byte, error) {
	if l.Store == nil {
		return nil, fmt.Errorf("node loader has no store")
	}
	reader, object, err := l.Store.Open(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", key, err)
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", key, err)
	}
	if len(data) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", key, limit)
	}
	if object.SHA256 != "" {
		expected := strings.TrimPrefix(object.SHA256, "sha256:")
		if !isHexSHA256(expected) || expected != nodeSHA256Hex(data) {
			return nil, fmt.Errorf("%s bytes do not match the store SHA-256", key)
		}
	}
	return data, nil
}

// LoadNodePackage adapts the loader to the projector's provider interface.
func (l *NodePackageLoader) LoadNodePackage(ctx context.Context, ref *NodeRef) (*LoadedNodePackage, error) {
	return l.Load(ctx, ref)
}

// loadManifestBytes strictly decodes manifest bytes and applies the
// field-level contract that does not depend on the NodeRef: versions, the
// content-addressed key shape and the background declaration. Shared by
// DescriptorFromManifest, Load and the upload ingest so all three reject the
// same way.
func loadManifestBytes(data []byte) (*nodePackageManifestV9, error) {
	var manifest nodePackageManifestV9
	if err := strictDecodeJSON(data, &manifest, "manifest"); err != nil {
		return nil, err
	}
	if manifest.ManifestVersion != "1" || manifest.ArtifactProtocol != "9" {
		return nil, fmt.Errorf("manifest version/protocol mismatch")
	}
	if !validNodeBackground(manifest.Background) {
		return nil, fmt.Errorf("manifest background must be %q or %q, got %q",
			NodeBackgroundPage, NodeBackgroundTransparent, manifest.Background)
	}
	if manifest.NodeID == "" {
		return nil, fmt.Errorf("manifest nodeId is required")
	}
	if !strings.HasSuffix(manifest.BundleKey, manifest.BundleHash+".bundle.json") ||
		!strings.HasSuffix(manifest.ManifestKey, manifest.BundleHash+".manifest.json") {
		return nil, fmt.Errorf("manifest keys must be content-addressed by bundleHash")
	}
	if manifest.FrameCount <= 0 {
		return nil, fmt.Errorf("manifest frameCount must be positive")
	}
	if manifest.FrameRate.Numerator <= 0 || manifest.FrameRate.Denominator != 1 {
		return nil, fmt.Errorf("manifest frameRate must be a positive integer over 1")
	}
	if manifest.Viewport.Width <= 0 || manifest.Viewport.Height <= 0 {
		return nil, fmt.Errorf("manifest viewport must be positive")
	}
	return &manifest, nil
}

// DescriptorFromManifest reads one manifest (strictly) and returns the NodeRef
// descriptor without timing anchors. The manifest's PUBLIC event windows ride
// along as the NodeRef's Events snapshot (Task 7) — Load has verified (and
// continues to verify, node_package.go compareNodeEvents) that manifest events
// equal the artifact boundary, so this snapshot is verified truth, and
// BeatMoment/NodeEventRef resolution reads it without reopening the bundle.
// Callers add atFrame/atBeat and bindings; Load then verifies the whole
// package.
func (l *NodePackageLoader) DescriptorFromManifest(ctx context.Context, manifestKey string) (*NodeRef, error) {
	data, err := l.readObject(ctx, manifestKey, maxNodeManifestBytes)
	if err != nil {
		return nil, err
	}
	manifest, err := loadManifestBytes(data)
	if err != nil {
		return nil, err
	}
	if manifest.ConsumerProfile != "reference-svg-v9@1" {
		return nil, fmt.Errorf("manifest version/profile/protocol mismatch")
	}
	return &NodeRef{
		ManifestKey:       manifest.ManifestKey,
		BundleKey:         manifest.BundleKey,
		BundleHash:        manifest.BundleHash,
		BundleBytesSHA256: manifest.BundleBytesSHA256,
		FrameCount:        manifest.FrameCount,
		FPS:               manifest.FrameRate.Numerator,
		ViewportW:         manifest.Viewport.Width,
		ViewportH:         manifest.Viewport.Height,
		Events:            nodeEventsFromManifest(manifest.Events),
	}, nil
}

// Load verifies the NodeRef descriptor, manifest, bundle bytes and recursive
// artifact invariants. A mismatch is always an error: no silent fallback.
func (l *NodePackageLoader) Load(ctx context.Context, ref *NodeRef) (*LoadedNodePackage, error) {
	if ref == nil {
		return nil, fmt.Errorf("nil node ref")
	}
	if !isHexSHA256(ref.BundleHash) || !isHexSHA256(ref.BundleBytesSHA256) {
		return nil, fmt.Errorf("node ref hashes must be 64-character lowercase sha256 hex strings")
	}
	if ref.FrameCount <= 0 || ref.FPS <= 0 || ref.ViewportW <= 0 || ref.ViewportH <= 0 {
		return nil, fmt.Errorf("node ref frameCount/FPS/viewport must be positive")
	}
	if ref.AtFrame != nil && ref.AtBeat != nil {
		return nil, fmt.Errorf("node ref atFrame and atBeat are mutually exclusive")
	}
	if ref.AtFrame == nil && ref.AtBeat == nil {
		return nil, fmt.Errorf("node ref requires exactly one of atFrame/atBeat")
	}
	if ref.AtFrame != nil && *ref.AtFrame < 0 {
		return nil, fmt.Errorf("node ref atFrame must be >= 0")
	}
	workspace, err := l.validateWorkspace(ref)
	if err != nil {
		return nil, err
	}
	_ = workspace

	manifestBytes, err := l.readObject(ctx, ref.ManifestKey, maxNodeManifestBytes)
	if err != nil {
		return nil, err
	}
	manifest, err := loadManifestBytes(manifestBytes)
	if err != nil {
		return nil, err
	}
	if manifest.ConsumerProfile != "reference-svg-v9@1" {
		return nil, fmt.Errorf("manifest version/profile/protocol mismatch")
	}
	if manifest.ManifestKey != ref.ManifestKey || manifest.BundleKey != ref.BundleKey {
		return nil, fmt.Errorf("manifest keys do not match the node ref")
	}
	if manifest.BundleHash != ref.BundleHash || manifest.BundleBytesSHA256 != ref.BundleBytesSHA256 {
		return nil, fmt.Errorf("manifest hashes do not match the node ref")
	}
	if !strings.HasSuffix(ref.BundleKey, ref.BundleHash+".bundle.json") ||
		!strings.HasSuffix(ref.ManifestKey, ref.BundleHash+".manifest.json") {
		return nil, fmt.Errorf("node keys must be content-addressed by bundleHash")
	}
	if manifest.FrameCount != ref.FrameCount {
		return nil, fmt.Errorf("manifest frameCount %d != node ref %d", manifest.FrameCount, ref.FrameCount)
	}
	if manifest.FrameRate.Denominator != 1 || manifest.FrameRate.Numerator != ref.FPS {
		return nil, fmt.Errorf("manifest frameRate must be %d/1", ref.FPS)
	}
	if manifest.Viewport.Width != ref.ViewportW || manifest.Viewport.Height != ref.ViewportH {
		return nil, fmt.Errorf("manifest viewport does not match the node ref")
	}
	// Events (Task 7) are a whole snapshot derived from artifact truth —
	// never hand-written. A ref that names windows the artifact does not
	// declare (or drops ones it does) is rejected here, so beat anchoring
	// can never resolve against forged choreography. nil (pre-Task-7 refs)
	// skips the check for backward compatibility.
	if ref.Events != nil && !nodeEventsMatchManifest(ref.Events, manifest.Events) {
		return nil, fmt.Errorf("node ref events do not match the manifest's public events (events are an immutable compile snapshot)")
	}

	bundleBytes, err := l.readObject(ctx, ref.BundleKey, maxNodeBundleBytes)
	if err != nil {
		return nil, err
	}
	if nodeSHA256Hex(bundleBytes) != ref.BundleBytesSHA256 {
		return nil, fmt.Errorf("bundle bytes SHA-256 does not match the node ref")
	}
	bundle, assets, fonts, degraded, err := verifyNodePackageBytes(manifest, bundleBytes, ref)
	if err != nil {
		return nil, err
	}
	if err := verifyNodeBindings(ref, assets, fonts); err != nil {
		return nil, err
	}
	// Bindings are not trusted just because they are shaped correctly: every
	// referenced asset/font byte sequence must exist and match its SHA-256.
	// Multiple bindings may alias the same key (asset/font aliases); read and
	// hash each distinct key once.
	bindingBytes := map[string][]byte{}
	readBinding := func(key string) ([]byte, error) {
		if data, ok := bindingBytes[key]; ok {
			return data, nil
		}
		data, err := l.readObject(ctx, key, maxNodeAssetBytes)
		if err != nil {
			return nil, err
		}
		bindingBytes[key] = data
		return data, nil
	}
	for _, binding := range ref.Assets {
		data, err := readBinding(binding.Key)
		if err != nil {
			return nil, fmt.Errorf("asset %q: %w", binding.AssetID, err)
		}
		if nodeSHA256Hex(data) != binding.SHA256 {
			return nil, fmt.Errorf("asset %q bytes do not match binding sha256", binding.AssetID)
		}
	}
	for _, binding := range ref.Fonts {
		data, err := readBinding(binding.Key)
		if err != nil {
			return nil, fmt.Errorf("font %q: %w", binding.ArtifactFamily, err)
		}
		if nodeSHA256Hex(data) != binding.SHA256 {
			return nil, fmt.Errorf("font %q bytes do not match binding sha256", binding.ArtifactFamily)
		}
	}
	return &LoadedNodePackage{
		Manifest: *manifest, Bundle: bundle, BundleBytes: bundleBytes, Degraded: degraded,
	}, nil
}

// verifyNodePackageBytes verifies the package ITSELF: the bundle bytes against
// the manifest and the descriptor's descriptive fields (hashes, frameCount,
// frameRate, viewport), the recursive artifact invariants and the capability
// gate. It is everything about a package that does not depend on how a host
// places it.
//
// It deliberately does NOT check asset/font bindings: a package only NAMES its
// assets; the bindings (storage key + sha256 per asset) are supplied when the
// package is placed on a timeline. Load runs this and then the bindings; the
// ingest entry (IngestNodePackage) runs only this, so a package is verified
// on admission by the SAME code that verifies it on use — one verifier, not a
// copy that can drift.
//
// The caller has already checked that bundleBytes hashes to
// ref.BundleBytesSHA256.
func verifyNodePackageBytes(manifest *nodePackageManifestV9, bundleBytes []byte, ref *NodeRef) (nodeBundleV9, []nodeAssetRefV9, []string, []string, error) {
	var bundle nodeBundleV9
	if err := strictDecodeJSON(bundleBytes, &bundle, "bundle"); err != nil {
		return nodeBundleV9{}, nil, nil, nil, err
	}

	assets := make([]nodeAssetRefV9, 0)
	fonts := make([]string, 0)
	degraded := make([]string, 0)
	if err := validateNodeBundleV9(&bundle, 0, &assets, &fonts, &degraded); err != nil {
		return nodeBundleV9{}, nil, nil, nil, err
	}
	// Semantic identity is recomputed after the structural gate so malformed
	// documents keep their precise field errors; a well-formed but altered
	// bundle is rejected here.
	semanticHash, err := SemanticBundleHash(bundleBytes)
	if err != nil {
		return nodeBundleV9{}, nil, nil, nil, fmt.Errorf("canonical bundle hash: %w", err)
	}
	if semanticHash != ref.BundleHash || semanticHash != manifest.BundleHash {
		return nodeBundleV9{}, nil, nil, nil, fmt.Errorf("semantic bundleHash %s does not match the descriptor", semanticHash)
	}
	// The exporter dedupes assets/fonts across the recursive bundle; mirror
	// that set semantics before comparing with the manifest.
	assets = dedupeNodeAssets(assets)
	fonts = dedupeNodeFonts(fonts)
	artifact := bundle.Artifact
	if artifact.NodeID != manifest.NodeID {
		return nodeBundleV9{}, nil, nil, nil, fmt.Errorf("artifact nodeId %q != manifest %q", artifact.NodeID, manifest.NodeID)
	}
	if artifact.Temporal.FrameCount != manifest.FrameCount || artifact.Motion.FrameCount != manifest.FrameCount {
		return nodeBundleV9{}, nil, nil, nil, fmt.Errorf("artifact frame counts do not match the manifest")
	}
	if artifact.Temporal.FrameRate.Denominator != 1 || artifact.Temporal.FrameRate.Numerator != ref.FPS {
		return nodeBundleV9{}, nil, nil, nil, fmt.Errorf("artifact frameRate must be %d/1", ref.FPS)
	}
	if artifact.Scene.Viewport.Width != ref.ViewportW || artifact.Scene.Viewport.Height != ref.ViewportH {
		return nodeBundleV9{}, nil, nil, nil, fmt.Errorf("artifact viewport does not match the node ref")
	}
	if !equalStringSlices(artifact.Requirements, manifest.Requirements) {
		return nodeBundleV9{}, nil, nil, nil, fmt.Errorf("artifact requirements do not match the manifest")
	}
	if err := compareNodeAssets(assets, manifest.Assets); err != nil {
		return nodeBundleV9{}, nil, nil, nil, err
	}
	sortedFonts := append([]string(nil), fonts...)
	sort.Strings(sortedFonts)
	if !equalStringSlices(sortedFonts, manifest.FontFamilies) {
		return nodeBundleV9{}, nil, nil, nil, fmt.Errorf("artifact fonts %v do not match manifest %v", sortedFonts, manifest.FontFamilies)
	}
	if err := compareNodeAnchors(artifact.Boundary.Anchors, manifest.Anchors); err != nil {
		return nodeBundleV9{}, nil, nil, nil, err
	}
	if err := compareNodeEvents(artifact.Boundary.Events, manifest.Events); err != nil {
		return nodeBundleV9{}, nil, nil, nil, err
	}
	sort.Strings(degraded)
	return bundle, assets, fonts, degraded, nil
}

func validateNodeBundleV9(bundle *nodeBundleV9, depth int, assets *[]nodeAssetRefV9, fonts *[]string, degraded *[]string) error {
	if depth > maxNodeBundleDepth {
		return fmt.Errorf("bundle nesting exceeds %d", maxNodeBundleDepth)
	}
	artifact := &bundle.Artifact
	if artifact.ProtocolVersion != "9" {
		return fmt.Errorf("artifact protocolVersion must be 9")
	}
	if artifact.NodeID == "" {
		return fmt.Errorf("artifact nodeId is required")
	}
	if artifact.Temporal.FrameCount <= 0 || artifact.Motion.FrameCount != artifact.Temporal.FrameCount {
		return fmt.Errorf("temporal/motion frameCount must be positive and equal")
	}
	if artifact.Temporal.FrameRate.Numerator <= 0 || artifact.Temporal.FrameRate.Denominator != 1 {
		return fmt.Errorf("artifact frameRate must be a positive integer")
	}
	if artifact.Boundary.FrameDomain.FrameCount != artifact.Temporal.FrameCount ||
		artifact.Boundary.FrameDomain.FrameRate != artifact.Temporal.FrameRate {
		return fmt.Errorf("boundary frameDomain does not match temporal")
	}
	if len(artifact.Scene.Instances) != len(bundle.Children) {
		return fmt.Errorf("artifact has %d instances but bundle has %d children",
			len(artifact.Scene.Instances), len(bundle.Children))
	}
	if err := validateNodeMotion(artifact); err != nil {
		return err
	}
	if err := validateNodeCapabilities(artifact, degraded); err != nil {
		return err
	}
	for i := range artifact.Scene.Instances {
		instance := &artifact.Scene.Instances[i]
		if instance.ID == "" || instance.Definition.Name == "" || instance.Definition.Version == "" {
			return fmt.Errorf("instance[%d] id/definition is required", i)
		}
		if !isHexSHA256(instance.BoundaryHash) {
			return fmt.Errorf("instance[%d] boundaryHash must be sha256", i)
		}
	}
	for _, asset := range artifact.Assets {
		if asset.AssetID == "" || asset.MimeType == "" || asset.Hash == "" {
			return fmt.Errorf("artifact asset entries need assetId/mimeType/hash")
		}
		hexHash := strings.TrimPrefix(asset.Hash, "sha256:")
		if !isHexSHA256(hexHash) {
			return fmt.Errorf("artifact asset %q hash must be a 64-character lowercase sha256 hex string (optionally prefixed with sha256:)", asset.AssetID)
		}
		*assets = append(*assets, asset)
	}
	assetIDs := make(map[string]bool, len(*assets))
	for _, a := range *assets {
		assetIDs[a.AssetID] = true
	}
	seenElementIDs := map[string]bool{}
	for i, element := range artifact.Scene.Elements {
		var obj map[string]json.RawMessage
		if trimmed := bytes.TrimSpace(element); len(trimmed) == 0 || trimmed[0] != '{' || json.Unmarshal(element, &obj) != nil {
			return fmt.Errorf("element[%d]: must be a JSON object", i)
		}
		var id string
		if err := json.Unmarshal(obj["id"], &id); err != nil || strings.TrimSpace(id) == "" {
			return fmt.Errorf("element[%d].id is required", i)
		}
		if seenElementIDs[id] {
			return fmt.Errorf("element[%d].id %q is duplicated in the scene", i, id)
		}
		seenElementIDs[id] = true
		var frame struct {
			X, Y, Width, Height *float64
		}
		if rawFrame, ok := obj["frame"]; !ok || json.Unmarshal(rawFrame, &frame) != nil ||
			frame.X == nil || frame.Y == nil || frame.Width == nil || frame.Height == nil ||
			!isFinite(*frame.X) || !isFinite(*frame.Y) || !isFinite(*frame.Width) || !isFinite(*frame.Height) ||
			*frame.Width < 0 || *frame.Height < 0 {
			return fmt.Errorf("element[%d].frame must be an object with finite x/y/width/height", i)
		}
		// The fixed consumer dereferences element.style.* on every draw path;
		// a missing/null style crashed the mount at render time even though
		// ingest reported a verified package.
		rawStyle, ok := obj["style"]
		if !ok || len(bytes.TrimSpace(rawStyle)) == 0 || bytes.TrimSpace(rawStyle)[0] != '{' {
			return fmt.Errorf("element[%d].style must be an object", i)
		}
		var header struct {
			Type    string `json:"kind"`
			Content *struct {
				Type       string `json:"type"`
				FontFamily string `json:"fontFamily"`
			} `json:"content"`
			Style *struct {
				FontFamily string `json:"fontFamily"`
			} `json:"style"`
		}
		if err := jsonUnmarshalRaw(element, &header); err != nil {
			return fmt.Errorf("element[%d]: %w", i, err)
		}
		if rawContent, ok := obj["content"]; ok && len(bytes.TrimSpace(rawContent)) > 0 && string(bytes.TrimSpace(rawContent)) != "null" {
			trimmed := bytes.TrimSpace(rawContent)
			if trimmed[0] != '{' {
				return fmt.Errorf("element[%d].content must be an object", i)
			}
			var content map[string]json.RawMessage
			if err := json.Unmarshal(rawContent, &content); err != nil {
				return fmt.Errorf("element[%d].content: %w", i, err)
			}
			var ctype string
			if rawType, ok := content["type"]; ok {
				_ = json.Unmarshal(rawType, &ctype)
			}
			switch ctype {
			case "text":
				_, hasText := content["text"]
				_, hasLines := content["lines"]
				if !hasText && !hasLines {
					return fmt.Errorf("element[%d].content: text elements need text or lines", i)
				}
			case "image":
				var assetID string
				if err := json.Unmarshal(content["assetId"], &assetID); err != nil || assetID == "" {
					return fmt.Errorf("element[%d].content.assetId is required for image elements", i)
				}
				if !assetIDs[assetID] {
					return fmt.Errorf("element[%d].content.assetId %q is not declared by the artifact assets", i, assetID)
				}
			case "path":
				var pts []json.RawMessage
				if err := json.Unmarshal(content["points"], &pts); err != nil || len(pts) == 0 {
					return fmt.Errorf("element[%d].content.points is required for path elements", i)
				}
			case "shape":
				var paths []json.RawMessage
				if err := json.Unmarshal(content["paths"], &paths); err != nil || len(paths) == 0 {
					return fmt.Errorf("element[%d].content.paths is required for shape elements", i)
				}
			case "":
				if header.Content != nil {
					return fmt.Errorf("element[%d].content.type is required when content is present", i)
				}
			default:
				return fmt.Errorf("element[%d].content.type %q is not supported by the consumer", i, ctype)
			}
		}
		if header.Content != nil && header.Content.FontFamily != "" {
			*fonts = append(*fonts, header.Content.FontFamily)
		}
		if header.Style != nil && header.Style.FontFamily != "" {
			*fonts = append(*fonts, header.Style.FontFamily)
		}
	}
	for i, relation := range artifact.Scene.Relations {
		var obj map[string]json.RawMessage
		if trimmed := bytes.TrimSpace(relation); len(trimmed) == 0 || trimmed[0] != '{' || json.Unmarshal(relation, &obj) != nil {
			return fmt.Errorf("relation[%d]: must be a JSON object", i)
		}
		var relID string
		if err := json.Unmarshal(obj["id"], &relID); err != nil || strings.TrimSpace(relID) == "" {
			return fmt.Errorf("relation[%d].id is required", i)
		}
		if rawStyle, ok := obj["style"]; !ok || len(bytes.TrimSpace(rawStyle)) == 0 || bytes.TrimSpace(rawStyle)[0] != '{' {
			return fmt.Errorf("relation[%d].style must be an object", i)
		}
		var path struct {
			Points []json.RawMessage `json:"points"`
		}
		if rawPath, ok := obj["path"]; !ok || json.Unmarshal(rawPath, &path) != nil || len(path.Points) == 0 {
			return fmt.Errorf("relation[%d].path.points is required", i)
		}
		var header struct {
			Label *struct {
				FontFamily string `json:"fontFamily"`
			} `json:"label"`
		}
		if err := jsonUnmarshalRaw(relation, &header); err != nil {
			return fmt.Errorf("relation[%d]: %w", i, err)
		}
		if header.Label != nil && header.Label.FontFamily != "" {
			*fonts = append(*fonts, header.Label.FontFamily)
		}
	}
	for i := range bundle.Children {
		if err := validateNodeBundleV9(&bundle.Children[i], depth+1, assets, fonts, degraded); err != nil {
			return fmt.Errorf("child[%d]: %w", i, err)
		}
	}
	return nil
}

// nodeLineBoilAlgorithm is the only line-boil algorithm the compiler emits
// (contract/vocabulary.ts LINE_BOIL_ALGORITHMS). The host implements none; it
// recognises the id to identify the compiler's static-fallback contract.
const nodeLineBoilAlgorithm = "boil-polyline@v1"

// validateNodeCapabilities is the fail-closed capability gate. Every value in
// capabilities.required must be one the fixed consumer (profile
// reference-svg-v9@1) renders, or the load is rejected with a stable error.
//
// supportedNodeCapabilities mirrors what node-consumer.js really draws:
//
//	rect/ellipse/text/image → drawElement; svg-path/stroke-draw → drawPoints
//	and drawRelation (the rough geometry is baked into the points by the
//	compiler, which is all rough-path needs); affine-transform →
//	transformAttr (translate → rotate → scale about the frame centre);
//	text-metrics → the consumer replays pre-measured lines, it never measures.
//
// NOT in the set: video-frame-sampling and video-playback (the consumer has no
// video branch) and any token outside the compiler's closed vocabulary.
//
// "line-boil" is handled apart: see acceptNodeLineBoil.
var supportedNodeCapabilities = map[string]bool{
	"rect": true, "ellipse": true, "text": true, "image": true, "text-metrics": true,
	"svg-path": true, "stroke-draw": true, "rough-path": true, "affine-transform": true,
}

// nodeCapabilityVocabulary is the compiler's closed Capability list
// (contract/vocabulary.ts CAPABILITIES). A required token outside it is a
// protocol violation even before the support check.
var nodeCapabilityVocabulary = map[string]bool{
	"rect": true, "ellipse": true, "text": true, "image": true, "svg-path": true,
	"affine-transform": true, "text-metrics": true, "rough-path": true, "stroke-draw": true,
	"line-boil": true, "video-frame-sampling": true, "video-playback": true,
}

func validateNodeCapabilities(artifact *nodeArtifactV9, degraded *[]string) error {
	caps := artifact.Boundary.Capabilities
	// `required` must be an ARRAY, even an empty one. JSON null decodes to a
	// nil slice, and a nil slice iterates zero times — i.e. a document that
	// writes "required": null would skip the whole gate. Every real artifact
	// emits an array (capabilitySet always returns one), so null is rejected.
	if caps.Required == nil {
		return fmt.Errorf("artifact capabilities.required must be an array")
	}
	// Duplicates are collapsed by the compiler (capabilitySet); a repeated
	// token means the document was not produced by it.
	seen := make(map[string]bool, len(caps.Required))
	for _, name := range caps.Required {
		// The empty string is simply not in the closed vocabulary; report it
		// with the one stable error every unsupported capability gets.
		if !nodeCapabilityVocabulary[name] {
			return fmt.Errorf("unsupported capability %q", name)
		}
		if seen[name] {
			return fmt.Errorf("artifact capabilities.required repeats %q", name)
		}
		seen[name] = true
		switch {
		case supportedNodeCapabilities[name]:
			// rendered natively
		case name == "line-boil":
			accepted, err := acceptNodeLineBoil(artifact)
			if err != nil {
				return err
			}
			if accepted {
				*degraded = append(*degraded, name)
			}
		default:
			// video-frame-sampling / video-playback
			return fmt.Errorf("unsupported capability %q", name)
		}
	}
	return nil
}

// acceptNodeLineBoil decides whether a `line-boil` requirement may be loaded
// through the compiler's documented static fallback.
//
// The host consumer implements no boil algorithm: it draws the artifact's
// points as they are. The compiler's hand-drawn styles declare `line-boil`
// together with a degradation rule — "Without line-boil the backend keeps the
// static rough path, which is still deterministic" — and write the matching
// scene.style.lineBoil block into the artifact. The requirement is accepted
// ONLY when that block is present and names the one algorithm the compiler
// emits, which is what identifies the package as coming from a style that
// promises this fallback. A `line-boil` requirement without it cannot be
// attributed to the contract and is rejected like any unsupported capability.
//
// This is a recorded degradation (the caller reports it in Degraded), not
// support: the reference backend boils the lines frame by frame, so such a
// node differs from its golden in the host.
func acceptNodeLineBoil(artifact *nodeArtifactV9) (bool, error) {
	boil := artifact.Scene.Style.LineBoil
	if boil == nil || boil.Algorithm != nodeLineBoilAlgorithm {
		return false, fmt.Errorf("unsupported capability %q (no scene.style.lineBoil %q declaration to fall back on)",
			"line-boil", nodeLineBoilAlgorithm)
	}
	return true, nil
}

func validateNodeMotion(artifact *nodeArtifactV9) error {
	seen := map[string]bool{}
	for i, track := range artifact.Motion.Tracks {
		dot := strings.LastIndex(track.Target, ".")
		if dot <= 0 || dot == len(track.Target)-1 {
			return fmt.Errorf("motion track[%d] target must be <id>.<property>", i)
		}
		property := track.Target[dot+1:]
		switch property {
		case "opacity", "progress", "translateX", "translateY", "scaleX", "scaleY", "rotation":
		default:
			return fmt.Errorf("motion track[%d] has unknown property %q", i, property)
		}
		if seen[track.Target] {
			return fmt.Errorf("motion track target %q is duplicated", track.Target)
		}
		seen[track.Target] = true
		if track.Before != "hold" || track.After != "hold" || track.Easing != "linear" {
			return fmt.Errorf("motion track %q must use before/after hold and linear easing", track.Target)
		}
		if len(track.Keys) == 0 {
			return fmt.Errorf("motion track %q has no keys", track.Target)
		}
		previous := -1
		for j, key := range track.Keys {
			if key.Frame <= previous {
				return fmt.Errorf("motion track %q keys must be strictly increasing", track.Target)
			}
			if key.Frame < 0 || key.Frame >= artifact.Temporal.FrameCount {
				return fmt.Errorf("motion track %q key frame %d is outside [0,%d)",
					track.Target, key.Frame, artifact.Temporal.FrameCount)
			}
			previous = key.Frame
			_ = j
		}
	}
	for name, window := range artifact.Boundary.Events {
		if name == "" || window.Start < 0 || window.End < window.Start {
			return fmt.Errorf("boundary event %q has an invalid window", name)
		}
	}
	return nil
}

func compareNodeAssets(actual []nodeAssetRefV9, expected []struct {
	AssetID  string `json:"assetId"`
	MimeType string `json:"mimeType"`
	Hash     string `json:"hash"`
}) error {
	if len(actual) == 0 && len(expected) == 0 {
		return nil
	}
	want := map[string]string{}
	for _, asset := range expected {
		want[asset.AssetID] = asset.MimeType + "|" + asset.Hash
	}
	if len(want) != len(actual) {
		return fmt.Errorf("manifest assets do not match artifact assets")
	}
	for _, asset := range actual {
		if want[asset.AssetID] != asset.MimeType+"|"+asset.Hash {
			return fmt.Errorf("asset %q differs between manifest and artifact", asset.AssetID)
		}
	}
	return nil
}

func compareNodeAnchors(actual map[string]json.RawMessage, expected []string) error {
	if len(actual) != len(expected) {
		return fmt.Errorf("manifest anchors do not match artifact boundary")
	}
	for _, name := range expected {
		if _, ok := actual[name]; !ok {
			return fmt.Errorf("manifest anchor %q is missing from the artifact", name)
		}
	}
	return nil
}

func compareNodeEvents(actual map[string]nodeWindowV9, expected map[string]nodeWindowV9) error {
	if len(actual) != len(expected) {
		return fmt.Errorf("manifest events do not match artifact boundary")
	}
	for name, window := range expected {
		if actual[name] != window {
			return fmt.Errorf("manifest event %q differs from the artifact", name)
		}
	}
	for name := range actual {
		if _, ok := expected[name]; !ok {
			return fmt.Errorf("artifact event %q is missing from the manifest", name)
		}
	}
	return nil
}

func verifyNodeBindings(ref *NodeRef, assets []nodeAssetRefV9, fonts []string) error {
	assetIDs := map[string]nodeAssetRefV9{}
	for _, asset := range assets {
		assetIDs[asset.AssetID] = asset
	}
	bound := map[string]bool{}
	for _, binding := range ref.Assets {
		if bound[binding.AssetID] {
			return fmt.Errorf("asset %q is bound more than once", binding.AssetID)
		}
		bound[binding.AssetID] = true
		declared, ok := assetIDs[binding.AssetID]
		if !ok {
			return fmt.Errorf("binding for unknown artifact asset %q", binding.AssetID)
		}
		if !isHexSHA256(binding.SHA256) || !strings.HasPrefix(binding.Key, "video/") {
			return fmt.Errorf("asset binding %q needs a video/ key and sha256", binding.AssetID)
		}
		// The content identity is the one the package DECLARED. Comparing the
		// stored bytes only against the caller-supplied binding hash was
		// self-referential: any substituted file passed as long as the caller
		// filled in that file's own sha256 (delivery audit 53-04).
		if want := strings.TrimPrefix(declared.Hash, "sha256:"); binding.SHA256 != want {
			return fmt.Errorf("asset %q binding sha256 does not match the package-declared asset hash", binding.AssetID)
		}
	}
	for id := range assetIDs {
		if !bound[id] {
			return fmt.Errorf("artifact asset %q has no binding", id)
		}
	}
	fontSet := map[string]bool{}
	for _, family := range fonts {
		fontSet[family] = true
	}
	boundFonts := map[string]bool{}
	for _, binding := range ref.Fonts {
		if boundFonts[binding.ArtifactFamily] {
			return fmt.Errorf("font %q is bound more than once", binding.ArtifactFamily)
		}
		boundFonts[binding.ArtifactFamily] = true
		if !fontSet[binding.ArtifactFamily] {
			return fmt.Errorf("binding for unknown artifact font %q", binding.ArtifactFamily)
		}
		if !isHexSHA256(binding.SHA256) || !strings.HasPrefix(binding.Key, "video/") {
			return fmt.Errorf("font binding %q needs a video/ key and sha256", binding.ArtifactFamily)
		}
	}
	for family := range fontSet {
		if !boundFonts[family] {
			return fmt.Errorf("artifact font %q has no binding", family)
		}
	}
	return nil
}

func equalStringSlices(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func jsonUnmarshalRaw(raw json.RawMessage, target any) error {
	// Header extraction is intentionally non-strict: the envelope already
	// rejected unknown top-level keys; element payloads carry many visual
	// fields the host does not interpret.
	return json.Unmarshal(raw, target)
}

func dedupeNodeAssets(assets []nodeAssetRefV9) []nodeAssetRefV9 {
	seen := map[string]nodeAssetRefV9{}
	for _, asset := range assets {
		if _, ok := seen[asset.AssetID]; !ok {
			seen[asset.AssetID] = asset
		}
	}
	result := make([]nodeAssetRefV9, 0, len(seen))
	for _, asset := range seen {
		result = append(result, asset)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].AssetID < result[j].AssetID })
	return result
}

func dedupeNodeFonts(fonts []string) []string {
	seen := map[string]bool{}
	for _, family := range fonts {
		seen[family] = true
	}
	result := make([]string, 0, len(seen))
	for family := range seen {
		result = append(result, family)
	}
	sort.Strings(result)
	return result
}
