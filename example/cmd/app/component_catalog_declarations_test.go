package main

// Composition-root drift tests for the unified component catalog's
// declaration table (delivery audit P2-02). The catalog shows exactly what
// componentDefinitionCatalog() declares, so this table is contract surface:
// these tests pin it against the two authorities it mirrors — the template
// package's builtin six-pack and the frozen component-library manifest
// (tovideo/component-library/manifest.json, read from disk when present so
// ref/capability drift fails here before a user ever sees the catalog).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	videoapp "myproduct/internal/video/app"
	"myproduct/internal/video/app/template"

	"github.com/stretchr/testify/require"
)

// 声明表 × template 包：六件套每个 builtin template 都必须有映射，且目录
// 构建不 panic、ref 全局唯一、kind 合法。
func TestComponentDefinitionCatalogCoversEveryBuiltinTemplate(t *testing.T) {
	defs := componentDefinitionCatalog() // must not panic
	require.Len(t, defs, len(template.Catalog())+len(packComponentDeclarations))

	byRef := map[string]videoapp.ComponentDefinition{}
	for _, d := range defs {
		require.NotEmpty(t, d.Ref)
		require.True(t, d.Kind.Valid(), "declared kind must be native|node|free-scene")
		require.NoError(t, json.Unmarshal(d.InputSchema, &map[string]any{}), "inputSchema must be valid JSON")
		require.NoError(t, json.Unmarshal(d.Variants, &map[string]any{}), "variants metadata must be valid JSON")
		require.NotContains(t, byRef, d.Ref, "duplicate declared ref %s", d.Ref)
		byRef[d.Ref] = d
	}
	for _, tp := range template.Catalog() {
		ref, ok := nativeTemplateDefinitionRefs[tp.Key]
		require.True(t, ok, "template %q missing from nativeTemplateDefinitionRefs", tp.Key)
		def, ok := byRef[ref]
		require.True(t, ok, "declared definition %q missing from the catalog", ref)
		require.Equal(t, videoapp.ComponentNative, def.Kind)
		require.NotEmpty(t, def.Capabilities)
		require.NotEmpty(t, def.Variants)
		require.NotEmpty(t, def.InputSchema)
	}
}

// componentLibraryManifest is the slice of tovideo/component-library/
// manifest.json this test reads (definitionRef/kind/capabilities/publicEvents).
type componentLibraryManifest struct {
	Components []struct {
		DefinitionRef string   `json:"definitionRef"`
		Kind          string   `json:"kind"`
		Capabilities  []string `json:"capabilities"`
		PublicEvents  []string `json:"publicEvents"`
	} `json:"components"`
}

// 冻结清单 × 声明表：当组件库清单在仓库内可达时（本仓库内是
// tovideo/component-library/manifest.json），每个清单条目的 ref/kind/
// capabilities/events 必须与目录声明逐一一致——manifest 升版时这里先红。
func TestComponentDefinitionCatalogMatchesFrozenLibraryManifest(t *testing.T) {
	manifestPath := filepath.Join("..", "..", "..", "tovideo", "component-library", "manifest.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Skipf("component-library manifest not reachable from this checkout (%v); skipping manifest parity check", err)
	}
	var m componentLibraryManifest
	require.NoError(t, json.Unmarshal(raw, &m))
	require.NotEmpty(t, m.Components)

	defs := componentDefinitionCatalog()
	byRef := map[string]videoapp.ComponentDefinition{}
	for _, d := range defs {
		byRef[d.Ref] = d
	}
	for _, c := range m.Components {
		def, ok := byRef[c.DefinitionRef]
		require.True(t, ok, "manifest component %s missing from the declaration table", c.DefinitionRef)
		require.Equal(t, c.Kind, string(def.Kind), "kind drift on %s", c.DefinitionRef)
		require.Equal(t, c.Capabilities, def.Capabilities, "capability drift on %s", c.DefinitionRef)
		require.Equal(t, c.PublicEvents, def.Events, "event drift on %s", c.DefinitionRef)
	}
}
