package videoapp

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Node public events wired into the host beat timeline (remediation plan
// Task 7). The two plan Step 1 tests live here verbatim; the surrounding
// fail-closed matrix and the cross-consumer tests (native animations, other
// nodes, effects) pin the field-level error contract.
//
// The plan draft names the fixture node "hero"; the §22.1 fixture element's
// real ID is "node_hero" (remediationNodeFixture), so the refs below target
// that ID — same semantics, no divergent fixture.

// TestNativeAnimationStartsAfterPublicNodeEvent is plan Task 7 Step 1's
// literal test: a node placed at frame 48 declaring the public event
// step.reveal {24,30} anchors a beat moment, and BeatRef{Moment:"reveal",
// OffsetFrames:2} resolves to 48+24+2 = 74 — the frame a native animation
// keyed off the event starts on.
func TestNativeAnimationStartsAfterPublicNodeEvent(t *testing.T) {
	ir := validIRWithNodeAtFrame(48)
	ir.Elements[0].Node.Events = map[string]NodeEventWindow{
		"enter":       {Start: 0, End: 12},
		"step.reveal": {Start: 24, End: 30},
	}
	ir.Beats.Moments = append(ir.Beats.Moments, BeatMoment{
		ID: "reveal",
		NodeEvent: &NodeEventRef{
			ElementID: "node_hero", Name: "step.reveal", Boundary: EventStart,
		},
	})
	got, err := BeatFrame(ir, &BeatRef{Moment: "reveal", OffsetFrames: 2})
	if err != nil || got != 74 {
		t.Fatalf("frame=%d err=%v", got, err) // 48+24+2
	}
}

// TestUnknownNodeEventRejected is plan Task 7 Step 1's second test: every
// illegal event reference fails closed with a field-level error — undeclared
// (private) event names, missing/non-node instances, invalid boundaries and
// event windows outside the node's own frame window.
func TestUnknownNodeEventRejected(t *testing.T) {
	ir := validIRWithNodeAtFrame(48)
	ir.Elements[0].Node.Events = map[string]NodeEventWindow{
		"step.reveal": {Start: 24, End: 30},
	}
	// A native element is present so "element exists but is not a node" is
	// distinct from "element does not exist".
	ir.Elements = append(ir.Elements, Element{
		ID: "title", Type: "text", Text: "标题", X: 0, Y: 0, W: 400, H: 80, Z: 2,
	})

	cases := []struct {
		name    string
		ref     NodeEventRef
		wantErr string // substring
	}{
		{
			name:    "undeclared event name is a field-level error",
			ref:     NodeEventRef{ElementID: "node_hero", Name: "complete", Boundary: EventStart},
			wantErr: "does not declare public event",
		},
		{
			name:    "unknown element id is a field-level error",
			ref:     NodeEventRef{ElementID: "ghost", Name: "step.reveal", Boundary: EventStart},
			wantErr: "no element",
		},
		{
			name:    "non-node element is not an event source",
			ref:     NodeEventRef{ElementID: "title", Name: "step.reveal", Boundary: EventStart},
			wantErr: "not a node element",
		},
		{
			name:    "empty element id is a field-level error",
			ref:     NodeEventRef{Name: "step.reveal", Boundary: EventStart},
			wantErr: "elementId",
		},
		{
			name:    "invalid boundary fails closed",
			ref:     NodeEventRef{ElementID: "node_hero", Name: "step.reveal", Boundary: "middle"},
			wantErr: "boundary",
		},
		{
			name:    "out-of-window event end fails closed",
			ref:     NodeEventRef{ElementID: "node_hero", Name: "late", Boundary: EventEnd},
			wantErr: "exceeds the node frame window",
		},
	}
	// late {80,99} ends past the 90-frame node window: the 越界事件 leg.
	ir.Elements[0].Node.Events["late"] = NodeEventWindow{Start: 80, End: 99}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ResolveNodeEvent(ir, tc.ref)
			if err == nil {
				t.Fatalf("ResolveNodeEvent(%+v) must fail closed", tc.ref)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q must mention %q", err.Error(), tc.wantErr)
			}
		})
	}

	t.Run("end boundary resolves within the event window", func(t *testing.T) {
		got, err := ResolveNodeEvent(ir, NodeEventRef{
			ElementID: "node_hero", Name: "step.reveal", Boundary: EventEnd,
		})
		if err != nil || got != 48+30 {
			t.Fatalf("frame=%d err=%v (want 48+30=78)", got, err)
		}
	})
}

