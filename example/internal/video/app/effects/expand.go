package effects

import (
	"fmt"

	videoapp "myproduct/internal/video/app"
)

// Phase says which end of the element's window an expansion is pinned to.
type Phase int

const (
	// Enter pins the first step to the window's opening frame.
	Enter Phase = iota
	// Exit pins the last step so that it ENDS on the window's closing frame.
	Exit
)

// Placement is the element an effect is being expanded onto: its id, its
// type (shape|text|image|node) and its box, plus the window the effect is
// pinned to. The box is what relative points ("+80") resolve against.
type Placement struct {
	ID         string
	Type       string
	X, Y       float64
	Start, End int // inclusive window in frames; End >= Start
}

// Expansion is what expanding one effect onto one element produces: the
// animations to append, and the effect's total length in frames (from the
// pinned edge inward), which a caller laying out a stagger needs.
type Expansion struct {
	Animations []videoapp.ElementAnimation
	// Span is how many frames the effect occupies from its pinned edge.
	Span int
}

// Expand turns a resolved recipe into IR animations for one element.
//
// Every step gets an explicit atFrame — the expander owns the anchoring so
// the result is predictable from the recipe alone, not from the builder's
// per-atom fallbacks (only fadeIn/fadeOut know how to anchor to a window;
// move and scaleIn resolve an unanchored animation to t=0, which would send
// every entrance to the first frame).
//
// Enter: step i starts at Start + step.At.
// Exit:  the effect ends on End; step i starts at End - span + step.At,
//
//	where span = max over steps of (At + Duration). A later step in an
//	exit recipe therefore still runs AFTER an earlier one. This matches
//	the builder's own fade-out anchoring (t = endFrame/fps - duration):
//	the tween's last frame IS the window's last frame, inclusive.
func Expand(e *Effect, phase Phase, p Placement, overrides map[string]float64) (*Expansion, error) {
	if phase != Enter && phase != Exit {
		return nil, fmt.Errorf("effect %s: unknown phase %d (enter|exit)", e.Name, int(phase))
	}
	if !applies(e, p.Type) {
		return nil, fmt.Errorf("effect %s applies to %v, not %q", e.Name, e.AppliesTo, p.Type)
	}
	steps, err := e.Resolve(overrides)
	if err != nil {
		return nil, err
	}
	span := 0
	for _, s := range steps {
		if end := s.At + s.Duration; end > span {
			span = end
		}
	}
	if p.End < p.Start {
		return nil, fmt.Errorf("effect %s: window [%d, %d] is empty", e.Name, p.Start, p.End)
	}
	// Exit pins the tween start at End - span (+ step offset); requiring
	// at >= Start for every step gives span <= End - Start. (The old
	// span-1 > End-Start check let span == End-Start+1 start at Start-1,
	// which produced a negative atFrame for windows starting at frame 0.)
	if span > p.End-p.Start {
		return nil, fmt.Errorf("effect %s needs %d frames but the window [%d, %d] has %d", e.Name, span, p.Start, p.End, p.End-p.Start+1)
	}

	out := &Expansion{Span: span}
	for i, s := range steps {
		at := p.Start + s.At
		if phase == Exit {
			at = p.End - span + s.At
		}
		an := videoapp.ElementAnimation{
			ID:             fmt.Sprintf("%s_%s_%d", e.Name, p.ID, i),
			Type:           s.Atom,
			DurationFrames: s.Duration,
			Easing:         s.Easing,
			AtFrame:        &at,
		}
		if s.From != nil {
			an.From = &videoapp.Point{X: place(s.From.X, p.X, s.From.XRel), Y: place(s.From.Y, p.Y, s.From.YRel)}
		}
		if s.To != nil {
			an.To = &videoapp.Point{X: place(s.To.X, p.X, s.To.XRel), Y: place(s.To.Y, p.Y, s.To.YRel)}
		}
		an.FromValue = s.FromValue
		an.ToValue = s.ToValue
		out.Animations = append(out.Animations, an)
	}
	return out, nil
}

// place turns one axis into an absolute canvas coordinate: an offset is
// added to the element's own coordinate, an absolute value stands alone.
func place(v, own float64, rel bool) float64 {
	if rel {
		return own + v
	}
	return v
}

func applies(e *Effect, typ string) bool {
	for _, t := range e.AppliesTo {
		if t == typ {
			return true
		}
	}
	return false
}

// Group expands a group-target effect onto several elements with a stagger
// between them. Elements are expanded in the order given; element k starts
// stagger × k frames after element 0. The stagger is clamped per element so
// no element's effect runs past its window's end.
func Group(e *Effect, phase Phase, ps []Placement, overrides map[string]float64) ([]Expansion, error) {
	if e.Target != TargetGroup {
		return nil, fmt.Errorf("effect %s targets a single element", e.Name)
	}
	stagger := int(e.Params["stagger"].Default)
	if v, ok := overrides["stagger"]; ok {
		stagger = int(v)
	}
	out := make([]Expansion, 0, len(ps))
	for k, p := range ps {
		q := p
		// enter: shift the pinned edge later; exit: shift it earlier — the
		// stagger always runs from the window's own edge inward.
		if phase == Enter {
			q.Start += stagger * k
			if q.Start > q.End {
				return nil, fmt.Errorf("effect %s: stagger pushes element %s past its window", e.Name, p.ID)
			}
		} else {
			q.End -= stagger * k
			if q.End < q.Start {
				return nil, fmt.Errorf("effect %s: stagger pushes element %s past its window", e.Name, p.ID)
			}
		}
		x, err := Expand(e, phase, q, overrides)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, nil
}

// Menu is the discovery projection: what the website and the MCP tool show.
type Menu struct {
	Name      string           `json:"name"`
	Phase     string           `json:"phase"`
	Summary   string           `json:"summary"`
	AppliesTo []string         `json:"appliesTo"`
	Target    string           `json:"target"`
	Params    map[string]Param `json:"params"`
}

// Menu lists the registry for clients.
func (r *Registry) Menu() []Menu {
	out := make([]Menu, 0, len(r.Effects))
	for _, e := range r.Effects {
		out = append(out, Menu{Name: e.Name, Phase: e.Phase, Summary: e.Summary, AppliesTo: e.AppliesTo, Target: e.Target, Params: e.Params})
	}
	return out
}
