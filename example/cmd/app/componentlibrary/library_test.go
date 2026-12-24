package componentlibrary

// The catalog's declaration source is GENERATED from the frozen component
// library (delivery audit R-16) — these tests keep the mirror honest:
//
//   - drift: the embedded mirror must equal what the generator produces from
//     tovideo/component-library right now (a library change without
//     `go generate ./cmd/app/componentlibrary` fails here);
//   - coverage: every builtin native template has a declared definition;
//   - honest availability (R-07): a lane never declares a viewport it
//     cannot produce — since r3 T3-06 that means BOTH canvases for every
//     lane, native included, and nothing named as unsupported.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	videotovideo "myproduct/internal/video/adapters/tovideo"
	videoapp "myproduct/internal/video/app"
	"myproduct/internal/video/app/template"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"
)

// TestMirrorMatchesFrozenLibrary is the drift gate between the frozen
// component library and the embedded mirror.
func TestMirrorMatchesFrozenLibrary(t *testing.T) {
	dir, ok := FindLibraryDir(".")
	if !ok {
		t.Skip("tovideo/component-library is not reachable from this checkout; skipping the mirror drift check")
	}
	want, err := Build(dir)
	require.NoError(t, err)
	require.Equal(t, string(want), string(Frozen()),
		"the frozen component library changed and the mirror was not regenerated: run `go generate ./cmd/app/componentlibrary`")
}

// TestCatalogCoversEveryBuiltinTemplate: the template package's six-pack is
// the native lane's authority — each builtin template needs a declared
// definition, and the mapping must be one-to-one.
func TestCatalogCoversEveryBuiltinTemplate(t *testing.T) {
	defs := Catalog()
	refs := NativeTemplateRefs()
	require.NotEmpty(t, defs)
	seenTemplates := map[string]bool{}
	for _, tp := range template.Catalog() {
		ref, ok := refs[tp.Key]
		require.True(t, ok, "builtin template %q has no native definition in the frozen library", tp.Key)
		require.False(t, seenTemplates[tp.Key], "template %q mapped twice", tp.Key)
		seenTemplates[tp.Key] = true
		e, ok := Lookup(ref)
		require.True(t, ok)
		require.Equal(t, "native", e.Kind)
		require.Equal(t, tp.Key, e.TemplateKey)
	}
	require.Len(t, refs, len(template.Catalog()), "the library declares exactly one native entry per builtin template")
}

// TestNativeExamplesCompile: every example the frozen library declares for a
// native entry — the default source and the long-text stress document — must
// compile through the PRODUCTION native lane under every declared style.
// Nothing compiled these files before: the acceptance matrix gave native
// entries a pseudo-pass, so a long-text quote example sat over its template's
// capacity unnoticed (delivery audit R-09). The matrix compiles them for real
// now; this is the fast guard that runs on every `go test`.
func TestNativeExamplesCompile(t *testing.T) {
	dir, ok := FindLibraryDir(".")
	if !ok {
		t.Skip("tovideo/component-library is not reachable from this checkout; skipping the native example compile guard")
	}
	lib, err := Parse(Frozen())
	require.NoError(t, err)
	store, err := storagex.NewLocal(t.TempDir())
	require.NoError(t, err)
	compiler := videotovideo.NewCompiler(store, videotovideo.Config{})
	checked := 0
	for _, entry := range lib.Components {
		if entry.Kind != "native" {
			continue
		}
		tpl, ok := template.Get(entry.TemplateKey)
		require.True(t, ok, "%s: template %q is not registered", entry.DefinitionRef, entry.TemplateKey)
		for _, example := range entry.Examples {
			source := entry.Source
			if example == "long-text" {
				// The stress document is the source's sibling <stem>.long.json.
				source = strings.TrimSuffix(entry.Source, ".json") + ".long.json"
			}
			inputs, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(source)))
			require.NoError(t, err, "%s: example %q source %s is unreadable", entry.DefinitionRef, example, source)
			for _, style := range entry.Styles {
				theme, _, _ := strings.Cut(style, "@") // the native theme key travels in style.name
				_, err := compiler.Compile(t.Context(), videoapp.ComponentSource{
					WorkspaceID:   "library",
					DefinitionRef: entry.DefinitionRef,
					Kind:          videoapp.ComponentNative,
					Inputs:        inputs,
					Context: videoapp.SourceContext{
						AlgorithmSetVersion: "library",
						Seed:                42,
						Assets:              json.RawMessage(`{}`),
						Measurements:        json.RawMessage(`{}`),
					},
				}, videoapp.StyleProfile{Name: theme, Version: "1"},
					videoapp.Viewport{Width: float64(tpl.CanvasW), Height: float64(tpl.CanvasH)}, 30)
				require.NoError(t, err, "%s: example %q (%s) under %s must compile through the native lane",
					entry.DefinitionRef, example, source, style)
				checked++
			}
		}
	}
	require.Greater(t, checked, 0, "the library declares no native example; the guard checked nothing")
}

