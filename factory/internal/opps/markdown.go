package opps

import (
	"fmt"
	"strings"
)

// RenderMarkdown renders a report as a human-readable Markdown document.
func RenderMarkdown(r Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# SEO opportunities — %s\n\n", r.Site)
	fmt.Fprintf(&b, "- Window: %s → %s (%d days)\n", r.Window.StartDate, r.Window.EndDate, r.Window.Days)
	fmt.Fprintf(&b, "- Generated: %s\n", r.GeneratedAt)
	if r.Window.DecayCurrentStart != "" {
		fmt.Fprintf(&b, "- Decay comparison: %s..%s vs %s..%s\n",
			r.Window.DecayCurrentStart, r.Window.DecayCurrentEnd,
			r.Window.DecayPreviousStart, r.Window.DecayPreviousEnd)
	}
	b.WriteString("\n")

	writeSection(&b, "Striking distance", r.StrikingDistance)
	writeSection(&b, "Low CTR", r.LowCTR)
	writeSection(&b, "Cannibalization", r.Cannibalization)

	b.WriteString("## Content gap\n\n")
	if r.ContentGap.Skipped != "" {
		fmt.Fprintf(&b, "_skipped: %s_\n\n", r.ContentGap.Skipped)
	} else if len(r.ContentGap.Items) == 0 {
		b.WriteString("_No opportunities._\n\n")
	} else {
		for _, op := range r.ContentGap.Items {
			writeOpportunity(&b, op)
		}
		b.WriteString("\n")
	}

	writeSection(&b, "Decay", r.Decay)
	return b.String()
}

func writeSection(b *strings.Builder, title string, items []Opportunity) {
	fmt.Fprintf(b, "## %s (%d)\n\n", title, len(items))
	if len(items) == 0 {
		b.WriteString("_No opportunities._\n\n")
		return
	}
	for _, op := range items {
		writeOpportunity(b, op)
	}
	b.WriteString("\n")
}

func writeOpportunity(b *strings.Builder, op Opportunity) {
	ev := op.Evidence
	head := op.Category
	if op.Query != "" {
		head = fmt.Sprintf("%s — %q", head, op.Query)
	}
	if op.Page != "" {
		head = fmt.Sprintf("%s — %s", head, op.Page)
	}
	fmt.Fprintf(b, "- **%s** (score %.2f)\n", head, op.Score)
	fmt.Fprintf(b, "  - Clicks %s / impressions %s / CTR %.2f%% / position %.1f\n",
		formatNum(ev.Clicks), formatNum(ev.Impressions), ev.CTR*100, ev.Position)
	if ev.ExpectedCTR > 0 {
		fmt.Fprintf(b, "  - Expected CTR %.2f%%\n", ev.ExpectedCTR*100)
	}
	if ev.PreviousImpressions > 0 || ev.PreviousClicks > 0 {
		fmt.Fprintf(b, "  - Previous: clicks %s / impressions %s (drop %.1f%%)\n",
			formatNum(ev.PreviousClicks), formatNum(ev.PreviousImpressions), ev.DropPct)
	}
	if len(ev.Queries) > 0 && op.Query == "" {
		fmt.Fprintf(b, "  - Queries: %s\n", strings.Join(ev.Queries, ", "))
	}
	if len(ev.Pages) > 1 {
		parts := make([]string, 0, len(ev.Pages))
		for _, p := range ev.Pages {
			parts = append(parts, fmt.Sprintf("%s (clicks %s, impr %s, pos %.1f)",
				p.Page, formatNum(p.Clicks), formatNum(p.Impressions), p.Position))
		}
		fmt.Fprintf(b, "  - Pages: %s\n", strings.Join(parts, "; "))
	}
	fmt.Fprintf(b, "  - Action: %s\n", op.Action)
}

func formatNum(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%.1f", v)
}
