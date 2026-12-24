// Package componentlibrary is the product's mirror of the frozen component
// library (tovideo/component-library/manifest.json): the unified component
// catalog's DECLARATION source (remediation plan Task 12, delivery audit
// R-16).
//
// The Go table used to be a hand copy of the manifest — refs, capabilities,
// events, styles and input keys retyped in main.go — so a manifest change
// never reached the catalog and the two drifted (the manifest declared
// landscape for native templates the compiler refuses; the README counted
// five native templates where there are six). Now the manifest is the one
// authority: `go generate ./cmd/app/componentlibrary` copies it into
// manifest.gen.json (plus each entry's top-level input keys, read from the
// library's own source.json), that file is embedded, and a drift test
// re-runs the generator and byte-compares — a library change without
// regeneration fails the build's tests, never a user's catalog.
package componentlibrary

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	videoapp "myproduct/internal/video/app"
)

//go:generate go run ./gen

//go:embed manifest.gen.json
var frozen []byte

// Library is the generated mirror of the frozen component-library manifest.
type Library struct {
	LibraryVersion string  `json:"libraryVersion"`
	Components     []Entry `json:"components"`
}

// Entry is one declared component definition.
type Entry struct {
	DefinitionRef string `json:"definitionRef"`
	Kind          string `json:"kind"`
	// Source is the library-relative source.json the input keys were read
	// from (documentation; the catalog publishes the keys).
	Source string `json:"source"`
	// TemplateKey is the native lane's template (native entries only).
	TemplateKey string   `json:"templateKey,omitempty"`
	Viewports   []string `json:"viewports"`
	// UnsupportedViewports names viewports the lane refuses, with the reason
	// (honest availability, R-07; empty since native templates reflow on both
	// canvases of their shape — r3 T3-06).
	UnsupportedViewports []struct {
		Ref    string `json:"ref"`
		Reason string `json:"reason"`
	} `json:"unsupportedViewports,omitempty"`
	Styles       []string `json:"styles"`
	Capabilities []string `json:"capabilities"`
	PublicEvents []string `json:"publicEvents"`
	Examples     []string `json:"examples"`
	// InputKeys are the top-level keys of the entry's source.json `inputs`
	// (sorted) — the fallback the catalog publishes when no typed schema is
	// exported for this entry.
	InputKeys []string `json:"inputKeys"`
	// InputSchema is the typed JSON-Schema projection of the entry's
	// authoritative NodeInputSchema (component-library/schemas.json, exported
	// from the TS definition registry by scripts/export-input-schemas.mts).
	// Delivery audit r3, T3-10: keys-only schemas left the Studio form unable
	// to tell an array from a string, and native `card` (an object) was
	// edited as a string.
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// NativeInputSchemaJSON is the native lane's declared input shape: the wire
// document a native ComponentSource carries (parsed by adapters/tovideo
// nativeSourceDoc; sourced from tovideo/component-library/native/*.json).
const NativeInputSchemaJSON = `{` +
	`"$comment":"wire shape of a native ComponentSource.Inputs (tovideo/component-library/native/*.json; parsed by adapters/tovideo nativeSourceDoc)",` +
	`"type":"object","required":["card"],"properties":{` +
	`"kind":{"const":"native"},` +
	`"templateKey":{"enum":["cover","listicle","feature","chart","quote","endcard"]},` +
	`"card":{"type":"object","required":["role"],"properties":{` +
	`"role":{"enum":["cover","listicle","feature","chart","quote","endcard"]},` +
	`"title":{"type":"string"},"body":{"type":"string"},` +
	`"items":{"type":"array","items":{"type":"string"}},` +
	`"values":{"type":"array","items":{"type":"number"}},` +
	`"imageKey":{"type":"string"}}},` +
	`"fps":{"type":"integer","minimum":1}}}`

// FreeSceneInputSchemaJSON is the free-scene lane's declared input shape:
// the frozen SVG, its frame count and an optional name (the sources under
// tovideo/component-library/free-scene/*/source.json carry exactly these).
// Typed for the same reason node schemas are (delivery audit r3, T3-10): a
// keys-only schema made the Studio form treat frameCount as a string.
const FreeSceneInputSchemaJSON = `{` +
	`"$comment":"wire shape of a free-scene ComponentSource.Inputs (tovideo/component-library/free-scene/*/source.json)",` +
	`"type":"object","required":["svg","frameCount"],"properties":{` +
	`"name":{"type":"string"},` +
	`"svg":{"type":"string"},` +
	`"frameCount":{"type":"integer","minimum":1}},` +
	`"additionalProperties":false}`

// ValidKinds are the lane names a manifest entry may declare.
var ValidKinds = map[string]videoapp.ComponentKind{
	"native":     videoapp.ComponentNative,
	"node":       videoapp.ComponentNode,
	"free-scene": videoapp.ComponentFreeScene,
}

// Frozen returns the embedded mirror as shipped.
func Frozen() []byte { return frozen }

// Parse decodes a manifest mirror and checks its shape.
func Parse(raw []byte) (*Library, error) {
	var lib Library
	if err := json.Unmarshal(raw, &lib); err != nil {
		return nil, fmt.Errorf("component library mirror: %w", err)
	}
	if len(lib.Components) == 0 {
		return nil, fmt.Errorf("component library mirror carries no components")
	}
	seen := map[string]bool{}
	for i := range lib.Components {
		e := &lib.Components[i]
		if e.DefinitionRef == "" || !strings.Contains(e.DefinitionRef, "@") {
			return nil, fmt.Errorf("component library mirror: components[%d] carries no name@version definitionRef", i)
		}
		if seen[e.DefinitionRef] {
			return nil, fmt.Errorf("component library mirror: duplicate definition ref %q", e.DefinitionRef)
		}
		seen[e.DefinitionRef] = true
		if _, ok := ValidKinds[e.Kind]; !ok {
			return nil, fmt.Errorf("component library mirror: %s declares unknown kind %q", e.DefinitionRef, e.Kind)
		}
		if len(e.Viewports) == 0 {
			return nil, fmt.Errorf("component library mirror: %s declares no viewport", e.DefinitionRef)
		}
		if len(e.Styles) == 0 {
			return nil, fmt.Errorf("component library mirror: %s declares no style", e.DefinitionRef)
		}
	}
	return &lib, nil
}

// Catalog maps the frozen mirror onto the catalog's declaration list. It
// panics on an invalid mirror: the file is generated and drift-tested, so a
// bad mirror is a build break, not a runtime condition.
func Catalog() []videoapp.ComponentDefinition {
	lib, err := Parse(frozen)
	if err != nil {
		panic(err)
	}
	defs := make([]videoapp.ComponentDefinition, 0, len(lib.Components))
	for i := range lib.Components {
		defs = append(defs, lib.Components[i].Definition())
	}
	return defs
}

// Definition maps one entry onto its catalog declaration.
func (e Entry) Definition() videoapp.ComponentDefinition {
	def := videoapp.ComponentDefinition{
		Ref:          e.DefinitionRef,
		Kind:         ValidKinds[e.Kind],
		Capabilities: append([]string(nil), e.Capabilities...),
		Events:       append([]string(nil), e.PublicEvents...),
	}
	variants := map[string]any{
		"styles":    append([]string(nil), e.Styles...),
		"viewports": append([]string(nil), e.Viewports...),
	}
	if len(e.UnsupportedViewports) > 0 {
		// Honest availability (R-07): a viewport the lane refuses is named
		// with its reason instead of being declared and then rejected.
		unsupported := make([]map[string]string, 0, len(e.UnsupportedViewports))
		for _, u := range e.UnsupportedViewports {
			unsupported = append(unsupported, map[string]string{"ref": u.Ref, "reason": u.Reason})
		}
		variants["unsupportedViewports"] = unsupported
	}
	def.Variants = mustJSON(variants)
	if e.Kind == "native" {
		// Native inputs are the wire document the adapter parses; its schema
		// is declared in Go itself (no TS definition registry involved).
		def.InputSchema = json.RawMessage(NativeInputSchemaJSON)
		return def
	}
	if e.Kind == "free-scene" {
		// The freeze lane's inputs are a fixed triple (svg/frameCount/name) —
		// declared here, typed, for the same reason the node schemas are.
		def.InputSchema = json.RawMessage(FreeSceneInputSchemaJSON)
		return def
	}
	if len(e.InputSchema) > 0 {
		// The typed schema exported from the definition registry: object,
		// array-item and number/boolean shapes AND the required list travel
		// to the catalog, so the Studio form can build real values.
		def.InputSchema = append(json.RawMessage(nil), e.InputSchema...)
		return def
	}
	// No exported schema: keys only, no type claims (an older checkout).
	props := map[string]any{}
	for _, k := range e.InputKeys {
		props[k] = struct{}{}
	}
	def.InputSchema = mustJSON(map[string]any{
		"$comment":   "top-level input keys from tovideo/component-library/" + e.Source + "; authoritative input schema: tovideo node-compiler definition registry",
		"type":       "object",
		"properties": props,
	})
	return def
}

// NativeTemplateRefs maps each native template key to its definition ref —
// the catalog's template ↔ definition identity, the authority the native
// compiler's cross-check is tested against (delivery audit R-07).
func NativeTemplateRefs() map[string]string {
	lib, err := Parse(frozen)
	if err != nil {
		panic(err)
	}
	refs := map[string]string{}
	for _, e := range lib.Components {
		if e.Kind == "native" && e.TemplateKey != "" {
			refs[e.TemplateKey] = e.DefinitionRef
		}
	}
	return refs
}

// Lookup returns one declared entry by ref.
func Lookup(ref string) (Entry, bool) {
	lib, err := Parse(frozen)
	if err != nil {
		panic(err)
	}
	for _, e := range lib.Components {
		if e.DefinitionRef == ref {
			return e, true
		}
	}
	return Entry{}, false
}

// Build reads the frozen component library under libraryDir (the
// tovideo/component-library directory) and produces the mirror bytes the
// generator writes. Deterministic: manifest order is kept, input keys are
// sorted, two-space JSON with a trailing newline.
func Build(libraryDir string) ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(libraryDir, "manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("component library manifest: %w", err)
	}
	var manifest struct {
		LibraryVersion string `json:"libraryVersion"`
		Components     []struct {
			DefinitionRef        string   `json:"definitionRef"`
			Kind                 string   `json:"kind"`
			Source               string   `json:"source"`
			TemplateKey          string   `json:"templateKey"`
			Viewports            []string `json:"viewports"`
			UnsupportedViewports []struct {
				Ref    string `json:"ref"`
				Reason string `json:"reason"`
			} `json:"unsupportedViewports"`
			Styles       []string `json:"styles"`
			Capabilities []string `json:"capabilities"`
			PublicEvents []string `json:"publicEvents"`
			Examples     []string `json:"examples"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, fmt.Errorf("component library manifest: %w", err)
	}
	// The typed input schemas exported from the TS definition registry
	// (scripts/export-input-schemas.mts). Optional: a checkout without the
	// export still builds the keys-only fallback.
	schemas := map[string]json.RawMessage{}
	if schemasRaw, err := os.ReadFile(filepath.Join(libraryDir, "schemas.json")); err == nil {
		if uerr := json.Unmarshal(schemasRaw, &schemas); uerr != nil {
			return nil, fmt.Errorf("component library schemas.json: %w", uerr)
		}
	}
	lib := Library{LibraryVersion: manifest.LibraryVersion}
	for i, c := range manifest.Components {
		if c.Source == "" {
			return nil, fmt.Errorf("component library manifest: %s declares no source file", c.DefinitionRef)
		}
		srcRaw, err := os.ReadFile(filepath.Join(libraryDir, filepath.FromSlash(c.Source)))
		if err != nil {
			return nil, fmt.Errorf("component library source %s: %w", c.Source, err)
		}
		var src struct {
			Inputs map[string]json.RawMessage `json:"inputs"`
		}
		if err := json.Unmarshal(srcRaw, &src); err != nil {
			return nil, fmt.Errorf("component library source %s: %w", c.Source, err)
		}
		inputs := src.Inputs
		if len(inputs) == 0 {
			// Native sources carry the inputs document at the top level
			// (kind/templateKey/card/fps) — no {inputs} wrapper.
			if err := json.Unmarshal(srcRaw, &inputs); err != nil {
				return nil, fmt.Errorf("component library source %s: %w", c.Source, err)
			}
		}
		if len(inputs) == 0 {
			return nil, fmt.Errorf("component library source %s carries no inputs", c.Source)
		}
		keys := make([]string, 0, len(inputs))
		for k := range inputs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		// Decode into the Entry's own shape through JSON so the struct
		// tags stay the single definition of the mirror's wire form.
		patch, _ := json.Marshal(c)
		var e Entry
		if err := json.Unmarshal(patch, &e); err != nil {
			return nil, fmt.Errorf("component library manifest: components[%d]: %w", i, err)
		}
		e.InputKeys = keys
		if schema, ok := schemas[c.DefinitionRef]; ok {
			if len(schema) == 0 || schema[0] != '{' {
				return nil, fmt.Errorf("component library schemas.json: %s is not a JSON object", c.DefinitionRef)
			}
			e.InputSchema = schema
		}
		lib.Components = append(lib.Components, e)
	}
	if _, err := Parse(mustJSON(lib)); err != nil {
		return nil, err
	}
	out, err := json.MarshalIndent(lib, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// FindLibraryDir walks up from start until it finds
// tovideo/component-library/manifest.json; ok=false when the library is not
// reachable (a product checkout that does not carry tovideo).
func FindLibraryDir(start string) (string, bool) {
	// A relative start must become absolute first: filepath.Dir(".") is ".",
	// so walking up from a relative path terminates at once and never
	// reaches the ancestors that hold the library (every test using this
	// skipped silently until that was found — the drift gate included).
	abs, err := filepath.Abs(start)
	if err != nil {
		return "", false
	}
	dir := abs
	for {
		candidate := filepath.Join(dir, "tovideo", "component-library")
		if _, err := os.Stat(filepath.Join(candidate, "manifest.json")); err == nil {
			return candidate, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("component library declaration: %v", err))
	}
	return b
}
