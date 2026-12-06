package videoapp

// Style equality is by VALUE (delivery audit r3, T3-03). StyleProfile carries
// a *TempoSegment, so Go's == compares the pointer's ADDRESS: a Tempo style
// that went through the canonical clone, an HTTP body, a JSON round trip or
// a database row never equaled its own origin — and the automatic variant
// lookup, which compared the scene's style to each candidate's with ==,
// answered "no matching variant" for a perfectly matching Tempo style
// (reproduced by the audit through SceneSpec.Clone()).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"math"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"io/fs"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStyleProfileEqualIsByValue(t *testing.T) {
	origin := tempoStyle("slow", 120, 4, 0)

	t.Run("same content, another address", func(t *testing.T) {
		twin := tempoStyle("slow", 120, 4, 0)
		require.False(t, origin == twin, "the premise: == reads two equal tempo segments as different (pointer addresses)")
		assert.True(t, origin.Equal(twin))
	})

	t.Run("JSON round trip", func(t *testing.T) {
		raw, err := json.Marshal(origin)
		require.NoError(t, err)
		var back StyleProfile
		require.NoError(t, json.Unmarshal(raw, &back))
		assert.False(t, origin == back)
		assert.True(t, origin.Equal(back), "a posted or re-read profile equals its origin")
	})

	t.Run("canonical clone of a spec", func(t *testing.T) {
		spec := validSceneSpec()
		spec.Components = nil
		styled := origin
		spec.Style = &styled
		clone, err := spec.Clone()
		require.NoError(t, err)
		require.NotNil(t, clone.Style)
		assert.True(t, styled.Equal(*clone.Style), "Clone() is the path every recompose takes")
	})

	for name, mutate := range map[string]func(p *StyleProfile){
		"another BPM":           func(p *StyleProfile) { p.Motion.Tempo.BPM = 121 },
		"another start frame":   func(p *StyleProfile) { p.Motion.Tempo.StartFrame = 12 },
		"another beats per bar": func(p *StyleProfile) { p.Motion.Tempo.BeatsPerBar = 3 },
		"another segment id":    func(p *StyleProfile) { p.Motion.Tempo.ID = "fast" },
		"no tempo at all":       func(p *StyleProfile) { p.Motion.Tempo = nil },
		"another accent":        func(p *StyleProfile) { p.Visual.Accent = "#FFFFFF" },
		"another type scale":    func(p *StyleProfile) { p.Typography.Scale = 2 },
	} {
		t.Run("differs by "+name, func(t *testing.T) {
			other := origin
			other.Motion.Tempo = &TempoSegment{ID: origin.Motion.Tempo.ID, StartFrame: origin.Motion.Tempo.StartFrame,
				BPM: origin.Motion.Tempo.BPM, BeatsPerBar: origin.Motion.Tempo.BeatsPerBar}
			mutate(&other)
			assert.False(t, origin.Equal(other), "a different token is a different style")
		})
	}

	t.Run("a profile that cannot be hashed equals nothing, itself included", func(t *testing.T) {
		broken := midnightProfile()
		broken.Typography.Scale = math.NaN()
		assert.False(t, broken.Equal(broken))
		assert.True(t, broken.Constrains(), "and it is never mistaken for 'no style'")
	})

	t.Run("the zero profile constrains nothing", func(t *testing.T) {
		assert.False(t, StyleProfile{}.Constrains())
		assert.True(t, StyleProfile{}.Equal(StyleProfile{}))
		assert.True(t, origin.Constrains())
	})
}

// TestAutoLookupTempoStyleMatchesAfterClone: the audit's reproduction. An
// ordinary component compiled under a Tempo style is found by a spec whose
// style is the same profile after Clone() — and found again when the same
// tokens arrive through JSON. Before the fix both were a miss.
func TestAutoLookupTempoStyleMatchesAfterClone(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	repo := &listingRepo{fakeSourceRepo: *newFakeSourceRepo()}
	v := seedVariant(t, repo, store, "ws", "v-tempo-style", tempoStyle("slow", 120, 4, 0),
		Viewport{Width: 1080, Height: 1920}, 30)

	ci := ComponentInstance{ID: "hero", DefinitionRef: "hero-title@3", X: 0, Y: 0, Z: 2, AtFrame: intp(0)}

	build := func(mutate func(styled *StyleProfile)) SceneSpec {
		styled := tempoStyle("slow", 120, 4, 0)
		mutate(&styled)
		spec := validSceneSpec()
		spec.Components = nil
		spec.Style = &styled
		return spec
	}

	// Through the canonical clone (the path every recompose takes).
	spec := build(func(*StyleProfile) {})
	clone, err := spec.Clone()
	require.NoError(t, err)
	els, err := lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &clone)
	require.NoError(t, err, "a Tempo style must match its own compiled variants after Clone()")
	require.Equal(t, v.ID, els[0].Node.VariantID)

	// Through a JSON round trip (the HTTP body / the stored spec).
	raw, err := json.Marshal(spec)
	require.NoError(t, err)
	var posted SceneSpec
	require.NoError(t, json.Unmarshal(raw, &posted))
	els, err = lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &posted)
	require.NoError(t, err)
	require.Equal(t, v.ID, els[0].Node.VariantID)

	// The comparison is still a constraint: another tempo is another style.
	other := build(func(styled *StyleProfile) { styled.Motion.Tempo.BPM = 150 })
	_, err = lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &other)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no published, visually reviewed variant of definition")

	// An ordinary component is NOT bound to a tempo identity by its style:
	// under the scene's fast segment (150 BPM) it still embeds — the tempo
	// identity rule is for declared beat-locked loops only (delivery audit
	// R-05), and value equality must not sneak it back in.
	fastScene := segmentSpec("fast")
	fastScene.Style = posted.Style
	els, err = lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &fastScene)
	require.NoError(t, err, "an ordinary component compiled under a Tempo style is reused under another segment")
	require.Equal(t, v.ID, els[0].Node.VariantID)
}

