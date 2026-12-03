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
func (c *CatalogService) TemplateCatalog(ctx context.Context) TemplateCatalogResponse {
	return c.svc.templateCatalogResponse(ctx)
}

// EffectsCatalog returns the effects menu (unwired source = empty menu).
func (c *CatalogService) EffectsCatalog() []EffectInfo {
	return c.svc.effectsCatalogMenu()
}
