package videoapp

import (
	"context"
	"sort"

	"github.com/haozing/ploykit/platform/webx"
)

// Unified component catalog (remediation plan Task 12): native registry,
// tovideo node definitions and free-scene sources read through ONE entry
// shape — with HONEST availability. The audit's rule is absolute: a variant
// is "supported" only when a verified compiled artifact exists for it; a
// Catalog declaration alone is never proof. Availability is therefore
// variant-row-driven (DB truth), and capability rejections come from the
// variant's recorded requirement set (video-frame-sampling / video-playback
// are declared non-goals and always unavailable).
//
// PreviewKey stays empty in this task: contact sheets / motion strips are
// the Task 15 review lane's evidence objects.

// CatalogEntry is the unified per-component catalog row (plan's
// ComponentCatalogEntry).
type CatalogEntry struct {
	Definition ComponentDefinition `json:"definition"`
	Available  bool                `json:"available"`
	Reason     string              `json:"reason,omitempty"`
	Variants   []VariantSummary    `json:"variants"`
	PreviewKey string              `json:"previewKey,omitempty"`
}

// VariantSummary is the per-variant availability line.
type VariantSummary struct {
	VariantHash string   `json:"variantHash"`
	Style       string   `json:"style"`
	Viewport    Viewport `json:"viewport"`
	FPS         int      `json:"fps"`
	Available   bool     `json:"available"`
	Reason      string   `json:"reason,omitempty"`
}

// CatalogVariantRow is one listing row: the variant JOINed with its source's
// definition identity (DefinitionRef/Kind live on ComponentSource, not the
// variant row).
type CatalogVariantRow struct {
	Variant       ComponentVariant
	DefinitionRef string
	Kind          ComponentKind
}

// SourceRepositoryList is the listing surface the catalog needs beyond the
// T4 read contract (optional capability: repositories may not list).
type SourceRepositoryList interface {
	ListVariants(ctx context.Context, wsID string) ([]CatalogVariantRow, error)
}

// ComponentCataloger builds the catalog for one workspace. definitions
// supplies the declared Definitions (the tovideo pack surface / native
// templates); nil = definitions only from variant rows.
type ComponentCataloger struct {
	repo        SourceRepository
	listable    SourceRepositoryList
	definitions func() []ComponentDefinition
}

// NewComponentCataloger assembles the catalog surface.
func NewComponentCataloger(repo SourceRepository,
	definitions func() []ComponentDefinition) *ComponentCataloger {
	c := &ComponentCataloger{repo: repo, definitions: definitions}
	if l, ok := repo.(SourceRepositoryList); ok {
		c.listable = l
	}
	return c
}

// Catalog builds the unified entry list: declared definitions joined with
// their verified variant rows. Unavailable entries carry a human-readable
// reason; variant rows whose definition vanished still surface (orphaned
// variants are visible, not hidden).
func (c *ComponentCataloger) Catalog(ctx context.Context, wsID string) ([]CatalogEntry, error) {
	if c == nil || c.repo == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "component catalog: variant repository not wired")
	}
	byRef := map[string]*CatalogEntry{}
	if c.definitions != nil {
		for _, d := range c.definitions() {
			byRef[d.Ref] = &CatalogEntry{Definition: d}
		}
	}
	rows, err := c.listVariants(ctx, wsID)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		v := &rows[i].Variant
		entry := byRef[rows[i].DefinitionRef]
		if entry == nil {
			entry = &CatalogEntry{Definition: ComponentDefinition{Ref: rows[i].DefinitionRef, Kind: rows[i].Kind}}
			byRef[rows[i].DefinitionRef] = entry
		}
		entry.Variants = append(entry.Variants, summarizeVariant(v))
	}
	// Availability roll-up + declared-but-never-compiled reasons.
	for ref, entry := range byRef {
		_ = ref
		if entry.Available {
			continue
		}
		for i := range entry.Variants {
			if entry.Variants[i].Available {
				entry.Available = true
				break
			}
		}
		if !entry.Available && entry.Reason == "" {
			if len(entry.Variants) > 0 {
				entry.Reason = entry.Variants[0].Reason
			} else {
				entry.Reason = "no verified variant compiled yet"
			}
		}
	}
	out := make([]CatalogEntry, 0, len(byRef))
	for _, entry := range byRef {
		out = append(out, *entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Definition.Ref < out[j].Definition.Ref })
	return out, nil
}

// listVariants enumerates the workspace's variant rows (list capability
// optional: without it the catalog renders declared definitions only).
func (c *ComponentCataloger) listVariants(ctx context.Context, wsID string) ([]CatalogVariantRow, error) {
	if c.listable != nil {
		return c.listable.ListVariants(ctx, wsID)
	}
	return nil, nil
}

// summarizeVariant renders one variant row as an availability line.
func summarizeVariant(v *ComponentVariant) VariantSummary {
	s := VariantSummary{
		VariantHash: v.VariantHash,
		Viewport:    v.Viewport,
		FPS:         v.FPS,
	}
	if v.Style.Name != "" {
		s.Style = v.Style.Name
	} else if h := v.Style.Hash(); len(h) >= 8 {
		s.Style = h[:8]
	}
	if v.Status != VariantStatusPublished {
		s.Reason = "variant is " + string(v.Status) + "; only published variants are usable"
	} else if reason := unavailableCapabilityReason(v); reason != "" {
		s.Reason = reason
	} else {
		s.Available = true
	}
	return s
}

// nonGoalCapabilities are the host's declared non-goals (plan Global
// Constraints): an artifact requiring them is NEVER available, regardless of
// its review status. The compile lane records them in Degraded.
var nonGoalCapabilities = map[string]bool{
	"video-frame-sampling": true,
	"video-playback":       true,
}

// unavailableCapabilityReason inspects the variant's recorded requirement
// set. Empty string = no capability objection.
func unavailableCapabilityReason(v *ComponentVariant) string {
	for _, cap := range v.Degraded {
		if nonGoalCapabilities[cap] {
			return "requires non-goal capability " + cap
		}
	}
	return ""
}
