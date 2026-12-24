package videoapp

import (
	"fmt"
	"math"
	"sort"
)

// Multi-segment tempo maps (remediation plan Task 14, F-05): one composition
// can change BPM / bar length mid-timeline WITHOUT splitting renders or
// recompiling node packages — the beat grid becomes a first-class semantic
// document (IR.Tempo) that the SAME beat resolution reads.
//
// Compatibility: IR.Beats (the single-grid form) stays fully valid; IR.Tempo
// takes precedence when set, and FromLegacyBeatGrid converts a grid into the
// single-segment TempoMap shape (AdoptIR's path). BeatRef.Segment names a
// segment; empty = the segment containing the resolved bar/beat position, or
// the first segment (plan Task 14).
//
// Beat-locked loops: ComponentInstance.Segment names the segment a component
// was compiled against — its variantHash carries that tempo (DeriveVariant
// includes MotionTokens.Tempo), so a 120BPM loop never silently plays under
// a 150BPM segment (the recompile EXECUTION is Task 12/15's; the identity
// rule lands here).

// TempoMap is the multi-segment beat document.
type TempoMap struct {
	Segments []TempoSegment `json:"segments"`
	Moments  []BeatMoment   `json:"moments,omitempty"`
	// AnalysisMode: "" (manual — author truth) | "energy-v1" (local
	// estimator) | "remote" (VIDEO_BEAT_ANALYSIS_URL provider). Manual and
	// estimated maps share one schema; Estimated marks non-author truth so
	// the review gate (Task 15) can WARN instead of trusting it blindly.
	AnalysisMode string  `json:"analysisMode,omitempty"`
	Estimated    bool    `json:"estimated,omitempty"`
	Confidence   float64 `json:"confidence,omitempty"` // [0,1] when Estimated
	// Truncated: the analyzer covered only the first AnalyzedSeconds of a
	// LONGER track (energy-v1 caps decoding). Tempo changes after that point
	// are unknown, not absent — the review gate WARNs on it, so a ten-minute
	// cap on a twenty-minute track is a recorded fact, never a silent one
	// (delivery audit R-11).
	Truncated       bool    `json:"truncated,omitempty"`
	AnalyzedSeconds float64 `json:"analyzedSeconds,omitempty"` // > 0 when Estimated and the analyzer knows the span
}

// ResolveTempo returns the active beat document: Tempo when set, else the
// legacy grid converted (nil = nil — "no beats" stays "no beats").
func ResolveTempo(ir *IR) *TempoMap {
	if ir == nil {
		return nil
	}
	if ir.Tempo != nil {
		return ir.Tempo
	}
	if ir.Beats != nil {
		return FromLegacyBeatGrid(ir.Beats)
	}
	return nil
}

// FromLegacyBeatGrid converts the single-grid form into a one-segment
// TempoMap (four beats per bar, ID "default"; moments carried over).
func FromLegacyBeatGrid(grid *BeatGrid) *TempoMap {
	if grid == nil {
		return nil
	}
	return &TempoMap{
		Segments: []TempoSegment{{
			ID:          "default",
			StartFrame:  grid.PhaseFrame,
			BPM:         grid.BPM,
			BeatsPerBar: 4,
		}},
		Moments: grid.Moments,
	}
}

// Moment returns the named moment or nil (same lookup rules as BeatGrid).
func (t *TempoMap) Moment(id string) *BeatMoment {
	if t == nil {
		return nil
	}
	for i := range t.Moments {
		if t.Moments[i].ID == id {
			return &t.Moments[i]
		}
	}
	return nil
}

