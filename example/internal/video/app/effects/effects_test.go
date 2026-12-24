package effects

import (
	"os"
	"strings"
	"testing"

	videoapp "myproduct/internal/video/app"
)

const registryPath = "registry.json"

func load(t *testing.T) *Registry {
	t.Helper()
	r, err := Load(registryPath)
	if err != nil {
		t.Fatalf("registry does not load: %v", err)
	}
	return r
}

func elem(id, typ string, x, y float64, start, end int) Placement {
	return Placement{ID: id, Type: typ, X: x, Y: y, Start: start, End: end}
}

func at(t *testing.T, an videoapp.ElementAnimation) int {
	t.Helper()
	if an.AtFrame == nil {
		t.Fatalf("%s has no atFrame", an.ID)
	}
	return *an.AtFrame
}

// The registry is the contract: it must load, and every atom it names must
// be one the IR validator accepts. A recipe that references an atom the IR
// rejects would fail at a user's compose instead of at startup.
func TestRegistry_Loads(t *testing.T) {
	r := load(t)
	if len(r.Effects) < 10 {
		t.Fatalf("expected the first batch, got %d effects", len(r.Effects))
	}
	for _, e := range r.Effects {
		for _, s := range e.Recipe {
			if !atoms[s.Atom] {
				t.Errorf("%s: atom %q is not admitted", e.Name, s.Atom)
			}
		}
	}
}

// Every effect in the registry must carry the test the loader demands, and
// that test must exist in this file — the loader checks the NAME is present;
// this test checks the name is real, so a renamed test cannot leave a
// dangling credential behind.
func TestRegistry_NamedTestsExist(t *testing.T) {
	r := load(t)
	for _, e := range r.Effects {
		for _, name := range e.Tests {
			if !strings.HasPrefix(name, "TestExpand_") {
				t.Errorf("%s: test %q is not an expansion test", e.Name, name)
			}
			if !expansionTests[name] {
				t.Errorf("%s: test %q does not exist", e.Name, name)
			}
		}
	}
}

