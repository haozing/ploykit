package scriptgen

import (
	"fmt"

	videoapp "myproduct/internal/video/app"
	"myproduct/internal/video/app/effects"
)

// DefaultMotion is the template pipeline's resting look: a plain fade both
// ways, which is what windowFades produced before the registry existed.
func DefaultMotion() videoapp.Motion {
	return videoapp.Motion{Enter: "fadeIn", Exit: "fadeOut"}
}

// registry is the loaded effects registry. It is a package-level value rather
// than a parameter because every compose in a process must see the same
// recipes: an effect that means two things in one process is not an effect.
// Loaded once at init from the embedded registry.json; a registry that does
// not load is a build error, not a runtime one (see effects_test.go).
var registry = mustLoad()

func mustLoad() *effects.Registry {
	r, err := effects.Default()
	if err != nil {
		panic("scriptgen: " + err.Error())
	}
	return r
}

// Validate checks that the motion names effects the registry knows and that
// their params are legal. It runs at compose so a bad name fails the
// request, and is also exported for callers that want to check earlier.
func ValidateMotion(m videoapp.Motion) error {
	if m.Enter != "" {
		e, ok := registry.Get(m.Enter)
		if !ok {
			return inval(fmt.Sprintf("motion.enter: 未知效果「%s」——可用：%v", m.Enter, registry.Names()))
		}
		if _, err := e.Resolve(m.EnterParam); err != nil {
			return inval("motion.enter: " + err.Error())
		}
	}
	if m.Exit != "" {
		e, ok := registry.Get(m.Exit)
		if !ok {
			return inval(fmt.Sprintf("motion.exit: 未知效果「%s」——可用：%v", m.Exit, registry.Names()))
		}
		if _, err := e.Resolve(m.ExitParam); err != nil {
			return inval("motion.exit: " + err.Error())
		}
	}
	return nil
}

// cardMotion expands the composition's motion onto one element of one card
// and returns the animations to append. The element's window is the card's
// window (Apply has already written it); the expander pins enter to the
// window's first frame and exit so that it ends on the last.
//
// Three rules, each learned from a render:
//   - the FIRST card does not get an enter effect. A fromTo anchored at
//     frame 0 renders its from-state at seek(0) (a faded-in first card would
//     be transparent at F0; a popped-in one would be at 60% scale on the
//     poster frame), so the opening card is simply there.
//   - the LAST card does not get an exit effect. Nothing comes after it to
//     dissolve into, so an exit only fades the picture to the bare canvas and
//     the film ends on black (measured: the last 4 frames at luma 0-6).
//   - a window of ≤1 frame has no room to animate; both sides are skipped.
//
// Node elements are skipped entirely: IR validation forbids host animations
// on type=node (their motion lives in the package). The registry's "node"
// appliesTo is therefore a statement about what WILL be legal once the
// package carries exits, not what Expand may write today.
func cardMotion(el *videoapp.Element, cardIndex, cardCount int, win [2]int, m videoapp.Motion, canvas videoapp.Meta) ([]videoapp.ElementAnimation, error) {
	if el.Type == videoapp.ElementNode {
		return nil, nil
	}
	if win[1]-win[0] <= 1 {
		return nil, nil
	}
	typ := "shape"
	switch el.Type {
	case videoapp.ElementText:
		typ = "text"
	case videoapp.ElementImage:
		typ = "image"
	}
	p := effects.Placement{ID: el.ID, Type: typ, X: el.X, Y: el.Y, Start: win[0], End: win[1]}
	var out []videoapp.ElementAnimation

	// The stage rule: an element that covers the whole canvas is the card's
	// paper, not an actor on it. It must not scale or move — a popped-in
	// background shrinks to 60% and shows the bare canvas around it, and
	// while it is semi-transparent every colour under it bleeds through
	// (measured: the end card's full-frame yellow bg under popIn read as a
	// dark red frame for 14 frames). The stage may only fade, so that is the
	// one effect it gets whichever enter/exit the card's actors use.
	if isStage(el, canvas) {
		return stageFade(el.ID, cardIndex, cardCount, win, m)
	}

	if m.Enter != "" && cardIndex > 0 {
		e, _ := registry.Get(m.Enter)
		x, err := effects.Expand(e, effects.Enter, p, m.EnterParam)
		if err != nil {
			return nil, inval(fmt.Sprintf("motion.enter %s on %s: %v", m.Enter, el.ID, err))
		}
		out = append(out, x.Animations...)
	}
	if m.Exit != "" && cardIndex < cardCount-1 {
		e, _ := registry.Get(m.Exit)
		x, err := effects.Expand(e, effects.Exit, p, m.ExitParam)
		if err != nil {
			return nil, inval(fmt.Sprintf("motion.exit %s on %s: %v", m.Exit, el.ID, err))
		}
		out = append(out, x.Animations...)
	}
	return out, nil
}

