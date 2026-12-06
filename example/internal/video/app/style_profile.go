package videoapp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// StyleProfile is the remediation plan's skin dimension (plan Task 4): the
// author-level style truth that lowers into native element styling (Task 9)
// and/or a tovideo Node StyleRef. It is one of the four orthogonal edit
// axes (Content / Placement / Style / Motion) — layout/typography changes
// re-run layout and re-measure; they are never a color swap in disguise.
//
// Task 4 ships the DTO and its hash only; token application lands with
// Task 9 (plan: "StyleProfile 在本任务仅定义 DTO 与 hash").
type NodeStyleRef struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type StyleProfile struct {
	Name       string           `json:"name"`
	Version    string           `json:"version"`
	Node       NodeStyleRef     `json:"node"`
	Visual     VisualTokens     `json:"visual"`
	Typography TypographyTokens `json:"typography"`
	Layout     LayoutTokens     `json:"layout"`
	Motion     MotionTokens     `json:"motion"`
}

type VisualTokens struct {
	Background string `json:"background"`
	Text       string `json:"text"`
	Accent     string `json:"accent"`
	Muted      string `json:"muted"`
	Surface    string `json:"surface"`
	Stroke     string `json:"stroke"`
}

type TypographyTokens struct {
	Family     string  `json:"family"`
	Weight     string  `json:"weight"`
	Scale      float64 `json:"scale"`
	LineHeight float64 `json:"lineHeight"`
}

type LayoutTokens struct {
	SafeMargin  float64 `json:"safeMargin"`
	Gap         float64 `json:"gap"`
	BlockHeight float64 `json:"blockHeight"`
	Small       float64 `json:"small"`
	Medium      float64 `json:"medium"`
	Large       float64 `json:"large"`
}

type MotionTokens struct {
	Mood           string        `json:"mood"`
	Enter          string        `json:"enter"`
	Exit           string        `json:"exit"`
	Easing         string        `json:"easing"`
	DurationFrames int           `json:"durationFrames"`
	Tempo          *TempoSegment `json:"tempo,omitempty"`
}

// Hash returns sha256(canonicalJSON(StyleProfile)) using the Node canonical
// rules (node_canonical.go: sorted object keys, ECMAScript number formatting)
// so Go and the tovideo compiler derive the same style identity. It is part
// of the variant identity (ComputeVariantHash), so a skin change always
// yields a new variant — never an in-place overwrite of an existing one.
//
// Returns the EMPTY string when the profile cannot be canonically hashed
// (non-finite token numbers — json.Marshal rejects NaN/Inf before any bytes
// exist). Callers must treat "" as fail-closed: ComputeVariantHash refuses
// such styles, and the only correct fix is to validate/repair the tokens.
func (s StyleProfile) Hash() string {
	raw, err := json.Marshal(s)
	if err != nil {
		return ""
	}
	canonical, err := CanonicalBundleJSON(raw)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

// Equal reports whether two profiles carry the same tokens — by VALUE. The
// struct must never be compared with ==: Motion.Tempo is a pointer, so ==
// compares its ADDRESS, and a profile that went through a JSON clone, an
// HTTP body or a database row never equals its own origin (delivery audit
// r3, T3-03: a Tempo style stopped matching its own compiled variants in
// the automatic lookup). The canonical hash is the identity both lanes
// already share; a profile that cannot be hashed equals nothing.
func (s StyleProfile) Equal(other StyleProfile) bool {
	a, b := s.Hash(), other.Hash()
	return a != "" && a == b
}

// Constrains reports whether a profile narrows a style-sensitive lookup at
// all: the zero profile carries no token and matches every style (it is the
// "this scene states no style" value, not a profile to compare against).
func (s StyleProfile) Constrains() bool {
	return !s.Equal(StyleProfile{})
}

// NodeStyleRef surfaces the tovideo node style this profile maps to (the
// explicit native-Role ↔ StyleRef mapping the audit demanded; empty strings
// mean the profile carries no node style mapping yet).
func (s StyleProfile) NodeStyleRef() (name, version string) {
	return s.Node.Name, s.Node.Version
}
