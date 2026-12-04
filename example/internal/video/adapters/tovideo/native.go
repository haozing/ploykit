// Native go-ir compile lane (delivery audit P1-02 §4.1): native components
// compile INSIDE the Go adapter — template.Get + template.Apply produce the
// canonical IR snapshot directly; NO Node CLI, NO TOVIDEO_COMPILER_* env and
// NO launcher process is ever involved on this lane.
//
// Implementation choice (vs the alternative of reusing
// app/scene_spec.go's lowerSceneDefault output as the snapshot): the
// adapter may import the template package (the app → template edge is the
// one that would close a cycle), so the compiler can call the template
// layer's REAL IR generation instead of reconstructing a SceneSpec-shaped
// proxy and hoping its lowering matches. The adapter-level call site also
// keeps the theme resolution explicit at the compile boundary
// (StyleProfile.Name → template.GetTheme), which is where the plan's
// "styles travel, never guessed" rule belongs. What app keeps is the
// RESTORE side: lowerComponentInstance reads the stored snapshot back as
// native elements (scene_spec.go), so compile and lower never duplicate the
// geometry logic — Apply produces it once, storage carries it verbatim.
//
// The native/ source shape (tovideo/component-library/native/*.json) is
// {kind:"native", templateKey, card:{role,title,body,items,values,imageKey}, fps}.
// inputs IS that document; the adapter parses the card out of it (its own
// DTO — template.Card's fields carry no JSON tags, so the wire shape is the
// component library's contract, not the Go struct's).
//
// Constraints honored: template.Apply bakes geometry for the template's own
// canvas (1080×1920), so a viewport that disagrees with it is refused (a
// mismatch would silently distort every element box — re-layout is
// template-layer work, not adapter improvisation). fps passes straight
// through (Apply does not read Template.FPS; the card window derives from
// the variant's fps). The snapshot is canonical JSON; its semantic hash is
// the variant's bundleHash and its raw-byte sha256 the bytes twin — the
// same integrity pair the import lane (verifyVariantArtifact) re-verifies
// for go-ir artifacts.
package tovideo

import (
	"context"
	"encoding/json"
	"fmt"

	videoapp "myproduct/internal/video/app"
	"myproduct/internal/video/app/template"
)

// nativeCardFrames is the composition length of one template card. One card
// IS the variant's whole world; three seconds @30fps = 90 frames matches the
// builtin layouts' single-card window contract (window [0, frames-1],
// inclusive end).
const nativeCardFrames = 90

// nativeCardDurationSec is the meta duration that keeps the snapshot's
// DurationFrames(meta) ≥ the card window's end frame (the IR Validate bound:
// endFrame ≤ DurationFrames), with the same snap-tolerance shape the app's
// single-source formula uses.
const nativeCardDurationSec = 3

// nativeSourceDoc is the wire shape of a native ComponentSource.Inputs
// (component-library native/ JSON: snake_case keys).
type nativeSourceDoc struct {
	Kind        string        `json:"kind"`
	TemplateKey string        `json:"templateKey"`
	Card        nativeCardDoc `json:"card"`
	FPS         int           `json:"fps"`
}

// nativeCardDoc mirrors the library's card object (lowercase wire keys).
type nativeCardDoc struct {
	Role     string    `json:"role"`
	Title    string    `json:"title"`
	Body     string    `json:"body"`
	Items    []string  `json:"items"`
	Values   []float64 `json:"values"`
	ImageKey string    `json:"imageKey"`
}

// nativeThemeKey resolves the theme the snapshot renders under: the style
// profile's Name is the explicit native-theme mapping (Task 9 rule: names
// travel through StyleProfile.Name — the builtin layouts' own channel);
// unknown or empty names are refused, never silently defaulted to ink.
func nativeThemeKey(style videoapp.StyleProfile) (string, error) {
	if style.Name == "" {
		return "", fmt.Errorf("native compile: style profile carries no name — the native theme key must travel in style.name (ink|midnight|vigoro|pastel), never guessed")
	}
	if _, ok := template.GetTheme(style.Name); !ok {
		return "", fmt.Errorf("native compile: unknown native theme %q (valid: ink|midnight|vigoro|pastel)", style.Name)
	}
	return style.Name, nil
}

