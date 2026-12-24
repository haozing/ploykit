package videoapp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// AuditNodeIngested records one node package accepted into the workspace
// store (the "controlled HTTP entry" of stage 3.7). Ingesting is a verified
// data write, not a render: it consumes no render quota, but the bytes and
// the identity of what was admitted are auditable.
const AuditNodeIngested = "video.node.ingested"

// NodeUploadLimit is the whole-request cap for POST /api/video/nodes
// (multipart: manifest.json + bundle.json). It is the OUTER channel cap the
// handler enforces while parsing; the per-object caps the loader applies
// (maxNodeManifestBytes 1MiB, maxNodeBundleBytes 16MiB) remain in charge of
// each object, so a request can never make the service buffer more than this.
const NodeUploadLimit = 18 << 20

// ErrNodePackageInvalid is the stable error for a node package the ingest
// refuses: hash mismatch, manifest/bundle disagreement, wrong profile, a key
// that does not belong to the caller's workspace, an unsupported capability.
// The detail says which gate fired.
var ErrNodePackageInvalid = webx.NewError(400, "E_VIDEO_NODE_PACKAGE_INVALID", "node package rejected")

// NodeIngestResult is the content-addressed outcome of one accepted package.
type NodeIngestResult struct {
	ManifestKey string  `json:"manifestKey"`
	BundleKey   string  `json:"bundleKey"`
	BundleHash  string  `json:"bundleHash"`
	FrameCount  int     `json:"frameCount"`
	ViewportW   float64 `json:"viewportW"`
	ViewportH   float64 `json:"viewportH"`
	NodeID      string  `json:"nodeId"`
	Background  string  `json:"background"`
	// Degraded lists capabilities accepted only through a documented fallback
	// (e.g. line-boil rendered as the static rough path). Reported, not hidden.
	Degraded []string `json:"degraded,omitempty"`
	// AlreadyExisted is true when the identical package was already stored:
	// the ingest is idempotent per content and wrote nothing.
	AlreadyExisted bool `json:"alreadyExisted"`
}

// errNodeRejected returns the stable ingest error carrying the gate detail.
func errNodeRejected(format string, args ...any) error {
	detail := fmt.Sprintf(format, args...)
	var we *webx.Error
	if errors.As(ErrNodePackageInvalid, &we) {
		copy := *we
		copy.Message = detail
		return &copy
	}
	return ErrNodePackageInvalid
}

