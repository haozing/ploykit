package opps

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"
	"time"
)

func fixedData(withSnapshot bool) Data {
	var snapshot []ContentPage
	if withSnapshot {
		snapshot = []ContentPage{{
			Path:        "/guides/bead-size",
			Title:       "Bead Size Guide",
			Slug:        "bead-size",
			Tags:        []string{"guides"},
			TextSnippet: "How to pick the right bead size.",
		}}
	}
	return Data{
		Site:        "beadsize",
		GeneratedAt: time.Date(2026, 12, 16, 3, 4, 5, 0, time.UTC),
		Window: Window{
			StartDate:          "2026-11-18",
			EndDate:            "2026-12-15",
			Days:               28,
			DecayCurrentStart:  "2026-12-09",
			DecayCurrentEnd:    "2026-12-15",
			DecayPreviousStart: "2026-12-02",
			DecayPreviousEnd:   "2026-12-08",
		},
		Current: []QueryPageStat{
			stat("bead size", "/guides/bead-size", 5, 100, 9),
			stat("ctr query", "/ctr", 0, 100, 1),
			stat("multi", "/a", 2, 60, 5),
			stat("multi", "/b", 1, 40, 8),
			stat("silver necklace clasp", "/pages/x", 1, 100, 15),
		},
		Current7:  []QueryPageStat{stat("decayed", "/old", 10, 100, 5)},
		Previous7: []QueryPageStat{stat("decayed", "/old", 50, 500, 5)},
		Snapshot:  snapshot,
	}
}

func TestBuildReport(t *testing.T) {
	rep := BuildReport(fixedData(true), Thresholds{})
	if rep.Site != "beadsize" {
		t.Fatalf("site = %q", rep.Site)
	}
	if rep.GeneratedAt != "2026-12-16T03:04:05Z" {
		t.Fatalf("generated_at = %q", rep.GeneratedAt)
	}
	if rep.Window.Days != 28 || rep.Thresholds.Top != 50 {
		t.Fatalf("window/thresholds = %+v / %+v", rep.Window, rep.Thresholds)
	}
	if len(rep.StrikingDistance) == 0 {
		t.Fatal("expected striking distance opportunities")
	}
	if len(rep.LowCTR) == 0 {
		t.Fatal("expected low_ctr opportunities")
	}
	if len(rep.Cannibalization) != 1 || rep.Cannibalization[0].Query != "multi" {
		t.Fatalf("cannibalization = %+v", rep.Cannibalization)
	}
	if rep.ContentGap.Skipped != "" || len(rep.ContentGap.Items) == 0 {
		t.Fatalf("content_gap = %+v", rep.ContentGap)
	}
	if len(rep.Decay) != 1 || rep.Decay[0].Page != "/old" {
		t.Fatalf("decay = %+v", rep.Decay)
	}
	for _, section := range [][]Opportunity{rep.StrikingDistance, rep.LowCTR, rep.Cannibalization, rep.ContentGap.Items, rep.Decay} {
		for _, op := range section {
			if op.Category == "" || op.Action == "" || op.Score == 0 {
				t.Fatalf("incomplete opportunity: %+v", op)
			}
			if op.Evidence.StartDate == "" || op.Evidence.EndDate == "" {
				t.Fatalf("missing evidence dates: %+v", op.Evidence)
			}
		}
	}
}

func TestBuildReportEmptySnapshotSkipsGap(t *testing.T) {
	rep := BuildReport(fixedData(false), Thresholds{})
	if rep.ContentGap.Skipped != "no content snapshot" {
		t.Fatalf("skipped = %q, want %q", rep.ContentGap.Skipped, "no content snapshot")
	}
	if rep.ContentGap.Items == nil || len(rep.ContentGap.Items) != 0 {
		t.Fatalf("items = %#v, want empty non-nil slice", rep.ContentGap.Items)
	}
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	gap, ok := m["content_gap"].(map[string]any)
	if !ok {
		t.Fatalf("content_gap = %T", m["content_gap"])
	}
	if gap["skipped"] != "no content snapshot" {
		t.Fatalf("content_gap.skipped = %v", gap["skipped"])
	}
	items, ok := gap["items"].([]any)
	if !ok || len(items) != 0 {
		t.Fatalf("content_gap.items = %#v (want [] JSON array)", gap["items"])
	}
}

func TestBuildReportEmptyDataHasStableArrays(t *testing.T) {
	rep := BuildReport(Data{Site: "empty", GeneratedAt: time.Unix(0, 0), Window: Window{StartDate: "2026-01-01", EndDate: "2026-01-01", Days: 1}}, Thresholds{})
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"striking_distance", "low_ctr", "cannibalization", "decay"} {
		arr, ok := m[key].([]any)
		if !ok {
			t.Fatalf("%s = %T %v, want JSON array", key, m[key], m[key])
		}
		if len(arr) != 0 {
			t.Fatalf("%s len = %d, want 0", key, len(arr))
		}
	}
	gap := m["content_gap"].(map[string]any)
	if gap["skipped"] != "no content snapshot" {
		t.Fatalf("content_gap = %v", gap)
	}
	if _, ok := gap["items"].([]any); !ok {
		t.Fatalf("content_gap.items = %T, want array", gap["items"])
	}
}

