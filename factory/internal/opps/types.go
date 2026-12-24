// Package opps contains the pure SEO opportunity algorithms used by the
// site factory. Nothing in this package performs I/O: callers load aggregated
// Search Console rows and a content snapshot, then call BuildReport (or the
// individual category functions) and render the result as JSON or Markdown.
package opps

import (
	"fmt"
	"time"
)

// Thresholds controls every opportunity rule. Zero values are replaced by
// defaults in Normalize; see DefaultThresholds for the effective defaults.
type Thresholds struct {
	StrikingMinPosition    float64   `json:"striking_min_position" yaml:"striking_min_position"`
	StrikingMaxPosition    float64   `json:"striking_max_position" yaml:"striking_max_position"`
	StrikingMinImpressions float64   `json:"striking_min_impressions" yaml:"striking_min_impressions"`
	LowCTRMinImpressions   float64   `json:"low_ctr_min_impressions" yaml:"low_ctr_min_impressions"`
	LowCTRTolerance        float64   `json:"low_ctr_tolerance" yaml:"low_ctr_tolerance"`
	CTRBands               []CTRBand `json:"ctr_bands" yaml:"ctr_bands"`
	CannibalMinPages       int       `json:"cannibal_min_pages" yaml:"cannibal_min_pages"`
	CannibalMinImpressions float64   `json:"cannibal_min_impressions" yaml:"cannibal_min_impressions"`
	GapMinImpressions      float64   `json:"gap_min_impressions" yaml:"gap_min_impressions"`
	DecayDropPct           float64   `json:"decay_drop_pct" yaml:"decay_drop_pct"`
	DecayMinImpressions    float64   `json:"decay_min_impressions" yaml:"decay_min_impressions"`
	Top                    int       `json:"top" yaml:"top"`
}

// CTRBand maps a maximum average position to the expected click-through rate.
// Bands are sorted ascending by MaxPosition in Normalize.
type CTRBand struct {
	MaxPosition float64 `json:"max_position" yaml:"max_position"`
	ExpectedCTR float64 `json:"expected_ctr" yaml:"expected_ctr"`
}

// DefaultThresholds returns the out-of-the-box rule thresholds.
//
// Defaults match the site factory plan:
//   - striking distance: 8 <= position <= 20 and impressions >= 50
//   - low CTR: at least 50 impressions and CTR below the position-band curve
//   - cannibalization: same query ranked by at least 2 pages, >= 1 impression
//   - content gap: at least 10 impressions and no matching snapshot page
//   - decay: last 7 days vs previous 7 days drop > 30%, >= 50 prior impressions
//   - top: 50 opportunities per category
func DefaultThresholds() Thresholds {
	return Thresholds{
		StrikingMinPosition:    8,
		StrikingMaxPosition:    20,
		StrikingMinImpressions: 50,
		LowCTRMinImpressions:   50,
		LowCTRTolerance:        0,
		CTRBands: []CTRBand{
			{MaxPosition: 1, ExpectedCTR: 0.28},
			{MaxPosition: 3, ExpectedCTR: 0.15},
			{MaxPosition: 5, ExpectedCTR: 0.10},
			{MaxPosition: 7, ExpectedCTR: 0.07},
			{MaxPosition: 10, ExpectedCTR: 0.05},
			{MaxPosition: 20, ExpectedCTR: 0.03},
			{MaxPosition: 1e9, ExpectedCTR: 0.01},
		},
		CannibalMinPages:       2,
		CannibalMinImpressions: 1,
		GapMinImpressions:      10,
		DecayDropPct:           30,
		DecayMinImpressions:    50,
		Top:                    50,
	}
}

