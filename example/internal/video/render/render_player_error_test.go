//go:build capx

// render_player_error_test.go: the renderer must treat window.__player.error
// as fatal AFTER the player became ready (stage 0, gap 2). Before the fix the
// node consumer painted NODE_CONSUMER_ERROR text into the frame and the
// render job still reported success — capx only read __player.error while
// waiting for ready.
//
// The fixture is a minimal player-contract document (ready immediately, one
// registered timeline) whose pause(t) raises __player.error at a chosen frame.
// No node bundle is involved: this isolates the renderer's per-frame read of
// the SAME error channel the fixed consumer writes. The consumer side (error
// recorded + no frame content) is covered without a browser by
// internal/video/app/node_consumer_error_runner.mjs.
package render

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// playerErrorDoc builds a projected-document stand-in: ready flips
// synchronously, the timeline's pause(t) raises __player.error once the frame
// index reaches errorAtFrame (FPS is fixed at 10 by the tests below).
func playerErrorDoc(errorAtFrame int) string {
	return fmt.Sprintf(`<!DOCTYPE html>
<html>
<head><meta charset="utf-8"><style>html,body{margin:0;padding:0;overflow:hidden;background:#fff}</style></head>
<body>
<script>
(function () {
  window.__player = { ready: true, error: null };
  window.__timelines = {};
  window.__timelines["main"] = {
    pause: function (t) {
      if (Math.round(t * 10) >= %d && !window.__player.error) {
        window.__player.error = 'NODE_CONSUMER_ERROR: injected by renderer test';
      }
    }
  };
})();
</script>
</body>
</html>`, errorAtFrame)
}

// playerErrorTestRuntime mirrors the testdata packages' chromePath gate:
// CAPX_TEST_CHROME wins, then the real Chrome install on Windows (Edge is
// often the only browser on PATH and does not accept every capx launch flag
// consistently), then the platform probe. Missing browser = skip.
func playerErrorTestRuntime(t *testing.T) *capx.Runtime {
	t.Helper()
	chrome := os.Getenv("CAPX_TEST_CHROME")
	if chrome == "" && runtime.GOOS == "windows" {
		rel := filepath.Join("Google", "Chrome", "Application", "chrome.exe")
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
			if root := os.Getenv(env); root != "" {
				p := filepath.Join(root, rel)
				if info, err := os.Stat(p); err == nil && !info.IsDir() {
					chrome = p
					break
				}
			}
		}
	}
	if chrome == "" {
		p, err := capx.ProbeChrome("") // PATH + platform default install locations
		if err != nil {
			t.Skipf("no chrome-family browser found: %v", err)
		}
		chrome = p
	}
	enabled := true
	rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chrome})
	if err != nil {
		t.Skipf("capx not usable: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	return rt
}

func TestRenderFrames_PlayerErrorAbortsRender(t *testing.T) {
	rt := playerErrorTestRuntime(t)
	renderer, err := rt.Renderer()
	require.NoError(t, err)

	spec := capx.FrameSpec{Width: 64, Height: 64, FPS: 10, DurationFrames: 5}
	var captured []int
	err = renderer.RenderFrames(context.Background(),
		capx.Doc{HTML: playerErrorDoc(2), TimelineID: "main"}, spec,
		func(_ context.Context, f capx.Frame) error {
			captured = append(captured, f.Index)
			return nil
		})

	require.Error(t, err, "a frame that raises __player.error must fail the render")
	assert.Contains(t, err.Error(), "NODE_CONSUMER_ERROR", "root cause surfaces in the render error")
	assert.Contains(t, err.Error(), "frame 2", "the failing frame index is named")
	assert.Equal(t, []int{0, 1}, captured,
		"frames before the failure are delivered; the broken frame is never captured")
	t.Logf("render aborted: %v", err)
}

// Control: the same document without the error trigger renders every frame —
// the per-frame check must not turn a healthy render into a failure.
func TestRenderFrames_PlayerErrorControlRendersAllFrames(t *testing.T) {
	rt := playerErrorTestRuntime(t)
	renderer, err := rt.Renderer()
	require.NoError(t, err)

	spec := capx.FrameSpec{Width: 64, Height: 64, FPS: 10, DurationFrames: 5}
	var captured []int
	err = renderer.RenderFrames(context.Background(),
		capx.Doc{HTML: playerErrorDoc(99), TimelineID: "main"}, spec,
		func(_ context.Context, f capx.Frame) error {
			captured = append(captured, f.Index)
			return nil
		})
	require.NoError(t, err)
	assert.Equal(t, []int{0, 1, 2, 3, 4}, captured)
}
