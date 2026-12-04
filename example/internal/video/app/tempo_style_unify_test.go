package videoapp

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// Delivery audit P1-05/P1-06 regression suite (audit doc §4 P1-05/P1-06 +
// §9.2 time/style checklist). Every test below pins one audit requirement:
//
//	§9.2 time: Tempo-only Host atBeat; Tempo NodeEvent moment driving a second
//	node; illegal/cyclic event chains; different-BPM loop variants must not be
//	reused (Segment identity).
//	§9.2 style: Motion tokens lower into animations; variant auto-lookup
//	hit/miss; Layout SafeMargin as a real layout input.

// ---- P1-05 #1: Tempo moments resolve NodeEvent/word legs -------------------

// tempoNodeEventFixture builds a Tempo-only IR (no Beats grid): one hero node
// at [48,138) declaring step.reveal {24,30} + complete {60,84}, the tempo map
// carrying a nodeEvent moment over hero.step.reveal.start.
func tempoNodeEventFixture() *IR {
	ir := validIRWithNodeAtFrame(48)
	ir.Beats = nil // TEMPO-ONLY: the legacy grid is gone
	ir.Elements[0].Node.Events = map[string]NodeEventWindow{
		"step.reveal": {Start: 24, End: 30},
		"complete":    {Start: 60, End: 84},
	}
	ir.Tempo = &TempoMap{
		Segments: []TempoSegment{
			{ID: "a", StartFrame: 0, BPM: 120, BeatsPerBar: 4},
			{ID: "b", StartFrame: 120, BPM: 150, BeatsPerBar: 4},
		},
		Moments: []BeatMoment{{
			ID:        "reveal",
			NodeEvent: &NodeEventRef{ElementID: "node_hero", Name: "step.reveal", Boundary: EventStart},
		}},
	}
	return ir
}

// TestTempoMomentResolvesNodeEvent is audit P1-05 #1's core fix: a
// Tempo-only IR's nodeEvent moment resolves to nodeWindowStart + window.Start
// (48+24 = 72) — before the fix the moment branch only read m.Bar/m.Beat and
// fell to the segment origin.
func TestTempoMomentResolvesNodeEvent(t *testing.T) {
	ir := tempoNodeEventFixture()
	got, err := BeatFrame(ir, &BeatRef{Moment: "reveal"})
	require.NoError(t, err)
	require.Equal(t, 72, got, "tempo nodeEvent moment = node start 48 + event start 24")

	// OffsetFrames rides the same resolution.
	got, err = BeatFrame(ir, &BeatRef{Moment: "reveal", OffsetFrames: 2})
	require.NoError(t, err)
	require.Equal(t, 74, got)

	// Double-validate stays clean (the write gate is idempotent).
	require.NoError(t, Validate(ir))
	require.NoError(t, Validate(ir))
}

// TestTempoMomentDrivesSecondNode is audit §9.2's "Tempo moment 驱动第二节点":
// a second node anchored atBeat on the Tempo nodeEvent moment gets its host
// window at hero.step.reveal.start (72), and a native animation on the same
// moment resolves to the identical frame — one event, one frame, three
// consumers, all through the unified resolution.
func TestTempoMomentDrivesSecondNode(t *testing.T) {
	ir := tempoNodeEventFixture()
	second := *ir.Elements[0].Node
	second.AtFrame = nil
	second.AtBeat = &BeatRef{Moment: "reveal"}
	ir.Elements = append(ir.Elements,
		Element{ // native title, event-anchored via animation
			ID: "title", Type: "text", Text: "标题", X: 40, Y: 200, W: 500, H: 90, Z: 3,
			Animations: []ElementAnimation{{
				ID: "title-in", Type: "fadeIn", DurationFrames: 12,
				AtBeat: &BeatRef{Moment: "reveal"},
			}},
		},
		Element{ID: "hero-b", Type: ElementNode, X: 0, Y: 0, W: 1080, H: 1920, Z: 2, Node: &second},
	)
	ir.Meta.DurationSec = float64(72+90+30) / 30 // the second node window must fit

	require.NoError(t, Validate(ir))
	require.NoError(t, ResolveBeats(ir))

	require.Equal(t, 72, *ir.Elements[1].Animations[0].AtFrame, "native animation on the tempo event moment")
	win, err := resolveNodeWindow(ir, ir.Elements[2])
	require.NoError(t, err)
	require.Equal(t, 72, win.StartFrame, "second node window starts at the tempo-resolved event frame")
}