// segmentFor resolves the target segment: the named one, else the one
// containing the bar/beat position (absolute frame within its range), else
// the first.
func (t *TempoMap) segmentFor(ref *BeatRef, sourceFPS int) (*TempoSegment, error) {
	if t == nil || len(t.Segments) == 0 {
		return nil, fmt.Errorf("tempo map carries no segments")
	}
	if ref != nil && ref.Segment != nil && *ref.Segment != "" {
		for i := range t.Segments {
			if t.Segments[i].ID == *ref.Segment {
				return &t.Segments[i], nil
			}
		}
		return nil, fmt.Errorf("unknown tempo segment %q", *ref.Segment)
	}
	// Containing-segment resolution: compute each segment's local answer and
	// take the last segment whose absolute position covers the ref.
	if ref != nil && ref.Bar != nil && ref.Beat != nil {
		best := -1
		for i := range t.Segments {
			seg := &t.Segments[i]
			f, err := tempoSegmentFrame(seg, *ref.Bar, *ref.Beat, sourceFPS)
			if err != nil {
				return nil, err
			}
			// A segment covers its answer when the absolute frame lands at
			// or after its start. Segments are sorted, so the LAST such
			// segment owns the position.
			if f >= seg.StartFrame {
				best = i
			}
		}
		if best >= 0 {
			return &t.Segments[best], nil
		}
	}
	return &t.Segments[0], nil
}

// tempoSegmentFrame is the per-segment frame formula (plan Task 14):
// StartFrame + round((bar×BeatsPerBar + beat) × 60/BPM × sourceFPS).
func tempoSegmentFrame(seg *TempoSegment, bar int, beat float64, sourceFPS int) (int, error) {
	if seg.BPM <= 0 {
		return 0, fmt.Errorf("tempo segment %q bpm must be > 0", seg.ID)
	}
	if seg.BeatsPerBar <= 0 {
		return 0, fmt.Errorf("tempo segment %q beatsPerBar must be > 0", seg.ID)
	}
	return seg.StartFrame +
		int(math.Round((float64(bar)*float64(seg.BeatsPerBar)+beat)*(60.0/seg.BPM)*float64(sourceFPS))), nil
}

// Frame resolves one BeatRef against the multi-segment map (the Tempo
// counterpart of BeatFrame; same OffsetFrames clamp semantics).
//
// Moment resolution shares ONE implementation with the legacy grid: bar/beat
// moments resolve through tempoSegmentFrame against the moment's containing
// segment, and NodeEvent moments delegate to momentFrameAt (the same
// resolver the legacy grid uses — delivery audit P1-05: a Tempo-only IR's
// node-event moments used to fall to the segment origin because this branch
// only read m.Bar/m.Beat). Word moments are likewise handled there.
func (t *TempoMap) Frame(ref BeatRef, sourceFPS int) (int, error) {
	if t == nil {
		return 0, fmt.Errorf("beat anchor used without a tempo map")
	}
	var frame int
	switch {
	case ref.Moment != "":
		if ref.Bar != nil || ref.Beat != nil {
			return 0, fmt.Errorf("beat ref must name a moment OR a (bar,beat), not both")
		}
		m := t.Moment(ref.Moment)
		if m == nil {
			return 0, fmt.Errorf("unknown beat moment %q", ref.Moment)
		}
		// NodeEvent / word moments resolve through the shared momentFrameAt
		// leg (ir.go) — one implementation, one fail-closed posture. The
		// caller (BeatFrame) threads it the IR, so the delegation happens
		// THERE when ir.Tempo != nil; this local branch only carries the
		// bar/beat math. A nodeEvent/word moment reached through
		// TempoMap.Frame directly (unit callers) is still resolved
		// correctly by BeatFrame; see the ir.go beatFrame Tempo branch.
		if m.NodeEvent != nil || m.Word != nil {
			return 0, fmt.Errorf("moment %q needs IR-scoped resolution (beatFrame); not a pure tempo position", m.ID)
		}
		bar, beat := m.Bar, m.Beat
		seg, err := t.segmentFor(&BeatRef{Bar: &bar, Beat: &beat}, sourceFPS)
		if err != nil {
			return 0, err
		}
		f, err := tempoSegmentFrame(seg, m.Bar, m.Beat, sourceFPS)
		if err != nil {
			return 0, err
		}
		frame = f
	case ref.Bar != nil && ref.Beat != nil:
		seg, err := t.segmentFor(&ref, sourceFPS)
		if err != nil {
			return 0, err
		}
		f, err := tempoSegmentFrame(seg, *ref.Bar, *ref.Beat, sourceFPS)
		if err != nil {
			return 0, err
		}
		frame = f
	default:
		return 0, fmt.Errorf("beat ref needs a moment or both bar and beat")
	}
	frame += ref.OffsetFrames
	if frame < 0 {
		frame = 0
	}
	return frame, nil
}

