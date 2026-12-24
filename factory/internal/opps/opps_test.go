package opps

import (
	"math"
	"testing"
)

func stat(query, page string, clicks, impressions, position float64) QueryPageStat {
	return QueryPageStat{Query: query, Page: page, Clicks: clicks, Impressions: impressions, Position: position}
}

func approx(a, b float64) bool {
	return math.Abs(a-b) < 1e-6
}

const (
	start = "2026-11-18"
	end   = "2026-12-15"
)

func TestStrikingDistance(t *testing.T) {
	cases := []struct {
		name      string
		stats     []QueryPageStat
		th        Thresholds
		wantCount int
	}{
		{
			name:      "position 8 with 50 impressions is included",
			stats:     []QueryPageStat{stat("q8", "/p", 5, 50, 8)},
			wantCount: 1,
		},
		{
			name:      "position 20 with 50 impressions is included",
			stats:     []QueryPageStat{stat("q20", "/p", 5, 50, 20)},
			wantCount: 1,
		},
		{
			name:      "position below 8 excluded",
			stats:     []QueryPageStat{stat("q", "/p", 5, 500, 7.99)},
			wantCount: 0,
		},
		{
			name:      "position above 20 excluded",
			stats:     []QueryPageStat{stat("q", "/p", 5, 500, 20.01)},
			wantCount: 0,
		},
		{
			name:      "impressions below 50 excluded",
			stats:     []QueryPageStat{stat("q", "/p", 5, 49.9, 12)},
			wantCount: 0,
		},
		{
			name:      "zero impressions excluded",
			stats:     []QueryPageStat{stat("q", "/p", 0, 0, 12)},
			wantCount: 0,
		},
		{
			name:      "empty query excluded",
			stats:     []QueryPageStat{stat("", "/p", 5, 500, 12)},
			wantCount: 0,
		},
		{
			name: "duplicate rows aggregate to weighted position",
			stats: []QueryPageStat{
				stat("q", "/p", 1, 25, 8),
				stat("q", "/p", 1, 25, 12),
			},
			wantCount: 1,
		},
		{
			name: "custom thresholds",
			stats: []QueryPageStat{
				stat("q1", "/p", 1, 10, 3),
			},
			th:        Thresholds{StrikingMinPosition: 2, StrikingMaxPosition: 4, StrikingMinImpressions: 10},
			wantCount: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := StrikingDistance(tc.stats, start, end, tc.th)
			if len(got) != tc.wantCount {
				t.Fatalf("got %d opportunities, want %d: %+v", len(got), tc.wantCount, got)
			}
			for _, op := range got {
				if op.Category != "striking_distance" {
					t.Fatalf("category = %q", op.Category)
				}
				if op.Action == "" || op.Evidence.StartDate != start || op.Evidence.EndDate != end {
					t.Fatalf("missing action/dates: %+v", op)
				}
				if len(op.Evidence.Queries) != 1 || len(op.Evidence.Pages) != 1 {
					t.Fatalf("evidence = %+v", op.Evidence)
				}
			}
		})
	}

	t.Run("weighted aggregation evidence", func(t *testing.T) {
		got := StrikingDistance([]QueryPageStat{
			stat("q", "/p", 1, 25, 8),
			stat("q", "/p", 1, 25, 12),
		}, start, end, Thresholds{})
		if len(got) != 1 {
			t.Fatalf("got %d", len(got))
		}
		if !approx(got[0].Evidence.Position, 10) || !approx(got[0].Evidence.Impressions, 50) {
			t.Fatalf("evidence = %+v", got[0].Evidence)
		}
		if got[0].Score != 50 {
			t.Fatalf("score = %v, want 50", got[0].Score)
		}
	})

	t.Run("ordered by impressions and truncated by top", func(t *testing.T) {
		got := StrikingDistance([]QueryPageStat{
			stat("small", "/p", 1, 60, 10),
			stat("big", "/p", 1, 600, 10),
			stat("mid", "/p", 1, 300, 10),
		}, start, end, Thresholds{Top: 2})
		if len(got) != 2 {
			t.Fatalf("got %d, want 2", len(got))
		}
		if got[0].Query != "big" || got[1].Query != "mid" {
			t.Fatalf("order = %q, %q", got[0].Query, got[1].Query)
		}
	})
}

