package videoapp

import (
	"context"
	"fmt"

	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/webx"
)

// AuditNodeEmbedded records one successful semantic-node embed. Embedding is
// metadata composition, not a render: it consumes no render quota, but its
// bytes/counts are auditable.
const AuditNodeEmbedded = "video.node.embedded"

// NodeEmbedMeta is the auditable shape of one embedded package.
type NodeEmbedMeta struct {
	BundleBytes     int
	BundleHash      string
	FrameCount      int
	AssetCount      int
	FontCount       int
	ConsumerProfile string
}

// EmbedNode appends one verified node element to the project IR.
//
// The caller is responsible for loading/verifying the package bytes (MCP tool
// preflight); this method enforces tenant ownership of every storage key and
// lets Mutate run the full IR validation (native viewport, half-open window,
// frame domain, bindings shape) before committing.
func (s *ProjectService) EmbedNode(
	ctx context.Context,
	p *webx.Principal,
	projectID string,
	ref *NodeRef,
	elementID string,
	x, y float64,
	meta NodeEmbedMeta,
	expectedVersion *int,
) (string, int, error) {
	if ref == nil {
		return "", 0, irInvalid(&ValidationError{Field: "node", Msg: "node ref is required"})
	}
	keys := []string{ref.ManifestKey, ref.BundleKey}
	for _, binding := range ref.Assets {
		keys = append(keys, binding.Key)
	}
	for _, binding := range ref.Fonts {
		keys = append(keys, binding.Key)
	}
	for _, key := range keys {
		workspace, err := workspaceOfKey(key)
		if err != nil {
			return "", 0, irInvalid(&ValidationError{Field: "node", Msg: err.Error()})
		}
		if workspace != p.WorkspaceID {
			return "", 0, webx.NewError(403, "E_VIDEO_FORBIDDEN", "node package belongs to another workspace")
		}
	}
	id := elementID
	if id == "" {
		id = "node_" + ids.NewV7().String()
	}
	newVersion, _, err := s.Mutate(ctx, p, projectID, expectedVersion, func(ir *IR) error {
		for i := range ir.Elements {
			if ir.Elements[i].ID == id {
				return irInvalid(&ValidationError{Field: fmt.Sprintf("elements[%d].id", i), Msg: "element id already exists"})
			}
		}
		ir.Elements = append(ir.Elements, Element{
			ID:   id,
			Type: ElementNode,
			X:    x,
			Y:    y,
			W:    ref.ViewportW,
			H:    ref.ViewportH,
			Node: ref,
		})
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	if s.ports.Audit != nil {
		s.ports.Audit.Record(ctx, &p.WorkspaceID, p.UserID, AuditNodeEmbedded, "video_project", projectID,
			map[string]any{
				"elementId":       id,
				"bundleHash":      meta.BundleHash,
				"bundleBytes":     meta.BundleBytes,
				"frameCount":      meta.FrameCount,
				"assets":          meta.AssetCount,
				"fonts":           meta.FontCount,
				"consumerProfile": meta.ConsumerProfile,
			})
	}
	return id, newVersion, nil
}
