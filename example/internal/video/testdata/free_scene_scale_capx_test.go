//go:build capx

package l1

// Chrome's coordinate scale, and why it matters to the frozen-scene path.
//
// Found while checking whether Chrome reads "1e+21" (how JavaScript prints
// a number that large) as the number an author wrote as "1e21". It does —
// both spellings draw identically. But both drew NOTHING, not even a
// backdrop rect filling the viewBox, so the question moved from the
// spelling to the magnitude.
//
// The ladder below (scale-1e03 .. scale-1e10: the same 160x90 frame with a
// gold circle, in units of 10^k) is monotone and gradual:
//
//   1e03..1e06   full circle      (~45000 gold pixels)
//   1e07         ~3% of it        the circle has shrunk to a dot
//   1e08         a speck
//   1e09..       nothing
//
// That slope is what makes it dangerous. A scene at such a scale is
// accepted by the sanitizer (any finite number is), frozen successfully,
// and rendered WRONG with no error on any side — and the author's own text
// renders the same wrong way, so a picture comparison of "frozen against
// author's" scores a perfect 0.0000. Blank against blank is the same trap
// as a broken-image placeholder was.
//
// So the assertions here count gold pixels; none of them trusts the MAE.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/stretchr/testify/require"
)

/** Gold pixels Chrome draws for one fixture's author SVG, as a document. */
func chromeGold(t *testing.T, rend capx.Renderer, name string) int {
	t.Helper()
	svg, err := os.ReadFile(filepath.Join(freeSceneLimitsRoot, name, "original.svg"))
	require.NoError(t, err)
	frames := freeSceneRender(t, rend, freeSceneReferenceDoc(svg), 2)
	gold, _ := countColours(task27DecodePNG(t, frames[0]))
	return gold
}

func TestFreeSceneLimits_ChromeCoordinateScale(t *testing.T) {
	enabled := true
	rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1})
	require.NoError(t, err)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)

	// The control, at a scale nothing could object to.
	require.Greater(t, chromeGold(t, rend, "scale-1e03"), 40_000, "scale-1e03 is the control and must draw the full circle")

	// The measured ladder. Each value is what THIS Chrome drew; the asserts
	// pin the shape of the boundary, not exact counts (they depend on the
	// rasterizer build): complete through 1e6, visibly degraded at 1e7,
	// gone at 1e9.
	// The ladder IS the index's "scale" fixtures whose names say scale-1eNN;
	// the names are zero-padded, so name order is numeric order.
	var ladder []string
	for _, row := range limitSceneIndex(t) {
		if row.Job == "scale" && strings.HasPrefix(row.Name, "scale-1e") {
			ladder = append(ladder, row.Name)
		}
	}
	require.Len(t, ladder, 8, "one rung per power of ten from 1e3 to 1e10")

	gold := map[string]int{}
	monotone := true
	for _, name := range ladder {
		gold[name] = chromeGold(t, rend, name)
		t.Logf("%-14s gold pixels: %6d", name, gold[name])
	}
	for i := 1; i < len(ladder); i++ {
		if gold[ladder[i]] > gold[ladder[i-1]] {
			monotone = false
		}
	}
	require.True(t, monotone, "a larger scale must not draw MORE than a smaller one")
	require.Greater(t, gold["scale-1e06"], 40_000, "1e6 must still draw the full circle")
	require.Less(t, gold["scale-1e07"], 10_000, "1e7 is where the picture starts to come apart")
	require.Zerof(t, gold["scale-1e09"], "1e9 draws nothing at all")

	// Is it the SIZE of the coordinates or their DISTANCE from the origin?
	// A normal-size viewBox whose origin sits at 1e7, with a normal-size
	// circle next to it: if this degrades too, precision is lost in the
	// absolute coordinate, and no amount of "keeping the drawing small"
	// saves a scene that is merely placed far away.
	origin1e7 := chromeGold(t, rend, "scale-origin-1e07")
	origin1e8 := chromeGold(t, rend, "scale-origin-1e08")
	t.Logf("scale-origin-1e07 gold pixels: %6d   scale-origin-1e08: %6d", origin1e7, origin1e8)
	require.Greater(t, origin1e7, 40_000, "a normal-size frame with its origin at 1e7 is drawn complete")
	require.Zerof(t, origin1e8, "with its origin at 1e8 nothing is drawn")

	// The rule the freeze entry draws from the two measurements above: a
	// viewBox at most 1e6 user units wide, its origin at most 1e6 from (0,0).
	// These are frozen packages at exactly those limits. Everything the entry
	// accepts must come out complete — if one of these ever degrades, the
	// limit is on the wrong side of the slide.
	for _, name := range []string{"range-extent-at-limit", "range-extent-inside", "range-origin-at-limit"} {
		r := renderLimit(t, rend, name)
		t.Logf("%-22s viewBox on the rule's line: gold %d -> %d, MAE %.4f", name, r.referenceGold, r.frozenGold, r.mae)
		require.Greaterf(t, r.frozenGold, 40_000, "%s is AT the limit and must be drawn complete", name)
		require.Zerof(t, r.mae, "%s: at the limit the frozen scene must still be the author's picture", name)
	}
}
