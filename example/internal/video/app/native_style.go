package videoapp

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Native style lowering (remediation plan Task 9): StyleProfile tokens applied
// onto native IR elements THROUGH semantic roles. The rules the audit pinned:
//
//   - explicit element fields always win; only UNSET fields inherit from the
//     role's token (legacy IRs with concrete colors behave unchanged);
//   - Visual tokens are pure color swaps (the cheap path — no relayout);
//   - Typography / Layout tokens REQUIRE re-measure/re-layout (RequiresNative-
//     Relayout) — never a color swap in disguise;
//   - Motion tokens REQUIRE re-resolving time windows (RequiresMotionRecompute);
//   - the tovideo mapping is EXPLICIT via StyleProfile.Node (RequireNodeStyleRef
//     fails closed) — the native Theme namespace and tovideo StyleRef namespace
//     are never conflated by name guessing.
//
// Package boundary: app cannot import app/effects (scriptgen/effects depend on
// app for types), so MotionTokens.Enter/Exit are format-validated here; the
// name→recipe check happens where the registry lives (scriptgen compose), the
// same place Motion expansion already happens today.

// validRoles is the closed semantic-role vocabulary (plan Task 9). Role is
// author-layer metadata: the renderer ignores it; lowering (SceneSpec → IR,
// Task 10/11) and style application read it.
var validRoles = map[string]bool{
	"title": true, "body": true, "label": true, "data": true,
	"background": true, "accent": true, "muted": true, "decoration": true,
}

// roleColorToken maps each role to its Visual token name. decoration uses the
// surface token (quiet, layered chrome) rather than accent — quote marks,
// progress dots and dividers should recede, not shout.
var roleColorToken = map[string]string{
	"title": "text", "body": "text", "label": "muted", "data": "accent",
	"accent": "accent", "background": "background", "muted": "muted",
	"decoration": "surface",
}

// ResolvedNativeStyle is the role-resolved projection of a StyleProfile:
// which concrete color/typography a native element of that role should carry.
// Fill mirrors Color for shape fills (shapes have no separate fill field —
// the builder writes Color into background/fill); Background is always the
// canvas token. FontScale participates in RELAYOUT (template font sizing),
// not in per-element writes.
type ResolvedNativeStyle struct {
	Color      string
	Fill       string
	Background string
	FontFamily string
	FontWeight string
	FontScale  float64
	LineHeight float64
}

func (p StyleProfile) tokenColor(name string) string {
	switch name {
	case "text":
		return p.Visual.Text
	case "muted":
		return p.Visual.Muted
	case "accent":
		return p.Visual.Accent
	case "background":
		return p.Visual.Background
	case "surface":
		return p.Visual.Surface
	case "stroke":
		return p.Visual.Stroke
	}
	return ""
}

// profileHasTokens reports whether ANY token carries a value. A zero profile
// has nothing to inherit: ResolveNativeStyle fails closed instead of silently
// no-oping.
func (p StyleProfile) profileHasTokens() bool {
	return p.Visual != VisualTokens{} || p.Typography != TypographyTokens{} ||
		p.Layout != LayoutTokens{} || p.Motion != MotionTokens{}
}

// ResolveNativeStyle resolves the profile's tokens for one semantic role.
// Errors: unknown role (field-level, "role"), zero profile (capability).
func ResolveNativeStyle(profile StyleProfile, role string) (ResolvedNativeStyle, error) {
	if !validRoles[role] {
		return ResolvedNativeStyle{}, &ValidationError{Field: "role", Msg: fmt.Sprintf("unknown role %q (valid: title|body|label|data|background|accent|muted|decoration)", role)}
	}
	if !profile.profileHasTokens() {
		return ResolvedNativeStyle{}, &ValidationError{Field: "style", Msg: "style profile carries no tokens — cannot resolve native style (capability error, no fallback)"}
	}
	color := profile.tokenColor(roleColorToken[role])
	return ResolvedNativeStyle{
		Color:      color,
		Fill:       color,
		Background: profile.Visual.Background,
		FontFamily: profile.Typography.Family,
		FontWeight: profile.Typography.Weight,
		FontScale:  profile.Typography.Scale,
		LineHeight: profile.Typography.LineHeight,
	}, nil
}

