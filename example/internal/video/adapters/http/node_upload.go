package videohttp

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

// Node ingest upload contract (stage 3.7):
//
//	POST /api/video/nodes            (multipart/form-data)
//	  part "manifest"  = <bundleHash>.manifest.json bytes (<= 1MiB)
//	  part "bundle"    = <bundleHash>.bundle.json   bytes (<= 16MiB)
//
//	201 {"manifestKey","bundleKey","bundleHash","frameCount",
//	     "viewportW","viewportH","nodeId","background","degraded"?,"alreadyExisted"}
//
// The client never names a storage key: both keys are derived from the
// caller's workspace and the bundle's content address. A re-upload of the
// same content is a 201 with alreadyExisted=true and writes nothing.
//
// Errors: 400 E_VIDEO_NODE_PACKAGE_INVALID (hash/profile/keys/structure/
// capability), 400 E_VIDEO_ASSET_TOO_LARGE (over cap — the same code and
// status POST /api/video/assets uses), 400 validation (missing/duplicate/
// unexpected part), 403 E_FORBIDDEN (membership), 503 E_NOT_CONFIGURED.
//
// Parsing is streaming (mime/multipart.Reader): each part is bounded by an
// io.LimitReader at its own cap, so an oversized part is cut off and rejected
// without buffering it, and no second MaxBytesReader is layered on the request
// body (the route is exempted from the global /api/ 1MiB gate in main.go —
// see the pairing note there).
const (
	nodeUploadManifestField = "manifest"
	nodeUploadBundleField   = "bundle"
	// nodeUploadPartManifestMax / nodeUploadPartBundleMax are the per-part
	// read caps, one byte over the object caps so an over-cap part is detected
	// by the reader rather than silently truncated into a different package.
	nodeUploadPartManifestMax = (1 << 20) + 1
	nodeUploadPartBundleMax   = (16 << 20) + 1
)

// parseNodeUpload reads exactly the two named file parts. Extra or unknown
// parts are an error: the request carries exactly one manifest and one bundle
// and nothing that could be mistaken for either.
func parseNodeUpload(r *http.Request) (manifest, bundle []byte, err error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, nil, err
	}
	var gotManifest, gotBundle bool
	remaining := int64(videoapp.NodeUploadLimit)
	for {
		part, perr := reader.NextPart()
		if errors.Is(perr, io.EOF) {
			break
		}
		if perr != nil {
			return nil, nil, perr
		}
		var target *[]byte
		var seen *bool
		var limit int64
		switch part.FormName() {
		case nodeUploadManifestField:
			target, seen, limit = &manifest, &gotManifest, nodeUploadPartManifestMax
		case nodeUploadBundleField:
			target, seen, limit = &bundle, &gotBundle, nodeUploadPartBundleMax
		default:
			part.Close()
			return nil, nil, errors.New("unexpected multipart part " + strconv.Quote(part.FormName()))
		}
		if *seen {
			part.Close()
			return nil, nil, errors.New("multipart part " + strconv.Quote(part.FormName()) + " appears more than once")
		}
		*seen = true
		data, rerr := io.ReadAll(io.LimitReader(part, limit))
		part.Close()
		if rerr != nil {
			return nil, nil, rerr
		}
		if int64(len(data)) > limit-1 {
			return nil, nil, storagex.ErrUploadTooLarge
		}
		remaining -= int64(len(data))
		if remaining <= 0 {
			return nil, nil, storagex.ErrUploadTooLarge
		}
		*target = data
	}
	if !gotManifest || !gotBundle {
		return nil, nil, errNodeUploadMissingPart
	}
	return manifest, bundle, nil
}

var errNodeUploadMissingPart = errors.New("manifest and bundle file parts are required")

// handleUploadNode is POST /api/video/nodes: the controlled HTTP entry for
// node packages. It shares the ingest service with the MCP path, so both
// surfaces run the same gates; this handler only owns multipart parsing and
// the status-code mapping.
func (d Deps) handleUploadNode(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if d.Svc == nil {
		webx.WriteErr(w, videoapp.ErrNotConfigured)
		return
	}
	manifest, bundle, err := parseNodeUpload(r)
	if err != nil {
		switch {
		case errors.Is(err, storagex.ErrUploadTooLarge):
			webx.WriteErr(w, videoapp.ErrAssetTooLarge)
		case errors.Is(err, multipart.ErrMessageTooLarge):
			webx.WriteErr(w, videoapp.ErrAssetTooLarge)
		default:
			webx.ErrValidation(w, "multipart file parts \"manifest\" and \"bundle\" are required")
		}
		return
	}
	result, err := d.Svc.IngestNodePackage(r.Context(), p, manifest, bundle)
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusCreated, result)
}

// handleReplaceComponentVariant is PUT /api/video/projects/{id}/components/
// {elementID}/variant (remediation plan Task 6 Step 2: the REST face of
// ComponentService.Replace / RestoreVariant — the MCP tool
// video_replace_component shares the same service method, so both surfaces
// run identical gates). Body: variant_id (required) + expected_version
// (optional optimistic lock, same semantics as PUT .../ir) + restore (true =
// the audited rollback RestoreVariant). The handler owns decoding and the
// restore switch only; tenancy, published/node-bundle gates, element
// existence, the version bump and the audit records live in the service.
func (d Deps) handleReplaceComponentVariant(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if d.Components == nil {
		webx.WriteErr(w, videoapp.ErrNotConfigured)
		return
	}
	var req struct {
		VariantID       string `json:"variant_id"`
		ExpectedVersion *int   `json:"expected_version"`
		Restore         bool   `json:"restore"`
	}
	if !webx.DecodeJSON(w, r, &req) {
		return
	}
	if req.VariantID == "" {
		webx.ErrValidation(w, "variant_id is required (the published node-bundle variant to embed)")
		return
	}
	apply := d.Components.Replace
	if req.Restore {
		apply = d.Components.RestoreVariant
	}
	version, err := apply(r.Context(), p, r.PathValue("id"), r.PathValue("elementID"),
		req.VariantID, req.ExpectedVersion)
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	out := map[string]any{"version": version, "element_id": r.PathValue("elementID"), "variant_id": req.VariantID}
	if req.Restore {
		out["restored"] = true
	}
	webx.WriteJSON(w, http.StatusOK, out)
}