func TestLowCTR(t *testing.T) {
	cases := []struct {
		name      string
		stats     []QueryPageStat
		th        Thresholds
		wantCount int
	}{
		{
			name:      "position 1 CTR below 28% expected included",
			stats:     []QueryPageStat{stat("q", "/p", 10, 100, 1)},
			wantCount: 1,
		},
		{
			name:      "position 1 CTR exactly 28% excluded",
			stats:     []QueryPageStat{stat("q", "/p", 28, 100, 1)},
			wantCount: 0,
		},
		{
			name:      "position 3 CTR exactly 15% boundary excluded",
			stats:     []QueryPageStat{stat("q", "/p", 15, 100, 3)},
			wantCount: 0,
		},
		{
			name:      "position 3 band applies up to 3",
			stats:     []QueryPageStat{stat("q", "/p", 14, 100, 2)},
			wantCount: 1,
		},
		{
			name:      "position 5 CTR below 10% included",
			stats:     []QueryPageStat{stat("q", "/p", 9, 100, 5)},
			wantCount: 1,
		},
		{
			name:      "position 30 zero clicks included",
			stats:     []QueryPageStat{stat("q", "/p", 0, 100, 30)},
			wantCount: 1,
		},
		{
			name:      "position 30 CTR exactly 1% excluded",
			stats:     []QueryPageStat{stat("q", "/p", 1, 100, 30)},
			wantCount: 0,
		},
		{
			name:      "impressions below 50 excluded",
			stats:     []QueryPageStat{stat("q", "/p", 0, 49, 1)},
			wantCount: 0,
		},
		{
			name:      "zero impressions excluded",
			stats:     []QueryPageStat{stat("q", "/p", 0, 0, 1)},
			wantCount: 0,
		},
		{
			name:      "empty query excluded",
			stats:     []QueryPageStat{stat("", "/p", 0, 100, 1)},
			wantCount: 0,
		},
		{
			name:      "tolerance allows CTR within band",
			stats:     []QueryPageStat{stat("q", "/p", 6, 100, 5)},
			th:        Thresholds{LowCTRTolerance: 0.5},
			wantCount: 0,
		},
		{
			name:      "tolerance still flags CTR below (1-tolerance)*expected",
			stats:     []QueryPageStat{stat("q", "/p", 4, 100, 5)},
			th:        Thresholds{LowCTRTolerance: 0.5},
			wantCount: 1,
		},
		{
			name:      "custom CTR bands",
			stats:     []QueryPageStat{stat("q", "/p", 15, 100, 5)},
			th:        Thresholds{CTRBands: []CTRBand{{MaxPosition: 10, ExpectedCTR: 0.2}}},
			wantCount: 1,
		},
		{
			name:      "zero expected CTR skipped",
			stats:     []QueryPageStat{stat("q", "/p", 0, 100, 5)},
			th:        Thresholds{CTRBands: []CTRBand{{MaxPosition: 100, ExpectedCTR: 0}}},
			wantCount: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := LowCTR(tc.stats, start, end, tc.th)
			if len(got) != tc.wantCount {
				t.Fatalf("got %d, want %d: %+v", len(got), tc.wantCount, got)
			}
			for _, op := range got {
				if op.Category != "low_ctr" || op.Evidence.ExpectedCTR <= 0 {
					t.Fatalf("bad opportunity: %+v", op)
				}
			}
		})
	}

	t.Run("missed clicks score and ordering", func(t *testing.T) {
		got := LowCTR([]QueryPageStat{
			stat("p1", "/a", 10, 100, 1),   // missed 28-10 = 18
			stat("p2", "/b", 100, 1000, 1), // missed 280-100 = 180
		}, start, end, Thresholds{})
		if len(got) != 2 {
			t.Fatalf("got %d", len(got))
		}
		if got[0].Query != "p2" || got[1].Query != "p1" {
			t.Fatalf("order = %q, %q", got[0].Query, got[1].Query)
		}
		if got[0].Score != 180 || got[1].Score != 18 {
			t.Fatalf("scores = %v, %v", got[0].Score, got[1].Score)
		}
		if !approx(got[0].Evidence.ExpectedCTR, 0.28) || !approx(got[0].Evidence.CTR, 0.1) {
			t.Fatalf("evidence = %+v", got[0].Evidence)
		}
	})

	t.Run("top truncation", func(t *testing.T) {
		got := LowCTR([]QueryPageStat{
			stat("a", "/a", 0, 100, 1),
			stat("b", "/b", 0, 1000, 1),
		}, start, end, Thresholds{Top: 1})
		if len(got) != 1 || got[0].Query != "b" {
			t.Fatalf("got %+v", got)
		}
	})
}

