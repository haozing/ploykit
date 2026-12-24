// Package effects is the named-motion layer above the IR's animation atoms.
//
// The IR vocabulary stays closed on purpose (a whitelist of atoms, each with
// a pixel-tested implementation in timeline-builder.js — that is what keeps
// untrusted compositions safe to render and cheap to verify). What users pick
// from is a much larger menu, and every item on it is a RECIPE over those
// atoms: popIn is scaleIn(back.out) + fadeIn, riseIn is move(from below) +
// fadeIn. Compose expands the recipe into atoms before the IR is written, so
// nothing downstream — validation, projection, the builder, the pixel tests —
// ever sees an effect name.
//
// This is the same governance the asset registry uses (one manifest, hash
// identity, whitelist admission, a discovery path) with one difference an
// effect must have and an asset cannot: a recipe is behaviour, so its
// admission credential is a green test, not a hash.
package effects

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

// registryFS carries the built-in recipes so a deployed binary cannot lose
// them to a wrong working directory. Load still takes a path — tests and
// tooling load other registries — Default is what production uses.
//
//go:embed registry.json
var registryFS embed.FS

// Default loads the built-in registry.
func Default() (*Registry, error) {
	raw, err := registryFS.ReadFile("registry.json")
	if err != nil {
		return nil, fmt.Errorf("effects registry: %w", err)
	}
	return parse(raw, "registry.json")
}

// Atom names an IR animation type a recipe may reference. Anything not in
// this set is refused at load — a recipe can only compose what the builder
// knows how to seek.
var atoms = map[string]bool{
	"move": true, "scaleIn": true, "rotate": true,
	"fadeIn": true, "fadeOut": true, "resize": true,
	"groupScale": true, "tilt": true, "blur": true,
}

// easings is the builder's easing table. Recipes pick from it; a name outside
// the table is refused at load rather than silently falling to a default.
var easings = map[string]bool{
	"linear": true, "power1.out": true, "power2.out": true, "power3.out": true,
	"back.out": true, "expo.out": true, "power2.inOut": true,
}

// Target kinds a recipe can apply to. "group" recipes expand once per
// element of the addressed set with a stagger between them.
const (
	TargetElement = "element"
	TargetGroup   = "group"
)