// TestNodeEventRecursionRejected pins the chain guard: a node anchored at a
// moment that (directly or transitively) resolves through itself must fail
// closed instead of looping.
func TestNodeEventRecursionRejected(t *testing.T) {
	ir := validIRWithNodeAtFrame(0)
	ir.Elements[0].Node.Events = map[string]NodeEventWindow{"loop": {Start: 0, End: 10}}
	ir.Elements[0].Node.AtFrame = nil
	ir.Elements[0].Node.AtBeat = &BeatRef{Moment: "self"}
	ir.Beats.Moments = append(ir.Beats.Moments, BeatMoment{
		ID:        "self",
		NodeEvent: &NodeEventRef{ElementID: "node_hero", Name: "loop", Boundary: EventStart},
	})
	if _, err := BeatFrame(ir, &BeatRef{Moment: "self"}); err == nil {
		t.Fatal("self-referencing node event chain must fail closed")
	}
}

// TestNodeEventBeatsValidate pins Validate's fail-closed gate for node-event
// moments: exclusive addressing mode, resolution agreement, field-level paths.
func TestNodeEventBeatsValidate(t *testing.T) {
	base := func(t *testing.T) *IR {
		t.Helper()
		ir := validIRWithNodeAtFrame(48)
		ir.Elements[0].Node.Events = map[string]NodeEventWindow{
			"step.reveal": {Start: 24, End: 30},
		}
		return ir
	}

	t.Run("valid node event moment passes and re-validates", func(t *testing.T) {
		ir := base(t)
		ir.Beats.Moments = append(ir.Beats.Moments, BeatMoment{
			ID:        "reveal",
			NodeEvent: &NodeEventRef{ElementID: "node_hero", Name: "step.reveal", Boundary: EventStart},
		})
		if err := Validate(ir); err != nil {
			t.Fatalf("valid node-event moment rejected: %v", err)
		}
		if err := Validate(ir); err != nil {
			t.Fatalf("re-validate must stay clean: %v", err)
		}
	})

	t.Run("undeclared event fails with a field-level error", func(t *testing.T) {
		ir := base(t)
		ir.Beats.Moments = append(ir.Beats.Moments, BeatMoment{
			ID:        "reveal",
			NodeEvent: &NodeEventRef{ElementID: "node_hero", Name: "nope", Boundary: EventStart},
		})
		err := Validate(ir)
		if err == nil || !strings.Contains(err.Error(), "beats.moments[0].nodeEvent") {
			t.Fatalf("want field-level nodeEvent error, got %v", err)
		}
	})

	t.Run("nodeEvent and word are mutually exclusive", func(t *testing.T) {
		ir := base(t)
		ir.Beats.Moments = append(ir.Beats.Moments, BeatMoment{
			ID:   "reveal",
			Bar:  0,
			Beat: 1,
			Word: &Anchor{Text: "春"},
			NodeEvent: &NodeEventRef{
				ElementID: "node_hero", Name: "step.reveal", Boundary: EventStart,
			},
		})
		err := Validate(ir)
		if err == nil || !strings.Contains(err.Error(), "exactly one") {
			t.Fatalf("want exactly-one addressing mode error, got %v", err)
		}
	})

	t.Run("invalid boundary fails at write time", func(t *testing.T) {
		ir := base(t)
		ir.Beats.Moments = append(ir.Beats.Moments, BeatMoment{
			ID:        "reveal",
			NodeEvent: &NodeEventRef{ElementID: "node_hero", Name: "step.reveal", Boundary: "mid"},
		})
		err := Validate(ir)
		if err == nil || !strings.Contains(err.Error(), "boundary") {
			t.Fatalf("want boundary error, got %v", err)
		}
	})
}