func TestCannibalization(t *testing.T) {
	cases := []struct {
		name      string
		stats     []QueryPageStat
		th        Thresholds
		wantCount int
	}{
		{
			name: "same query on two pages included",
			stats: []QueryPageStat{
				stat("q", "/a", 10, 100, 5),
				stat("q", "/b", 5, 50, 10),
			},
			wantCount: 1,
		},
		{
			name: "single page excluded",
			stats: []QueryPageStat{
				stat("q", "/a", 10, 100, 5),
			},
			wantCount: 0,
		},
		{
			name: "page with zero impressions does not count",
			stats: []QueryPageStat{
				stat("q", "/a", 10, 100, 5),
				stat("q", "/b", 0, 0, 10),
			},
			wantCount: 0,
		},
		{
			name: "duplicate query+page rows aggregate to one page",
			stats: []QueryPageStat{
				stat("q", "/a", 5, 50, 5),
				stat("q", "/a", 5, 50, 7),
			},
			wantCount: 0,
		},
		{
			name: "minimum impressions threshold",
			stats: []QueryPageStat{
				stat("q", "/a", 1, 4, 5),
				stat("q", "/b", 1, 4, 10),
			},
			th:        Thresholds{CannibalMinImpressions: 10},
			wantCount: 0,
		},
		{
			name: "minimum impressions boundary included",
			stats: []QueryPageStat{
				stat("q", "/a", 1, 5, 5),
				stat("q", "/b", 1, 5, 10),
			},
			th:        Thresholds{CannibalMinImpressions: 10},
			wantCount: 1,
		},
		{
			name: "minimum pages threshold",
			stats: []QueryPageStat{
				stat("q", "/a", 1, 5, 5),
				stat("q", "/b", 1, 5, 10),
			},
			th:        Thresholds{CannibalMinPages: 3},
			wantCount: 0,
		},
		{
			name: "three pages included",
			stats: []QueryPageStat{
				stat("q", "/a", 1, 5, 5),
				stat("q", "/b", 1, 6, 10),
				stat("q", "/c", 1, 7, 15),
			},
			wantCount: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Cannibalization(tc.stats, start, end, tc.th)
			if len(got) != tc.wantCount {
				t.Fatalf("got %d, want %d: %+v", len(got), tc.wantCount, got)
			}
		})
	}

	t.Run("evidence totals and sorted pages", func(t *testing.T) {
		got := Cannibalization([]QueryPageStat{
			stat("q", "/a", 10, 100, 5),
			stat("q", "/b", 5, 50, 10),
		}, start, end, Thresholds{})
		if len(got) != 1 {
			t.Fatalf("got %d", len(got))
		}
		op := got[0]
		if op.Query != "q" || op.Page != "" {
			t.Fatalf("query/page = %q/%q", op.Query, op.Page)
		}
		ev := op.Evidence
		if ev.Clicks != 15 || ev.Impressions != 150 || !approx(ev.CTR, 0.1) {
			t.Fatalf("totals = %+v", ev)
		}
		// weighted position: (5*100 + 10*50)/150 = 6.6667
		if !approx(ev.Position, 6.6667) {
			t.Fatalf("position = %v", ev.Position)
		}
		if len(ev.Pages) != 2 || ev.Pages[0].Page != "/a" || ev.Pages[1].Page != "/b" {
			t.Fatalf("pages = %+v", ev.Pages)
		}
		if len(ev.Queries) != 1 || ev.Queries[0] != "q" {
			t.Fatalf("queries = %v", ev.Queries)
		}
		if op.Action == "" {
			t.Fatal("missing action")
		}
	})

	t.Run("ordered and truncated", func(t *testing.T) {
		got := Cannibalization([]QueryPageStat{
			stat("small", "/a", 1, 10, 5), stat("small", "/b", 1, 10, 8),
			stat("big", "/a", 1, 100, 5), stat("big", "/b", 1, 100, 8),
		}, start, end, Thresholds{Top: 1})
		if len(got) != 1 || got[0].Query != "big" {
			t.Fatalf("got %+v", got)
		}
	})
}

