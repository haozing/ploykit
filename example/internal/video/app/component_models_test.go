package videoapp

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// Plan Task 4 Step 1 tests: schema/hash identity contracts, written BEFORE
// the DTO/hash implementation (TDD — these failed with "undefined:
// ComponentSource / StyleProfile / DeriveVariant" first, see closeout).

// inkStyle is this file's light counterpart of midnightStyle() (the §22.1
// shared fixture): the plan's Task 4 test sketches style the same source
// with "ink@1" vs "midnight@1", so the discriminating axis is the style
// tokens, not the fixture name registry.
func inkStyle() StyleProfile {
	s := midnightStyle()
	s.Name = "ink"
	s.Version = "1"
	s.Node = NodeStyleRef{Name: "hero-title", Version: "3"}
	s.Visual.Background = "#FFFFFF"
	s.Visual.Text = "#111827"
	s.Visual.Accent = "#FF3D8A"
	s.Visual.Surface = "#F9FAFB"
	s.Motion.Mood = "crisp"
	return s
}

// TestComponentSourceHash pins the source identity formula (plan Task 4
// Step 2): sha256(canonicalJSON(definitionRef+kind+inputs+context)). The
// hash must be canonical — key order inside inputs/context never moves it —
// and must cover every identity-bearing field.
func TestComponentSourceHash(t *testing.T) {
	base := validComponentSource()
	if err := base.ComputeSourceHash(); err != nil {
		t.Fatalf("ComputeSourceHash: %v", err)
	}
	if len(base.SourceHash) != 64 || strings.ToLower(base.SourceHash) != base.SourceHash {
		t.Fatalf("source hash must be 64 lowercase hex chars, got %q", base.SourceHash)
	}

	// Canonical rule: the same content with re-ordered JSON keys hashes
	// identically (no Go map order, no byte-order dependence).
	reordered := base
	reordered.Inputs = json.RawMessage(`{"lines":2,"accentColor":"#FF3D8A","title":"春天"}`)
	reordered.Context.Assets = json.RawMessage(`{"background":"bg-dawn.png"}`)
	reordered.SourceHash = ""
	if err := reordered.ComputeSourceHash(); err != nil {
		t.Fatalf("ComputeSourceHash(reordered): %v", err)
	}
	if reordered.SourceHash != base.SourceHash {
		t.Fatalf("reordered JSON keys must not change the source hash: %s vs %s",
			base.SourceHash, reordered.SourceHash)
	}

	// Every identity field participates: inputs, seed (context),
	// definitionRef, kind. Changing any one of them must move the hash.
	mutants := []struct {
		name   string
		mutate func(*ComponentSource)
	}{
		{"inputs", func(s *ComponentSource) {
			s.Inputs = json.RawMessage(`{"title":"秋天","accentColor":"#FF3D8A","lines":2}`)
		}},
		{"context seed", func(s *ComponentSource) { s.Context.Seed = 43 }},
		{"context algorithm set", func(s *ComponentSource) { s.Context.AlgorithmSetVersion = "as-2027-01" }},
		{"context measurements", func(s *ComponentSource) { s.Context.Measurements = json.RawMessage(`{"safeArea":[72,72]}`) }},
		{"definitionRef", func(s *ComponentSource) { s.DefinitionRef = "hero-title@4" }},
		{"kind", func(s *ComponentSource) { s.Kind = ComponentNode }},
	}
	for _, m := range mutants {
		s := base
		s.SourceHash = ""
		m.mutate(&s)
		if err := s.ComputeSourceHash(); err != nil {
			t.Fatalf("%s: ComputeSourceHash: %v", m.name, err)
		}
		if s.SourceHash == base.SourceHash {
			t.Fatalf("%s: mutation must change the source hash", m.name)
		}
	}

	// Style/viewport are variant identity, not source identity.
	styled := base
	styled.ComputeSourceHash()
	if styled.SourceHash != base.SourceHash {
		t.Fatal("source identity must not depend on style or viewport")
	}

	// Invalid JSON inputs are rejected at hash time, not silently hashed.
	bad := base
	bad.Inputs = json.RawMessage(`{"title":`)
	if err := bad.ComputeSourceHash(); err == nil {
		t.Fatal("invalid JSON inputs must fail ComputeSourceHash")
	}
}