// styleWeightValue parses a CSS weight token into the numeric IR field, with
// the same 100–900 rule ApplyNativeStyle enforces.
func styleWeightValue(weight string) (float64, error) {
	value, err := strconv.ParseFloat(strings.TrimSpace(weight), 64)
	if err != nil || value < 100 || value > 900 {
		return 0, &ValidationError{Field: "style.typography.weight", Msg: fmt.Sprintf("weight %q must parse to a CSS weight 100–900", weight)}
	}
	return value, nil
}

// ApplyNativeTextStyle writes the profile's TYPOGRAPHY tokens that a native
// template can honor without re-deriving its baked geometry (delivery audit
// r3, T3-05): font weight and line height, on UNSET fields only (an element
// that names its own always wins). FontSize is the template's: token Scale
// re-derives it through the themed layout (template renderer fs()), never a
// per-element multiply. FontFamily is deliberately NOT applied here: the
// native templates' line-breaking model is calibrated on the theme's CJK
// font chain (template/width.go), so an arbitrary family would re-wrap text
// nobody measured — a family change is a template/measurement change.
// A profile with no tokens is a no-op (legacy compiles byte-identical).
func ApplyNativeTextStyle(profile StyleProfile, element *Element) error {
	if !profile.profileHasTokens() {
		return nil
	}
	if element.FontWeight == 0 && profile.Typography.Weight != "" {
		weight, err := styleWeightValue(profile.Typography.Weight)
		if err != nil {
			return err
		}
		element.FontWeight = weight
	}
	if element.LineHeight == 0 && profile.Typography.LineHeight > 0 {
		element.LineHeight = profile.Typography.LineHeight
	}
	return nil
}

// ApplyNativeStyle writes the profile's tokens onto UNSET fields of one
// element. Explicit fields are never touched (the override guarantee); the
// stroke pair is never single-sidedly applied (a color without its width is a
// write-time IR error — see the TextShadow/Stroke field contract).
// FontSize is deliberately NOT written here: token Scale changes go through
// relayout (template sizing), not per-element scaling.
func ApplyNativeStyle(profile StyleProfile, element *Element) error {
	resolved, err := ResolveNativeStyle(profile, element.Role)
	if err != nil {
		return err
	}
	if element.Color == "" && resolved.Color != "" {
		element.Color = resolved.Color
	}
	if element.FontFamily == "" && resolved.FontFamily != "" {
		element.FontFamily = resolved.FontFamily
	}
	if element.FontWeight == 0 && resolved.FontWeight != "" {
		weight, perr := strconv.ParseFloat(strings.TrimSpace(resolved.FontWeight), 64)
		if perr != nil || weight < 100 || weight > 900 {
			return &ValidationError{Field: "style.typography.weight", Msg: fmt.Sprintf("weight %q must parse to a CSS weight 100–900", resolved.FontWeight)}
		}
		element.FontWeight = weight
	}
	if element.LineHeight == 0 && resolved.LineHeight > 0 {
		element.LineHeight = resolved.LineHeight
	}
	return nil
}

// RequireNodeStyleRef surfaces the explicit native→tovideo mapping. Missing
// mapping is a capability error: the caller must not guess a style by name
// (the audit's explicit no-silent-fallback rule).
func RequireNodeStyleRef(profile StyleProfile) (NodeStyleRef, error) {
	if profile.Node.Name == "" || profile.Node.Version == "" {
		return NodeStyleRef{}, &ValidationError{Field: "style.node", Msg: "style profile carries no node style mapping — tovideo lowering needs an explicit StyleProfile.Node"}
	}
	return profile.Node, nil
}

