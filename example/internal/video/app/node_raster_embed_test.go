package videoapp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Phase-0 (node-component-system Task 22): raster-static-only embedding.
//
// Three still images occupy consecutive windows of one node segment. This
// test proves storage keys, beat-derived placement and the ordinary
// [StartFrame+1, EndFrame] window arithmetic — it deliberately does NOT
// claim continuous animation, NodeRef projection or native consumer behavior.
//
// Known protocol fact encoded here: an ordinary element window is visible on
// [StartFrame+1, EndFrame] (END INCLUSIVE), so the node's own start frame S
// cannot be displayed by a one-frame element window. The raster segment
// therefore starts at S+1; the first still covers S+1..S+28, mid S+29..S+57,
// last S+58..S+59, leaving frame S itself unrendered by this Phase-0 path.

type nodeRasterFixture struct {
	Mode  string    `json:"mode"`
	Meta  Meta      `json:"meta"`
	Beats *BeatGrid `json:"beats"`
	Node  struct {
		FrameCount int `json:"frameCount"`
	} `json:"node"`
	Segments []struct {
		Key         string `json:"key"`
		StartOffset int    `json:"startOffset"`
		EndOffset   int    `json:"endOffset"`
		Src         string `json:"src"`
	} `json:"segments"`
}

func loadNodeRasterFixture(t *testing.T) nodeRasterFixture {
	t.Helper()
	path := filepath.Join("..", "testdata", "node_raster_fixture.json")
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "fixture exists at %s", path)
	var fixture nodeRasterFixture
	require.NoError(t, json.Unmarshal(raw, &fixture))
	require.Equal(t, "raster-static-only", fixture.Mode, "fixture must not claim animation")
	require.Len(t, fixture.Segments, 3)
	return fixture
}

func buildRasterElements(t *testing.T, fixture nodeRasterFixture, start int) []Element {
	t.Helper()
	elements := make([]Element, 0, len(fixture.Segments))
	for _, segment := range fixture.Segments {
		begin := start + segment.StartOffset
		end := start + segment.EndOffset
		require.GreaterOrEqual(t, begin, 0)
		elements = append(elements, Element{
			ID:         "node-key-" + segment.Key,
			Type:       ElementImage,
			Src:        segment.Src,
			X:          0,
			Y:          0,
			W:          float64(fixture.Meta.Width),
			H:          float64(fixture.Meta.Height),
			StartFrame: intp(begin),
			EndFrame:   intp(end),
		})
	}
	return elements
}

func rasterElementVisible(el Element, frame int) bool {
	if el.StartFrame == nil && el.EndFrame == nil {
		return true
	}
	if el.EndFrame != nil && frame > *el.EndFrame {
		return false
	}
	if el.StartFrame == nil {
		return frame >= 1
	}
	return frame >= *el.StartFrame+1
}

func TestNodeRasterEmbed_StaticKeyframeWindows(t *testing.T) {
	fixture := loadNodeRasterFixture(t)
	ir := &IR{Meta: fixture.Meta, Beats: fixture.Beats, Script: "phase0 raster"}
	startA, err := BeatFrame(ir, &BeatRef{Moment: "node-start-a"})
	require.NoError(t, err)
	require.Equal(t, 60, startA, "bar 1 @120bpm/30fps = frame 60")

	ir.Elements = buildRasterElements(t, fixture, startA)
	require.NoError(t, Validate(ir), "three image elements are a valid IR")

	durationFrames := DurationFrames(ir, ir.Meta.FPS)
	require.Equal(t, 120, durationFrames)

	// Every raster element keeps the closed prefix and positive geometry.
	for _, el := range ir.Elements {
		assert.Equal(t, ElementImage, el.Type)
		assert.Contains(t, el.Src, "video/ws-demo/nodes/")
		assert.Nil(t, el.Animations, "Phase-0 adds no animation to the image elements")
	}

	// The three windows tile S+1..S+frameCount-1 with no gap and no overlap.
	nodeLast := startA + fixture.Node.FrameCount - 1
	covered := map[int]string{}
	for _, el := range ir.Elements {
		first := *el.StartFrame + 1
		last := *el.EndFrame
		for frame := first; frame <= last; frame++ {
			require.LessOrEqual(t, frame, durationFrames-1, "window stays inside the composition")
			_, duplicate := covered[frame]
			require.False(t, duplicate, "windows must not overlap at frame %d", frame)
			covered[frame] = el.ID
		}
	}
	require.Equal(t, nodeLast-startA, len(covered), "S+1..last are covered exactly once")
	_, startsAtNodeStart := covered[startA]
	assert.False(t, startsAtNodeStart, "Phase-0 cannot display frame S with an ordinary element window")
	assert.Equal(t, "node-key-first", covered[startA+1])
	assert.Equal(t, "node-key-mid", covered[startA+fixture.Segments[1].StartOffset+1])
	assert.Equal(t, "node-key-last", covered[nodeLast])
}

func TestNodeRasterEmbed_WindowsFollowBeatStart(t *testing.T) {
	fixture := loadNodeRasterFixture(t)
	ir := &IR{Meta: fixture.Meta, Beats: fixture.Beats, Script: "phase0 raster bias"}
	startA, err := BeatFrame(ir, &BeatRef{Moment: "node-start-a"})
	require.NoError(t, err)
	startB, err := BeatFrame(ir, &BeatRef{Moment: "node-start-b"})
	require.NoError(t, err)
	delta := startB - startA
	require.NotZero(t, delta, "the fixture deliberately moves the start")

	ir.Elements = buildRasterElements(t, fixture, startB)
	require.NoError(t, Validate(ir))
	for index, el := range ir.Elements {
		segment := fixture.Segments[index]
		require.NotNil(t, el.StartFrame)
		require.NotNil(t, el.EndFrame)
		assert.Equal(t, startB+segment.StartOffset, *el.StartFrame, "start moves with the beat anchor")
		assert.Equal(t, startB+segment.EndOffset, *el.EndFrame, "end moves with the beat anchor")
	}
}