// isStage reports whether an element is the card's full-canvas paper.
func isStage(el *videoapp.Element, canvas videoapp.Meta) bool {
	if el.Type != videoapp.ElementShape || el.W <= 0 || el.H <= 0 {
		return false
	}
	const tolerance = 2 // evenUp() may round a dimension up by 1px
	return el.X <= tolerance && el.Y <= tolerance &&
		el.W >= float64(canvas.Width)-tolerance && el.H >= float64(canvas.Height)-tolerance
}

// stageFade is the one motion the stage gets: it fades IN, and never out.
//
// Two semi-transparent layers do not add up to one opaque one. CSS compositing
// gives a1 + a2*(1-a1): a card's bg at 0.77 under the next card's at 0.23 is
// 0.823 opaque, and the missing 0.177 is the bare black canvas — measured as
// a 43-luma dip over the 12-frame cut on every theme (the render gate's first
// catch). So the stage does not cross-fade at all. The next card's bg fades in
// OVER the previous card's bg, which stays fully opaque until its window
// closes — by which time it is completely covered. bg*a + bg*1*(1-a) = bg,
// on every frame.
//
// The actors (titles, shapes, images) cross-fade as usual: they sit on an
// opaque stage, so their own transparency never shows the canvas.
func stageFade(id string, cardIndex, cardCount int, win [2]int, m videoapp.Motion) ([]videoapp.ElementAnimation, error) {
	const stageFadeFrames = 12
	// the first card's stage is simply there (a fade anchored at frame 0
	// renders its from-state — transparent — on the poster frame)
	if cardIndex == 0 {
		return nil, nil
	}
	// a composition with no enter motion keeps its hard cut: no fade either way
	if m.Enter == "" {
		return nil, nil
	}
	p := effects.Placement{ID: id, Type: "shape", Start: win[0], End: win[1]}
	x, err := effects.Expand(mustEffect("fadeIn"), effects.Enter, p, map[string]float64{"duration": stageFadeFrames})
	if err != nil {
		return nil, inval("stage fade-in: " + err.Error())
	}
	return x.Animations, nil
}

func mustEffect(name string) *effects.Effect {
	e, ok := registry.Get(name)
	if !ok {
		panic("scriptgen: registry is missing " + name)
	}
	return e
}

// EffectsMenu projects the registry for the templates/MCP surface.
func EffectsMenu() []effects.Menu { return registry.Menu() }

// EffectsCatalog projects the registry into the service's row type, for
// main.go to inject as the GET /api/video/effects source.
func EffectsCatalog() []videoapp.EffectCatalogEntry {
	menu := EffectsMenu()
	out := make([]videoapp.EffectCatalogEntry, 0, len(menu))
	for _, m := range menu {
		params := make(map[string]videoapp.EffectParamInfo, len(m.Params))
		for k, p := range m.Params {
			params[k] = videoapp.EffectParamInfo{Type: p.Type, Default: p.Default, Min: p.Min, Max: p.Max}
		}
		out = append(out, videoapp.EffectCatalogEntry{Name: m.Name, Phase: m.Phase, Summary: m.Summary, Target: m.Target, AppliesTo: m.AppliesTo, Params: params})
	}
	return out
}

// MotionRecipes adapts the effects registry to the SceneSpec lowering's
// motion port (videoapp.MotionRecipes; delivery audit R-08). A recipe name
// expands to the atoms its definition names — popIn is a scaleIn + fadeIn,
// riseIn a move + fadeIn — and a name the registry does not know is an
// error. The lowering used to render every name as a fade.
type MotionRecipes struct{}

// MotionNames lists the registry's recipes in declaration order.
func (MotionRecipes) MotionNames() []string { return registry.Names() }

// ExpandMotion expands one recipe onto one element window.
func (MotionRecipes) ExpandMotion(name, phase string, el videoapp.MotionPlacement, durationFrames int) ([]videoapp.ElementAnimation, error) {
	e, ok := registry.Get(name)
	if !ok {
		return nil, fmt.Errorf("unknown motion recipe %q (known: %v)", name, registry.Names())
	}
	var ph effects.Phase
	switch phase {
	case videoapp.MotionPhaseEnter:
		ph = effects.Enter
	case videoapp.MotionPhaseExit:
		ph = effects.Exit
	default:
		return nil, fmt.Errorf("unknown motion phase %q", phase)
	}
	var overrides map[string]float64
	if durationFrames > 0 {
		if _, has := e.Params["duration"]; has {
			overrides = map[string]float64{"duration": float64(durationFrames)}
		}
	}
	x, err := effects.Expand(e, ph, effects.Placement{
		ID: el.ID, Type: el.Type, X: el.X, Y: el.Y, Start: el.Start, End: el.End,
	}, overrides)
	if err != nil {
		return nil, err
	}
	return x.Animations, nil
}

var _ videoapp.MotionRecipes = MotionRecipes{}