// Normalize fills zero value fields with defaults and returns a copy whose
// CTR bands are sorted ascending by MaxPosition.
func (t Thresholds) Normalize() Thresholds {
	d := DefaultThresholds()
	out := t
	if out.StrikingMinPosition == 0 {
		out.StrikingMinPosition = d.StrikingMinPosition
	}
	if out.StrikingMaxPosition == 0 {
		out.StrikingMaxPosition = d.StrikingMaxPosition
	}
	if out.StrikingMinImpressions == 0 {
		out.StrikingMinImpressions = d.StrikingMinImpressions
	}
	if out.LowCTRMinImpressions == 0 {
		out.LowCTRMinImpressions = d.LowCTRMinImpressions
	}
	if out.CannibalMinPages == 0 {
		out.CannibalMinPages = d.CannibalMinPages
	}
	if out.CannibalMinImpressions == 0 {
		out.CannibalMinImpressions = d.CannibalMinImpressions
	}
	if out.GapMinImpressions == 0 {
		out.GapMinImpressions = d.GapMinImpressions
	}
	if out.DecayDropPct == 0 {
		out.DecayDropPct = d.DecayDropPct
	}
	if out.DecayMinImpressions == 0 {
		out.DecayMinImpressions = d.DecayMinImpressions
	}
	if out.Top == 0 {
		out.Top = d.Top
	}
	if len(out.CTRBands) == 0 {
		out.CTRBands = append([]CTRBand(nil), d.CTRBands...)
	} else {
		out.CTRBands = append([]CTRBand(nil), out.CTRBands...)
		sortCTRBands(out.CTRBands)
	}
	return out
}

func sortCTRBands(bands []CTRBand) {
	for i := 1; i < len(bands); i++ {
		for j := i; j > 0 && bands[j].MaxPosition < bands[j-1].MaxPosition; j-- {
			bands[j], bands[j-1] = bands[j-1], bands[j]
		}
	}
}

// Validate checks that a normalized Thresholds value is within valid ranges.
// Call Normalize first: zero fields have already been replaced by defaults.
// Negative values are rejected instead of silently inverting a rule, and the
// CTR bands must be positive, strictly ascending and carry CTRs in (0, 1].
func (t Thresholds) Validate() error {
	if t.StrikingMinPosition <= 0 {
		return fmt.Errorf("striking_min_position must be > 0")
	}
	if t.StrikingMaxPosition <= 0 {
		return fmt.Errorf("striking_max_position must be > 0")
	}
	if t.StrikingMaxPosition < t.StrikingMinPosition {
		return fmt.Errorf("striking_max_position (%v) must be >= striking_min_position (%v)", t.StrikingMaxPosition, t.StrikingMinPosition)
	}
	if t.StrikingMinImpressions < 0 {
		return fmt.Errorf("striking_min_impressions must be >= 0")
	}
	if t.LowCTRMinImpressions < 0 {
		return fmt.Errorf("low_ctr_min_impressions must be >= 0")
	}
	if t.LowCTRTolerance < 0 || t.LowCTRTolerance >= 1 {
		return fmt.Errorf("low_ctr_tolerance must be in [0, 1)")
	}
	if t.CannibalMinPages < 2 {
		return fmt.Errorf("cannibal_min_pages must be >= 2")
	}
	if t.CannibalMinImpressions < 0 {
		return fmt.Errorf("cannibal_min_impressions must be >= 0")
	}
	if t.GapMinImpressions < 0 {
		return fmt.Errorf("gap_min_impressions must be >= 0")
	}
	if t.DecayDropPct <= 0 || t.DecayDropPct > 100 {
		return fmt.Errorf("decay_drop_pct must be in (0, 100]")
	}
	if t.DecayMinImpressions < 0 {
		return fmt.Errorf("decay_min_impressions must be >= 0")
	}
	if t.Top <= 0 {
		return fmt.Errorf("top must be > 0")
	}
	if len(t.CTRBands) == 0 {
		return fmt.Errorf("ctr_bands must not be empty")
	}
	prev := 0.0
	for i, b := range t.CTRBands {
		if b.MaxPosition <= 0 {
			return fmt.Errorf("ctr_bands[%d].max_position must be > 0", i)
		}
		if b.MaxPosition <= prev {
			return fmt.Errorf("ctr_bands[%d].max_position must be strictly ascending (got %v after %v)", i, b.MaxPosition, prev)
		}
		prev = b.MaxPosition
		if b.ExpectedCTR <= 0 || b.ExpectedCTR > 1 {
			return fmt.Errorf("ctr_bands[%d].expected_ctr must be in (0, 1]", i)
		}
	}
	return nil
}

