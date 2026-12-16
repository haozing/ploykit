package gsc

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/haozing/ploykit-factory/internal/dims"
)

// DateLayout is the ISO date format used by the Search Analytics API and the
// gsc_daily table.
const DateLayout = "2006-01-02"

// DailyRow is one mapped, normalized Search Console row ready to be upserted
// into gsc_daily. The table primary key is
// (Site, Date, Query, Page, DimensionKey).
type DailyRow struct {
	Site         string
	Date         string
	Query        string
	Page         string
	DimensionKey string
	Country      string
	Device       string
	Clicks       float64
	Impressions  float64
	CTR          float64
	Position     float64
}

// ParseDate parses a YYYY-MM-DD date.
func ParseDate(s string) (time.Time, error) {
	t, err := time.Parse(DateLayout, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid date %q (want YYYY-MM-DD): %w", s, err)
	}
	return t, nil
}

// FormatDate formats a date as YYYY-MM-DD.
func FormatDate(t time.Time) string { return t.Format(DateLayout) }

// DateChunks splits the inclusive range [start, end] into consecutive chunks
// of at most chunkDays days (the final chunk may be shorter).
func DateChunks(start, end time.Time, chunkDays int) ([][2]time.Time, error) {
	if chunkDays <= 0 {
		return nil, errors.New("chunkDays must be > 0")
	}
	s := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	e := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC)
	if e.Before(s) {
		return nil, fmt.Errorf("end date %s is before start date %s", FormatDate(e), FormatDate(s))
	}
	var chunks [][2]time.Time
	for cur := s; !cur.After(e); {
		chunkEnd := cur.AddDate(0, 0, chunkDays-1)
		if chunkEnd.After(e) {
			chunkEnd = e
		}
		chunks = append(chunks, [2]time.Time{cur, chunkEnd})
		cur = chunkEnd.AddDate(0, 0, 1)
	}
	return chunks, nil
}

// RequestDimensions returns the API dimension list: the fixed dimensions
// query, page and date followed by the enabled optional dimensions in
// canonical order.
func RequestDimensions(enabled []string) ([]string, error) {
	norm, err := dims.Normalize(enabled)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, 3+len(norm))
	out = append(out, "query", "page", "date")
	out = append(out, norm...)
	return out, nil
}

// BuildDailyRows maps Search Analytics rows to DailyRow records.
//
// dimensions is the exact dimension list requested from the API (query, page,
// date plus optional country/device, in any order). Row keys are matched by
// dimension name, not position. The canonical dimension_key is derived from
// the enabled optional dimensions only, so a row fetched with country+device
// enabled can never overwrite a row fetched without them.
func BuildDailyRows(site string, dimensions []string, rows []ApiRow) ([]DailyRow, error) {
	if strings.TrimSpace(site) == "" {
		return nil, errors.New("site is required")
	}
	index := make(map[string]int, len(dimensions))
	enabled := make([]string, 0, 2)
	for i, raw := range dimensions {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			return nil, fmt.Errorf("dimensions[%d] is empty", i)
		}
		if _, dup := index[name]; dup {
			return nil, fmt.Errorf("duplicate dimension %q", raw)
		}
		switch name {
		case "query", "page", "date":
		case "country", "device":
			enabled = append(enabled, name)
		default:
			return nil, fmt.Errorf("unsupported dimension %q", raw)
		}
		index[name] = i
	}
	for _, required := range []string{"query", "page", "date"} {
		if _, ok := index[required]; !ok {
			return nil, fmt.Errorf("required dimension %q is missing", required)
		}
	}
	normEnabled, err := dims.Normalize(enabled)
	if err != nil {
		return nil, err
	}

	out := make([]DailyRow, 0, len(rows))
	for ri, row := range rows {
		if len(row.Keys) != len(dimensions) {
			return nil, fmt.Errorf("row %d: got %d keys, want %d (dimensions %v)", ri, len(row.Keys), len(dimensions), dimensions)
		}
		date := strings.TrimSpace(row.Keys[index["date"]])
		if _, err := ParseDate(date); err != nil {
			return nil, fmt.Errorf("row %d: %w", ri, err)
		}
		rec := DailyRow{
			Site:        site,
			Date:        date,
			Query:       row.Keys[index["query"]],
			Page:        row.Keys[index["page"]],
			Clicks:      row.Clicks,
			Impressions: row.Impressions,
			CTR:         row.CTR,
			Position:    row.Position,
		}
		if idx, ok := index["country"]; ok {
			rec.Country = dims.NormalizeValue(row.Keys[idx])
		}
		if idx, ok := index["device"]; ok {
			rec.Device = dims.NormalizeValue(row.Keys[idx])
		}
		rec.DimensionKey = dims.Key(normEnabled, map[string]string{
			"country": rec.Country,
			"device":  rec.Device,
		})
		if rec.CTR == 0 && rec.Clicks > 0 && rec.Impressions > 0 {
			rec.CTR = rec.Clicks / rec.Impressions
		}
		out = append(out, rec)
	}
	return out, nil
}
