package attribution_test

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/attribution"
)

func TestParseValuesFitsCookieBudget(t *testing.T) {
	q := url.Values{}
	cjk := strings.Repeat("中", 128)
	q.Set("utm_source", cjk)
	q.Set("utm_medium", cjk)
	q.Set("utm_campaign", cjk)
	q.Set("utm_term", cjk)
	q.Set("utm_content", cjk)
	q.Set("gclid", strings.Repeat("g", 256))
	path := "/" + strings.Repeat("文", 511) // 512 runes

	touch, ok := attribution.ParseValues(q, "", path, "", time.Now())
	require.True(t, ok)
	require.NoError(t, touch.Validate(), "parsed touch must always satisfy Validate/encode budget")

	cfg := attribution.DefaultConfig()
	cfg.SignKey = attribution.DeriveKey("test-secret")
	val, err := attribution.EncodeCookie(touch, cfg)
	require.NoError(t, err, "a parsed touch must always be encodable")
	assert.LessOrEqual(t, len(val), attribution.MaxCookieBytes)
	assert.NotEmpty(t, touch.Source, "source should survive trimming")
}

func TestValidateRejectsOverBudgetCookie(t *testing.T) {
	touch := attribution.FirstTouch{
		Source:      strings.Repeat("中", 128),
		Medium:      strings.Repeat("中", 128),
		Campaign:    strings.Repeat("中", 128),
		Term:        strings.Repeat("中", 128),
		Content:     strings.Repeat("中", 128),
		GCLID:       strings.Repeat("g", 256),
		LandingPath: "/" + strings.Repeat("文", 511),
		FirstSeenAt: time.Now(),
	}
	err := touch.Validate()
	require.Error(t, err)
	assert.ErrorIs(t, err, attribution.ErrCookieTooLarge)
}