// ValidateAggregate is the DRAFT-time gate: the whole map shape (ids unique,
// sorted, non-overlapping, BPM/BeatsPerBar bounds, confidence range, estimate
// labels) is checked BEFORE the analysis service returns a draft, so a
// provider or estimator cannot hand the author a map the IR write gate will
// reject minutes later (delivery audit r3, T3-09). Duration is unknown at
// draft time; the adopt path re-runs the same validation with the project's
// frame domain through validate(durationFrames).
func (t *TempoMap) ValidateAggregate() error {
	return t.validate(0)
}

// SortSegments orders segments by StartFrame and validates the map shape:
// non-empty IDs, unique, positive BPM/BeatsPerBar, non-overlapping sorted
// starts, confidence in [0,1]. IR.Validate calls this (write gate).
func (t *TempoMap) validate(durationFrames int) error {
	if t == nil || len(t.Segments) == 0 {
		return ve("tempo.segments", "tempo map needs at least one segment")
	}
	ids := map[string]bool{}
	for i := range t.Segments {
		seg := &t.Segments[i]
		f := fmt.Sprintf("tempo.segments[%d]", i)
		if seg.ID == "" {
			return ve(f+".id", "segment id is required")
		}
		if ids[seg.ID] {
			return ve(f+".id", "segment id "+seg.ID+" appears twice")
		}
		ids[seg.ID] = true
		if seg.BPM <= 0 || seg.BPM > 300 {
			return ve(f+".bpm", "bpm must be in (0, 300]")
		}
		if seg.BeatsPerBar <= 0 || seg.BeatsPerBar > 16 {
			return ve(f+".beatsPerBar", "beatsPerBar must be in [1, 16]")
		}
		if seg.StartFrame < 0 {
			return ve(f+".startFrame", "startFrame must be >= 0")
		}
		if durationFrames > 0 && seg.StartFrame > durationFrames {
			return ve(f+".startFrame", fmt.Sprintf("segment starts at %d beyond durationFrames (%d)", seg.StartFrame, durationFrames))
		}
	}
	if !sort.SliceIsSorted(t.Segments, func(i, j int) bool {
		return t.Segments[i].StartFrame < t.Segments[j].StartFrame
	}) {
		return ve("tempo.segments", "segments must be sorted by startFrame")
	}
	for i := 1; i < len(t.Segments); i++ {
		if t.Segments[i].StartFrame <= t.Segments[i-1].StartFrame {
			return ve(fmt.Sprintf("tempo.segments[%d].startFrame", i), "segments must not overlap (strictly increasing starts)")
		}
	}
	if t.Confidence < 0 || t.Confidence > 1 {
		return ve("tempo.confidence", "confidence must be in [0, 1]")
	}
	if t.Estimated && t.AnalysisMode == "" {
		return ve("tempo.analysisMode", "estimated maps must name their analysis mode")
	}
	if t.AnalyzedSeconds < 0 {
		return ve("tempo.analyzedSeconds", "analyzedSeconds must be >= 0")
	}
	if t.Truncated && !t.Estimated {
		return ve("tempo.truncated", "only an estimated map can be truncated (a manual map is not derived from audio)")
	}
	return nil
}
