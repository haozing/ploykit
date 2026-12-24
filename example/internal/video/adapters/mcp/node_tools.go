package videomcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

// video_embed_node (Task 26): the director places one verified semantic node
// package on the timeline. The package is loaded and hash-checked before the
// IR write; embedding consumes no render quota (metadata composition), but the
// service records an audit row with bytes/frameCount/profile.
type embedNodeIn struct {
	ProjectID       string              `json:"project_id" jsonschema:"project id"`
	ManifestKey     string              `json:"manifest_key" jsonschema:"video/<workspace>/nodes/<hash>.manifest.json (from export-node-package)"`
	BundleKey       string              `json:"bundle_key,omitempty" jsonschema:"optional expected bundle key; defaults to the manifest's bundleKey"`
	AtFrame         *int                `json:"at_frame,omitempty" jsonschema:"explicit host frame; mutually exclusive with at_beat"`
	AtBeat          *embedBeatIn        `json:"at_beat,omitempty" jsonschema:"beat anchor {moment?|bar+beat?, offset_frames?}; mutually exclusive with at_frame"`
	X               float64             `json:"x,omitempty" jsonschema:"canvas x placement (default 0)"`
	Y               float64             `json:"y,omitempty" jsonschema:"canvas y placement (default 0)"`
	ElementID       string              `json:"element_id,omitempty" jsonschema:"optional element id; generated when omitted"`
	AssetBindings   []embedAssetBinding `json:"asset_bindings,omitempty" jsonschema:"assetId -> storage key + raw bytes sha256 (one per artifact asset)"`
	FontBindings    []embedFontBinding  `json:"font_bindings,omitempty" jsonschema:"artifactFamily -> font storage key/family + bytes sha256 (one per artifact font)"`
	ExpectedVersion *int                `json:"expected_version,omitempty" jsonschema:"optimistic-lock version"`
	WorkspaceID     string              `json:"workspace_id,omitempty" jsonschema:"target workspace — required only for multi-workspace PATs"`
}

type embedBeatIn struct {
	Moment       string   `json:"moment,omitempty" jsonschema:"named beat moment in IR.beats.moments"`
	Bar          *int     `json:"bar,omitempty" jsonschema:"bar index (with beat)"`
	Beat         *float64 `json:"beat,omitempty" jsonschema:"fractional beat within the bar"`
	OffsetFrames int      `json:"offset_frames,omitempty" jsonschema:"frame nudge off the grid"`
}

type embedAssetBinding struct {
	AssetID string `json:"asset_id" jsonschema:"artifact assetId"`
	Key     string `json:"key" jsonschema:"video/<workspace>/ storage key"`
	SHA256  string `json:"sha256" jsonschema:"raw asset bytes sha256"`
}

type embedFontBinding struct {
	ArtifactFamily string `json:"artifact_family" jsonschema:"artifact cssFamily string"`
	Key            string `json:"key" jsonschema:"video/<workspace>/ font storage key"`
	Family         string `json:"family" jsonschema:"host font family name"`
	Weight         string `json:"weight,omitempty" jsonschema:"optional host weight"`
	SHA256         string `json:"sha256" jsonschema:"raw font bytes sha256"`
}

func beatRefOf(in *embedBeatIn) (*videoapp.BeatRef, error) {
	if in == nil {
		return nil, nil
	}
	hasMoment := in.Moment != ""
	hasBarBeat := in.Bar != nil || in.Beat != nil
	if hasMoment == hasBarBeat {
		return nil, webx.NewValidation("at_beat needs exactly one of moment or bar+beat")
	}
	if hasBarBeat && (in.Bar == nil || in.Beat == nil) {
		return nil, webx.NewValidation("at_beat bar and beat must be provided together")
	}
	return &videoapp.BeatRef{
		Moment:       in.Moment,
		Bar:          in.Bar,
		Beat:         in.Beat,
		OffsetFrames: in.OffsetFrames,
	}, nil
}

// wrapNodePackageErr preserves explicit validation messages from the node
// package loader as E_VALIDATION while leaving storage/transport failures
// untyped so the MCP layer sanitizes them to E_INTERNAL (never echoing storage
// keys or backend error text). The loader wraps storage reads as
// "open <key>: ...", "read <key>: ..." and binding reads as
// `asset "<id>": ...` / `font "<family>": ...`.
func wrapNodePackageErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	var we *webx.Error
	if errors.As(err, &we) {
		return err
	}
	msg := err.Error()
	if isNodeStorageErr(msg) {
		return err
	}
	return webx.NewValidation(msg)
}

