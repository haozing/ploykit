package components

// A StyleProfile read back from PostgreSQL equals its origin BY VALUE
// (delivery audit r3, T3-03). The row stores the profile as jsonb and hands
// back a fresh *TempoSegment: Go's == on the struct reads that as a
// different style — the automatic variant lookup used to, and a Tempo style
// posted to the API then never matched the variants compiled from it. The
// lookup compares with StyleProfile.Equal (the canonical hash); this pins
// that the value survives the real round trip and that a different tempo
// really is a different style.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

func TestPGStore_StyleProfileReadsBackByValue_RealPG(t *testing.T) {
	pool, wsMain, _ := newComponentsEnv(t)
	ctx := context.Background()
	store := NewPGStore(pool)

	src := fixtureSource(wsMain)
	require.NoError(t, store.PutSource(ctx, &src))
	style := fixtureStyle("tempo-style")
	style.Motion.Tempo = &videoapp.TempoSegment{ID: "slow", StartFrame: 0, BPM: 120, BeatsPerBar: 4}
	v, err := videoapp.DeriveVariant(src, style, videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	require.NoError(t, store.PutVariant(ctx, &v))

	back, err := store.VariantByHash(ctx, wsMain, v.VariantHash)
	require.NoError(t, err)
	require.NotNil(t, back.Style.Motion.Tempo)
	assert.NotSame(t, style.Motion.Tempo, back.Style.Motion.Tempo, "the premise: the row hands back its own pointer")
	assert.False(t, back.Style == style, "== reads the round-tripped profile as a different style")
	assert.True(t, style.Equal(back.Style), "Equal reads it as the same style — the comparison the automatic lookup makes")
	assert.Equal(t, style.Hash(), back.Style.Hash(), "and it is still the identity the variant was compiled under")

	for name, mutate := range map[string]func(p *videoapp.StyleProfile){
		"another BPM":           func(p *videoapp.StyleProfile) { p.Motion.Tempo.BPM = 150 },
		"another start frame":   func(p *videoapp.StyleProfile) { p.Motion.Tempo.StartFrame = 120 },
		"another beats per bar": func(p *videoapp.StyleProfile) { p.Motion.Tempo.BeatsPerBar = 3 },
	} {
		t.Run(name, func(t *testing.T) {
			other := back.Style
			other.Motion.Tempo = &videoapp.TempoSegment{ID: "slow", StartFrame: 0, BPM: 120, BeatsPerBar: 4}
			mutate(&other)
			assert.False(t, back.Style.Equal(other), "a different tempo is a different style, pointer or not")
		})
	}

	// The same profile re-posted (a JSON body in between) matches the stored
	// row by value — never by ==.
	raw, err := json.Marshal(back.Style)
	require.NoError(t, err)
	var posted videoapp.StyleProfile
	require.NoError(t, json.Unmarshal(raw, &posted))
	assert.False(t, posted == back.Style)
	assert.True(t, posted.Equal(back.Style))
}