// TestVariantIdentityChangesWithStyleViewportAndSource is the plan Task 4
// Step 1 test: variant identity discriminates on style, viewport/fps and
// source, while source identity stays style-independent.
func TestVariantIdentityChangesWithStyleViewportAndSource(t *testing.T) {
	base := validComponentSource()
	a := variantFor(base, inkStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	b := variantFor(base, midnightStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	c := variantFor(base, inkStyle(), Viewport{Width: 1920, Height: 1080}, 30)
	if a.VariantHash == b.VariantHash || a.VariantHash == c.VariantHash || b.VariantHash == c.VariantHash {
		t.Fatal("variant identity is not discriminating")
	}
	if a.SourceHash != b.SourceHash {
		t.Fatal("source identity must not depend on style")
	}
	if len(a.VariantHash) != 64 {
		t.Fatalf("variant hash must be 64 hex chars, got %q", a.VariantHash)
	}

	// The remaining identity axes from the plan formula: fps, consumer
	// profile and the source itself.
	fpsB := variantFor(base, inkStyle(), Viewport{Width: 1080, Height: 1920}, 60)
	if fpsB.VariantHash == a.VariantHash {
		t.Fatal("fps must participate in variant identity")
	}
	profileB := a
	profileB.ConsumerProfile = "reference-svg-v9@2"
	profileB.VariantHash = ""
	if err := profileB.ComputeVariantHash(); err != nil {
		t.Fatalf("ComputeVariantHash: %v", err)
	}
	if profileB.VariantHash == a.VariantHash {
		t.Fatal("consumer profile must participate in variant identity")
	}
	otherSource := base
	otherSource.Context.Seed = 7
	otherSource.SourceHash = ""
	if err := otherSource.ComputeSourceHash(); err != nil {
		t.Fatalf("ComputeSourceHash: %v", err)
	}
	d := variantFor(otherSource, inkStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	if d.VariantHash == a.VariantHash || d.SourceHash == a.SourceHash {
		t.Fatal("a different source must produce a different variant identity")
	}

	// Determinism: identical inputs → identical hash (stable, not random).
	again := variantFor(base, inkStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	if again.VariantHash != a.VariantHash {
		t.Fatal("variant identity must be deterministic")
	}

	// DeriveVariant fills the draft defaults the plan fixes for Task 4.
	if a.Status != VariantStatusDraft {
		t.Fatalf("derived variant must default to draft, got %q", a.Status)
	}
	if a.ArtifactKind != ArtifactKindGoIR {
		t.Fatalf("native source derives go-ir, got %q", a.ArtifactKind)
	}
	nodeVariant := variantFor(ComponentSource{WorkspaceID: "ws", DefinitionRef: "loop@1", Kind: ComponentNode}, inkStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	if nodeVariant.ArtifactKind != ArtifactKindNodeBundle {
		t.Fatalf("node source derives node-bundle, got %q", nodeVariant.ArtifactKind)
	}
	freeVariant := variantFor(ComponentSource{WorkspaceID: "ws", DefinitionRef: "scene@1", Kind: ComponentFreeScene}, inkStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	if freeVariant.ArtifactKind != ArtifactKindNodeBundle {
		t.Fatalf("free-scene source derives node-bundle, got %q", freeVariant.ArtifactKind)
	}
}

// TestStyleProfileHash pins StyleProfile.Hash(): canonical JSON of the whole
// token set (Node canonical rules), discriminating on every token group,
// with the node style ref surfaced through NodeStyleRef().
func TestStyleProfileHash(t *testing.T) {
	base := midnightStyle()
	h1 := base.Hash()
	if len(h1) != 64 {
		t.Fatalf("style hash must be 64 hex chars, got %q", h1)
	}
	if h1 != midnightStyle().Hash() {
		t.Fatal("style hash must be deterministic")
	}
	// T10 fixture unification: midnightStyle() aliases midnightProfile() —
	// the two midnight constructions had drifted (the T4 body carried a
	// DEFINITION name, hero-title@3, in the style-ref slot and an easing
	// outside the IR whitelist). The style ref is a STYLE name now.
	if name, version := base.NodeStyleRef(); name != "editorial-mcp" || version != "1" {
		t.Fatalf("NodeStyleRef() = (%q, %q), want (editorial-mcp, 1)", name, version)
	}

	mutants := []struct {
		name   string
		mutate func(*StyleProfile)
	}{
		{"visual accent", func(s *StyleProfile) { s.Visual.Accent = "#00FF00" }},
		{"typography scale", func(s *StyleProfile) { s.Typography.Scale = 1.5 }},
		{"layout safe margin", func(s *StyleProfile) { s.Layout.SafeMargin = 72 }},
		{"motion easing", func(s *StyleProfile) { s.Motion.Easing = "ease-in-out" }},
		{"motion tempo", func(s *StyleProfile) {
			s.Motion.Tempo = &TempoSegment{ID: "hook", StartFrame: 0, BPM: 96, BeatsPerBar: 4, PhaseFrame: 0}
		}},
		{"node style ref", func(s *StyleProfile) { s.Node = NodeStyleRef{Name: "hero-title", Version: "4"} }},
	}
	for _, m := range mutants {
		s := midnightStyle()
		m.mutate(&s)
		if s.Hash() == h1 {
			t.Fatalf("%s: token mutation must change the style hash", m.name)
		}
	}

	// Non-finite token values cannot be canonically hashed: Hash() returns
	// the empty sentinel (documented) instead of garbage, and
	// ComputeVariantHash refuses it fail-closed.
	NaN := midnightStyle()
	NaN.Typography.Scale = math.NaN()
	if NaN.Hash() != "" {
		t.Fatal("non-finite tokens must yield the empty hash sentinel")
	}
	v := variantFor(validComponentSource(), midnightStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	v.Style.Typography.Scale = math.NaN()
	v.VariantHash = ""
	if err := v.ComputeVariantHash(); err == nil {
		t.Fatal("variant hash must refuse an unhashable style")
	}
}

// TestGoIRVariantKeys documents the go-ir storage-key semantics (plan Task 4
// Step 2): the variant manifest and the IR snapshot live at
// video/<ws>/variants/<variantHash>.variant.json / .ir.json. Task 4 stores
// these as FIELD VALUES only — no storagex write path is wired here.
func TestGoIRVariantKeys(t *testing.T) {
	v := variantFor(validComponentSource(), midnightStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	irKey, manifestKey := GoIRVariantKeys(v.WorkspaceID, v.VariantHash)
	if irKey != "video/ws-components/variants/"+v.VariantHash+".ir.json" {
		t.Fatalf("ir snapshot key = %q", irKey)
	}
	if manifestKey != "video/ws-components/variants/"+v.VariantHash+".variant.json" {
		t.Fatalf("variant manifest key = %q", manifestKey)
	}

	// Validate: a derived variant with its keys and snapshot passes. The
	// source ID arrives from the stored source row (DeriveVariant leaves
	// identity assignment to the repository), so the post-PutSource state is
	// what Validate accepts.
	v.IRSnapshot = json.RawMessage(`{"meta":{"fps":30}}`)
	v.ManifestKey = manifestKey
	v.BundleKey = irKey
	v.SourceID = "0192c0de-0000-7000-8000-000000000001"
	if err := v.Validate(); err != nil {
		t.Fatalf("derived variant must validate: %v", err)
	}

	// Enum guards fail closed.
	badKind := v
	badKind.ArtifactKind = "node-bundle-with-js"
	if err := badKind.Validate(); err == nil {
		t.Fatal("unknown artifact kind must be rejected")
	}
	badStatus := v
	badStatus.Status = "approved"
	if err := badStatus.Validate(); err == nil {
		t.Fatal("unknown status must be rejected")
	}
	badViewport := v
	badViewport.Viewport = Viewport{Width: 0, Height: 100}
	if err := badViewport.Validate(); err == nil {
		t.Fatal("non-positive viewport must be rejected")
	}
	badFPS := v
	badFPS.FPS = 0
	if err := badFPS.Validate(); err == nil {
		t.Fatal("fps must be positive")
	}

	// Source validate mirrors the same discipline.
	src := validComponentSource()
	if err := src.Validate(); err == nil {
		t.Fatal("source without a computed hash must not validate yet")
	}
	if err := src.ComputeSourceHash(); err != nil {
		t.Fatalf("ComputeSourceHash: %v", err)
	}
	if err := src.Validate(); err != nil {
		t.Fatalf("computed source must validate: %v", err)
	}
	unknownKind := validComponentSource()
	unknownKind.Kind = ComponentKind("plugin")
	if err := unknownKind.Validate(); err == nil {
		t.Fatal("unknown component kind must be rejected")
	}
}
