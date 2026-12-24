package opps

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"
)

func round2(v float64) float64 { return roundTo(v, 2) }
func round4(v float64) float64 { return roundTo(v, 4) }

func roundTo(v float64, digits int) float64 {
	p := math.Pow(10, float64(digits))
	r := math.Round(v*p) / p
	if r == 0 {
		return 0
	}
	return r
}

func ctrOf(clicks, impressions float64) float64 {
	if impressions <= 0 {
		return 0
	}
	return clicks / impressions
}

type aggRow struct {
	query       string
	page        string
	clicks      float64
	impressions float64
	position    float64
}

// aggregateByQueryPage merges duplicate (query, page) rows, summing clicks and
// impressions and computing the impression-weighted average position. Rows
// with zero impressions contribute no position weight.
func aggregateByQueryPage(stats []QueryPageStat) []aggRow {
	type acc struct {
		row         aggRow
		weightedPos float64
	}
	m := make(map[[2]string]*acc, len(stats))
	order := make([][2]string, 0, len(stats))
	for _, s := range stats {
		k := [2]string{s.Query, s.Page}
		a := m[k]
		if a == nil {
			a = &acc{row: aggRow{query: s.Query, page: s.Page}}
			m[k] = a
			order = append(order, k)
		}
		a.row.clicks += s.Clicks
		a.row.impressions += s.Impressions
		if s.Impressions > 0 {
			a.weightedPos += s.Position * s.Impressions
		}
	}
	out := make([]aggRow, 0, len(order))
	for _, k := range order {
		a := m[k]
		if a.row.impressions > 0 {
			a.row.position = a.weightedPos / a.row.impressions
		}
		out = append(out, a.row)
	}
	return out
}

func expectedCTR(position float64, bands []CTRBand) float64 {
	if len(bands) == 0 {
		bands = DefaultThresholds().CTRBands
	}
	// Callers normally pass Normalize()d bands; sort a copy defensively.
	sorted := append([]CTRBand(nil), bands...)
	sortCTRBands(sorted)
	for _, b := range sorted {
		if position <= b.MaxPosition {
			return b.ExpectedCTR
		}
	}
	return sorted[len(sorted)-1].ExpectedCTR
}

func truncate(items []Opportunity, top int) []Opportunity {
	if items == nil {
		return []Opportunity{}
	}
	if top > 0 && len(items) > top {
		items = items[:top]
	}
	return items
}

func pageStat(page string, clicks, impressions, position float64) PageStat {
	return PageStat{
		Page:        page,
		Clicks:      clicks,
		Impressions: impressions,
		CTR:         round4(ctrOf(clicks, impressions)),
		Position:    round4(position),
	}
}

