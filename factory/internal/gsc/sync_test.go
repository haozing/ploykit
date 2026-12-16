package gsc

import (
	"reflect"
	"testing"
	"time"
)

func TestBuildDailyRows(t *testing.T) {
	t.Run("no optional dimensions", func(t *testing.T) {
		rows, err := BuildDailyRows("beadsize", []string{"query", "page", "date"}, []ApiRow{
			{Keys: []string{"bead size", "https://beadsize.com/", "2026-12-01"}, Clicks: 4, Impressions: 100, CTR: 0.04, Position: 9.5},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 {
			t.Fatalf("rows = %d", len(rows))
		}
		r := rows[0]
		if r.Site != "beadsize" || r.Date != "2026-12-01" || r.Query != "bead size" || r.Page != "https://beadsize.com/" {
			t.Fatalf("row = %+v", r)
		}
		if r.DimensionKey != "" || r.Country != "" || r.Device != "" {
			t.Fatalf("optional fields should be empty: %+v", r)
		}
		if r.Clicks != 4 || r.Impressions != 100 || r.CTR != 0.04 || r.Position != 9.5 {
			t.Fatalf("metrics = %+v", r)
		}
	})

	t.Run("country and device enabled", func(t *testing.T) {
		dims := []string{"query", "page", "date", "country", "device"}
		rows, err := BuildDailyRows("beadsize", dims, []ApiRow{
			{Keys: []string{"bead size", "https://beadsize.com/", "2026-12-01", "usa", "desktop"}, Clicks: 2, Impressions: 50, Position: 8},
		})
		if err != nil {
			t.Fatal(err)
		}
		r := rows[0]
		if r.DimensionKey != "country=USA|device=DESKTOP" {
			t.Fatalf("dimension_key = %q", r.DimensionKey)
		}
		if r.Country != "USA" || r.Device != "DESKTOP" {
			t.Fatalf("values = %q, %q", r.Country, r.Device)
		}
	})

	t.Run("keys matched by dimension name not order", func(t *testing.T) {
		dims := []string{"date", "page", "query", "device", "country"}
		rows, err := BuildDailyRows("site", dims, []ApiRow{
			{Keys: []string{"2026-12-05", "https://x.com/p", "q1", "MOBILE", "gbr"}, Clicks: 1, Impressions: 10, Position: 5},
		})
		if err != nil {
			t.Fatal(err)
		}
		r := rows[0]
		if r.Date != "2026-12-05" || r.Page != "https://x.com/p" || r.Query != "q1" {
			t.Fatalf("mapped row = %+v", r)
		}
		if r.DimensionKey != "country=GBR|device=MOBILE" {
			t.Fatalf("dimension_key = %q", r.DimensionKey)
		}
	})

	t.Run("ctr computed when missing", func(t *testing.T) {
		rows, err := BuildDailyRows("site", []string{"query", "page", "date"}, []ApiRow{
			{Keys: []string{"q", "p", "2026-12-01"}, Clicks: 3, Impressions: 12},
		})
		if err != nil {
			t.Fatal(err)
		}
		if rows[0].CTR != 0.25 {
			t.Fatalf("ctr = %v, want 0.25", rows[0].CTR)
		}
	})

	t.Run("same query/page/date distinct dimension keys", func(t *testing.T) {
		dims := []string{"query", "page", "date", "country", "device"}
		rows, err := BuildDailyRows("site", dims, []ApiRow{
			{Keys: []string{"q", "p", "2026-12-01", "USA", "DESKTOP"}, Clicks: 1, Impressions: 10},
			{Keys: []string{"q", "p", "2026-12-01", "USA", "MOBILE"}, Clicks: 2, Impressions: 20},
			{Keys: []string{"q", "p", "2026-12-01", "GBR", "DESKTOP"}, Clicks: 3, Impressions: 30},
		})
		if err != nil {
			t.Fatal(err)
		}
		got := []string{rows[0].DimensionKey, rows[1].DimensionKey, rows[2].DimensionKey}
		want := []string{"country=USA|device=DESKTOP", "country=USA|device=MOBILE", "country=GBR|device=DESKTOP"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("keys = %v, want %v", got, want)
		}
	})

	t.Run("only country enabled leaves device out of key", func(t *testing.T) {
		rows, err := BuildDailyRows("site", []string{"query", "page", "date", "country"}, []ApiRow{
			{Keys: []string{"q", "p", "2026-12-01", "USA"}, Clicks: 1, Impressions: 1},
		})
		if err != nil {
			t.Fatal(err)
		}
		if rows[0].DimensionKey != "country=USA" {
			t.Fatalf("key = %q", rows[0].DimensionKey)
		}
	})
}

func TestBuildDailyRowsErrors(t *testing.T) {
	cases := []struct {
		name string
		site string
		dims []string
		rows []ApiRow
	}{
		{"empty site", "", []string{"query", "page", "date"}, nil},
		{"missing date dim", "s", []string{"query", "page"}, nil},
		{"missing query dim", "s", []string{"page", "date"}, nil},
		{"unsupported dim", "s", []string{"query", "page", "date", "city"}, nil},
		{"duplicate dim", "s", []string{"query", "page", "date", "country", "country"}, nil},
		{"key count mismatch", "s", []string{"query", "page", "date"}, []ApiRow{{Keys: []string{"q", "p"}}}},
		{"invalid date", "s", []string{"query", "page", "date"}, []ApiRow{{Keys: []string{"q", "p", "12/01/2026"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := BuildDailyRows(tc.site, tc.dims, tc.rows); err == nil {
				t.Fatal("expected error")
			}
		})
	}
	if rows, err := BuildDailyRows("s", []string{"query", "page", "date"}, nil); err != nil || len(rows) != 0 {
		t.Fatalf("empty rows = %v, %v", rows, err)
	}
}

func TestDateChunks(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	chunks, err := DateChunks(start, end, 7)
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]string{
		{"2026-01-01", "2026-01-07"},
		{"2026-01-08", "2026-01-14"},
		{"2026-01-15", "2026-01-15"},
	}
	if len(chunks) != len(want) {
		t.Fatalf("chunks = %d, want %d", len(chunks), len(want))
	}
	for i, ch := range chunks {
		if FormatDate(ch[0]) != want[i][0] || FormatDate(ch[1]) != want[i][1] {
			t.Fatalf("chunk %d = %s..%s, want %v", i, FormatDate(ch[0]), FormatDate(ch[1]), want[i])
		}
	}
	// Single-day range.
	one, err := DateChunks(end, end, 7)
	if err != nil || len(one) != 1 || FormatDate(one[0][0]) != "2026-01-15" {
		t.Fatalf("single-day chunks = %v, %v", one, err)
	}
	if _, err := DateChunks(start, end, 0); err == nil {
		t.Fatal("chunkDays 0 should error")
	}
	if _, err := DateChunks(end, start, 7); err == nil {
		t.Fatal("reversed range should error")
	}
}

func TestRequestDimensions(t *testing.T) {
	got, err := RequestDimensions([]string{"device", "country"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"query", "page", "date", "country", "device"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RequestDimensions = %v, want %v", got, want)
	}
	if _, err := RequestDimensions([]string{"browser"}); err == nil {
		t.Fatal("unknown dimension should error")
	}
}

func TestParseDate(t *testing.T) {
	if _, err := ParseDate("2026-12-16"); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseDate("2026-13-40"); err == nil {
		t.Fatal("expected invalid date error")
	}
}
