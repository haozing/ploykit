package videoapp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Task 23: node windows are half-open [S, S+N). Ordinary elements are
// [StartFrame+1, EndFrame] inclusive; mixing them costs a frame on hard cuts.

func TestResolveNodeWindow(t *testing.T) {
	ir := nodeTestIR()
	base := func(ref NodeRef) Element {
		return Element{ID: "node", Type: ElementNode, X: 0, Y: 0, W: 960, H: 540, Node: &ref}
	}

	t.Run("explicit atFrame 0 with N=1 covers only frame 0", func(t *testing.T) {
		ref := NodeRef{AtFrame: intp(0), FrameCount: 1}
		window, err := resolveNodeWindow(ir, base(ref))
		require.NoError(t, err)
		assert.Equal(t, 0, window.StartFrame)
		assert.Equal(t, 1, window.EndFrameExclusive)
		assert.True(t, nodeVisible(window, 0))
		assert.False(t, nodeVisible(window, 1))
	})

	t.Run("atFrame 1 and N=1 does not cover frame 0", func(t *testing.T) {
		ref := NodeRef{AtFrame: intp(1), FrameCount: 1}
		window, err := resolveNodeWindow(ir, base(ref))
		require.NoError(t, err)
		assert.Equal(t, 1, window.StartFrame)
		assert.Equal(t, 2, window.EndFrameExclusive)
		assert.False(t, nodeVisible(window, 0))
		assert.True(t, nodeVisible(window, 1))
	})

	t.Run("beat anchor resolves through BeatFrame", func(t *testing.T) {
		ref := NodeRef{AtBeat: &BeatRef{Moment: "start"}, FrameCount: 60}
		window, err := resolveNodeWindow(ir, base(ref))
		require.NoError(t, err)
		assert.Equal(t, 60, window.StartFrame)
		assert.Equal(t, 120, window.EndFrameExclusive)
		assert.Equal(t, 60, window.FrameCount)
	})

	t.Run("negative start is rejected", func(t *testing.T) {
		ref := NodeRef{AtFrame: intp(-1), FrameCount: 10}
		_, err := resolveNodeWindow(ir, base(ref))
		require.Error(t, err)
	})

	t.Run("zero frame count is rejected", func(t *testing.T) {
		ref := NodeRef{AtFrame: intp(0), FrameCount: 0}
		_, err := resolveNodeWindow(ir, base(ref))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "frameCount")
	})

	t.Run("both anchors are rejected", func(t *testing.T) {
		ref := NodeRef{AtFrame: intp(10), AtBeat: &BeatRef{Moment: "start"}, FrameCount: 10}
		_, err := resolveNodeWindow(ir, base(ref))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "mutually exclusive")
	})

	t.Run("beat anchor without grid is rejected", func(t *testing.T) {
		empty := &IR{Meta: ir.Meta}
		ref := NodeRef{AtBeat: &BeatRef{Moment: "start"}, FrameCount: 10}
		_, err := resolveNodeWindow(empty, base(ref))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "without a beats grid")
	})
}

func nodeVisible(window NodeWindow, frame int) bool {
	return frame >= window.StartFrame && frame < window.EndFrameExclusive
}