// TestTempoMomentsValidate is the audit's "Tempo moments 做完整校验": the
// tempo map's own moments go through the same fail-closed matrix as the
// legacy grid's (id required, unique, addressing-mode exclusivity,
// resolvability, cycling rejection) — before the fix only ir.Beats.Moments
// were validated.
func TestTempoMomentsValidate(t *testing.T) {
	mk := func(mut func(*TempoMap)) *IR {
		ir := tempoNodeEventFixture()
		mut(ir.Tempo)
		return ir
	}
	bad := []struct {
		name    string
		mut     func(*TempoMap)
		wantErr string
	}{
		{
			name: "empty moment id",
			mut:  func(tm *TempoMap) { tm.Moments[0].ID = "" },
			wantErr: "tempo.moments[0].id",
		},
		{
			name: "duplicate moment id",
			mut: func(tm *TempoMap) {
				tm.Moments = append(tm.Moments, BeatMoment{ID: "reveal", Bar: 1, Beat: 0})
			},
			wantErr: "duplicate moment id",
		},
		{
			name: "nodeEvent and bar/beat are mutually exclusive",
			mut:  func(tm *TempoMap) { tm.Moments[0].Bar = 1 },
			wantErr: "exactly one",
		},
		{
			name: "undeclared event fails closed",
			mut: func(tm *TempoMap) {
				tm.Moments[0].NodeEvent.Name = "private.thing"
			},
			wantErr: "does not declare public event",
		},
		{
			name: "cyclic event chain fails closed",
			mut: func(tm *TempoMap) {
				// hero's own window becomes event-anchored on the moment that
				// resolves through hero — the cycle must be rejected at write
				// time, not loop. (The node's own anchor validation surfaces
				// the cycle first: its atBeat resolves through the same
				// moment.)
				tm.Moments[0].NodeEvent.Name = "complete"
			},
			wantErr: "event moments must not cycle",
		},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			ir := mk(tc.mut)
			// The cycle case needs the hero anchored via the moment itself to
			// be a true cycle; with the hero at a fixed frame the undeclared/
			// exclusive legs still hold. For the cycle leg, re-anchor hero on
			// the moment.
			if tc.name == "cyclic event chain fails closed" {
				ir.Elements[0].Node.AtFrame = nil
				ir.Elements[0].Node.AtBeat = &BeatRef{Moment: "reveal"}
				ir.Meta.DurationSec = 8
			}
			err := Validate(ir)
			require.Error(t, err, "must fail closed")
			require.Contains(t, err.Error(), tc.wantErr)
		})
	}

	t.Run("cyclic chain through resolution fails closed", func(t *testing.T) {
		ir := mk(func(tm *TempoMap) { tm.Moments[0].NodeEvent.Name = "complete" })
		ir.Elements[0].Node.AtFrame = nil
		ir.Elements[0].Node.AtBeat = &BeatRef{Moment: "reveal"}
		ir.Meta.DurationSec = 8
		_, err := BeatFrame(ir, &BeatRef{Moment: "reveal"})
		require.Error(t, err, "self-referencing tempo nodeEvent chain must fail closed")
	})
}

// ---- P1-05 #2: Tempo-only Host atBeat --------------------------------------

