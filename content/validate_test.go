package content

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeCollectionsRejectsOverlappingBasePaths(t *testing.T) {
	ok, err := NormalizeCollections([]Collection{
		{Key: "guides", BasePath: "/docs/guides"},
		{Key: "reference", BasePath: "/docs/reference"},
		{Key: "blog", BasePath: "/blog"},
	})
	require.NoError(t, err, "sibling base paths sharing a parent segment do not overlap")
	require.Len(t, ok, 3)

	cases := []struct {
		name string
		cols []Collection
	}{
		{"exact duplicate", []Collection{{Key: "a", BasePath: "/docs"}, {Key: "b", BasePath: "/docs"}}},
		{"nested", []Collection{{Key: "docs", BasePath: "/docs"}, {Key: "guides", BasePath: "/docs/guides"}}},
		{"nested reversed order", []Collection{{Key: "guides", BasePath: "/docs/guides"}, {Key: "docs", BasePath: "/docs"}}},
		{"default base path overlap", []Collection{{Key: "blog"}, {Key: "blog-lang", BasePath: "/blog/lang"}}},
		{"shared segment boundary only", []Collection{{Key: "a", BasePath: "/docs"}, {Key: "b", BasePath: "/docsx"}}},
	}
	// /docs and /docsx do not overlap: the prefix must end at a segment
	// boundary, so that case is expected to pass rather than fail.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NormalizeCollections(tc.cols)
			if tc.name == "shared segment boundary only" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrInvalidCollection)
			if tc.name != "exact duplicate" {
				assert.Contains(t, err.Error(), "overlaps")
			}
		})
	}
}

func TestNormalizeCollectionsStillRejectsDuplicateKeys(t *testing.T) {
	_, err := NormalizeCollections([]Collection{
		{Key: "blog", BasePath: "/blog"},
		{Key: "blog", BasePath: "/notes"},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidCollection)
	assert.Contains(t, err.Error(), "duplicate collection key")
}

func TestNormalizeRedirectFromNilMeansOmittedAndDoesNotRoundTrip(t *testing.T) {
	got, err := NormalizeRedirectFrom(nil, "current")
	require.NoError(t, err)
	assert.Nil(t, got, "nil input must stay nil so update paths can detect an omitted field")

	got, err = NormalizeRedirectFrom([]string{}, "current")
	require.NoError(t, err)
	assert.NotNil(t, got, "an explicit empty list must stay non-nil so update paths can clear")
	assert.Empty(t, got)

	got, err = NormalizeRedirectFrom([]string{"old", "#older", "old", "current"}, "current")
	require.NoError(t, err)
	assert.Equal(t, []string{"old", "older"}, got)
}

func TestNormalizeRedirectFromSentinelErrors(t *testing.T) {
	tooMany := make([]string, 0, MaxRedirects+1)
	for i := 0; i <= MaxRedirects; i++ {
		tooMany = append(tooMany, "slug-"+string(rune('a'+i)))
	}
	_, err := NormalizeRedirectFrom(tooMany, "current")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrRedirectLimit)
	assert.Contains(t, err.Error(), "max 16")

	_, err = NormalizeRedirectFrom([]string{"Not_A_Slug"}, "current")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidRedirect)

	_, err = NormalizeRedirectFrom([]string{"tag"}, "current")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidRedirect)
}

func TestValidateFrontRejectsOversizedData(t *testing.T) {
	small := Front{Title: "T", Slug: "t", Data: map[string]any{"blob": strings.Repeat("x", MaxDataBytes-100)}}
	require.NoError(t, ValidateFront(&small, DefaultLang))

	big := Front{Title: "T", Slug: "t", Data: map[string]any{"blob": strings.Repeat("x", MaxDataBytes)}}
	err := ValidateFront(&big, DefaultLang)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "data exceeds")
}

func TestCheckRenderBudgetWithDataCountsDataTwice(t *testing.T) {
	// A body near the HTML ceiling plus a 32KB data object (carried twice in
	// detail props) must be rejected even though each half is individually
	// within its own limit.
	body := strings.Repeat("a", MaxRenderedHTMLBytes-1024)
	data := map[string]any{"blob": strings.Repeat("b", MaxDataBytes-100)}
	err := CheckRenderBudgetWithData(body, "markdown", data)
	require.ErrorIs(t, err, ErrContentTooLarge)

	// The same data with a modest body fits.
	err = CheckRenderBudgetWithData("## body", "markdown", data)
	require.NoError(t, err)

	// The two-argument form remains equivalent to an empty data object.
	require.NoError(t, CheckRenderBudget("## body", "markdown"))
}