func TestBuildReportTopIsPerCategory(t *testing.T) {
	data := fixedData(false)
	var current []QueryPageStat
	for _, q := range []string{"q1", "q2", "q3"} {
		current = append(current, stat(q, "/p", 5, 100, 12))
	}
	data.Current = current
	rep := BuildReport(data, Thresholds{Top: 2})
	if len(rep.StrikingDistance) != 2 {
		t.Fatalf("striking_distance len = %d, want 2", len(rep.StrikingDistance))
	}
	if rep.Thresholds.Top != 2 {
		t.Fatalf("thresholds.top = %d", rep.Thresholds.Top)
	}
}

func TestReportJSONSchemaStability(t *testing.T) {
	rep := BuildReport(fixedData(true), DefaultThresholds())
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	assertExactKeys(t, "report", m, []string{
		"site", "generated_at", "window", "thresholds",
		"striking_distance", "low_ctr", "cannibalization", "content_gap", "decay",
	})

	window := m["window"].(map[string]any)
	assertExactKeys(t, "window", window, []string{
		"start_date", "end_date", "days",
		"decay_current_start", "decay_current_end", "decay_previous_start", "decay_previous_end",
	})

	thresholds, ok := m["thresholds"].(map[string]any)
	if !ok {
		t.Fatalf("thresholds = %T", m["thresholds"])
	}
	assertExactKeys(t, "thresholds", thresholds, []string{
		"striking_min_position", "striking_max_position", "striking_min_impressions",
		"low_ctr_min_impressions", "low_ctr_tolerance", "ctr_bands",
		"cannibal_min_pages", "cannibal_min_impressions",
		"gap_min_impressions", "decay_drop_pct", "decay_min_impressions", "top",
	})

	for _, key := range []string{"striking_distance", "low_ctr", "cannibalization", "decay"} {
		arr, ok := m[key].([]any)
		if !ok {
			t.Fatalf("%s = %T, want array", key, m[key])
		}
		if len(arr) == 0 {
			t.Fatalf("%s unexpectedly empty in fixed report", key)
		}
		for _, raw := range arr {
			checkOpportunitySchema(t, key, raw.(map[string]any))
		}
	}

	gap := m["content_gap"].(map[string]any)
	if _, hasSkipped := gap["skipped"]; hasSkipped {
		t.Fatalf("content_gap.skipped should be omitted when snapshot exists: %v", gap)
	}
	assertExactKeys(t, "content_gap", gap, []string{"items"})
	gapItems := gap["items"].([]any)
	if len(gapItems) == 0 {
		t.Fatal("expected content gap item in fixed report")
	}
	for _, raw := range gapItems {
		checkOpportunitySchema(t, "content_gap", raw.(map[string]any))
	}

	// Round-trip into the typed struct must preserve the report identity.
	var back Report
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("round-trip: %v", err)
	}
	if back.Site != rep.Site || back.GeneratedAt != rep.GeneratedAt || len(back.StrikingDistance) != len(rep.StrikingDistance) {
		t.Fatalf("round-trip mismatch: %+v", back)
	}
}

func checkOpportunitySchema(t *testing.T, section string, op map[string]any) {
	t.Helper()
	allowed := map[string]bool{"category": true, "query": true, "page": true, "score": true, "action": true, "evidence": true}
	for k := range op {
		if !allowed[k] {
			t.Fatalf("%s: unexpected opportunity key %q", section, k)
		}
	}
	for _, required := range []string{"category", "score", "action", "evidence"} {
		if _, ok := op[required]; !ok {
			t.Fatalf("%s: opportunity missing %q: %v", section, required, op)
		}
	}
	if op["category"] != section && !(section == "content_gap" && op["category"] == "content_gap") {
		t.Fatalf("%s: opportunity category = %v", section, op["category"])
	}
	ev, ok := op["evidence"].(map[string]any)
	if !ok {
		t.Fatalf("%s: evidence = %T", section, op["evidence"])
	}
	allowedEv := map[string]bool{
		"start_date": true, "end_date": true, "queries": true, "pages": true,
		"clicks": true, "impressions": true, "ctr": true, "position": true,
		"expected_ctr": true, "previous_start_date": true, "previous_end_date": true,
		"previous_clicks": true, "previous_impressions": true, "drop_pct": true,
	}
	for k := range ev {
		if !allowedEv[k] {
			t.Fatalf("%s: unexpected evidence key %q", section, k)
		}
	}
	for _, required := range []string{"start_date", "end_date", "clicks", "impressions", "ctr", "position"} {
		if _, ok := ev[required]; !ok {
			t.Fatalf("%s: evidence missing %q: %v", section, required, ev)
		}
	}
}

func assertExactKeys(t *testing.T, label string, obj map[string]any, want []string) {
	t.Helper()
	got := make([]string, 0, len(obj))
	for k := range obj {
		got = append(got, k)
	}
	sort.Strings(got)
	sortedWant := append([]string(nil), want...)
	sort.Strings(sortedWant)
	if strings.Join(got, ",") != strings.Join(sortedWant, ",") {
		t.Fatalf("%s keys = %v, want %v", label, got, sortedWant)
	}
}

func TestRenderMarkdown(t *testing.T) {
	rep := BuildReport(fixedData(true), Thresholds{})
	md := RenderMarkdown(rep)
	for _, want := range []string{
		"# SEO opportunities — beadsize",
		"## Striking distance",
		"## Low CTR",
		"## Cannibalization",
		"## Content gap",
		"## Decay",
		"silver necklace clasp",
		"Action:",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}

	skipped := RenderMarkdown(BuildReport(fixedData(false), Thresholds{}))
	if !strings.Contains(skipped, "_skipped: no content snapshot_") {
		t.Fatalf("markdown missing skipped marker:\n%s", skipped)
	}
}
