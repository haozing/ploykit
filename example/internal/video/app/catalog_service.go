package videoapp

import "context"

// CatalogService owns the read-only catalog surfaces (remediation plan
// Task 17): the template/theme catalogs behind GET /api/video/templates, the
// effects menu behind GET /api/video/effects, and — from Task 12 on — the
// component catalog. This phase the catalogs stay the injected func() sources
// the compose batch wired (app cannot import scriptgen/template — package
// cycle); the service is the seam the T12 component entities will slot into.
// Nil-safe: a zero-value ProjectService (struct-literal tests) resolves the
// service lazily through the facade accessors.
type CatalogService struct {
	svc *ProjectService
}

// NewCatalogService binds the catalog surface to the parent service's
// injected catalog sources.
func NewCatalogService(parent *ProjectService) *CatalogService {
	return &CatalogService{svc: parent}
}

// catalogOf resolves the catalog surface for a possibly zero-value facade
// (struct-literal construction in tests skips NewProjectService).
func (s *ProjectService) catalogOf() *CatalogService {
	if s.catalog == nil {
		return &CatalogService{svc: s}
	}
	return s.catalog
}

// TemplateCatalog returns the template + theme catalog (read path: no DB;
// the route layer already gates video:read). Unwired sources = empty catalog.
// The injected func() sources live on the parent struct (scriptgen/template
// stay out of app by design — package cycle); the source-walking logic lives
// HERE since delivery audit P1-13 (it used to sit on a parent execution hook,
// leaving CatalogService a pass-through).
func (c *CatalogService) TemplateCatalog(_ context.Context) TemplateCatalogResponse {
	out := TemplateCatalogResponse{Templates: []TemplateInfo{}, Themes: []ThemeInfo{}}
	if c.svc.templateCatalog != nil {
		for _, t := range c.svc.templateCatalog() {
			out.Templates = append(out.Templates, TemplateInfo{
				Key: t.Key, Name: t.Name, Description: t.Description,
				CanvasW: t.CanvasW, CanvasH: t.CanvasH, FPS: t.FPS, SafeMargin: t.SafeMargin,
				Layout: t.Layout,
			})
		}
	}
	if c.svc.themeCatalog != nil {
		for _, th := range c.svc.themeCatalog() {
			out.Themes = append(out.Themes, ThemeInfo{
				Key: th.Key, Name: th.Name, BG: th.BG, FG: th.FG,
				Accent: th.Accent, Muted: th.Muted, FontScale: th.FontScale,
			})
		}
	}
	return out
}

// EffectsCatalog returns the effects menu (unwired source = empty menu).
// Parent-injected source, service-owned mapping — same shape as
// TemplateCatalog above.
func (c *CatalogService) EffectsCatalog() []EffectInfo {
	out := []EffectInfo{}
	if c.svc.effectsCatalog == nil {
		return out
	}
	for _, e := range c.svc.effectsCatalog() {
		out = append(out, EffectInfo{Name: e.Name, Phase: e.Phase, Summary: e.Summary, AppliesTo: e.AppliesTo, Target: e.Target, Params: e.Params})
	}
	return out
}