// TestTempoOnlyHostTransformAtBeat is audit P1-05 #2: a Tempo-only IR (no
// Beats grid) resolves a HostTransform atBeat — before the fix
// ResolveHostTransform hard-required ir.Beats != nil and rejected the anchor
// even though BeatFrame supports Tempo.
func TestTempoOnlyHostTransformAtBeat(t *testing.T) {
	ir := validIRWithNodeAtFrame(0)
	ir.Beats = nil
	// Tempo: 150BPM, 4/4 → bar1 beat0 = round(4 × 60/150 × 30) = 48.
	ir.Tempo = &TempoMap{Segments: []TempoSegment{
		{ID: "a", StartFrame: 0, BPM: 150, BeatsPerBar: 4},
	}}
	ir.Elements[0].Node.Host = &HostTransform{
		Scale: &ScalarTween{From: 1, To: 2, AtBeat: &BeatRef{Bar: intp(1), Beat: f64p(0)}, DurationFrames: 10},
	}
	require.NoError(t, Validate(ir), "tempo-only host atBeat must validate")
	resolved, err := ResolveHostTransform(ir.Elements[0].Node.Host, ir)
	require.NoError(t, err)
	require.NotNil(t, resolved.Scale.AtFrame)
	require.Equal(t, 48, *resolved.Scale.AtFrame, "bar1 @150BPM30fps = 48")
	require.Nil(t, resolved.Scale.AtBeat, "resolved transform must carry the flat frame")

	// And the segment-addressed form too.
	ir.Elements[0].Node.Host.Scale.AtBeat = &BeatRef{Segment: strp("a"), Bar: intp(1), Beat: f64p(0)}
	resolved, err = ResolveHostTransform(ir.Elements[0].Node.Host, ir)
	require.NoError(t, err)
	require.NotNil(t, resolved.Scale.AtFrame)
	require.Equal(t, 48, *resolved.Scale.AtFrame)
}

// TestNodeAtBeatOnTempoOnlyIR pins the same unification for the node's own
// atBeat (node_ir.go / node_timing.go carried the same grid-only gate).
func TestNodeAtBeatOnTempoOnlyIR(t *testing.T) {
	ir := validIRWithNodeAtFrame(0)
	ir.Beats = nil
	ir.Tempo = &TempoMap{Segments: []TempoSegment{
		{ID: "a", StartFrame: 0, BPM: 150, BeatsPerBar: 4},
	}}
	ir.Elements[0].Node.AtFrame = nil
	ir.Elements[0].Node.AtBeat = &BeatRef{Segment: strp("a"), Bar: intp(1), Beat: f64p(0)}
	// The tempo-resolved window [48,138) must fit: extend the composition.
	ir.Meta.DurationSec = float64(138+30) / 30
	require.NoError(t, Validate(ir))
	win, err := resolveNodeWindow(ir, ir.Elements[0])
	require.NoError(t, err)
	require.Equal(t, 48, win.StartFrame)

	// No beat document at all still fails closed.
	ir.Tempo = nil
	err = Validate(ir)
	require.Error(t, err)
	require.Contains(t, err.Error(), "beats grid or tempo map")
}

// ---- P1-05 #3: Segment identity / variant selection ------------------------

// listingRepo is a fakeSourceRepo with the optional ListVariants capability
// (§22.1 fake registry extension; no divergent fixture).
type listingRepo struct {
	fakeSourceRepo
}

func (r *listingRepo) ListVariants(_ context.Context, wsID string) ([]CatalogVariantRow, error) {
	var out []CatalogVariantRow
	for _, v := range r.variants {
		if v.WorkspaceID == wsID {
			out = append(out, CatalogVariantRow{Variant: *v, DefinitionRef: "hero-title@3", Kind: ComponentNode})
		}
	}
	return out, nil
}