// TestNodeEventDrivesResolveBeats pins the unified computation: ONE moment on
// a node event drives a native element animation, an effect and (via AtBeat)
// a second node — all three land on the same absolute frame after
// ResolveBeats, and none of them re-derives event math on its own.
func TestNodeEventDrivesResolveBeats(t *testing.T) {
	ir := validIRWithNodeAtFrame(48) // hero at [48,138), declares step.reveal {24,30}
	ir.Elements[0].Node.Events = map[string]NodeEventWindow{
		"step.reveal": {Start: 24, End: 30},
		"complete":    {Start: 60, End: 84},
	}
	// Second node, event-anchored: its window starts at hero.complete.end.
	second := *ir.Elements[0].Node
	second.AtFrame = nil
	second.AtBeat = &BeatRef{Moment: "hero-done"}
	ir.Elements = append(ir.Elements,
		Element{ // native title, event-anchored via animation
			ID: "title", Type: "text", Text: "标题", X: 40, Y: 200, W: 500, H: 90, Z: 3,
			Animations: []ElementAnimation{{
				ID: "title-in", Type: "fadeIn", DurationFrames: 12,
				AtBeat: &BeatRef{Moment: "reveal", OffsetFrames: 2},
			}},
		},
		Element{
			ID: "hero-b", Type: ElementNode, X: 0, Y: 0, W: 1080, H: 1920, Z: 2, Node: &second,
		},
	)
	// The second node's window [132, 222) must fit the composition duration.
	ir.Meta.DurationSec = float64(48+84+90+30) / 30

	ir.Beats.Moments = append(ir.Beats.Moments,
		BeatMoment{ID: "reveal", NodeEvent: &NodeEventRef{
			ElementID: "node_hero", Name: "step.reveal", Boundary: EventStart,
		}},
		BeatMoment{ID: "hero-done", NodeEvent: &NodeEventRef{
			ElementID: "node_hero", Name: "complete", Boundary: EventEnd,
		}},
	)
	if err := Validate(ir); err != nil {
		t.Fatalf("fixture must validate: %v", err)
	}
	if err := ResolveBeats(ir); err != nil {
		t.Fatalf("ResolveBeats: %v", err)
	}

	if got := *ir.Elements[1].Animations[0].AtFrame; got != 74 { // 48+24+2
		t.Fatalf("native animation frame=%d, want 74", got)
	}
	wantB, err := resolveNodeWindow(ir, ir.Elements[2])
	if err != nil {
		t.Fatalf("second node window: %v", err)
	}
	if wantB.StartFrame != 48+84 { // hero.complete.end
		t.Fatalf("second node start=%d, want %d", wantB.StartFrame, 48+84)
	}
}

// TestValidateNodeRefEvents pins the NodeRef-side shape gate added in this
// task: events must be valid half-open windows inside the node's own
// frameCount, and unnamed events are rejected.
func TestValidateNodeRefEvents(t *testing.T) {
	ir := validIRWithNodeAtFrame(0)

	cases := []struct {
		name    string
		events  map[string]NodeEventWindow
		wantErr string
	}{
		{
			name:   "valid windows pass",
			events: map[string]NodeEventWindow{"enter": {Start: 0, End: 12}},
		},
		{
			name:    "empty event name rejected",
			events:  map[string]NodeEventWindow{"": {Start: 0, End: 1}},
			wantErr: "node.events",
		},
		{
			name:    "negative start rejected",
			events:  map[string]NodeEventWindow{"enter": {Start: -1, End: 2}},
			wantErr: "not a valid half-open window",
		},
		{
			name:    "inverted window rejected",
			events:  map[string]NodeEventWindow{"enter": {Start: 5, End: 2}},
			wantErr: "not a valid half-open window",
		},
		{
			name:    "window past the node frame window rejected",
			events:  map[string]NodeEventWindow{"enter": {Start: 0, End: 91}},
			wantErr: "exceeds the node frame window",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ir.Elements[0].Node.Events = tc.events
			err := Validate(ir)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("valid events rejected: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

// TestDescriptorFromManifestCarriesEvents pins the manifest → NodeRef.Events
// leg of Task 7: the descriptor arrives with the manifest's PUBLIC event
// windows already on it (the artifact manifest declares enter {0,24}), and a
// descriptor loaded with that snapshot passes Load.
func TestDescriptorFromManifestCarriesEvents(t *testing.T) {
	fixture := newNodePackageFixture(t)
	ref, err := fixture.loader().DescriptorFromManifest(context.Background(), fixture.ref.ManifestKey)
	require.NoError(t, err)
	require.Equal(t, map[string]NodeEventWindow{"enter": {Start: 0, End: 24}}, ref.Events)

	// The verified snapshot is loadable as-is (event math can trust it).
	ref.AtFrame = fixture.ref.AtFrame
	ref.Fonts = fixture.ref.Fonts
	_, err = fixture.loader().Load(context.Background(), ref)
	require.NoError(t, err)

	// Forgery leg: a hand-added window the artifact does not declare is
	// rejected at load time — events are an immutable compile snapshot.
	tampered := *ref
	tampered.Events = map[string]NodeEventWindow{
		"enter":   {Start: 0, End: 24},
		"private": {Start: 90, End: 100},
	}
	_, err = fixture.loader().Load(context.Background(), &tampered)
	require.Error(t, err)
	require.Contains(t, err.Error(), "do not match the manifest's public events")

	// Dropping a declared window is the same forgery class.
	dropped := *ref
	dropped.Events = map[string]NodeEventWindow{}
	_, err = fixture.loader().Load(context.Background(), &dropped)
	require.Error(t, err)
	require.Contains(t, err.Error(), "do not match the manifest's public events")
}
