package videohttp

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/haozing/ploykit/platform/webx"
	videoapp "myproduct/internal/video/app"
)

// Component catalog + single-package distribution surface (remediation plan
// Task 12). All routes share Deps.Components and the standard authz chain;
// compile additionally needs the component service (T5/T6), catalog/export/
// import need the exporter/importer wired on Deps.

// handleListComponents is GET /api/video/components.
func (d Deps) handleListComponents(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if d.ComponentCatalog == nil {
		webx.WriteErr(w, videoapp.ErrNotConfigured)
		return
	}
	entries, err := d.ComponentCatalog.Catalog(r.Context(), p.WorkspaceID)
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{"items": entries})
}

// handleCompileComponent is POST /api/video/components/compile: the HTTP
// face of ComponentService.CreateVariant (Source+Style+Viewport+FPS in,
// the persisted variant out).
func (d Deps) handleCompileComponent(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if d.Components == nil {
		webx.WriteErr(w, videoapp.ErrNotConfigured)
		return
	}
	var in struct {
		Source   json.RawMessage `json:"source"`
		Style    json.RawMessage `json:"style"`
		Viewport *struct {
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		} `json:"viewport"`
		FPS int `json:"fps"`
	}
	if !webx.DecodeJSON(w, r, &in) {
		return
	}
	if len(in.Source) == 0 || len(in.Style) == 0 || in.Viewport == nil || in.FPS <= 0 {
		webx.ErrValidation(w, "source, style, viewport and fps are required")
		return
	}
	source, style, viewport, err := videoapp.ParseCompileInput(in.Source, in.Style, in.Viewport.Width, in.Viewport.Height)
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	variant, err := d.Components.CreateVariantParsed(r.Context(), p, source, style, viewport, in.FPS)
	// A compile that ended FAIL answers 422 with the rejected row and its
	// report (the caller learns why without a second request). Everything
	// else is 201 with the DRAFT row: since the visual gate a compile never
	// publishes — the response's review carries the evidence and the digest
	// a visual conclusion must be bound to (delivery audit R-02).
	if writeReviewOutcome(w, variant, err) {
		return
	}
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusCreated, variant)
}