// tempoStyle is midnightProfile with a Motion.Tempo identity: the variant is
// "compiled against" that segment.
func tempoStyle(id string, bpm float64, beatsPerBar, start int) StyleProfile {
	p := midnightProfile()
	p.Motion.Tempo = &TempoSegment{ID: id, StartFrame: start, BPM: bpm, BeatsPerBar: beatsPerBar}
	return p
}

// segmentSpec builds a tempo-carrying spec with one component instance.
func segmentSpec(segment string) SceneSpec {
	spec := validSceneSpec()
	spec.Components = nil // drop the legacy instance; tests add their own
	spec.Beats = &TempoMap{Segments: []TempoSegment{
		{ID: "slow", StartFrame: 0, BPM: 120, BeatsPerBar: 4},
		{ID: "fast", StartFrame: 120, BPM: 150, BeatsPerBar: 4},
	}}
	return spec
}

// seedVariant stores a published node-bundle variant with a working manifest
// under ws (P1-02: the artifact lane is declared explicitly — these fixtures
// exercise the NodeRef path, so they must not fall into the go-ir fork).
func seedVariant(t *testing.T, repo *listingRepo, store *fakeManifestStore, ws, id string, style StyleProfile, viewport Viewport, fps int) ComponentVariant {
	t.Helper()
	v := variantFor(validComponentSource(), style, viewport, fps)
	v.ID = id
	v.Status = VariantStatusPublished
	v.WorkspaceID = ws
	v.ArtifactKind = ArtifactKindNodeBundle
	v.IRSnapshot = nil
	manifestKey, bundleKey := NodeBundleKeys(ws, remediationNodeHash)
	v.ManifestKey = manifestKey
	v.BundleHash = remediationNodeHash
	v.BundleKey = bundleKey
	v.BundleBytesSHA256 = remediationNodeHash
	store.putManifest(manifestKey, ws, remediationNodeHash, 90, fps, viewport, nil)
	repo.variants[ws + "|" + v.VariantHash] = &v
	return v
}

// TestDifferentBPMLoopDoesNotReuseVariant is audit §9.2's "不同 BPM loop 不
// 复用变体": an explicit variant compiled at 120BPM placed into a scene whose
// instance binds the 150BPM segment is rejected with the structured
// recompile error; the same variant against the matching segment embeds.
func TestDifferentBPMLoopDoesNotReuseVariant(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	repo := &listingRepo{fakeSourceRepo: *newFakeSourceRepo()}
	v := seedVariant(t, repo, store, "ws", "v-120", tempoStyle("slow", 120, 4, 0),
		Viewport{Width: 960, Height: 540}, 30)

	spec := segmentSpec("")
	ci := ComponentInstance{ID: "loop", VariantID: v.ID, X: 0, Y: 0, Z: 2,
		AtFrame: intp(0), Segment: "fast"}

	// 120BPM variant under the 150BPM segment: rejected, structured error.
	_, err := lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.Error(t, err)
	require.Contains(t, err.Error(), "recompile", "the error must point at the remedy")
	require.Contains(t, err.Error(), "segment \"fast\"")

	// The same variant under its own segment: embeds.
	ci.Segment = "slow"
	els, err := lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.NoError(t, err)
	require.Len(t, els, 1, "node-bundle variants lower to exactly one NodeRef element")
	require.Equal(t, v.ID, els[0].Node.VariantID)

	// A tempo-less variant is equally rejected under a bound segment.
	plain := seedVariant(t, repo, store, "ws", "v-plain", midnightProfile(),
		Viewport{Width: 960, Height: 540}, 30)
	ci.VariantID = plain.ID
	ci.Segment = "slow"
	_, err = lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no tempo identity")

	// Unset segment on a tempo-map spec binds the FIRST segment: the 120
	// variant matches, the 150 one does not.
	ci.VariantID = v.ID
	ci.Segment = ""
	_, err = lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.NoError(t, err)

	fast := seedVariant(t, repo, store, "ws", "v-150", tempoStyle("fast", 150, 4, 120),
		Viewport{Width: 960, Height: 540}, 30)
	ci.VariantID = fast.ID
	_, err = lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.Error(t, err, "150BPM variant must not embed under the default (first) segment")

	// Unknown segment name fails closed (no silent re-bind).
	ci.Segment = "nope"
	_, err = lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unknown tempo segment")

	// A spec without a tempo document ignores Segment entirely.
	noTempo := validSceneSpec()
	noTempo.Components = nil
	ci.Segment = "fast"
	els, err = lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &noTempo)
	require.NoError(t, err, "segment is meaningless without a tempo document")
	require.Len(t, els, 1)
	require.Equal(t, fast.ID, els[0].Node.VariantID)
}