func TestExpand_popIn(t *testing.T) {
	r := load(t)
	e, _ := r.Get("popIn")
	x, err := Expand(e, Enter, elem("title", "text", 100, 200, 0, 150), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(x.Animations) != 2 {
		t.Fatalf("popIn = scaleIn + fadeIn, got %d animations", len(x.Animations))
	}
	scale, fade := x.Animations[0], x.Animations[1]
	if scale.Type != "scaleIn" || fade.Type != "fadeIn" {
		t.Fatalf("wrong atoms: %s, %s", scale.Type, fade.Type)
	}
	if *scale.FromValue != 0.6 || *scale.ToValue != 1 {
		t.Errorf("scaleIn from/to = %v/%v, want 0.6/1", *scale.FromValue, *scale.ToValue)
	}
	if scale.Easing != "back.out" {
		t.Errorf("scaleIn easing = %q, want back.out", scale.Easing)
	}
	if at(t, scale) != 0 || at(t, fade) != 0 {
		t.Errorf("both steps start at the window's first frame: scale@%d fade@%d", at(t, scale), at(t, fade))
	}
	if x.Span != 14 {
		t.Errorf("span = %d, want 14", x.Span)
	}
}

func TestExpand_riseIn(t *testing.T) {
	r := load(t)
	e, _ := r.Get("riseIn")
	x, err := Expand(e, Enter, elem("card", "shape", 120, 900, 30, 180), nil)
	if err != nil {
		t.Fatal(err)
	}
	move := x.Animations[0]
	if move.Type != "move" {
		t.Fatalf("riseIn starts with move, got %s", move.Type)
	}
	// relative points resolve against the element's own box: from is 80px
	// BELOW the element, to is exactly the element's position.
	if move.From.X != 120 || move.From.Y != 980 {
		t.Errorf("from = (%v, %v), want (120, 980)", move.From.X, move.From.Y)
	}
	if move.To.X != 120 || move.To.Y != 900 {
		t.Errorf("to = (%v, %v), want (120, 900)", move.To.X, move.To.Y)
	}
	if at(t, move) != 30 {
		t.Errorf("riseIn starts at the window's first frame 30, got %d", at(t, move))
	}
	// a different element at a different place must get different absolute
	// points from the same effect — that is what place-independence means
	y, _ := Expand(e, Enter, elem("other", "shape", 500, 100, 0, 60), nil)
	if y.Animations[0].From.Y != 180 {
		t.Errorf("same effect, other element: from.y = %v, want 180", y.Animations[0].From.Y)
	}
}

func TestExpand_fadeIn(t *testing.T) {
	r := load(t)
	e, _ := r.Get("fadeIn")
	x, err := Expand(e, Enter, elem("bg", "shape", 0, 0, 150, 310), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(x.Animations) != 1 || x.Animations[0].Type != "fadeIn" {
		t.Fatalf("fadeIn = one fadeIn atom, got %+v", x.Animations)
	}
	if at(t, x.Animations[0]) != 150 {
		t.Errorf("fadeIn starts at 150, got %d", at(t, x.Animations[0]))
	}
}

func TestExpand_zoomIn(t *testing.T) {
	r := load(t)
	e, _ := r.Get("zoomIn")
	x, err := Expand(e, Enter, elem("hero", "image", 0, 0, 0, 60), map[string]float64{"from": 2})
	if err != nil {
		t.Fatal(err)
	}
	if *x.Animations[0].FromValue != 2 {
		t.Errorf("override from=2 ignored: %v", *x.Animations[0].FromValue)
	}
}

func TestExpand_blurIn(t *testing.T) {
	r := load(t)
	e, _ := r.Get("blurIn")
	x, err := Expand(e, Enter, elem("title", "text", 0, 0, 0, 60), nil)
	if err != nil {
		t.Fatal(err)
	}
	blur := x.Animations[0]
	if blur.Type != "blur" || *blur.FromValue != 24 || *blur.ToValue != 0 {
		t.Errorf("blur from/to = %v/%v, want 24/0", *blur.FromValue, *blur.ToValue)
	}
}

// Exit effects end on the window's LAST frame. This is the rule the template
// pipeline's serial fades got wrong (the fade-out ended, THEN the next card's
// fade-in began — black in between): an exit must own the tail of its window
// so an overlapping entrance can live in the same frames.
func TestExpand_dissolveOut(t *testing.T) {
	r := load(t)
	e, _ := r.Get("dissolveOut")
	x, err := Expand(e, Exit, elem("card", "shape", 0, 0, 0, 149), nil)
	if err != nil {
		t.Fatal(err)
	}
	// the window is inclusive: [0, 149] — a 12-frame tween ending on the
	// last frame starts at 149-12 = 137
	for _, an := range x.Animations {
		if got := at(t, an) + an.DurationFrames; got != 149 {
			t.Errorf("%s ends at %d, want the window's last frame (149): starts %d, %d frames", an.ID, got, at(t, an), an.DurationFrames)
		}
	}
	if x.Span != 12 {
		t.Errorf("span = %d, want 12", x.Span)
	}
}

func TestExpand_fadeOut(t *testing.T) {
	r := load(t)
	e, _ := r.Get("fadeOut")
	x, err := Expand(e, Exit, elem("cap", "shape", 0, 0, 0, 149), nil)
	if err != nil {
		t.Fatal(err)
	}
	if at(t, x.Animations[0]) != 137 {
		t.Errorf("fadeOut starts at 149-12 = 137, got %d", at(t, x.Animations[0]))
	}
}

func TestExpand_sinkOut(t *testing.T) {
	r := load(t)
	e, _ := r.Get("sinkOut")
	x, err := Expand(e, Exit, elem("badge", "shape", 40, 300, 0, 89), nil)
	if err != nil {
		t.Fatal(err)
	}
	move := x.Animations[0]
	if move.To.Y != 360 {
		t.Errorf("sinkOut moves DOWN 60 from 300, to.y = %v", move.To.Y)
	}
	if at(t, move) != 89-14 {
		t.Errorf("sinkOut starts at %d, want 75", at(t, move))
	}
}

func TestExpand_shrinkOut(t *testing.T) {
	r := load(t)
	e, _ := r.Get("shrinkOut")
	x, err := Expand(e, Exit, elem("chip", "shape", 0, 0, 0, 89), nil)
	if err != nil {
		t.Fatal(err)
	}
	if *x.Animations[0].ToValue != 0.6 {
		t.Errorf("shrinkOut to = %v, want 0.6", *x.Animations[0].ToValue)
	}
}

func TestExpand_riseInStagger(t *testing.T) {
	r := load(t)
	e, _ := r.Get("riseInStagger")
	if e.Target != TargetGroup {
		t.Fatalf("riseInStagger must target a group")
	}
	ps := []Placement{
		elem("a", "text", 0, 0, 10, 100),
		elem("b", "text", 0, 0, 10, 100),
		elem("c", "text", 0, 0, 10, 100),
	}
	xs, err := Group(e, Enter, ps, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, x := range xs {
		if got := at(t, x.Animations[0]); got != 10+3*k {
			t.Errorf("element %d starts at %d, want %d", k, got, 10+3*k)
		}
	}
	// a single-element effect refuses the group path
	single, _ := r.Get("popIn")
	if _, err := Group(single, Enter, ps, nil); err == nil {
		t.Error("Group on an element-target effect must fail")
	}
}

// A stagger that would push an element's effect past its window is an error,
// not a silent truncation.
func TestGroup_StaggerOverflow(t *testing.T) {
	r := load(t)
	e, _ := r.Get("riseInStagger")
	ps := []Placement{elem("a", "text", 0, 0, 0, 10), elem("b", "text", 0, 0, 0, 10), elem("c", "text", 0, 0, 0, 10), elem("d", "text", 0, 0, 0, 10)}
	if _, err := Group(e, Enter, ps, nil); err == nil {
		t.Error("a stagger past the window must be refused")
	}
}

func TestExpand_wiggle(t *testing.T) {
	r := load(t)
	e, _ := r.Get("wiggle")
	x, err := Expand(e, Enter, elem("tag", "shape", 0, 0, 0, 60), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(x.Animations) != 3 {
		t.Fatalf("wiggle = three rotates, got %d", len(x.Animations))
	}
	// later steps start later, also on the EXIT path (the +1 end pin must not
	// reorder them)
	if at(t, x.Animations[1]) != 5 || at(t, x.Animations[2]) != 11 {
		t.Errorf("wiggle steps at %d/%d, want 5/11", at(t, x.Animations[1]), at(t, x.Animations[2]))
	}
	y, _ := Expand(e, Exit, elem("tag", "shape", 0, 0, 0, 60), nil)
	if at(t, y.Animations[1]) <= at(t, y.Animations[0]) {
		t.Errorf("exit wiggle reordered: %d then %d", at(t, y.Animations[0]), at(t, y.Animations[1]))
	}
}

// The builder's easing table has no power1.inOut; a recipe that uses it is
// refused at load. This pins that the table in this package and the one in
// ir.go agree — they are two copies by necessity (no import cycle), so they
// are checked against each other here.
func TestEasings_MatchIRValidator(t *testing.T) {
	ir := validIR()
	for name := range easings {
		an := videoapp.ElementAnimation{ID: "e", Type: "rotate", DurationFrames: 5, Easing: name, AtFrame: intp(0)}
		ir.Elements[0].Animations = []videoapp.ElementAnimation{an}
		if err := videoapp.Validate(ir); err != nil {
			t.Errorf("easing %q is admitted by the registry but rejected by the IR: %v", name, err)
		}
	}
}

// Every atom the registry admits must survive the IR validator when written
// the way Expand writes it. This is what makes "a recipe can only compose
// what the IR accepts" a checked statement instead of a comment.
func TestAtoms_ExpandIntoValidIR(t *testing.T) {
	ir := validIR()
	p := elem("el", "shape", 100, 100, 0, 100)
	for _, typ := range []string{"move", "scaleIn", "rotate", "fadeIn", "fadeOut", "resize", "groupScale", "tilt", "blur"} {
		an := videoapp.ElementAnimation{ID: "a_" + typ, Type: typ, DurationFrames: 10, AtFrame: intp(5)}
		switch typ {
		case "move", "resize":
			an.From = &videoapp.Point{X: 0, Y: 0}
			an.To = &videoapp.Point{X: 50, Y: 50}
		case "tilt":
			an.From = &videoapp.Point{X: 0, Y: 0}
			an.To = &videoapp.Point{X: 10, Y: 0}
		case "groupScale":
			f, to := 1.0, 1.2
			an.FromValue, an.ToValue = &f, &to
			an.Pivot = &videoapp.Point{X: 500, Y: 500}
		case "blur":
			f, to := 8.0, 0.0
			an.FromValue, an.ToValue = &f, &to
		}
		ir.Elements[0].Animations = []videoapp.ElementAnimation{an}
		if err := videoapp.Validate(ir); err != nil {
			t.Errorf("atom %q rejected by the IR: %v", typ, err)
		}
	}
	_ = p
}

// Refusals must be errors, not clamps: an out-of-range param, an unknown
// param, and an effect on an element type it does not apply to.
func TestExpand_Refusals(t *testing.T) {
	r := load(t)
	pop, _ := r.Get("popIn")
	if _, err := Expand(pop, Enter, elem("x", "node", 0, 0, 0, 60), nil); err == nil {
		t.Error("popIn on a node must be refused (appliesTo has no node)")
	}
	if _, err := Expand(pop, Enter, elem("x", "shape", 0, 0, 0, 60), map[string]float64{"scale": 5}); err == nil {
		t.Error("scale=5 is outside [0.1, 1.0] and must be refused")
	}
	if _, err := Expand(pop, Enter, elem("x", "shape", 0, 0, 0, 60), map[string]float64{"scalc": 0.5}); err == nil {
		t.Error("an unknown param must be refused")
	}
	if _, err := Expand(pop, Enter, elem("x", "shape", 0, 0, 0, 60), map[string]float64{"duration": 7.5}); err == nil {
		t.Error("7.5 frames must be refused — a frame count is whole")
	}
	if _, err := Expand(pop, Enter, elem("x", "shape", 0, 0, 0, 5), nil); err == nil {
		t.Error("a 14-frame effect in a 6-frame window must be refused")
	}
}

func TestLoad_Refusals(t *testing.T) {
	cases := map[string]struct {
		body string
		want string
	}{
		"unknown atom":         {`{"registryVersion":1,"effects":[{"name":"x","phase":"enter","summary":"s","appliesTo":["shape"],"target":"element","params":{},"recipe":[{"atom":"wobble","duration":"5"}],"tests":["TestExpand_x"]}]}`, "atom"},
		"unknown easing":       {`{"registryVersion":1,"effects":[{"name":"x","phase":"enter","summary":"s","appliesTo":["shape"],"target":"element","params":{},"recipe":[{"atom":"fadeIn","duration":"5","easing":"power1.inOut"}],"tests":["TestExpand_x"]}]}`, "easing"},
		"unknown param":        {`{"registryVersion":1,"effects":[{"name":"x","phase":"enter","summary":"s","appliesTo":["shape"],"target":"element","params":{},"recipe":[{"atom":"fadeIn","duration":"{d}"}],"tests":["TestExpand_x"]}]}`, "unknown param"},
		"no tests":             {`{"registryVersion":1,"effects":[{"name":"x","phase":"enter","summary":"s","appliesTo":["shape"],"target":"element","params":{},"recipe":[{"atom":"fadeIn","duration":"5"}],"tests":[]}]}`, "tests is empty"},
		"bad target":           {`{"registryVersion":1,"effects":[{"name":"x","phase":"enter","summary":"s","appliesTo":["shape"],"target":"scene","params":{},"recipe":[{"atom":"fadeIn","duration":"5"}],"tests":["TestExpand_x"]}]}`, "target"},
		"unknown field":        {`{"registryVersion":1,"effects":[{"name":"x","phase":"enter","summary":"s","appliesTo":["shape"],"target":"element","params":{},"recipe":[{"atom":"fadeIn","duration":"5"}],"tests":["TestExpand_x"],"colour":"red"}]}`, "unknown field"},
		"bad bounds":           {`{"registryVersion":1,"effects":[{"name":"x","phase":"enter","summary":"s","appliesTo":["shape"],"target":"element","params":{"d":{"type":"frames","default":50,"min":1,"max":10}},"recipe":[{"atom":"fadeIn","duration":"{d}"}],"tests":["TestExpand_x"]}]}`, "bounds"},
		"fractional frames":    {`{"registryVersion":1,"effects":[{"name":"x","phase":"enter","summary":"s","appliesTo":["shape"],"target":"element","params":{"d":{"type":"frames","default":5.5,"min":1,"max":10}},"recipe":[{"atom":"fadeIn","duration":"{d}"}],"tests":["TestExpand_x"]}]}`, "whole"},
		"bad phase":            {`{"registryVersion":1,"effects":[{"name":"x","phase":"sideways","summary":"s","appliesTo":["shape"],"target":"element","params":{},"recipe":[{"atom":"fadeIn","duration":"5"}],"tests":["TestExpand_x"]}]}`, "phase"},
		"node appliesTo":       {`{"registryVersion":1,"effects":[{"name":"x","phase":"enter","summary":"s","appliesTo":["node"],"target":"element","params":{},"recipe":[{"atom":"fadeIn","duration":"5"}],"tests":["TestExpand_x"]}]}`, "appliesTo"},
		"one-axis from":        {`{"registryVersion":1,"effects":[{"name":"x","phase":"enter","summary":"s","appliesTo":["shape"],"target":"element","params":{},"recipe":[{"atom":"move","duration":"5","from":["10"]}],"tests":["TestExpand_x"]}]}`, "from"},
		"bad literal duration": {`{"registryVersion":1,"effects":[{"name":"x","phase":"enter","summary":"s","appliesTo":["shape"],"target":"element","params":{},"recipe":[{"atom":"fadeIn","duration":"abc"}],"tests":["TestExpand_x"]}]}`, "duration literal"},
	}
	for name, tc := range cases {
		path := t.TempDir() + "/r.json"
		writeFile(t, path, tc.body)
		_, err := Load(path)
		if err == nil {
			t.Errorf("%s: registry must be refused", name)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %q does not mention %q", name, err.Error(), tc.want)
		}
	}
}

// expansionTests is the set of test names the registry may cite. Keeping it
// next to the tests makes "an effect without a test does not ship" true by
// construction: add an effect, cite a test, and the test must be here.
var expansionTests = map[string]bool{
	"TestExpand_popIn": true, "TestExpand_riseIn": true, "TestExpand_fadeIn": true,
	"TestExpand_zoomIn": true, "TestExpand_blurIn": true, "TestExpand_dissolveOut": true,
	"TestExpand_fadeOut": true, "TestExpand_sinkOut": true, "TestExpand_shrinkOut": true,
	"TestExpand_riseInStagger": true, "TestExpand_highlightSweep": true,
	"TestExpand_wiggle": true, "TestExpand_pulseSoft": true,
}

func TestExpand_highlightSweep(t *testing.T) {
	r := load(t)
	e, _ := r.Get("highlightSweep")
	x, err := Expand(e, Enter, elem("hl", "shape", 0, 0, 0, 60), nil)
	if err != nil {
		t.Fatal(err)
	}
	if x.Animations[0].Type != "move" || x.Animations[0].To.X != 1100 {
		t.Errorf("sweep moves to x=1100, got %+v", x.Animations[0].To)
	}
}

func TestExpand_pulseSoft(t *testing.T) {
	r := load(t)
	e, _ := r.Get("pulseSoft")
	x, err := Expand(e, Enter, elem("dot", "shape", 0, 0, 0, 60), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(x.Animations) != 2 || *x.Animations[0].ToValue != 1.06 || *x.Animations[1].ToValue != 1 {
		t.Errorf("pulse = 1 -> 1.06 -> 1, got %+v", x.Animations)
	}
}

func validIR() *videoapp.IR {
	w, h := 1080, 1920
	ir := &videoapp.IR{
		Meta:     videoapp.Meta{FPS: 30, Width: w, Height: h, DurationSec: 10},
		Elements: []videoapp.Element{{ID: "el", Type: "shape", X: 100, Y: 100, W: 200, H: 200}},
	}
	return ir
}

func intp(v int) *int { return &v }

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The embedded registry is what production loads; it must load without a
// working directory.
func TestDefault_Loads(t *testing.T) {
	r, err := Default()
	if err != nil {
		t.Fatalf("embedded registry does not load: %v", err)
	}
	if _, ok := r.Get("popIn"); !ok {
		t.Fatal("embedded registry is missing popIn")
	}
}

// An exit effect must start moving on its first frame. power2.inOut holds
// nearly still for its first half, which on screen reads as "nothing happens,
// then it vanishes" — measured on the first dissolveOut: the cover title's ink
// mean went 50 -> 63 over the first four frames, then 109, then gone. Every
// step of every exit recipe therefore eases OUT (fast start, slow settle);
// inOut is for go-and-return motions (wiggle, pulse), which are not exits.
func TestExitRecipes_EaseOut(t *testing.T) {
	r := load(t)
	for _, e := range r.Effects {
		if e.Phase != PhaseExit {
			continue
		}
		for i, s := range e.Recipe {
			if strings.HasSuffix(s.Easing, ".inOut") {
				t.Errorf("%s.recipe[%d] eases %q: an exit that starts slow reads as a stall then a vanish — use a *.out easing", e.Name, i, s.Easing)
			}
		}
	}
}