func isNodeStorageErr(msg string) bool {
	if strings.HasPrefix(msg, "open ") || strings.HasPrefix(msg, "read ") {
		return true
	}
	if strings.HasPrefix(msg, "asset \"") && strings.Contains(msg, "\": ") {
		return true
	}
	if strings.HasPrefix(msg, "font \"") && strings.Contains(msg, "\": ") {
		return true
	}
	return false
}

// registerEmbedNodeTool is called from RegisterTools (same package mcpAdd).
func registerEmbedNodeTool(s *mcp.Server, deps Deps) {
	mcpAdd(s, "video_embed_node",
		"Embed one verified semantic node package (exported by node-compiler) onto the timeline. "+
			"The manifest/bundle and every asset/font binding are hash-checked before the IR write; a mismatch is rejected (no silent fallback). "+
			"Node elements use native viewport size and a half-open host window [start, start+frameCount); ordinary startFrame/endFrame is forbidden. "+
			"Placement is x/y in canvas pixels. Embedding consumes no render quota; the audit row records bundle bytes, frameCount, assets/fonts and consumer profile. "+
			"The reply names the package's PUBLIC event windows (frame offsets inside the node window) — choreograph the rest of the film off them with beat moments "+
			"(beats.moments[].nodeEvent {elementId,name,boundary}); undeclared/private internal events are not addressable.",
		ScopeWrite, func(ctx context.Context, _ *mcp.CallToolRequest, in embedNodeIn) (any, error) {
			p, err := resolveWorkspacePrincipal(ctx, deps, webx.PrincipalFrom(ctx), in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			if deps.Store == nil {
				return nil, videoapp.ErrNotConfigured
			}
			loader := &videoapp.NodePackageLoader{Store: deps.Store, Workspace: p.WorkspaceID}
			ref, err := loader.DescriptorFromManifest(ctx, in.ManifestKey)
			if err != nil {
				return nil, wrapNodePackageErr(err)
			}
			if in.BundleKey != "" && in.BundleKey != ref.BundleKey {
				return nil, webx.NewValidation(fmt.Sprintf("bundle_key %q does not match the manifest bundleKey %q", in.BundleKey, ref.BundleKey))
			}
			ref.AtFrame = in.AtFrame
			beat, err := beatRefOf(in.AtBeat)
			if err != nil {
				return nil, err
			}
			ref.AtBeat = beat
			if (ref.AtFrame == nil) == (ref.AtBeat == nil) {
				return nil, webx.NewValidation("video_embed_node needs exactly one of at_frame or at_beat")
			}
			for _, binding := range in.AssetBindings {
				ref.Assets = append(ref.Assets, videoapp.NodeAssetBinding{
					AssetID: binding.AssetID, Key: binding.Key, SHA256: binding.SHA256,
				})
			}
			for _, binding := range in.FontBindings {
				ref.Fonts = append(ref.Fonts, videoapp.NodeFontBinding{
					ArtifactFamily: binding.ArtifactFamily, Key: binding.Key,
					Family: binding.Family, Weight: binding.Weight, SHA256: binding.SHA256,
				})
			}
			pkg, err := loader.Load(ctx, ref)
			if err != nil {
				return nil, wrapNodePackageErr(err)
			}
			elementID, version, err := deps.Svc.EmbedNode(ctx, p, in.ProjectID, ref,
				in.ElementID, in.X, in.Y,
				videoapp.NodeEmbedMeta{
					BundleBytes:     len(pkg.BundleBytes),
					BundleHash:      ref.BundleHash,
					FrameCount:      ref.FrameCount,
					AssetCount:      len(ref.Assets),
					FontCount:       len(ref.Fonts),
					ConsumerProfile: pkg.Manifest.ConsumerProfile,
				},
				in.ExpectedVersion)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"element_id":       elementID,
				"version":          version,
				"bundle_hash":      ref.BundleHash,
				"frame_count":      ref.FrameCount,
				"consumer_profile": pkg.Manifest.ConsumerProfile,
				"window":           "half-open [start, start+frame_count)",
				// Public event windows (Task 7), in NODE-frame offsets inside
				// [0, frame_count): a beat moment resolving
				// {elementId,name,boundary} lands on nodeStart+window.start/end.
				// Derived from the verified manifest — internal/private events
				// are never listed (fail-closed addressability).
				"events": ref.Events,
			}, nil
		})
}