// TestVariantAutoLookupHitAndMiss is audit P1-06's auto-lookup requirement:
// an instance without variantID finds the published variant matching the
// spec's Style/Viewport/FPS; a miss (or a tempo mismatch under a bound
// segment) is the structured compile remedy error.
func TestVariantAutoLookupHitAndMiss(t *testing.T) {
	store := &fakeManifestStore{objects: map[string][]byte{}}
	repo := &listingRepo{fakeSourceRepo: *newFakeSourceRepo()}

	spec := validSceneSpec()
	spec.Components = nil
	// The default spec meta is 1080x1920@30 with Style unset.
	v := seedVariant(t, repo, store, "ws", "v-auto", midnightProfile(),
		Viewport{Width: 1080, Height: 1920}, 30)

	ci := ComponentInstance{ID: "hero", X: 0, Y: 0, Z: 2, AtFrame: intp(0)}
	els, err := lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec)
	require.NoError(t, err, "auto-lookup must find the matching published variant")
	require.Len(t, els, 1)
	require.Equal(t, v.ID, els[0].Node.VariantID)

	// Draft variants are not candidates: seed only drafts → miss.
	repo2 := &listingRepo{fakeSourceRepo: *newFakeSourceRepo()}
	d := v
	d.Status = VariantStatusDraft
	repo2.variants["ws|"+d.VariantHash] = &d
	_, err = lowerComponentInstance(context.Background(), &ci, repo2, "ws", store, 0, &spec)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no published variant matches")

	// Viewport/fps mismatch → miss.
	spec2 := validSceneSpec()
	spec2.Components = nil
	spec2.Meta.Width, spec2.Meta.Height = 1920, 1080
	_, err = lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &spec2)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no published variant matches")

	// Style mismatch → miss.
	styled := validSceneSpec()
	styled.Components = nil
	st := midnightProfile()
	st.Name = "editorial-clean"
	styled.Style = &st
	_, err = lowerComponentInstance(context.Background(), &ci, repo, "ws", store, 0, &styled)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no published variant matches")

	// Tempo-mismatch under a bound segment → miss even when style/viewport/fps
	// would otherwise hit.
	tempoSpec := segmentSpec("")
	tempoSpec.Meta = spec.Meta
	ci2 := ci
	ci2.Segment = "fast" // 150BPM; only the 120 variant exists → tempo miss
	_, err = lowerComponentInstance(context.Background(), &ci2, repo, "ws", store, 0, &tempoSpec)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no published variant matches")

	// Non-listing repository → explicit capability error (not a silent fail).
	_, err = lowerComponentInstance(context.Background(), &ci, newFakeSourceRepo(), "ws", store, 0, &spec)
	require.Error(t, err)
	require.Contains(t, err.Error(), "pass the variantId explicitly")
}

// ---- P1-06 #1: Motion tokens lower into animations -------------------------