// TestCatalogDeclarationsWellFormed pins the declaration shape the catalog
// and the Studio read.
func TestCatalogDeclarationsWellFormed(t *testing.T) {
	defs := Catalog()
	byRef := map[string]videoapp.ComponentDefinition{}
	for _, d := range defs {
		require.NotEmpty(t, d.Ref)
		require.True(t, d.Kind.Valid(), "%s: declared kind must be native|node|free-scene", d.Ref)
		require.NotContains(t, byRef, d.Ref, "duplicate declared ref %s", d.Ref)
		require.NoError(t, json.Unmarshal(d.InputSchema, &map[string]any{}), "%s: inputSchema must be valid JSON", d.Ref)
		require.NoError(t, json.Unmarshal(d.Variants, &map[string]any{}), "%s: variants metadata must be valid JSON", d.Ref)
		require.NotEmpty(t, d.Capabilities, "%s: capabilities", d.Ref)
		byRef[d.Ref] = d
	}
	lib, err := Parse(Frozen())
	require.NoError(t, err)
	require.Len(t, defs, len(lib.Components))
	// Six native templates, twelve node definitions, three free-scene
	// sources: the library's own count, read from the mirror — never a
	// retyped number (the README used to say five natives).
	kinds := map[string]int{}
	for _, e := range lib.Components {
		kinds[e.Kind]++
	}
	require.Equal(t, map[string]int{"native": len(template.Catalog()), "node": 12, "free-scene": 3}, kinds)
}

// TestEveryEntryDeclaresBothAspects (delivery audit R-07 + r3 T3-06): the
// declaration must never promise a variant the lane cannot produce, nor hide
// one it can. R-07 made native entries declare portrait only because the
// compile refused landscape; T3-06 made the layout layer reflow on the swapped
// canvas, so native entries now name both aspects like every other lane — and
// name nothing as unsupported.
func TestEveryEntryDeclaresBothAspects(t *testing.T) {
	lib, err := Parse(Frozen())
	require.NoError(t, err)
	for _, e := range lib.Components {
		var variants struct {
			Viewports            []string `json:"viewports"`
			UnsupportedViewports []struct {
				Ref    string `json:"ref"`
				Reason string `json:"reason"`
			} `json:"unsupportedViewports"`
		}
		require.NoError(t, json.Unmarshal(e.Definition().Variants, &variants), e.DefinitionRef)
		require.Equal(t, []string{"portrait", "landscape"}, variants.Viewports,
			"%s (%s): both aspects are supported", e.DefinitionRef, e.Kind)
		require.Empty(t, variants.UnsupportedViewports,
			"%s: nothing is refused once the lane produces both aspects", e.DefinitionRef)
	}
}

// TestCatalogInputSchemasCarryProductionDepth: the shapes the Studio form
// must construct come from the PRODUCTION catalog (the embedded mirror and
// the exported registry projection), not a hand-written fixture. Arrays carry
// their item type and bounds; the native `card` is a declared object with its
// properties (delivery audit r3, T3-10).
func TestCatalogInputSchemasCarryProductionDepth(t *testing.T) {
	barChart, ok := Lookup("bar-chart@2")
	require.True(t, ok)
	var bc struct {
		Properties map[string]struct {
			Type  string `json:"type"`
			Items struct {
				Type string `json:"type"`
			} `json:"items"`
			MinItems int `json:"minItems"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	require.NoError(t, json.Unmarshal(barChart.Definition().InputSchema, &bc))
	require.Equal(t, "array", bc.Properties["values"].Type)
	require.Equal(t, "number", bc.Properties["values"].Items.Type, "a number array must say so (the form built strings before)")
	require.Greater(t, bc.Properties["values"].MinItems, 0)
	require.Contains(t, bc.Required, "values")
	require.Equal(t, "string", bc.Properties["labels"].Items.Type)
	require.Equal(t, "boolean", bc.Properties["showValues"].Type)

	cover, ok := Lookup("cover@1")
	require.True(t, ok)
	var native struct {
		Properties map[string]struct {
			Type       string `json:"type"`
			Properties map[string]struct {
				Type string `json:"type"`
			} `json:"properties"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(cover.Definition().InputSchema, &native))
	require.Equal(t, "object", native.Properties["card"].Type, "native card is an object, never a string")
	require.Equal(t, "string", native.Properties["card"].Properties["title"].Type)
	require.Equal(t, "array", native.Properties["card"].Properties["items"].Type)
}

// TestInputKeysComeFromTheLibrarySources: the keys-only input schema of a
// node definition equals its source.json's input keys (the hand table used
// to retype them).
func TestInputKeysComeFromTheLibrarySources(t *testing.T) {
	e, ok := Lookup("hero-title@3")
	require.True(t, ok)
	require.Equal(t, []string{"subtitle", "title"}, e.InputKeys)
	var schema struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	require.NoError(t, json.Unmarshal(e.Definition().InputSchema, &schema))
	// The typed export (schemas.json, delivery audit r3 T3-10): real types
	// and the required list, not the old empty key bags.
	require.Equal(t, "string", schema.Properties["title"].Type)
	require.Equal(t, "string", schema.Properties["subtitle"].Type)
	require.Equal(t, "string", schema.Properties["eyebrow"].Type)
	require.Equal(t, []string{"title"}, schema.Required)

	native, ok := Lookup("cover@1")
	require.True(t, ok)
	require.Equal(t, []string{"card", "fps", "kind", "templateKey"}, native.InputKeys)
	require.JSONEq(t, NativeInputSchemaJSON, string(native.Definition().InputSchema))
}
