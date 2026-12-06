package videoapp

// MotionRecipes is the trusted motion registry the SceneSpec lowering
// expands Enter/Exit recipe names through (delivery audit R-08).
//
// The registry itself lives above the app package (scriptgen composes
// app/effects, which depends on app for types), so the composition root
// injects it: ProjectService.WithMotionRecipes. Before this port the
// lowering format-checked the names and lowered EVERY recipe to fadeIn /
// fadeOut — popIn, riseIn and dissolveOut all rendered as a fade, a silent
// downgrade the author never asked for.
//
//   - With the registry: a name expands to the atoms its definition names
//     (popIn is a scaleIn + fadeIn, riseIn a move + fadeIn); a name the
//     registry does not know is a capability error.
//   - Without it: only the two fade recipes the lowering itself knows are
//     legal; any other name is a capability error that says the registry is
//     not wired — never a fade in disguise.
type MotionRecipes interface {
	// ExpandMotion lowers one recipe onto one element window. phase is
	// MotionPhaseEnter or MotionPhaseExit. durationFrames (> 0) overrides the
	// recipe's duration when the recipe has a duration parameter.
	ExpandMotion(name, phase string, el MotionPlacement, durationFrames int) ([]ElementAnimation, error)
	// MotionNames lists the recipes the registry knows.
	MotionNames() []string
}

// MotionPlacement is the element a motion recipe is expanded onto: its id,
// its type (text|image|shape) and its inclusive window in frames.
type MotionPlacement struct {
	ID         string
	Type       string
	X, Y       float64
	Start, End int
}

// Motion phases: enter pins the recipe to the window's opening frame, exit
// pins it so that it ends on the closing frame.
const (
	MotionPhaseEnter = "enter"
	MotionPhaseExit  = "exit"
)