// TestMotionTokensLowerIntoAnimations is audit P1-06's schema assertion:
// MotionTokens.Enter/Exit/Easing/DurationFrames become concrete
// ElementAnimation atoms on the lowered IR — changing Motion changes the
// video, not just the spec hash.
func TestMotionTokensLowerIntoAnimations(t *testing.T) {
	spec := validSceneSpec()
	spec.Elements = spec.Elements[:1]
	spec.Components = nil
	// A visibility window (inside the 90-frame composition) so the
	// window-scoped fade contract is observable.
	start, end := 12, 80
	spec.Elements[0].StartFrame = &start
	spec.Elements[0].EndFrame = &end
	st := midnightProfile()
	st.Motion = MotionTokens{Enter: "fadeIn", Exit: "fadeOut", Easing: "power3.out", DurationFrames: 24}
	spec.Style = &st

	ir, err := lowerSceneDefault(context.Background(), spec, nil, "ws", nil)
	require.NoError(t, err)
	el := ir.Elements[0]
	require.NotEmpty(t, el.Animations, "motion tokens must lower into animations")

	var enter, exit *ElementAnimation
	for i := range el.Animations {
		switch el.Animations[i].Type {
		case "fadeIn":
			enter = &el.Animations[i]
		case "fadeOut":
			exit = &el.Animations[i]
		}
	}
	require.NotNil(t, enter, "Enter token lowers a fadeIn")
	require.NotNil(t, exit, "Exit token lowers a fadeOut")
	require.Equal(t, 24, enter.DurationFrames, "DurationFrames token applied")
	require.Equal(t, "power3.out", enter.Easing, "Easing token applied")
	require.NotNil(t, enter.AtFrame, "enter is explicitly anchored")
	require.Equal(t, 12, *enter.AtFrame, "enter pins to the element window's opening frame")
	require.Equal(t, 56, *exit.AtFrame, "exit pins to endFrame 80 - the 24-frame token duration")

	// Without a window, enter defaults to frame 0 and exit stays
	// builder-anchored (window contract).
	spec2 := spec
	spec2.Elements[0].StartFrame, spec2.Elements[0].EndFrame = nil, nil
	ir2, err := lowerSceneDefault(context.Background(), spec2, nil, "ws", nil)
	require.NoError(t, err)
	var enter2, exit2 *ElementAnimation
	for i := range ir2.Elements[0].Animations {
		an := ir2.Elements[0].Animations[i]
		if an.Type == "fadeIn" {
			enter2 = &an
		}
		if an.Type == "fadeOut" {
			exit2 = &an
		}
	}
	require.NotNil(t, enter2)
	require.NotNil(t, exit2)
	require.Equal(t, 0, *enter2.AtFrame, "window-less enter anchors at 0")
	require.Nil(t, exit2.AtFrame, "window-less exit defers to the builder's fade anchoring")

	// Explicit element motion wins: an existing fadeIn suppresses the token's.
	spec3 := spec
	spec3.Elements[0].Motion = []ElementAnimation{{ID: "own", Type: "fadeIn", DurationFrames: 6}}
	ir3, err := lowerSceneDefault(context.Background(), spec3, nil, "ws", nil)
	require.NoError(t, err)
	fades := 0
	for _, an := range ir3.Elements[0].Animations {
		if an.Type == "fadeIn" {
			fades++
			require.Equal(t, 6, an.DurationFrames, "the explicit animation survives untouched")
		}
	}
	require.Equal(t, 1, fades, "no duplicate fadeIn lowered over the explicit one")
}

// TestMotionTokenRecipeNameValidation pins the format gate: an illegal
// recipe name (whitespace, leading caps, separators) fails closed at
// lowering with a field-level error.
func TestMotionTokenRecipeNameValidation(t *testing.T) {
	spec := validSceneSpec()
	spec.Elements = spec.Elements[:1]
	spec.Components = nil
	st := midnightProfile()
	st.Motion = MotionTokens{Enter: "pop in", Easing: "power2.out"}
	spec.Style = &st
	_, err := lowerSceneDefault(context.Background(), spec, nil, "ws", nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "not a legal motion recipe name")

	st.Motion.Enter = "PopIn"
	_, err = lowerSceneDefault(context.Background(), spec, nil, "ws", nil)
	require.Error(t, err)

	// A legal recipe name lowers (resolution happens at the compose layer).
	st.Motion.Enter = "popIn"
	_, err = lowerSceneDefault(context.Background(), spec, nil, "ws", nil)
	require.NoError(t, err)

	// Illegal easing fails through the IR whitelist.
	st.Motion.Enter = "fadeIn"
	st.Motion.Easing = "spring(3)"
	_, err = lowerSceneDefault(context.Background(), spec, nil, "ws", nil)
	require.Error(t, err)
}