// QueryPageStat is one aggregated (query, page) row for a date window.
// Position must be the impression-weighted average position.
type QueryPageStat struct {
	Query       string
	Page        string
	Clicks      float64
	Impressions float64
	Position    float64
}

// ContentPage is the subset of site_content_page used for content-gap matching.
type ContentPage struct {
	Path        string
	Title       string
	Description string
	H1          string
	Slug        string
	Tags        []string
	TextSnippet string
}

// Window records the date ranges a report was computed over.
type Window struct {
	StartDate          string `json:"start_date"`
	EndDate            string `json:"end_date"`
	Days               int    `json:"days"`
	DecayCurrentStart  string `json:"decay_current_start,omitempty"`
	DecayCurrentEnd    string `json:"decay_current_end,omitempty"`
	DecayPreviousStart string `json:"decay_previous_start,omitempty"`
	DecayPreviousEnd   string `json:"decay_previous_end,omitempty"`
}

// Report is the stable JSON output of the opportunity analysis.
type Report struct {
	Site             string            `json:"site"`
	GeneratedAt      string            `json:"generated_at"`
	Window           Window            `json:"window"`
	Thresholds       Thresholds        `json:"thresholds"`
	StrikingDistance []Opportunity     `json:"striking_distance"`
	LowCTR           []Opportunity     `json:"low_ctr"`
	Cannibalization  []Opportunity     `json:"cannibalization"`
	ContentGap       ContentGapSection `json:"content_gap"`
	Decay            []Opportunity     `json:"decay"`
}

// ContentGapSection is either a list of gap opportunities or, when no content
// snapshot exists for the site, a skipped marker with the reason.
type ContentGapSection struct {
	Skipped string        `json:"skipped,omitempty"`
	Items   []Opportunity `json:"items"`
}

// Opportunity is one actionable finding. Category is one of
// striking_distance, low_ctr, cannibalization, content_gap, decay.
type Opportunity struct {
	Category string   `json:"category"`
	Query    string   `json:"query,omitempty"`
	Page     string   `json:"page,omitempty"`
	Score    float64  `json:"score"`
	Action   string   `json:"action"`
	Evidence Evidence `json:"evidence"`
}

// Evidence carries the numbers behind an opportunity so an operator or agent
// can verify it without re-querying Search Console.
type Evidence struct {
	StartDate           string     `json:"start_date"`
	EndDate             string     `json:"end_date"`
	PreviousStartDate   string     `json:"previous_start_date,omitempty"`
	PreviousEndDate     string     `json:"previous_end_date,omitempty"`
	Queries             []string   `json:"queries,omitempty"`
	Pages               []PageStat `json:"pages,omitempty"`
	Clicks              float64    `json:"clicks"`
	Impressions         float64    `json:"impressions"`
	CTR                 float64    `json:"ctr"`
	Position            float64    `json:"position"`
	ExpectedCTR         float64    `json:"expected_ctr,omitempty"`
	PreviousClicks      float64    `json:"previous_clicks,omitempty"`
	PreviousImpressions float64    `json:"previous_impressions,omitempty"`
	DropPct             float64    `json:"drop_pct,omitempty"`
}

// PageStat is per-page evidence within an opportunity.
type PageStat struct {
	Page        string  `json:"page"`
	Clicks      float64 `json:"clicks"`
	Impressions float64 `json:"impressions"`
	CTR         float64 `json:"ctr"`
	Position    float64 `json:"position"`
}

// Data is the input to BuildReport.
type Data struct {
	Site        string
	GeneratedAt time.Time
	Window      Window
	// Current is the main window aggregate (used by striking distance,
	// low CTR, cannibalization and content gap).
	Current []QueryPageStat
	// Current7 and Previous7 are the two 7-day windows used for decay.
	Current7  []QueryPageStat
	Previous7 []QueryPageStat
	// Snapshot is the site's content snapshot; empty means gap is skipped.
	Snapshot []ContentPage
}