// Param is one tunable of a recipe with its bounds. Frames are integers; the
// rest are floats. A value outside [Min, Max] is a compose-time error, never
// a clamp — a silently clamped recipe renders something the user did not pick.
type Param struct {
	Type    string  `json:"type"` // frames | number
	Default float64 `json:"default"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
}

// Step is one atom in a recipe, with {param} placeholders resolved at
// expansion. At is the offset in frames from the effect's start (negative
// allowed: a recipe may run two atoms concurrently from the same frame).
// Only fields the atom uses are set; the rest stay nil and are omitted.
type Step struct {
	Atom      string   `json:"atom"`
	At        int      `json:"at,omitempty"`
	Duration  string   `json:"duration"` // a {param} reference or a literal frame count
	Easing    string   `json:"easing,omitempty"`
	From      []string `json:"from,omitempty"` // per-axis values / {param} refs
	To        []string `json:"to,omitempty"`
	FromValue string   `json:"fromValue,omitempty"`
	ToValue   string   `json:"toValue,omitempty"`
}

// Effect phases: which end of a window a recipe is pinned to.
const (
	PhaseEnter     = "enter"     // pinned to the window's first frame
	PhaseExit      = "exit"      // ends on the window's last frame
	PhaseEmphasize = "emphasize" // plays inside an open window (not a card motion)
)

// Effect is one named recipe.
type Effect struct {
	Name      string           `json:"name"`
	Phase     string           `json:"phase"`
	Summary   string           `json:"summary"`
	AppliesTo []string         `json:"appliesTo"` // element types: shape|text|image|node
	Target    string           `json:"target"`    // element | group
	Params    map[string]Param `json:"params"`
	Recipe    []Step           `json:"recipe"`
	// Tests names the Go tests that pin this recipe's pixels. The loader
	// checks they exist (see Load): an effect without a test does not exist.
	Tests []string `json:"tests"`
}

// Registry is the loaded, validated set of effects.
type Registry struct {
	Version int       `json:"registryVersion"`
	Effects []*Effect `json:"effects"`
	byName  map[string]*Effect
}

// Load reads and validates a registry from disk. Every refusal names the
// effect and the field, because a broken recipe must fail at startup, not at
// a user's compose.
func Load(path string) (*Registry, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("effects registry: %w", err)
	}
	return parse(raw, path)
}

func parse(raw []byte, path string) (*Registry, error) {
	var r Registry
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("effects registry %s: %w", path, err)
	}
	if len(r.Effects) == 0 {
		return nil, fmt.Errorf("effects registry %s: no effects", path)
	}
	if r.Version != 1 {
		return nil, fmt.Errorf("effects registry %s: registryVersion must be 1, got %d", path, r.Version)
	}
	r.byName = make(map[string]*Effect, len(r.Effects))
	for _, e := range r.Effects {
		if e.Name == "" || !validName(e.Name) {
			return nil, fmt.Errorf("effects registry: effect name %q must be lowerCamel letters/digits", e.Name)
		}
		if _, dup := r.byName[e.Name]; dup {
			return nil, fmt.Errorf("effects registry: effect %q declared twice", e.Name)
		}
		if e.Target != TargetElement && e.Target != TargetGroup {
			return nil, fmt.Errorf("effects registry: %s.target must be element|group", e.Name)
		}
		switch e.Phase {
		case PhaseEnter, PhaseExit, PhaseEmphasize:
		default:
			return nil, fmt.Errorf("effects registry: %s.phase must be enter|exit|emphasize", e.Name)
		}
		if len(e.AppliesTo) == 0 {
			return nil, fmt.Errorf("effects registry: %s.appliesTo is empty", e.Name)
		}
		seenApplies := make(map[string]bool, len(e.AppliesTo))
		for _, typ := range e.AppliesTo {
			switch typ {
			case "shape", "text", "image":
			default:
				return nil, fmt.Errorf("effects registry: %s.appliesTo contains unsupported type %q (shape|text|image)", e.Name, typ)
			}
			if seenApplies[typ] {
				return nil, fmt.Errorf("effects registry: %s.appliesTo repeats %q", e.Name, typ)
			}
			seenApplies[typ] = true
		}
		if len(e.Recipe) == 0 {
			return nil, fmt.Errorf("effects registry: %s.recipe is empty", e.Name)
		}
		if len(e.Tests) == 0 {
			return nil, fmt.Errorf("effects registry: %s.tests is empty — an effect without a pixel test does not ship", e.Name)
		}
		for i, s := range e.Recipe {
			if !atoms[s.Atom] {
				return nil, fmt.Errorf("effects registry: %s.recipe[%d].atom %q is not an IR atom (%v)", e.Name, i, s.Atom, atomNames())
			}
			if s.Easing != "" && !easings[s.Easing] {
				return nil, fmt.Errorf("effects registry: %s.recipe[%d].easing %q is not in the builder's table", e.Name, i, s.Easing)
			}
			if s.Duration == "" {
				return nil, fmt.Errorf("effects registry: %s.recipe[%d].duration is required", e.Name, i)
			}
			if !strings.HasPrefix(s.Duration, "{") {
				n, derr := strconv.Atoi(s.Duration)
				if derr != nil || n <= 0 {
					return nil, fmt.Errorf("effects registry: %s.recipe[%d].duration literal %q must be a positive frame count", e.Name, i, s.Duration)
				}
			}
			if len(s.From) != 0 && len(s.From) != 2 {
				return nil, fmt.Errorf("effects registry: %s.recipe[%d].from must have 0 or 2 entries, got %d", e.Name, i, len(s.From))
			}
			if len(s.To) != 0 && len(s.To) != 2 {
				return nil, fmt.Errorf("effects registry: %s.recipe[%d].to must have 0 or 2 entries, got %d", e.Name, i, len(s.To))
			}
			for _, ref := range s.refs() {
				if _, ok := e.Params[ref]; !ok {
					return nil, fmt.Errorf("effects registry: %s.recipe[%d] references unknown param %q", e.Name, i, ref)
				}
			}
		}
		for name, p := range e.Params {
			if p.Type != "frames" && p.Type != "number" {
				return nil, fmt.Errorf("effects registry: %s.params.%s.type must be frames|number", e.Name, name)
			}
			if p.Min > p.Max || p.Default < p.Min || p.Default > p.Max {
				return nil, fmt.Errorf("effects registry: %s.params.%s bounds are inconsistent", e.Name, name)
			}
			if p.Type == "frames" && (p.Min != float64(int64(p.Min)) || p.Max != float64(int64(p.Max)) || p.Default != float64(int64(p.Default))) {
				return nil, fmt.Errorf("effects registry: %s.params.%s frames must be whole (min, max and default)", e.Name, name)
			}
			if p.Type == "frames" && p.Min < 0 {
				return nil, fmt.Errorf("effects registry: %s.params.%s frames min must be >= 0", e.Name, name)
			}
			if p.Min < -1e6 || p.Max > 1e6 || p.Default < -1e6 || p.Default > 1e6 {
				return nil, fmt.Errorf("effects registry: %s.params.%s bounds are out of range", e.Name, name)
			}
		}
		r.byName[e.Name] = e
	}
	return &r, nil
}

// Get returns the named effect.
func (r *Registry) Get(name string) (*Effect, bool) {
	e, ok := r.byName[name]
	return e, ok
}

// Names lists effect names in declaration order (the menu order users see).
func (r *Registry) Names() []string {
	out := make([]string, 0, len(r.Effects))
	for _, e := range r.Effects {
		out = append(out, e.Name)
	}
	return out
}

// refs lists the {param} placeholders a step uses.
func (s Step) refs() []string {
	var out []string
	add := func(v string) {
		if strings.HasPrefix(v, "{") && strings.HasSuffix(v, "}") {
			out = append(out, strings.Trim(v, "{}"))
		}
	}
	add(s.Duration)
	add(s.FromValue)
	add(s.ToValue)
	for _, v := range s.From {
		add(v)
	}
	for _, v := range s.To {
		add(v)
	}
	return out
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z' && i > 0:
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

func atomNames() string {
	names := make([]string, 0, len(atoms))
	for a := range atoms {
		names = append(names, a)
	}
	sort.Strings(names)
	return strings.Join(names, "/")
}

// value resolves one step field against the effect's params and the
// caller's overrides. A literal is returned as-is; a {param} is resolved to
// its (validated) value.
func (e *Effect) value(field string, overrides map[string]float64) (string, error) {
	if !strings.HasPrefix(field, "{") {
		return field, nil
	}
	name := strings.Trim(field, "{}")
	p, ok := e.Params[name]
	if !ok {
		return "", fmt.Errorf("effect %s: unknown param %q", e.Name, name)
	}
	v, given := overrides[name]
	if !given {
		v = p.Default
	}
	if v < p.Min || v > p.Max {
		return "", fmt.Errorf("effect %s: param %s=%v outside [%v, %v]", e.Name, name, v, p.Min, p.Max)
	}
	if p.Type == "frames" {
		if v != float64(int64(v)) {
			return "", fmt.Errorf("effect %s: param %s=%v must be a whole number of frames", e.Name, name, v)
		}
		return strconv.Itoa(int(v)), nil
	}
	return strconv.FormatFloat(v, 'g', -1, 64), nil
}

// Point is a resolved from/to axis pair, carrying whether each axis was
// written as an offset ("+") in the recipe.
type Point struct {
	X, Y float64
	XRel bool
	YRel bool
}

// ResolvedStep is a recipe step with every placeholder replaced by a number.
type ResolvedStep struct {
	Atom      string
	At        int
	Duration  int
	Easing    string
	From, To  *Point
	FromValue *float64
	ToValue   *float64
}

// Resolve expands the effect's recipe with the caller's param overrides.
// It does not know about elements: turning steps into IR animations (and
// anchoring them to a window) is the caller's job, so this stays testable
// as a pure function.
func (e *Effect) Resolve(overrides map[string]float64) ([]ResolvedStep, error) {
	// unknown override names are an error: a typo would otherwise silently
	// render the default and tell the user nothing.
	for k := range overrides {
		if _, ok := e.Params[k]; !ok {
			return nil, fmt.Errorf("effect %s: unknown param %q", e.Name, k)
		}
	}
	out := make([]ResolvedStep, 0, len(e.Recipe))
	for _, s := range e.Recipe {
		d, err := e.value(s.Duration, overrides)
		if err != nil {
			return nil, err
		}
		frames, err := strconv.Atoi(d)
		if err != nil || frames <= 0 {
			return nil, fmt.Errorf("effect %s: duration must resolve to a positive frame count, got %q", e.Name, d)
		}
		rs := ResolvedStep{Atom: s.Atom, At: s.At, Duration: frames, Easing: s.Easing}
		fromRel, toRel := s.relative()
		if len(s.From) > 0 {
			nums, err := e.numbers(s.From, overrides)
			if err != nil {
				return nil, err
			}
			if len(nums) != 2 {
				return nil, fmt.Errorf("effect %s: from must resolve to 2 axes, got %d", e.Name, len(nums))
			}
			rs.From = &Point{X: nums[0], Y: nums[1], XRel: fromRel[0], YRel: fromRel[1]}
		}
		if len(s.To) > 0 {
			nums, err := e.numbers(s.To, overrides)
			if err != nil {
				return nil, err
			}
			if len(nums) != 2 {
				return nil, fmt.Errorf("effect %s: to must resolve to 2 axes, got %d", e.Name, len(nums))
			}
			rs.To = &Point{X: nums[0], Y: nums[1], XRel: toRel[0], YRel: toRel[1]}
		}
		if s.FromValue != "" {
			v, err := e.number(s.FromValue, overrides)
			if err != nil {
				return nil, err
			}
			rs.FromValue = &v
		}
		if s.ToValue != "" {
			v, err := e.number(s.ToValue, overrides)
			if err != nil {
				return nil, err
			}
			rs.ToValue = &v
		}
		out = append(out, rs)
	}
	return out, nil
}

func (e *Effect) numbers(fields []string, overrides map[string]float64) ([]float64, error) {
	out := make([]float64, 0, len(fields))
	for _, f := range fields {
		v, err := e.number(strings.TrimPrefix(f, "+"), overrides)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// relative reports, per axis, whether a step's from/to point is an OFFSET
// from the element's own position ("+80") rather than an absolute canvas
// coordinate ("80"). Effects are place-independent — riseIn moves up 80px
// from wherever the element sits — and move's Points are absolute, so the
// expander needs to know which kind it was handed.
func (s Step) relative() (fromRel, toRel []bool) {
	mark := func(fields []string) []bool {
		out := make([]bool, len(fields))
		for i, f := range fields {
			out[i] = strings.HasPrefix(f, "+")
		}
		return out
	}
	return mark(s.From), mark(s.To)
}

func (e *Effect) number(field string, overrides map[string]float64) (float64, error) {
	r, err := e.value(field, overrides)
	if err != nil {
		return 0, err
	}
	v, err := strconv.ParseFloat(r, 64)
	if err != nil {
		return 0, fmt.Errorf("effect %s: %q is not a number", e.Name, r)
	}
	return v, nil
}