func TestContentGap(t *testing.T) {
	snapshot := []ContentPage{
		{
			Path:        "/guides/bead-size",
			Title:       "Bead Size Guide",
			Slug:        "bead-size",
			Tags:        []string{"guides", "beads", "bracelet"},
			TextSnippet: "How to choose the right bead size for your bracelet project.",
		},
		{
			Path:        "/about",
			Title:       "About BeadSize",
			Slug:        "about",
			Tags:        []string{"about"},
			TextSnippet: "We build tools for jewelry makers.",
		},
	}

	cases := []struct {
		name      string
		stats     []QueryPageStat
		snapshot  []ContentPage
		th        Thresholds
		wantGaps  []string
		wantEmpty bool
	}{
		{
			name:     "query matching title is not a gap",
			stats:    []QueryPageStat{stat("bead size", "/p", 1, 100, 5)},
			snapshot: snapshot,
			wantGaps: nil,
		},
		{
			name:     "query sharing a significant token is not a gap",
			stats:    []QueryPageStat{stat("bead sizes chart", "/p", 1, 100, 5)},
			snapshot: snapshot,
			wantGaps: nil,
		},
		{
			name:     "query matching tag is not a gap",
			stats:    []QueryPageStat{stat("bracelet", "/p", 1, 100, 5)},
			snapshot: snapshot,
			wantGaps: nil,
		},
		{
			name:     "query matching snippet is not a gap",
			stats:    []QueryPageStat{stat("jewelry makers", "/p", 1, 100, 5)},
			snapshot: snapshot,
			wantGaps: nil,
		},
		{
			name:     "query matching path segment is not a gap",
			stats:    []QueryPageStat{stat("guides", "/p", 1, 100, 5)},
			snapshot: snapshot,
			wantGaps: nil,
		},
		{
			name:     "unmatched query is a gap",
			stats:    []QueryPageStat{stat("silver necklace clasp", "/p", 2, 100, 7)},
			snapshot: snapshot,
			wantGaps: []string{"silver necklace clasp"},
		},
		{
			name:     "stop words do not create a false match",
			stats:    []QueryPageStat{stat("how to tie a knot", "/p", 1, 100, 7)},
			snapshot: snapshot,
			wantGaps: []string{"how to tie a knot"},
		},
		{
			name:     "short query relies on full substring only",
			stats:    []QueryPageStat{stat("ai", "/p", 1, 100, 7)},
			snapshot: snapshot,
			wantGaps: []string{"ai"},
		},
		{
			name:     "query below min impressions excluded",
			stats:    []QueryPageStat{stat("silver necklace clasp", "/p", 1, 9, 7)},
			snapshot: snapshot,
			wantGaps: nil,
		},
		{
			name:     "query at min impressions included",
			stats:    []QueryPageStat{stat("silver necklace clasp", "/p", 0, 10, 7)},
			snapshot: snapshot,
			wantGaps: []string{"silver necklace clasp"},
		},
		{
			name:     "zero impressions excluded",
			stats:    []QueryPageStat{stat("silver necklace clasp", "/p", 0, 0, 7)},
			snapshot: snapshot,
			wantGaps: nil,
		},
		{
			name:     "empty query excluded",
			stats:    []QueryPageStat{stat("", "/p", 0, 100, 7)},
			snapshot: snapshot,
			wantGaps: nil,
		},
		{
			name: "query impressions aggregate across pages",
			stats: []QueryPageStat{
				stat("unmatched query", "/a", 1, 30, 5),
				stat("unmatched query", "/b", 1, 30, 9),
			},
			snapshot: snapshot,
			wantGaps: []string{"unmatched query"},
		},
		{
			name:     "custom gap threshold",
			stats:    []QueryPageStat{stat("silver necklace clasp", "/p", 0, 50, 7)},
			snapshot: snapshot,
			th:       Thresholds{GapMinImpressions: 100},
			wantGaps: nil,
		},
		{
			name:      "empty snapshot returns empty list",
			stats:     []QueryPageStat{stat("silver necklace clasp", "/p", 0, 100, 7)},
			snapshot:  nil,
			wantEmpty: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ContentGap(tc.stats, tc.snapshot, start, end, tc.th)
			if tc.wantEmpty {
				if got == nil || len(got) != 0 {
					t.Fatalf("expected empty non-nil slice, got %#v", got)
				}
				return
			}
			if len(got) != len(tc.wantGaps) {
				t.Fatalf("got %d gaps, want %d: %+v", len(got), len(tc.wantGaps), got)
			}
			for i, q := range tc.wantGaps {
				if got[i].Query != q {
					t.Fatalf("gap %d = %q, want %q", i, got[i].Query, q)
				}
				if got[i].Category != "content_gap" || got[i].Action == "" {
					t.Fatalf("bad opportunity: %+v", got[i])
				}
				if got[i].Evidence.Clicks < 0 || got[i].Evidence.Impressions <= 0 {
					t.Fatalf("evidence = %+v", got[i].Evidence)
				}
			}
		})
	}

	t.Run("aggregated evidence and ordering", func(t *testing.T) {
		got := ContentGap([]QueryPageStat{
			stat("unmatched query", "/a", 2, 30, 5),
			stat("unmatched query", "/b", 4, 30, 9),
			stat("another unmatched", "/a", 1, 200, 3),
		}, snapshot, start, end, Thresholds{})
		if len(got) != 2 {
			t.Fatalf("got %d", len(got))
		}
		if got[0].Query != "another unmatched" {
			t.Fatalf("order = %+v", got)
		}
		gap := got[1]
		if gap.Evidence.Clicks != 6 || gap.Evidence.Impressions != 60 {
			t.Fatalf("aggregates = %+v", gap.Evidence)
		}
		if !approx(gap.Evidence.Position, 7) {
			t.Fatalf("weighted position = %v, want 7", gap.Evidence.Position)
		}
		if len(gap.Evidence.Pages) != 0 {
			t.Fatalf("gap evidence should not list pages: %+v", gap.Evidence.Pages)
		}
	})

	t.Run("top truncation", func(t *testing.T) {
		got := ContentGap([]QueryPageStat{
			stat("unmatched one", "/p", 0, 100, 5),
			stat("unmatched two", "/p", 0, 200, 5),
		}, snapshot, start, end, Thresholds{Top: 1})
		if len(got) != 1 || got[0].Query != "unmatched two" {
			t.Fatalf("got %+v", got)
		}
	})
}