// TestAutoLookupBeatLockedLoopMatchesClonedStyle: a declared beat-locked loop
// is found by value-equal style AND still checked for segment identity — the
// loop compiled for the slow segment is the candidate under slow, and is not
// reused under fast.
func TestAutoLookupBeatLockedLoopMatchesClonedStyle(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	repo := &listingRepo{fakeSourceRepo: *newFakeSourceRepo()}
	loop := seedVariant(t, repo, store, "ws", "v-loop", tempoStyle("slow", 120, 4, 0),
		Viewport{Width: 1080, Height: 1920}, 30)
	store.putManifest(loop.ManifestKey, "ws", remediationNodeHash, 90, 30, loop.Viewport, nil, true)

	ci := ComponentInstance{ID: "loop", DefinitionRef: "hero-title@3", X: 0, Y: 0, Z: 2, AtFrame: intp(0), Segment: "slow"}
	styled := tempoStyle("slow", 120, 4, 0)
	scene := segmentSpec("slow")
	scene.Style = &styled
	clone, err := scene.Clone()
	require.NoError(t, err)

	els, err := lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &clone)
	require.NoError(t, err, "the loop's own style, cloned, still selects the loop")
	require.Equal(t, loop.ID, els[0].Node.VariantID)

	// Same style, another segment: the loop is not reused across tempos.
	fast := clone
	ci.Segment = "fast"
	_, err = lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &fast)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no published, visually reviewed variant of definition",
		"segment identity is still enforced for a beat-locked loop")
}

// TestStyleProfilesAreNeverComparedByAddress guards the rule itself: in the
// package's production code no `==` / `!=` reads a style profile (or a
// tempo segment) as an operand — the pointer inside makes that an address
// comparison. Compare with StyleProfile.Equal.
func TestStyleProfilesAreNeverComparedByAddress(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(info fs.FileInfo) bool {
		return !strings.HasSuffix(info.Name(), "_test.go")
	}, 0)
	require.NoError(t, err)
	require.Len(t, pkgs, 1)
	// A profile (or its tempo segment) named as a whole: `style`, `x.Style`,
	// `x.Style.Motion.Tempo`. Against nil is the legitimate presence check;
	// against anything else that is not a plain literal it is an address
	// comparison.
	styleOperand := regexp.MustCompile(`^(style|(?:\w+\.)*\w*\.Style|(?:\w+\.)*Tempo)$`)
	plainLiteral := regexp.MustCompile(`^nil$|^"|^\d|^true$|^false$`)
	text := func(expr ast.Expr) string {
		var buf bytes.Buffer
		require.NoError(t, printer.Fprint(&buf, fset, expr))
		return buf.String()
	}
	var hits []string
	for _, file := range pkgs {
		for name, astFile := range file.Files {
			ast.Inspect(astFile, func(node ast.Node) bool {
				bin, ok := node.(*ast.BinaryExpr)
				if !ok || (bin.Op != token.EQL && bin.Op != token.NEQ) {
					return true
				}
				for _, pair := range [][2]ast.Expr{{bin.X, bin.Y}, {bin.Y, bin.X}} {
					side, other := text(pair[0]), text(pair[1])
					if styleOperand.MatchString(side) && !plainLiteral.MatchString(other) {
						hits = append(hits, fmt.Sprintf("%s:%d: %s %s %s", filepath.Base(name),
							fset.Position(bin.Pos()).Line, side, bin.Op, other))
					}
				}
				return true
			})
		}
	}
	assert.Empty(t, hits, "a style profile compared with ==/!= compares a pointer address; use StyleProfile.Equal")
}
