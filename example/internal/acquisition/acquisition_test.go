package acquisition

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseDays(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    int
		wantErr bool
	}{
		{name: "empty defaults to 30", raw: "", want: DefaultDays},
		{name: "whitespace defaults to 30", raw: "  ", want: DefaultDays},
		{name: "explicit 30", raw: "30", want: 30},
		{name: "trimmed", raw: " 7 ", want: 7},
		{name: "min", raw: "1", want: 1},
		{name: "max", raw: "365", want: 365},
		{name: "zero", raw: "0", wantErr: true},
		{name: "negative", raw: "-3", wantErr: true},
		{name: "above max", raw: "366", wantErr: true},
		{name: "not an integer", raw: "abc", wantErr: true},
		{name: "fraction", raw: "1.5", wantErr: true},
		{name: "overflow", raw: "999999999999999999999", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseDays(tc.raw)
			if tc.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, ErrInvalidDays)
				assert.Equal(t, 0, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestNewWindowRollingUTC(t *testing.T) {
	// Non-UTC input must still produce a UTC window anchored at the same instant.
	now := time.Date(2026, 12, 17, 18, 30, 0, 0, time.FixedZone("UTC+8", 8*3600))
	w := NewWindow(now, 30)
	assert.Equal(t, 30, w.Days)
	assert.Equal(t, time.UTC, w.End.Location())
	assert.Equal(t, time.Date(2026, 12, 17, 10, 30, 0, 0, time.UTC), w.End)
	assert.Equal(t, w.End.Add(-30*24*time.Hour), w.Start)
	assert.True(t, w.Start.Before(w.End))
}

func TestAssembleRows(t *testing.T) {
	keyAI := sourceMedium{source: "chatgpt.com", medium: "ai"}
	keyCPC := sourceMedium{source: "google.com", medium: "cpc"}

	rows := assembleRows(
		[]funnelCount{{key: keyAI, users: 2}, {key: keyCPC, users: 1}},
		[]funnelCount{{key: keyAI, users: 1}},
		[]funnelCount{{key: keyAI, users: 1}},
		[]funnelCount{{key: keyAI, users: 1}, {key: keyCPC, users: 1}},
		[]revenueAggregate{
			{key: keyAI, currency: "USD", amountMinor: 4998, paidOrders: 2},
			{key: keyCPC, currency: "USD", amountMinor: 1000, paidOrders: 1},
			{key: keyCPC, currency: "CNY", amountMinor: 2000, paidOrders: 1},
		},
	)
	require.Len(t, rows, 2)

	byKey := map[sourceMedium]SourceRow{}
	for _, row := range rows {
		byKey[sourceMedium{source: row.Source, medium: row.Medium}] = row
	}
	ai, ok := byKey[keyAI]
	require.True(t, ok)
	assert.Equal(t, int64(2), ai.Registrations)
	assert.Equal(t, int64(1), ai.PATUsers)
	assert.Equal(t, int64(1), ai.MCPActiveUsers)
	assert.Equal(t, int64(1), ai.PaidUsers)
	assert.Equal(t, []RevenueRow{{Currency: "USD", AmountMinor: 4998, PaidOrders: 2}}, ai.Revenue)

	cpc, ok := byKey[keyCPC]
	require.True(t, ok)
	assert.Equal(t, int64(1), cpc.Registrations)
	assert.Equal(t, int64(0), cpc.PATUsers)
	assert.Equal(t, int64(0), cpc.MCPActiveUsers)
	assert.Equal(t, int64(1), cpc.PaidUsers)
	assert.Equal(t, []RevenueRow{
		{Currency: "USD", AmountMinor: 1000, PaidOrders: 1},
		{Currency: "CNY", AmountMinor: 2000, PaidOrders: 1},
	}, cpc.Revenue)

	t.Run("empty input yields empty non-nil rows", func(t *testing.T) {
		empty := assembleRows(nil, nil, nil, nil, nil)
		require.NotNil(t, empty)
		assert.Empty(t, empty)
	})
}

func TestBuildReportSortsAndTotals(t *testing.T) {
	window := Window{
		Days:  30,
		Start: time.Date(2026, 11, 17, 0, 0, 0, 0, time.UTC),
		End:   time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
	}
	input := []SourceRow{
		{
			Source: "google.com", Medium: "cpc",
			Registrations: 1, PaidUsers: 1,
			Revenue: []RevenueRow{
				{Currency: "USD", AmountMinor: 1000, PaidOrders: 1},
				{Currency: "CNY", AmountMinor: 2000, PaidOrders: 1},
			},
		},
		{
			Source: "google.com", Medium: "organic",
			Registrations: 3, PATUsers: 2,
		},
		{
			Source: "chatgpt.com", Medium: "ai",
			Registrations: 2, PATUsers: 1, MCPActiveUsers: 1, PaidUsers: 1,
			Revenue: []RevenueRow{
				{Currency: "USD", AmountMinor: 4998, PaidOrders: 2},
			},
		},
	}

	report := buildReport(window, input)

	assert.Equal(t, window, report.Window)
	require.Len(t, report.Rows, 3)
	// Stable sort: source asc, then medium asc.
	assert.Equal(t, "chatgpt.com", report.Rows[0].Source)
	assert.Equal(t, "google.com", report.Rows[1].Source)
	assert.Equal(t, "cpc", report.Rows[1].Medium)
	assert.Equal(t, "google.com", report.Rows[2].Source)
	assert.Equal(t, "organic", report.Rows[2].Medium)

	// Revenue currencies sorted; missing revenue is an empty array, not null.
	assert.Equal(t, []RevenueRow{{Currency: "USD", AmountMinor: 4998, PaidOrders: 2}}, report.Rows[0].Revenue)
	assert.Equal(t, []RevenueRow{
		{Currency: "CNY", AmountMinor: 2000, PaidOrders: 1},
		{Currency: "USD", AmountMinor: 1000, PaidOrders: 1},
	}, report.Rows[1].Revenue)
	require.NotNil(t, report.Rows[2].Revenue)
	assert.Empty(t, report.Rows[2].Revenue)

	// Totals are sums of disjoint cohorts; revenue aggregates by currency.
	assert.Equal(t, int64(6), report.Totals.Registrations)
	assert.Equal(t, int64(3), report.Totals.PATUsers)
	assert.Equal(t, int64(1), report.Totals.MCPActiveUsers)
	assert.Equal(t, int64(2), report.Totals.PaidUsers)
	assert.Equal(t, []RevenueRow{
		{Currency: "CNY", AmountMinor: 2000, PaidOrders: 1},
		{Currency: "USD", AmountMinor: 5998, PaidOrders: 3},
	}, report.Totals.Revenue)

	// Policy documents the revenue exclusions.
	assert.Equal(t, []string{"subscription", "credit_pack"}, report.Policy.RevenueIncludedPurposes)
	assert.Equal(t, []string{"metered_overage"}, report.Policy.RevenueExcludedPurposes)

	// The input slice and its revenue slices are not mutated by sorting.
	assert.Equal(t, "google.com", input[0].Source)
	assert.Equal(t, "USD", input[0].Revenue[0].Currency)
}

func TestBuildReportEmptyRowsNonNull(t *testing.T) {
	report := buildReport(Window{Days: DefaultDays}, nil)
	require.NotNil(t, report.Rows)
	assert.Empty(t, report.Rows)
	require.NotNil(t, report.Totals.Revenue)
	assert.Empty(t, report.Totals.Revenue)
	assert.Equal(t, int64(0), report.Totals.Registrations)
	assert.Equal(t, DefaultDays, report.Window.Days)
}

func TestParseDaysErrorMessage(t *testing.T) {
	_, err := ParseDays("0")
	require.True(t, errors.Is(err, ErrInvalidDays))
	assert.Equal(t, "days must be an integer between 1 and 365", err.Error())
}