// ValidateStyleProfile is the closed token validation (plan Task 9): colors in
// the same CSS whitelist the styling layer documents, weights that parse to
// 100–900, finite positive scale/line-height, non-negative layout metrics and
// motion durations, easing in the IR whitelist, tempo segments positive.
// Everything absent stays absent (omitempty semantics — a partial profile is
// legal).
func ValidateStyleProfile(p *StyleProfile) error {
	for name, tok := range map[string]string{
		"style.visual.background": p.Visual.Background,
		"style.visual.text":       p.Visual.Text,
		"style.visual.accent":     p.Visual.Accent,
		"style.visual.muted":      p.Visual.Muted,
		"style.visual.surface":    p.Visual.Surface,
		"style.visual.stroke":     p.Visual.Stroke,
	} {
		if tok == "" {
			continue
		}
		if !validCSSColorRe.MatchString(tok) {
			return &ValidationError{Field: name, Msg: fmt.Sprintf("%q is not a valid CSS color token (#rgb/#rrggbb/#rrggbbaa/rgb()/rgba())", tok)}
		}
	}
	if err := validateStyleWeight(p.Typography.Weight); err != nil {
		return err
	}
	if err := validateStylePositive("style.typography.scale", p.Typography.Scale, 4); err != nil {
		return err
	}
	if err := validateStylePositive("style.typography.lineHeight", p.Typography.LineHeight, 4); err != nil {
		return err
	}
	for name, v := range map[string]float64{
		"style.layout.safeMargin":  p.Layout.SafeMargin,
		"style.layout.gap":         p.Layout.Gap,
		"style.layout.blockHeight": p.Layout.BlockHeight,
		"style.layout.small":       p.Layout.Small,
		"style.layout.medium":      p.Layout.Medium,
		"style.layout.large":       p.Layout.Large,
	} {
		if v == 0 {
			continue
		}
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return &ValidationError{Field: name, Msg: fmt.Sprintf("%v must be a finite non-negative px value", v)}
		}
	}
	if p.Motion.Easing != "" && !validEasings[p.Motion.Easing] {
		return &ValidationError{Field: "style.motion.easing", Msg: fmt.Sprintf("easing %q is not in the IR whitelist", p.Motion.Easing)}
	}
	if p.Motion.DurationFrames < 0 {
		return &ValidationError{Field: "style.motion.durationFrames", Msg: fmt.Sprintf("%d must be >= 0", p.Motion.DurationFrames)}
	}
	if t := p.Motion.Tempo; t != nil {
		if t.ID == "" {
			return &ValidationError{Field: "style.motion.tempo.id", Msg: "tempo segment needs an id"}
		}
		if math.IsNaN(t.BPM) || t.BPM <= 0 || t.BPM > 300 {
			return &ValidationError{Field: "style.motion.tempo.bpm", Msg: fmt.Sprintf("%v must be a finite BPM in (0, 300]", t.BPM)}
		}
		if t.BeatsPerBar <= 0 || t.BeatsPerBar > 16 {
			return &ValidationError{Field: "style.motion.tempo.beatsPerBar", Msg: fmt.Sprintf("%d must be in [1, 16]", t.BeatsPerBar)}
		}
		if t.StartFrame < 0 {
			return &ValidationError{Field: "style.motion.tempo.startFrame", Msg: "startFrame must be >= 0"}
		}
	}
	return nil
}

func validateStyleWeight(weight string) error {
	if weight == "" {
		return nil
	}
	w, err := strconv.ParseFloat(strings.TrimSpace(weight), 64)
	if err != nil || w < 100 || w > 900 {
		return &ValidationError{Field: "style.typography.weight", Msg: fmt.Sprintf("%q must parse to a CSS weight 100–900", weight)}
	}
	return nil
}

func validateStylePositive(field string, v, max float64) error {
	if v == 0 {
		return nil
	}
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > max {
		return &ValidationError{Field: field, Msg: fmt.Sprintf("%v must be a finite value in (0, %g]", v, max)}
	}
	return nil
}

// RequiresNativeRelayout reports whether the profile changes metrics the
// templates re-derive (typography scale/family/line-height, layout
// margins/gaps/sizes). True ⇒ the caller MUST go through relayout, never a
// pure color swap.
func RequiresNativeRelayout(p StyleProfile) bool {
	if p.Typography != (TypographyTokens{}) {
		return true
	}
	return p.Layout != (LayoutTokens{})
}

// RequiresMotionRecompute reports whether motion tokens demand re-resolving
// the composition's time windows (enter/exit/easing/duration/tempo).
func RequiresMotionRecompute(p StyleProfile) bool {
	return p.Motion != (MotionTokens{})
}