func TestContentGapTokenBoundaries(t *testing.T) {
	snapshot := []ContentPage{
		{
			Path:        "/pearl-heart-pendant",
			Title:       "Pearl Heart Pendant",
			Description: "A delicate pearl heart pendant",
			Slug:        "pearl-heart-pendant",
			Tags:        []string{"pearl", "heart", "pendant"},
			TextSnippet: "Handmade pearl heart pendant",
		},
		{
			Path:        "/category/rings",
			Title:       "Category Rings",
			H1:          "Browse Rings",
			Description: "Handmade silver clasp",
			Slug:        "category",
			Tags:        []string{"category", "rings"},
			TextSnippet: "Ring collection",
		},
		{
			Path:        "/earrings/pearl",
			Title:       "Pearl Earrings",
			Slug:        "pearl",
			Tags:        []string{"earrings", "pearl"},
			TextSnippet: "Statement earrings",
		},
	}
	cases := []struct {
		name    string
		query   string
		wantGap bool
	}{
		{"art does not match heart", "art nouveau necklace", true},
		{"cat does not match category", "cat carrier", true},
		{"ear does not match pearl or earrings", "ear cuff", true},
		{"full phrase matches description", "silver clasp", false},
		{"title tokens match", "pearl pendant", false},
		{"h1 tokens match", "browse rings", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ContentGap([]QueryPageStat{stat(tc.query, "/p", 1, 100, 7)}, snapshot, start, end, Thresholds{})
			isGap := len(got) == 1 && got[0].Query == tc.query
			if tc.wantGap && !isGap {
				t.Fatalf("query %q should be a gap, got %+v", tc.query, got)
			}
			if !tc.wantGap && len(got) != 0 {
				t.Fatalf("query %q should match a page, got %+v", tc.query, got)
			}
		})
	}
}