// StrikingDistance finds queries/pages ranking on page 2-3 (positions
// [StrikingMinPosition, StrikingMaxPosition]) with enough impressions to be
// worth optimizing.
func StrikingDistance(stats []QueryPageStat, start, end string, th Thresholds) []Opportunity {
	th = th.Normalize()
	var items []Opportunity
	for _, a := range aggregateByQueryPage(stats) {
		if strings.TrimSpace(a.query) == "" || a.impressions <= 0 {
			continue
		}
		if a.position < th.StrikingMinPosition || a.position > th.StrikingMaxPosition {
			continue
		}
		if a.impressions < th.StrikingMinImpressions {
			continue
		}
		items = append(items, Opportunity{
			Category: "striking_distance",
			Query:    a.query,
			Page:     a.page,
			Score:    round2(a.impressions),
			Action: fmt.Sprintf("Improve title/meta and add internal links for query %q on %s to move from position %.1f into the top 10",
				a.query, a.page, a.position),
			Evidence: Evidence{
				StartDate:   start,
				EndDate:     end,
				Queries:     []string{a.query},
				Pages:       []PageStat{pageStat(a.page, a.clicks, a.impressions, a.position)},
				Clicks:      a.clicks,
				Impressions: a.impressions,
				CTR:         round4(ctrOf(a.clicks, a.impressions)),
				Position:    round4(a.position),
			},
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Evidence.Impressions != items[j].Evidence.Impressions {
			return items[i].Evidence.Impressions > items[j].Evidence.Impressions
		}
		if items[i].Evidence.Position != items[j].Evidence.Position {
			return items[i].Evidence.Position < items[j].Evidence.Position
		}
		if items[i].Query != items[j].Query {
			return items[i].Query < items[j].Query
		}
		return items[i].Page < items[j].Page
	})
	return truncate(items, th.Top)
}

// LowCTR finds queries/pages whose click-through rate falls below the
// position-band expected CTR (scaled down by LowCTRTolerance).
func LowCTR(stats []QueryPageStat, start, end string, th Thresholds) []Opportunity {
	th = th.Normalize()
	var items []Opportunity
	for _, a := range aggregateByQueryPage(stats) {
		if strings.TrimSpace(a.query) == "" || a.impressions <= 0 {
			continue
		}
		if a.impressions < th.LowCTRMinImpressions {
			continue
		}
		expected := expectedCTR(a.position, th.CTRBands)
		if expected <= 0 {
			continue
		}
		limit := expected * (1 - th.LowCTRTolerance)
		if limit <= 0 {
			continue
		}
		actual := a.clicks / a.impressions
		if actual >= limit {
			continue
		}
		missed := a.impressions*expected - a.clicks
		if missed < 0 {
			missed = 0
		}
		items = append(items, Opportunity{
			Category: "low_ctr",
			Query:    a.query,
			Page:     a.page,
			Score:    round2(missed),
			Action: fmt.Sprintf("Rewrite title and meta description for %q on %s: CTR is %.2f%% vs expected %.2f%% at position %.1f (%.0f missed clicks)",
				a.query, a.page, actual*100, expected*100, a.position, missed),
			Evidence: Evidence{
				StartDate:   start,
				EndDate:     end,
				Queries:     []string{a.query},
				Pages:       []PageStat{pageStat(a.page, a.clicks, a.impressions, a.position)},
				Clicks:      a.clicks,
				Impressions: a.impressions,
				CTR:         round4(actual),
				Position:    round4(a.position),
				ExpectedCTR: round4(expected),
			},
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Score != items[j].Score {
			return items[i].Score > items[j].Score
		}
		if items[i].Evidence.Impressions != items[j].Evidence.Impressions {
			return items[i].Evidence.Impressions > items[j].Evidence.Impressions
		}
		if items[i].Query != items[j].Query {
			return items[i].Query < items[j].Query
		}
		return items[i].Page < items[j].Page
	})
	return truncate(items, th.Top)
}

// Cannibalization finds queries for which multiple pages rank in the same
// window.
func Cannibalization(stats []QueryPageStat, start, end string, th Thresholds) []Opportunity {
	th = th.Normalize()
	byQuery := make(map[string][]aggRow)
	for _, a := range aggregateByQueryPage(stats) {
		if strings.TrimSpace(a.query) == "" || a.impressions <= 0 {
			continue
		}
		byQuery[a.query] = append(byQuery[a.query], a)
	}
	var items []Opportunity
	for query, rows := range byQuery {
		if len(rows) < th.CannibalMinPages {
			continue
		}
		var totalClicks, totalImpressions, weightedPos float64
		for _, r := range rows {
			totalClicks += r.clicks
			totalImpressions += r.impressions
			weightedPos += r.position * r.impressions
		}
		if totalImpressions < th.CannibalMinImpressions || totalImpressions <= 0 {
			continue
		}
		sort.SliceStable(rows, func(i, j int) bool {
			if rows[i].impressions != rows[j].impressions {
				return rows[i].impressions > rows[j].impressions
			}
			if rows[i].clicks != rows[j].clicks {
				return rows[i].clicks > rows[j].clicks
			}
			return rows[i].page < rows[j].page
		})
		pages := make([]PageStat, 0, len(rows))
		pages = append(pages, pageStat(rows[0].page, rows[0].clicks, rows[0].impressions, rows[0].position))
		for _, r := range rows[1:] {
			pages = append(pages, pageStat(r.page, r.clicks, r.impressions, r.position))
		}
		items = append(items, Opportunity{
			Category: "cannibalization",
			Query:    query,
			Score:    round2(totalImpressions),
			Action:   fmt.Sprintf("Consolidate or differentiate the %d pages ranking for %q (canonicalize/redirect overlaps or retarget their titles)", len(rows), query),
			Evidence: Evidence{
				StartDate:   start,
				EndDate:     end,
				Queries:     []string{query},
				Pages:       pages,
				Clicks:      totalClicks,
				Impressions: totalImpressions,
				CTR:         round4(ctrOf(totalClicks, totalImpressions)),
				Position:    round4(weightedPos / totalImpressions),
			},
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Evidence.Impressions != items[j].Evidence.Impressions {
			return items[i].Evidence.Impressions > items[j].Evidence.Impressions
		}
		return items[i].Query < items[j].Query
	})
	return truncate(items, th.Top)
}

var stopWords = map[string]struct{}{
	"a": {}, "an": {}, "and": {}, "are": {}, "as": {}, "at": {}, "be": {}, "by": {},
	"for": {}, "from": {}, "how": {}, "in": {}, "is": {}, "it": {}, "of": {}, "on": {},
	"or": {}, "that": {}, "the": {}, "this": {}, "to": {}, "vs": {}, "what": {},
	"when": {}, "where": {}, "which": {}, "who": {}, "why": {}, "with": {}, "you": {},
	"your": {}, "my": {},
}

func tokenize(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

func normalizedText(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// pageText is one content-snapshot page tokenized for content-gap matching.
// Token equality (not substring containment) prevents short tokens like "art"
// from matching "heart" or "cat" from matching "category".
type pageText struct {
	seqs [][]string
	set  map[string]struct{}
}

func newPageText(fields ...string) pageText {
	pt := pageText{set: make(map[string]struct{})}
	for _, field := range fields {
		tokens := tokenize(normalizedText(field))
		if len(tokens) == 0 {
			continue
		}
		pt.seqs = append(pt.seqs, tokens)
		for _, tok := range tokens {
			pt.set[tok] = struct{}{}
		}
	}
	return pt
}

func containsTokenSequence(haystack, needle []string) bool {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return false
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		match := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func isSignificantToken(tok string) bool {
	if _, stop := stopWords[tok]; stop {
		return false
	}
	runes := []rune(tok)
	if len(runes) >= 3 {
		return true
	}
	if len(runes) == 2 {
		for _, r := range runes {
			if unicode.Is(unicode.Han, r) {
				return true
			}
		}
	}
	return false
}

// queryMatchesPage reports whether a query has a matching page in the content
// snapshot. The match is deliberately simple but token-based: the full query
// token sequence or any significant query token (length >= 3, 2-rune CJK
// tokens allowed, not a stop word) must equal a token from at least one page's
// title, description, h1, path, slug, tags or text snippet.
func queryMatchesPage(query string, pages []pageText) bool {
	nq := normalizedText(query)
	if nq == "" {
		return true
	}
	qTokens := tokenize(nq)
	if len(qTokens) == 0 {
		return false
	}
	for _, p := range pages {
		for _, seq := range p.seqs {
			if containsTokenSequence(seq, qTokens) {
				return true
			}
		}
	}
	significant := make([]string, 0, len(qTokens))
	for _, tok := range qTokens {
		if isSignificantToken(tok) {
			significant = append(significant, tok)
		}
	}
	if len(significant) == 0 {
		return false
	}
	for _, p := range pages {
		for _, tok := range significant {
			if _, ok := p.set[tok]; ok {
				return true
			}
		}
	}
	return false
}

// ContentGap finds queries with impressions that have no matching page in the
// content snapshot. Callers must only invoke this when a snapshot exists; an
// empty snapshot yields an empty list (BuildReport marks it skipped).
func ContentGap(stats []QueryPageStat, snapshot []ContentPage, start, end string, th Thresholds) []Opportunity {
	th = th.Normalize()
	if len(snapshot) == 0 {
		return []Opportunity{}
	}
	pages := make([]pageText, 0, len(snapshot))
	for _, p := range snapshot {
		pages = append(pages, newPageText(
			p.Title, p.Description, p.H1, p.Path, p.Slug,
			strings.Join(p.Tags, " "), p.TextSnippet,
		))
	}

	type queryAgg struct {
		query       string
		clicks      float64
		impressions float64
		weightedPos float64
	}
	m := make(map[string]*queryAgg)
	order := make([]string, 0)
	for _, a := range aggregateByQueryPage(stats) {
		q := strings.TrimSpace(a.query)
		if q == "" || a.impressions <= 0 {
			continue
		}
		qa := m[q]
		if qa == nil {
			qa = &queryAgg{query: q}
			m[q] = qa
			order = append(order, q)
		}
		qa.clicks += a.clicks
		qa.impressions += a.impressions
		qa.weightedPos += a.position * a.impressions
	}
	var items []Opportunity
	for _, q := range order {
		qa := m[q]
		if qa.impressions < th.GapMinImpressions {
			continue
		}
		if queryMatchesPage(q, pages) {
			continue
		}
		pos := 0.0
		if qa.impressions > 0 {
			pos = qa.weightedPos / qa.impressions
		}
		items = append(items, Opportunity{
			Category: "content_gap",
			Query:    qa.query,
			Score:    round2(qa.impressions),
			Action:   fmt.Sprintf("Create or expand a page targeting %q; no matching page was found in the content snapshot", qa.query),
			Evidence: Evidence{
				StartDate:   start,
				EndDate:     end,
				Queries:     []string{qa.query},
				Clicks:      qa.clicks,
				Impressions: qa.impressions,
				CTR:         round4(ctrOf(qa.clicks, qa.impressions)),
				Position:    round4(pos),
			},
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Evidence.Impressions != items[j].Evidence.Impressions {
			return items[i].Evidence.Impressions > items[j].Evidence.Impressions
		}
		return items[i].Query < items[j].Query
	})
	return truncate(items, th.Top)
}

func pctDrop(previous, current float64) float64 {
	if previous <= 0 {
		return 0
	}
	// Multiply before dividing so common boundaries (e.g. 70 from 100 -> 30%)
	// evaluate exactly instead of 30.000000000000004.
	return (previous - current) * 100 / previous
}

type decayPage struct {
	page        string
	clicks      float64
	impressions float64
	position    float64
}

func aggregateByPage(stats []QueryPageStat) (map[string]decayPage, []aggRow) {
	rows := aggregateByQueryPage(stats)
	m := make(map[string]decayPage)
	for _, r := range rows {
		p := m[r.page]
		p.page = r.page
		p.clicks += r.clicks
		p.impressions += r.impressions
		p.position += r.position * r.impressions
		m[r.page] = p
	}
	for k, p := range m {
		if p.impressions > 0 {
			p.position /= p.impressions
		} else {
			p.position = 0
		}
		m[k] = p
	}
	return m, rows
}

// Decay compares the last 7 days (current) against the previous 7 days
// (previous) per page and reports pages whose clicks or impressions dropped by
// more than DecayDropPct percent, provided the previous window had at least
// DecayMinImpressions impressions.
func Decay(current, previous []QueryPageStat, currentStart, currentEnd, previousStart, previousEnd string, th Thresholds) []Opportunity {
	th = th.Normalize()
	curPages, _ := aggregateByPage(current)
	prevPages, prevRows := aggregateByPage(previous)
	if len(prevPages) == 0 {
		return []Opportunity{}
	}

	topQueries := make(map[string][]string)
	{
		byPage := make(map[string][]aggRow)
		for _, r := range prevRows {
			if strings.TrimSpace(r.query) == "" || r.impressions <= 0 {
				continue
			}
			byPage[r.page] = append(byPage[r.page], r)
		}
		for page, rows := range byPage {
			sort.SliceStable(rows, func(i, j int) bool {
				if rows[i].impressions != rows[j].impressions {
					return rows[i].impressions > rows[j].impressions
				}
				return rows[i].query < rows[j].query
			})
			limit := 5
			if len(rows) < limit {
				limit = len(rows)
			}
			qs := make([]string, 0, limit)
			for _, r := range rows[:limit] {
				qs = append(qs, r.query)
			}
			topQueries[page] = qs
		}
	}

	var items []Opportunity
	for page, prev := range prevPages {
		if prev.impressions < th.DecayMinImpressions || prev.impressions <= 0 {
			continue
		}
		cur := curPages[page]
		impDrop := pctDrop(prev.impressions, cur.impressions)
		clickDrop := pctDrop(prev.clicks, cur.clicks)
		if impDrop <= th.DecayDropPct && clickDrop <= th.DecayDropPct {
			continue
		}
		drop := math.Max(impDrop, clickDrop)
		items = append(items, Opportunity{
			Category: "decay",
			Page:     page,
			Score:    round2(drop),
			Action: fmt.Sprintf("Refresh and update %s: clicks/impressions dropped %.1f%% versus the previous 7 days",
				page, drop),
			Evidence: Evidence{
				StartDate:           currentStart,
				EndDate:             currentEnd,
				PreviousStartDate:   previousStart,
				PreviousEndDate:     previousEnd,
				Queries:             topQueries[page],
				Pages:               []PageStat{pageStat(page, cur.clicks, cur.impressions, cur.position)},
				Clicks:              cur.clicks,
				Impressions:         cur.impressions,
				CTR:                 round4(ctrOf(cur.clicks, cur.impressions)),
				Position:            round4(cur.position),
				PreviousClicks:      prev.clicks,
				PreviousImpressions: prev.impressions,
				DropPct:             round2(drop),
			},
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Evidence.DropPct != items[j].Evidence.DropPct {
			return items[i].Evidence.DropPct > items[j].Evidence.DropPct
		}
		if items[i].Evidence.PreviousImpressions != items[j].Evidence.PreviousImpressions {
			return items[i].Evidence.PreviousImpressions > items[j].Evidence.PreviousImpressions
		}
		return items[i].Page < items[j].Page
	})
	return truncate(items, th.Top)
}

// BuildReport runs all five opportunity categories and assembles the stable
// report structure. Content gap is marked skipped when the snapshot is empty.
func BuildReport(d Data, th Thresholds) Report {
	th = th.Normalize()
	w := d.Window
	rep := Report{
		Site:             d.Site,
		GeneratedAt:      d.GeneratedAt.UTC().Format(time.RFC3339),
		Window:           w,
		Thresholds:       th,
		StrikingDistance: StrikingDistance(d.Current, w.StartDate, w.EndDate, th),
		LowCTR:           LowCTR(d.Current, w.StartDate, w.EndDate, th),
		Cannibalization:  Cannibalization(d.Current, w.StartDate, w.EndDate, th),
		ContentGap:       ContentGapSection{Items: []Opportunity{}},
		Decay:            Decay(d.Current7, d.Previous7, w.DecayCurrentStart, w.DecayCurrentEnd, w.DecayPreviousStart, w.DecayPreviousEnd, th),
	}
	if len(d.Snapshot) == 0 {
		rep.ContentGap.Skipped = "no content snapshot"
	} else {
		rep.ContentGap.Items = ContentGap(d.Current, d.Snapshot, w.StartDate, w.EndDate, th)
	}
	// Guarantee empty arrays (never null) in the JSON schema.
	if rep.StrikingDistance == nil {
		rep.StrikingDistance = []Opportunity{}
	}
	if rep.LowCTR == nil {
		rep.LowCTR = []Opportunity{}
	}
	if rep.Cannibalization == nil {
		rep.Cannibalization = []Opportunity{}
	}
	if rep.ContentGap.Items == nil {
		rep.ContentGap.Items = []Opportunity{}
	}
	if rep.Decay == nil {
		rep.Decay = []Opportunity{}
	}
	return rep
}
