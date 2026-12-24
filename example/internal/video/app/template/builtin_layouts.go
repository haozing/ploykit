package template

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	videoapp "myproduct/internal/video/app"
)

// Builtin layout definitions (remediation plan Task 11): the six card
// templates wrapped as videoapp.LayoutDefinition so the registry path can
// reproduce template.Apply's output WITHOUT any core-switch edits — this
// file is the only place the wrapping exists, and Apply's old signature is
// untouched.
//
// Authoring contract (role-driven, Task 9's roles are the channel):
//   - role title     → Card.Title
//   - role body      → single = Card.Body; multiple = Card.Items (listicle)
//   - role accent    → endcard CTA text (Card.Body) / decorative chrome ignored
//   - role data      → chart value labels (paired with label-role texts into
//     Card.Body "标签:值,…" — the format parseValues already accepts)
//   - role background/label/muted/decoration → chrome, geometry comes from
//     template.Apply (matched back by output order)
//
// The native theme key travels in Style.Name (Task 9: style names are
// explicit, never guessed); unknown/empty → ink. idx/total reconstruct from
// the "NN/MM" counter element (num/idx role data) when present, else 1/1.
// The card window is [1, DurationFrames] — the spec's single-composition
// semantics (multi-card projects adopt per card).

// BuiltinLayoutDefinitions returns the six wrapped card templates (called
// from the composition root; the registry seals after registration).
func BuiltinLayoutDefinitions() []videoapp.LayoutDefinition {
	defs := make([]videoapp.LayoutDefinition, 0, len(builtinTemplates))
	for _, t := range builtinTemplates {
		defs = append(defs, builtinLayout{key: t.Key})
	}
	return defs
}

type builtinLayout struct{ key string }

func (b builtinLayout) Ref() string { return b.key }

func (b builtinLayout) Apply(elements []videoapp.SceneElement, canvas videoapp.Meta, style *videoapp.StyleProfile) ([]videoapp.SceneElement, error) {
	tpl, ok := Get(b.key)
	if !ok {
		return nil, fmt.Errorf("template %q vanished from the builtin set", b.key)
	}
	themeKey := "ink"
	if style != nil && style.Name != "" {
		themeKey = style.Name
	}
	th, ok := GetTheme(themeKey)
	if !ok {
		return nil, fmt.Errorf("unknown native theme %q (valid: ink|midnight|vigoro|pastel)", themeKey)
	}
	card, idx, total, err := assembleCard(b.key, elements)
	if err != nil {
		return nil, err
	}
	elems, err := Apply(tpl, th, card, idx, total, [2]int{1, videoapp.DurationFramesOf(canvas)})
	if err != nil {
		return nil, err
	}
	out := make([]videoapp.SceneElement, 0, len(elems))
	for i := range elems {
		se, cerr := SceneElementFromElement(&elems[i])
		if cerr != nil {
			return nil, cerr
		}
		out = append(out, se)
	}
	return out, nil
}

// sceneElementFromElement converts a rendered element into an author-level
// scene element (content bag = the presentation fields; geometry in
// Placement; windows carried explicitly).
func SceneElementFromElement(el *videoapp.Element) (videoapp.SceneElement, error) {
	bag, err := videoapp.ElementContentBag(el)
	if err != nil {
		return videoapp.SceneElement{}, err
	}
	return videoapp.SceneElement{
		ID:         el.ID,
		Type:       el.Type,
		Role:       el.Role,
		Content:    bag,
		Placement:  videoapp.PlacementSpec{Mode: "absolute", X: el.X, Y: el.Y, W: el.W, H: el.H, Z: el.Z},
		StartFrame: el.StartFrame,
		EndFrame:   el.EndFrame,
		Motion:     el.Animations,
	}, nil
}

// assembleCard reconstructs (Card, idx, total) from the group's role-tagged
// elements. Text extraction reads the content bag's "text" field (the bag is
// the adopted presentation shape).
func assembleCard(key string, elements []videoapp.SceneElement) (Card, int, int, error) {
	card := Card{Role: key}
	var bodyTexts []string
	var labels, values []string
	counter := ""
	for i := range elements {
		se := &elements[i]
		text := sceneText(se.Content)
		switch se.Role {
		case "title":
			card.Title = text
		case "body":
			bodyTexts = append(bodyTexts, text)
		case "data":
			if strings.Contains(text, "/") && strings.Count(text, "/") == 1 {
				counter = text // "NN/MM" card counter
			}
			if strings.HasPrefix(se.ID, "tpl_chart") || strings.Contains(strings.ToLower(se.ID), "value") {
				values = append(values, text)
			}
		case "label":
			labels = append(labels, text)
		case "accent":
			if key == "endcard" && text != "" {
				card.Body = text // the CTA text rides the accent role
			}
		}
	}
	// listicle items: multiple body-role texts become the item list.
	if len(bodyTexts) == 1 {
		card.Body = bodyTexts[0]
	} else if len(bodyTexts) > 1 {
		card.Items = bodyTexts
	}
	// chart: the bar COUNT comes from Items (labels), the values from
	// parseValues(Body) — reconstruct both: Items = label-role texts,
	// Body = "标签:值,…" pairs (labels paired with value-role texts in
	// bar order; the pair format is what the template already accepts).
	if key == "chart" && len(values) > 0 {
		card.Items = labels
		pairs := make([]string, 0, len(values))
		for i, v := range values {
			label := fmt.Sprintf("类目%d", i+1)
			if i < len(labels) {
				label = labels[i]
			}
			pairs = append(pairs, label+":"+v)
		}
		card.Body = strings.Join(pairs, ",")
	}
	idx, total := 1, 1
	if counter != "" {
		parts := strings.SplitN(counter, "/", 2)
		a, e1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		b, e2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if e1 == nil && e2 == nil && a >= 1 && b >= a {
			idx, total = a, b
		}
	}
	return card, idx, total, nil
}

// sceneText reads the bag's "text" field (author text content).
func sceneText(content json.RawMessage) string {
	if len(content) == 0 {
		return ""
	}
	var bag struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(content, &bag); err != nil {
		return ""
	}
	return bag.Text
}