// IngestNodePackage is the controlled entry that puts one node package into
// the caller's workspace store. It is the single implementation behind
// POST /api/video/nodes and is reused by the MCP path, so both surfaces run
// exactly the same gates.
//
// Gates, in order (nothing is written before all of them pass):
//
//  1. tenant membership — the same canAccess check as UploadAsset;
//  2. size — per-object caps, before any decode;
//  3. the manifest is strictly decoded and its background declaration,
//     versions and key shape are validated;
//  4. profile — consumerProfile must be the one this host implements;
//  5. KEYS — the manifest's own manifestKey/bundleKey must EQUAL the keys
//     derived from the caller's workspace and the bundle's content address.
//     The client never chooses a key: it cannot land a package under another
//     tenant's prefix, nor claim it lives somewhere else. This is the tenant
//     gate for an upload (the body carries no key of its own);
//  6. hash agreement — manifest.bundleBytesSha256 must match the uploaded
//     bundle bytes, and the semantic bundleHash is recomputed and must match;
//  7. the full loader verification (structure, capabilities, anchors, events,
//     recursive children) runs on the exact bytes about to be stored;
//  8. storage — content-addressed, idempotent. An object already present must
//     hold the SAME bytes (its SHA-256 is checked); a different object under
//     the same hash is never overwritten, it is an error.
//
// Asset/font bindings are NOT part of this call: a node package's artifact
// only names assets by id. The bindings (storage key + sha256 per asset) are
// supplied when the package is placed on a timeline (video_embed_node).
func (s *ProjectService) IngestNodePackage(
	ctx context.Context,
	p *webx.Principal,
	manifestBytes, bundleBytes []byte,
) (NodeIngestResult, error) {
	if p == nil || p.WorkspaceID == "" {
		return NodeIngestResult{}, errNodeRejected("a workspace principal is required to ingest a node package")
	}
	// 1. tenant membership (platform-admin exemption lives in canAccess).
	ok, err := s.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if err != nil {
		return NodeIngestResult{}, err
	}
	if !ok {
		return NodeIngestResult{}, ErrForbidden
	}
	// 2. size, before any decode or buffering beyond what the caller passed.
	if len(manifestBytes) > maxNodeManifestBytes {
		return NodeIngestResult{}, ErrAssetTooLarge
	}
	if len(bundleBytes) > maxNodeBundleBytes {
		return NodeIngestResult{}, ErrAssetTooLarge
	}
	if len(manifestBytes) == 0 || len(bundleBytes) == 0 {
		return NodeIngestResult{}, errNodeRejected("manifest and bundle are both required")
	}
	if s.ports.Store == nil {
		return NodeIngestResult{}, webx.NewError(503, "E_NOT_CONFIGURED", "video: storage port not wired")
	}

	// 3. strict manifest decode + field-level contract.
	manifest, err := loadManifestBytes(manifestBytes)
	if err != nil {
		return NodeIngestResult{}, errNodeRejected("%v", err)
	}
	// 4. profile.
	if manifest.ConsumerProfile != "reference-svg-v9@1" {
		return NodeIngestResult{}, errNodeRejected(
			"unsupported consumerProfile %q: this host implements reference-svg-v9@1", manifest.ConsumerProfile)
	}
	if !isHexSHA256(manifest.BundleHash) || !isHexSHA256(manifest.BundleBytesSHA256) {
		return NodeIngestResult{}, errNodeRejected("bundleHash and bundleBytesSha256 must be 64-character lowercase sha256 hex strings")
	}

	// 5. keys are derived here, never taken from the client.
	wantManifestKey := fmt.Sprintf("video/%s/nodes/%s.manifest.json", p.WorkspaceID, manifest.BundleHash)
	wantBundleKey := fmt.Sprintf("video/%s/nodes/%s.bundle.json", p.WorkspaceID, manifest.BundleHash)
	if manifest.ManifestKey != wantManifestKey || manifest.BundleKey != wantBundleKey {
		// Do not echo the other tenant's key back: say what is wrong, not
		// where it points.
		return NodeIngestResult{}, errNodeRejected(
			"manifest keys must equal video/%s/nodes/<bundleHash>.{manifest,bundle}.json as derived from the caller's workspace (cross-workspace keys are rejected)", p.WorkspaceID)
	}

	// 6. hash agreement between the manifest and the uploaded bytes.
	if nodeSHA256Hex(bundleBytes) != manifest.BundleBytesSHA256 {
		return NodeIngestResult{}, errNodeRejected("bundleBytesSha256 does not match the uploaded bundle bytes")
	}
	semantic, err := SemanticBundleHash(bundleBytes)
	if err != nil {
		return NodeIngestResult{}, errNodeRejected("bundle is not a valid artifact bundle: %v", err)
	}
	if semantic != manifest.BundleHash {
		return NodeIngestResult{}, errNodeRejected("bundleHash %s does not match the bundle's semantic hash %s", manifest.BundleHash, semantic)
	}

	// 7. the package itself, on the exact bytes about to be stored, through the
	// SAME verifier Load uses (strict bundle decode, manifest <-> bundle
	// agreement, recursive artifact invariants, the capability gate). The
	// NodeRef carries only the descriptive fields the verifier compares
	// against; asset/font bindings are deliberately absent because they are
	// supplied when the package is placed, not when it is admitted.
	descriptor := &NodeRef{
		ManifestKey:       wantManifestKey,
		BundleKey:         wantBundleKey,
		BundleHash:        manifest.BundleHash,
		BundleBytesSHA256: manifest.BundleBytesSHA256,
		FrameCount:        manifest.FrameCount,
		FPS:               manifest.FrameRate.Numerator,
		ViewportW:         manifest.Viewport.Width,
		ViewportH:         manifest.Viewport.Height,
	}
	_, _, _, degraded, err := verifyNodePackageBytes(manifest, bundleBytes, descriptor)
	if err != nil {
		return NodeIngestResult{}, errNodeRejected("%v", err)
	}

	// 8. storage: content-addressed and idempotent.
	result := NodeIngestResult{
		ManifestKey: wantManifestKey,
		BundleKey:   wantBundleKey,
		BundleHash:  manifest.BundleHash,
		FrameCount:  manifest.FrameCount,
		ViewportW:   manifest.Viewport.Width,
		ViewportH:   manifest.Viewport.Height,
		NodeID:      manifest.NodeID,
		Background:  manifest.Background,
		Degraded:    degraded,
	}
	if err := func() error {
		s.nodeIngestMu.Lock()
		defer s.nodeIngestMu.Unlock()
		existingManifest, merr := readStoredBytes(ctx, s.ports.Store, wantManifestKey)
		existingBundle, berr := readStoredBytes(ctx, s.ports.Store, wantBundleKey)
		manifestPresent, bundlePresent := merr == nil, berr == nil
		if merr != nil && !errors.Is(merr, os.ErrNotExist) {
			return merr
		}
		if berr != nil && !errors.Is(berr, os.ErrNotExist) {
			return berr
		}
		// A stored object under this content address must be byte-identical.
		// bundleBytes: same semantic hash AND same raw sha, so equality is
		// guaranteed for the bundle; the manifest is checked explicitly because
		// it is not part of the content address.
		if manifestPresent && !bytes.Equal(existingManifest, manifestBytes) {
			return errNodeRejected(
				"a different manifest is already stored under %s; it is never overwritten", wantManifestKey)
		}
		if bundlePresent && !bytes.Equal(existingBundle, bundleBytes) {
			return errNodeRejected(
				"a different bundle is already stored under %s; it is never overwritten", wantBundleKey)
		}
		result.AlreadyExisted = manifestPresent && bundlePresent
		if !result.AlreadyExisted {
			if !bundlePresent {
				if _, err := s.ports.Store.Put(ctx, wantBundleKey, "application/json", bytesReader(bundleBytes)); err != nil {
					return fmt.Errorf("video: store node bundle: %w", err)
				}
			}
			if !manifestPresent {
				if _, err := s.ports.Store.Put(ctx, wantManifestKey, "application/json", bytesReader(manifestBytes)); err != nil {
					return fmt.Errorf("video: store node manifest: %w", err)
				}
			}
		}
		return nil
	}(); err != nil {
		return NodeIngestResult{}, err
	}
	if s.ports.Audit != nil {
		meta := map[string]any{
			"bundleHash":      manifest.BundleHash,
			"bundleBytes":     len(bundleBytes),
			"manifestBytes":   len(manifestBytes),
			"frameCount":      result.FrameCount,
			"nodeId":          result.NodeID,
			"background":      result.Background,
			"consumerProfile": manifest.ConsumerProfile,
			"degraded":        strings.Join(degraded, ","),
			"alreadyExisted":  result.AlreadyExisted,
			"origin":          originOf(ctx),
		}
		s.ports.Audit.Record(ctx, &p.WorkspaceID, p.UserID, AuditNodeIngested, "video_node", wantBundleKey, meta)
	}
	return result, nil
}

// readStoredBytes reads one object fully; a missing object is os.ErrNotExist.
func readStoredBytes(ctx context.Context, store storagex.Store, key string) ([]byte, error) {
	body, _, err := store.Open(ctx, key)
	if err != nil {
		if body != nil {
			body.Close()
		}
		return nil, err
	}
	defer body.Close()
	return io.ReadAll(body)
}