// compileNative lowers one native source into a canonical go-ir snapshot
// through template.Apply. It is the ComponentCompiler implementation for
// ComponentNative: pure Go, no process, no env dependency.
func compileNative(_ context.Context, source videoapp.ComponentSource,
	style videoapp.StyleProfile, viewport videoapp.Viewport, fps int) ([]byte, string, error) {
	var doc nativeSourceDoc
	if len(source.Inputs) == 0 {
		return nil, "", fmt.Errorf("native compile: inputs must carry the {kind,templateKey,card,fps} document")
	}
	if err := json.Unmarshal(source.Inputs, &doc); err != nil {
		return nil, "", fmt.Errorf("native compile: inputs: %w", err)
	}
	if doc.TemplateKey == "" {
		doc.TemplateKey = doc.Card.Role // the library files carry both; role is the semantic key
	}
	tpl, ok := template.Get(doc.TemplateKey)
	if !ok {
		return nil, "", fmt.Errorf("native compile: unknown templateKey %q (valid: cover|listicle|feature|chart|quote|endcard)", doc.TemplateKey)
	}
	themeKey, err := nativeThemeKey(style)
	if err != nil {
		return nil, "", err
	}
	th, _ := template.GetTheme(themeKey)
	// Geometry guard: Apply bakes element boxes for the template's own
	// canvas; a different viewport would lie about every x/y/w/h. The
	// variant identity already discriminates on viewport, so a re-layout
	// request is a NEW variant compiled under a template that owns that
	// canvas — not a distortion of this one.
	if int(viewport.Width) != tpl.CanvasW || int(viewport.Height) != tpl.CanvasH {
		return nil, "", fmt.Errorf(
			"native compile: viewport %vx%v does not match template %s's canvas %dx%d — native templates bake geometry for their own canvas; choose a matching viewport",
			viewport.Width, viewport.Height, tpl.Key, tpl.CanvasW, tpl.CanvasH)
	}
	card := template.Card{
		Role:     doc.Card.Role,
		Title:    doc.Card.Title,
		Body:     doc.Card.Body,
		Items:    doc.Card.Items,
		Values:   doc.Card.Values,
		ImageKey: doc.Card.ImageKey,
	}
	// The card window [0, nativeCardFrames-1] is inclusive of the end — the
	// app's window contract ([StartFrame+1, EndFrame] visible). DurationSec
	// is pinned so DurationFrames(meta) == nativeCardFrames at every valid
	// fps (exactly frames/fps seconds; the meta formula snaps float noise).
	elems, err := template.Apply(tpl, th, card, 1, 1, [2]int{0, nativeCardFrames - 1})
	if err != nil {
		return nil, "", fmt.Errorf("native compile: template.Apply: %w", err)
	}
	ir := videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta: videoapp.Meta{
			FPS:         fps,
			Width:       tpl.CanvasW,
			Height:      tpl.CanvasH,
			DurationSec: float64(nativeCardFrames) / float64(fps),
		},
		Elements: elems,
	}
	snapshot, err := canonicalIRSnapshot(ir)
	if err != nil {
		return nil, "", fmt.Errorf("native compile: canonical snapshot: %w", err)
	}
	return []byte(snapshot), themeKey, nil
}

// irJSON / canonicalIRSnapshot serialize one IR into the canonical JSON the
// hash formulas consume (no channels/funcs on the struct; a marshal failure
// is a struct-contract bug and surfaces as the error it is).
func irJSON(ir videoapp.IR) ([]byte, error) { return json.Marshal(ir) }

func canonicalIRSnapshot(ir videoapp.IR) (string, error) {
	b, err := irJSON(ir)
	if err != nil {
		return "", err
	}
	return videoapp.CanonicalBundleJSON(b)
}

// nativeVariantManifest builds the .variant.json sidecar for one native
// compile: artifact kind, identity, viewport/fps and the resolved theme.
func nativeVariantManifest(v videoapp.ComponentVariant, semanticHash, themeKey string) ([]byte, error) {
	manifest := videoapp.ComponentVariantManifest{
		ManifestVersion:   videoapp.ManifestVersionV1,
		ArtifactKind:      videoapp.ArtifactKindGoIR,
		SourceHash:        v.SourceHash,
		VariantHash:       v.VariantHash,
		BundleHash:        semanticHash,
		BundleBytesSHA256: v.BundleBytesSHA256,
		Viewport:          v.Viewport,
		FPS:               v.FPS,
		Theme:             themeKey,
	}
	b, err := json.Marshal(manifest)
	if err != nil {
		return nil, fmt.Errorf("native compile: variant manifest: %w", err)
	}
	return b, nil
}
