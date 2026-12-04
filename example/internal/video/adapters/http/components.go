package videohttp

import (
	"encoding/json"
	"net/http"

	videoapp "myproduct/internal/video/app"
	"github.com/haozing/ploykit/platform/webx"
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
