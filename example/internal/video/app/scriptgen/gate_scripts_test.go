package scriptgen

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// TestGateScripts dry-runs the render gate's scripts (freefilm/render-gate.mjs
// --scripts) through SplitCards BEFORE anything is rendered. Two traps cost a
// full matrix run each before this test existed:
//
//   - cover / feature / endcard do not force a middle layout, so on text-only
//     input one script under all three keys is ONE film (12 of 48 cells were
//     byte-identical copies while the gate reported 48/48);
//   - the cover card absorbs paragraph 2 as its subtitle, so a 4-paragraph
//     script has no middle card at all — the chart cells never showed a chart.
//
// Every template must get its own card sequence, and the layout a template is
// supposed to exercise must actually be on stage.
func TestGateScripts(t *testing.T) {
	path := os.Getenv("PLOYKIT_GATE_SCRIPTS")
	if path == "" {
		t.Skip("PLOYKIT_GATE_SCRIPTS not set (point at the exported render-gate scripts.json)")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("render gate scripts not exported (%s): %v", path, err)
	}
	var scripts map[string]string
	if err := json.Unmarshal(raw, &scripts); err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, key := range []string{"cover", "listicle", "chart", "quote"} {
		s, ok := scripts[key]
		if !ok {
			t.Fatalf("gate has no script for %q", key)
		}
		cards, err := SplitCards(s, key)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		sig := ""
		for _, c := range cards {
			sig += c.Role + ","
		}
		if other, dup := seen[sig]; dup {
			t.Errorf("%s and %s produce the same layout %q — the gate would count them twice", key, other, sig)
		}
		seen[sig] = key
		fmt.Printf("  LAYOUT %-9s %s\n", key, sig)
		if key == "cover" {
			continue // cover stands for the derived-layout class; nothing to assert
		}
		onStage := false
		for _, c := range cards[1 : len(cards)-1] {
			if c.Role == key {
				onStage = true
			}
		}
		if !onStage {
			t.Errorf("%s: no middle card is a %s (layout %q) — the gate would not exercise it", key, key, sig)
		}
	}
}
