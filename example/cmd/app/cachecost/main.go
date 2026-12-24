//go:build capx

// Command cachecost measures the static-subtree cache A/B on the REAL
// projection/capture path (delivery audit r3, T3-11): the same text-heavy
// document is projected and captured with the cache ON and OFF, and the two
// wall times are reported. The component-library performance report folds
// this in as `costs.staticCache` — the cache is a product default, so its
// effect has to be a measured number, not an assumption.
//
// Run it through the matrix (scripts/verify-component-library.mts) or by hand:
//
//	CAPX_CHROME_PATH=... CAPX_FFMPEG_PATH=... go run -tags capx ./cmd/app/cachecost
//
// Output is one JSON object on stdout. No Chrome/ffmpeg = {"available":false}
// with the reason, exit 0 (the matrix records the skip honestly).
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/haozing/ploykit/platform/capx"

	videoapp "myproduct/internal/video/app"
)

const (
	costFrames = 30 // one second at 30fps — enough to amortise setup
	costRounds = 2  // best-of-two per mode, modes alternate
)

func main() {
	out := measure()
	enc := json.NewEncoder(os.Stdout)
	if err := enc.Encode(out); err != nil {
		fmt.Fprintln(os.Stderr, "cachecost:", err)
		os.Exit(1)
	}
}

type result struct {
	Available  bool    `json:"available"`
	Reason     string  `json:"reason,omitempty"`
	Frames     int     `json:"frames,omitempty"`
	CacheOnMs  float64 `json:"cacheOnMs,omitempty"`
	CacheOffMs float64 `json:"cacheOffMs,omitempty"`
	Rounds     int     `json:"rounds,omitempty"`
}

func measure() result {
	chrome := os.Getenv("CAPX_CHROME_PATH")
	if chrome == "" {
		return result{Reason: "CAPX_CHROME_PATH is not set"}
	}
	enabled := true
	rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chrome, FFMpegPath: os.Getenv("CAPX_FFMPEG_PATH"), PoolSize: 1})
	if err != nil {
		return result{Reason: "capx runtime: " + err.Error()}
	}
	defer rt.Close()
	if !rt.Available() {
		return result{Reason: "capx runtime not available (chrome/ffmpeg missing)"}
	}
	rend, err := rt.Renderer()
	if err != nil {
		return result{Reason: "capx renderer: " + err.Error()}
	}
	ir := textHeavyIR()
	if err := videoapp.Validate(ir); err != nil {
		return result{Reason: "fixture invalid: " + err.Error()}
	}
	videoapp.ResolveAll(ir, nil)

	bestOn, bestOff := 0.0, 0.0
	for round := 0; round < costRounds; round++ {
		// Alternate the order so a warming browser does not systematically
		// favour whichever mode runs second.
		for _, mode := range []bool{round%2 == 0, round%2 != 0} {
			ms, merr := capture(rend, ir, mode)
			if merr != nil {
				return result{Reason: "capture: " + merr.Error()}
			}
			if mode {
				if bestOn == 0 || ms < bestOn {
					bestOn = ms
				}
			} else if bestOff == 0 || ms < bestOff {
				bestOff = ms
			}
		}
	}
	return result{Available: true, Frames: costFrames, CacheOnMs: round1(bestOn), CacheOffMs: round1(bestOff), Rounds: costRounds}
}

func capture(rend capx.Renderer, ir *videoapp.IR, staticCache bool) (float64, error) {
	html, err := videoapp.NewProjector(nil).WithStaticCache(staticCache).HTML(context.Background(), ir, "")
	if err != nil {
		return 0, err
	}
	start := time.Now()
	frames := 0
	err = rend.RenderFrames(context.Background(),
		capx.Doc{HTML: string(html), TimelineID: "main"},
		capx.FrameSpec{Width: ir.Meta.Width, Height: ir.Meta.Height, FPS: ir.Meta.FPS, DurationFrames: costFrames},
		func(context.Context, capx.Frame) error {
			frames++
			return nil
		})
	if err != nil {
		return 0, err
	}
	if frames != costFrames {
		return 0, fmt.Errorf("captured %d of %d frames", frames, costFrames)
	}
	return float64(time.Since(start).Microseconds()) / 1000, nil
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}

// textHeavyIR exercises the cache's target shape: several text elements with
// word-level reveals plus a clip. Static elements stay identical per frame;
// the cache decides whether their subtrees are rebuilt on every seek.
func textHeavyIR() *videoapp.IR {
	at := 0
	reveal := &videoapp.TextReveal{Style: "rise", AtFrame: &at}
	return &videoapp.IR{
		Meta: videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 3},
		Elements: []videoapp.Element{
			{ID: "bg", Type: videoapp.ElementShape, X: 0, Y: 0, W: 1080, H: 1920, Z: 0, Color: "#101010"},
			{ID: "t1", Type: videoapp.ElementText, Text: "静态缓存成本对比 第一段文字", X: 96, Y: 200, W: 888, H: 200,
				FontSize: 72, Color: "#FFFFFF", TextReveal: reveal},
			{ID: "t2", Type: videoapp.ElementText, Text: "第二段文字 用于制造稳定的文本子树", X: 96, Y: 500, W: 888, H: 200,
				FontSize: 56, Color: "#DDDDDD", TextReveal: reveal},
			{ID: "t3", Type: videoapp.ElementText, Text: "第三段文字", X: 96, Y: 800, W: 888, H: 200,
				FontSize: 56, Color: "#BBBBBB", Clip: &videoapp.Clip{X: 0, Y: 0, W: 888, H: 200, Radius: 8}},
		},
	}
}