func TestDecay(t *testing.T) {
	const (
		curStart  = "2026-12-09"
		curEnd    = "2026-12-15"
		prevStart = "2026-12-02"
		prevEnd   = "2026-12-08"
	)
	cases := []struct {
		name      string
		current   []QueryPageStat
		previous  []QueryPageStat
		th        Thresholds
		wantCount int
	}{
		{
			name:      "50 percent drop included",
			previous:  []QueryPageStat{stat("q", "/p", 100, 1000, 5)},
			current:   []QueryPageStat{stat("q", "/p", 50, 500, 5)},
			wantCount: 1,
		},
		{
			name:      "exactly 30 percent drop excluded",
			previous:  []QueryPageStat{stat("q", "/p", 100, 1000, 5)},
			current:   []QueryPageStat{stat("q", "/p", 70, 700, 5)},
			wantCount: 0,
		},
		{
			name:      "just over 30 percent included",
			previous:  []QueryPageStat{stat("q", "/p", 100, 1000, 5)},
			current:   []QueryPageStat{stat("q", "/p", 69, 690, 5)},
			wantCount: 1,
		},
		{
			name:      "impressions drop over threshold with flat clicks",
			previous:  []QueryPageStat{stat("q", "/p", 10, 1000, 5)},
			current:   []QueryPageStat{stat("q", "/p", 10, 600, 5)},
			wantCount: 1,
		},
		{
			name:      "clicks drop over threshold with flat impressions",
			previous:  []QueryPageStat{stat("q", "/p", 10, 1000, 5)},
			current:   []QueryPageStat{stat("q", "/p", 5, 1000, 5)},
			wantCount: 1,
		},
		{
			name:      "previous impressions below minimum excluded",
			previous:  []QueryPageStat{stat("q", "/p", 50, 49, 5)},
			current:   []QueryPageStat{stat("q", "/p", 0, 0, 5)},
			wantCount: 0,
		},
		{
			name:      "growth excluded",
			previous:  []QueryPageStat{stat("q", "/p", 10, 100, 5)},
			current:   []QueryPageStat{stat("q", "/p", 50, 500, 5)},
			wantCount: 0,
		},
		{
			name:      "page missing in current window drops 100 percent",
			previous:  []QueryPageStat{stat("q", "/p", 20, 200, 5)},
			current:   nil,
			wantCount: 1,
		},
		{
			name: "aggregates across queries per page",
			previous: []QueryPageStat{
				stat("q1", "/p", 50, 500, 5),
				stat("q2", "/p", 50, 500, 7),
			},
			current: []QueryPageStat{
				stat("q1", "/p", 25, 250, 5),
				stat("q2", "/p", 25, 250, 7),
			},
			wantCount: 1,
		},
		{
			name:      "custom threshold 50 excludes 40 percent drop",
			previous:  []QueryPageStat{stat("q", "/p", 10, 100, 5)},
			current:   []QueryPageStat{stat("q", "/p", 6, 60, 5)},
			th:        Thresholds{DecayDropPct: 50},
			wantCount: 0,
		},
		{
			name:      "custom threshold 50 includes 60 percent drop",
			previous:  []QueryPageStat{stat("q", "/p", 10, 100, 5)},
			current:   []QueryPageStat{stat("q", "/p", 4, 40, 5)},
			th:        Thresholds{DecayDropPct: 50},
			wantCount: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Decay(tc.current, tc.previous, curStart, curEnd, prevStart, prevEnd, tc.th)
			if len(got) != tc.wantCount {
				t.Fatalf("got %d, want %d: %+v", len(got), tc.wantCount, got)
			}
			for _, op := range got {
				if op.Category != "decay" || op.Page != "/p" || op.Action == "" {
					t.Fatalf("bad opportunity: %+v", op)
				}
				ev := op.Evidence
				if ev.StartDate != curStart || ev.EndDate != curEnd || ev.PreviousStartDate != prevStart || ev.PreviousEndDate != prevEnd {
					t.Fatalf("dates = %+v", ev)
				}
			}
		})
	}

	t.Run("evidence and top queries from previous window", func(t *testing.T) {
		got := Decay(
			[]QueryPageStat{stat("q1", "/p", 20, 200, 6)},
			[]QueryPageStat{
				stat("q1", "/p", 30, 400, 5),
				stat("q2", "/p", 20, 300, 5),
				stat("q3", "/p", 10, 200, 5),
				stat("q4", "/p", 5, 100, 5),
				stat("q5", "/p", 2, 50, 5),
				stat("q6", "/p", 1, 25, 5),
			},
			curStart, curEnd, prevStart, prevEnd,
			Thresholds{},
		)
		if len(got) != 1 {
			t.Fatalf("got %d", len(got))
		}
		op := got[0]
		ev := op.Evidence
		if ev.Clicks != 20 || ev.Impressions != 200 || !approx(ev.CTR, 0.1) || !approx(ev.Position, 6) {
			t.Fatalf("current evidence = %+v", ev)
		}
		if ev.PreviousClicks != 68 || ev.PreviousImpressions != 1075 {
			t.Fatalf("previous evidence = %+v", ev)
		}
		// previous impressions drop: (1075-200)*100/1075 = 81.395...
		if !approx(ev.DropPct, 81.4) {
			t.Fatalf("drop pct = %v", ev.DropPct)
		}
		if len(ev.Queries) != 5 || ev.Queries[0] != "q1" || ev.Queries[1] != "q2" || ev.Queries[4] != "q5" {
			t.Fatalf("top queries = %v", ev.Queries)
		}
		if len(ev.Pages) != 1 || ev.Pages[0].Page != "/p" {
			t.Fatalf("pages = %+v", ev.Pages)
		}
	})

	t.Run("ordered by drop pct and truncated", func(t *testing.T) {
		got := Decay(
			[]QueryPageStat{stat("q", "/mild", 50, 800, 5), stat("q", "/severe", 10, 100, 5)},
			[]QueryPageStat{stat("q", "/mild", 100, 1000, 5), stat("q", "/severe", 50, 500, 5)},
			curStart, curEnd, prevStart, prevEnd,
			Thresholds{Top: 1},
		)
		if len(got) != 1 || got[0].Page != "/severe" {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("no previous data returns empty", func(t *testing.T) {
		got := Decay([]QueryPageStat{stat("q", "/p", 1, 100, 5)}, nil, curStart, curEnd, prevStart, prevEnd, Thresholds{})
		if got == nil || len(got) != 0 {
			t.Fatalf("got %#v", got)
		}
	})
}