// handleExportComponent is GET /api/video/components/{variantID}/export.
func (d Deps) handleExportComponent(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if d.ComponentExport == nil {
		webx.WriteErr(w, videoapp.ErrNotConfigured)
		return
	}
	bundle, err := d.ComponentExport.ExportBundle(r.Context(), p, r.PathValue("variantID"))
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="component-`+r.PathValue("variantID")+`.json"`)
	webx.WriteJSON(w, http.StatusOK, bundle)
}

// handleImportComponent is POST /api/video/components/import.
func (d Deps) handleImportComponent(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if d.ComponentImport == nil {
		webx.WriteErr(w, videoapp.ErrNotConfigured)
		return
	}
	var bundle videoapp.ComponentBundle
	if !webx.DecodeJSON(w, r, &bundle) {
		return
	}
	result, err := d.ComponentImport.ImportBundle(r.Context(), p, &bundle)
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusCreated, result)
}

// ---- visual review surface (delivery audit R-02) ---------------------------
//
// A compile leaves the variant DRAFT with its evidence on the report; these
// routes are the loop a human walks (the Studio page) or an Agent drives:
// look at the evidence, submit a conclusion bound to its digest, read the
// published row. Evidence images themselves are served by the file route
// (GET /api/video/files/{key...}) — AssetService.CanAccessKey authorizes them
// through the owning variant row.

// evidenceURL is the same-origin file-route URL of one evidence image.
func evidenceURL(key string) string { return "/api/video/files/" + key }

// evidenceDigestOf reads the evidence digest off a stored variant's report
// ("" when the row carries no evidence yet).
func evidenceDigestOf(variant *videoapp.ComponentVariant) string {
	var report videoapp.ReviewReport
	if err := json.Unmarshal(variant.Review, &report); err != nil {
		return ""
	}
	return report.EvidenceDigest
}

// reviewOf decodes a stored variant's report (nil when absent/unreadable).
func reviewOf(variant *videoapp.ComponentVariant) *videoapp.ReviewReport {
	var report videoapp.ReviewReport
	if err := json.Unmarshal(variant.Review, &report); err != nil {
		return nil
	}
	return &report
}

// writeReviewOutcome writes a review-lane result: a rejected variant answers
// 422 E_VIDEO_VARIANT_REVIEW_FAILED with the row AND its report in details,
// so the client learns why without a second request.
func writeReviewOutcome(w http.ResponseWriter, variant *videoapp.ComponentVariant, err error) bool {
	if err == nil || !errors.Is(err, videoapp.ErrVariantReviewFailed) || variant == nil {
		return false
	}
	message := "the review ended FAIL; the variant is persisted as rejected (see details.review)"
	webx.WriteError(w, http.StatusUnprocessableEntity, "E_VIDEO_VARIANT_REVIEW_FAILED", message, map[string]any{
		"variant": variant,
		"review":  reviewOf(variant),
	})
	return true
}

// handleGetComponentVariant is GET /api/video/component-variants/{variantID}:
// the row as stored — status, the review report (checks, evidence keys,
// evidence digest, any visual conclusion) and the artifact identity.
func (d Deps) handleGetComponentVariant(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if d.Components == nil {
		webx.WriteErr(w, videoapp.ErrNotConfigured)
		return
	}
	variant, err := d.Components.GetVariant(r.Context(), p, r.PathValue("variantID"))
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, variant)
}

// handleGetVariantEvidence is GET
// /api/video/component-variants/{variantID}/review/evidence: the verified
// evidence set (the same byte-level gate a review passes) with same-origin
// image URLs and the digest a conclusion must be bound to.
func (d Deps) handleGetVariantEvidence(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if d.Components == nil {
		webx.WriteErr(w, videoapp.ErrNotConfigured)
		return
	}
	variantID := r.PathValue("variantID")
	images, err := d.Components.VariantEvidence(r.Context(), p, variantID)
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	variant, err := d.Components.GetVariant(r.Context(), p, variantID)
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	items := make([]map[string]any, 0, len(images))
	for _, img := range images {
		items = append(items, map[string]any{
			"name":   img.Name,
			"key":    img.Key,
			"sha256": img.SHA256,
			"bytes":  len(img.PNG),
			"url":    evidenceURL(img.Key),
		})
	}
	reviewStatus, visualReview := "", ""
	if report := reviewOf(variant); report != nil {
		reviewStatus = string(report.Status)
		if report.Visual != nil {
			visualReview = string(report.Visual.Decision)
		}
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{
		"variantId":      variant.ID,
		"status":         variant.Status,
		"reviewStatus":   reviewStatus,
		"evidenceDigest": evidenceDigestOf(variant),
		"visualReview":   visualReview,
		"images":         items,
	})
}

// handleRefreshVariantEvidence is POST
// /api/video/component-variants/{variantID}/review/evidence: re-collect the
// evidence of a variant that is not finally reviewed (the capture bridge was
// offline at compile time; or a pre-gate published row that never had any).
func (d Deps) handleRefreshVariantEvidence(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if d.Components == nil {
		webx.WriteErr(w, videoapp.ErrNotConfigured)
		return
	}
	variant, err := d.Components.RefreshEvidence(r.Context(), p, r.PathValue("variantID"))
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, variant)
}

// handleReviewComponentVariant is POST
// /api/video/component-variants/{variantID}/review: the visual conclusion
// (decision, note, evidenceDigest, optional overrideReason, reviewer). This
// is the only way a variant becomes published.
func (d Deps) handleReviewComponentVariant(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if d.Components == nil {
		webx.WriteErr(w, videoapp.ErrNotConfigured)
		return
	}
	var in videoapp.VisualReviewInput
	if !webx.DecodeJSON(w, r, &in) {
		return
	}
	variant, err := d.Components.SubmitVisualReview(r.Context(), p, r.PathValue("variantID"), in)
	if writeReviewOutcome(w, variant, err) {
		return
	}
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, variant)
}