// ---- P1-06 #3: Layout tokens as a real layout input ------------------------

// TestSafeMarginConstrainsLayoutGeometry is audit P1-06's layout-token
// requirement: the two-column layout consumes SafeMargin/Gap for its
// computed columns, and layout output that violates the band is rejected.
func TestSafeMarginConstrainsLayoutGeometry(t *testing.T) {
	elements := NewElementRegistry()
	require.NoError(t, elements.Register(TwoLineBadgeDefinition{}))
	elements.Seal()
	layouts := NewLayoutRegistry()
	require.NoError(t, layouts.Register(TwoColumnLayoutDefinition{}))
	layouts.Seal()

	spec := validSceneSpecWithBadge("two-line-badge", "two-column")
	spec.Meta.Width, spec.Meta.Height = 1080, 1920
	st := midnightProfile() // SafeMargin 96, Gap 24
	spec.Style = &st
	ir, err := LowerScene(context.Background(), spec, elements, layouts, nil, "ws", nil)
	require.NoError(t, err)
	for _, el := range ir.Elements {
		if el.Role == "" || el.Role == "background" || el.Role == "decoration" {
			continue
		}
		require.GreaterOrEqual(t, el.X, 96.0, "computed geometry must keep the safe band")
		require.LessOrEqual(t, el.X+el.W, 1080.0-96.0)
	}

	// The same spec without tokens keeps the legacy column math (30).
	specPlain := validSceneSpecWithBadge("two-line-badge", "two-column")
	specPlain.Meta.Width, specPlain.Meta.Height = 1080, 1920
	irPlain, err := LowerScene(context.Background(), specPlain, elements, layouts, nil, "ws", nil)
	require.NoError(t, err)
	require.Equal(t, 1080/4.0-480/2.0, irPlain.Elements[0].X, "token-less path is unchanged")
}

// TestSafeMarginRejectsViolatingLayout pins the fail-closed leg: a layout
// definition that computes geometry outside the profile's safe band is a
// field-level rejection (a rogue registered layout cannot silently violate
// the author's safe margin).
func TestSafeMarginRejectsViolatingLayout(t *testing.T) {
	violating := boundedLayout{}
	elements := NewElementRegistry()
	require.NoError(t, elements.Register(TwoLineBadgeDefinition{}))
	elements.Seal()
	layouts := NewLayoutRegistry()
	require.NoError(t, layouts.Register(violating))
	layouts.Seal()

	spec := validSceneSpecWithBadge("two-line-badge", "violating")
	spec.Meta.Width, spec.Meta.Height = 1080, 1920
	// The badge scene element carries a role so the constraint (which
	// exempts role-less chrome) gates it; the lowered lines inherit title/
	// label roles from the definition.
	spec.Elements[0].Role = "body"
	st := midnightProfile()
	spec.Style = &st
	_, err := LowerScene(context.Background(), spec, elements, layouts, nil, "ws", nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "safe margin")
}

// boundedLayout is a deliberately bad layout: it drags content to x=0,
// inside any positive safe margin.
type boundedLayout struct{}

func (boundedLayout) Ref() string { return "violating" }

func (boundedLayout) Apply(elements []SceneElement, _ Meta, _ *StyleProfile) ([]SceneElement, error) {
	for i := range elements {
		if elements[i].Role == "background" {
			continue
		}
		elements[i].Placement.X = 0
	}
	return elements, nil
}