func TestValidateEntryInputPreservesRedirectFromOmission(t *testing.T) {
	omitted := EntryInput{Title: "T", Slug: "t"}
	require.NoError(t, ValidateEntryInput(&omitted, DefaultLang))
	assert.Nil(t, omitted.RedirectFrom, "omitted redirect_from must stay nil through validation")

	explicitEmpty := EntryInput{Title: "T", Slug: "t", RedirectFrom: []string{}}
	require.NoError(t, ValidateEntryInput(&explicitEmpty, DefaultLang))
	assert.NotNil(t, explicitEmpty.RedirectFrom)
	assert.Empty(t, explicitEmpty.RedirectFrom)

	provided := EntryInput{Title: "T", Slug: "t", RedirectFrom: []string{"#old", "old"}}
	require.NoError(t, ValidateEntryInput(&provided, DefaultLang))
	assert.Equal(t, []string{"old"}, provided.RedirectFrom)
}

func TestValidateLangIsAliasOfValidLang(t *testing.T) {
	for _, s := range []string{"en", "zh-CN", "zh-cn", "", "bad_lang"} {
		assert.Equal(t, ValidLang(s), ValidateLang(s), s)
	}
}

func TestResolveUpdateRedirects(t *testing.T) {
	old := Entry{Slug: "b", RedirectFrom: []string{"a"}}

	t.Run("same slug omitted keeps accumulated redirects", func(t *testing.T) {
		got, err := resolveUpdateRedirects(nil, old, true, "b")
		require.NoError(t, err)
		assert.Equal(t, []string{"a"}, got)
	})

	t.Run("same slug explicit empty clears", func(t *testing.T) {
		got, err := resolveUpdateRedirects([]string{}, old, true, "b")
		require.NoError(t, err)
		assert.NotNil(t, got)
		assert.Empty(t, got)
	})

	t.Run("same slug explicit list replaces", func(t *testing.T) {
		got, err := resolveUpdateRedirects([]string{"x"}, old, true, "b")
		require.NoError(t, err)
		assert.Equal(t, []string{"x"}, got)
	})

	t.Run("published rename omitted merges old slug", func(t *testing.T) {
		got, err := resolveUpdateRedirects(nil, old, true, "c")
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"a", "b"}, got)
	})

	t.Run("published rename explicit list keeps old slug only", func(t *testing.T) {
		got, err := resolveUpdateRedirects([]string{"x"}, old, true, "c")
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"x", "b"}, got)
	})

	t.Run("draft rename never adds a redirect", func(t *testing.T) {
		got, err := resolveUpdateRedirects(nil, old, false, "c")
		require.NoError(t, err)
		assert.Equal(t, []string{"a"}, got)
	})

	t.Run("rename at the 16-entry ceiling returns an actionable limit error", func(t *testing.T) {
		full := Entry{Slug: "cur"}
		for i := 0; i < MaxRedirects; i++ {
			full.RedirectFrom = append(full.RedirectFrom, "old-"+string(rune('a'+i)))
		}
		_, err := resolveUpdateRedirects(nil, full, true, "next")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrRedirectLimit)
		assert.Contains(t, err.Error(), "remove one entry", "error must tell the operator how to unblock")

		// Removing one entry from the explicit list makes the rename fit.
		trimmed := append([]string{}, full.RedirectFrom[:MaxRedirects-1]...)
		got, err := resolveUpdateRedirects(trimmed, full, true, "next")
		require.NoError(t, err)
		assert.Len(t, got, MaxRedirects)
		assert.Contains(t, got, "cur")
	})
}

func TestCheckUpdatedAtPrecondition(t *testing.T) {
	ts := time.Date(2026, 12, 24, 10, 0, 0, 123456000, time.UTC)
	plus2 := time.FixedZone("UTC+2", 2*60*60)
	old := Entry{UpdatedAt: ts}

	assert.NoError(t, checkUpdatedAtPrecondition(EntryInput{}, old), "no precondition")
	assert.NoError(t, checkUpdatedAtPrecondition(EntryInput{UpdatedAt: &time.Time{}}, old), "zero time disables the check")

	same := ts.In(plus2)
	assert.NoError(t, checkUpdatedAtPrecondition(EntryInput{UpdatedAt: &same}, old), "same instant in another zone matches")

	other := ts.Add(time.Microsecond)
	err := checkUpdatedAtPrecondition(EntryInput{UpdatedAt: &other}, old)
	require.Error(t, err)
	var ce *ConflictError
	require.True(t, errors.As(err, &ce))
	assert.Equal(t, "updated_at", ce.Field)
}
