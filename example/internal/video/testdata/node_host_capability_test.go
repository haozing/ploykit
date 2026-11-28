//go:build capx

package l1

// What a host may do to a semantic node element (2026-11-23 capability audit).
//
//  1. the write gate rejects `animations` on node elements but accepts
//     `effects` targeted at them; IR budgets cap placements/effects;
//  2. a host `pulse` effect really scales ONLY its target node element;
//  3. a node hides once its own frameCount is exhausted (no hold, no loop);
//  4. a unit that bakes its loop into ONE multi-key track keeps looping in the
//     host with zero host effects -- the scalable way to repeat a short unit;
//  5. core/host frame domain now agree: the compiler clamps a preset's closing
//     key to the last renderable frame, so the built-in pulse on a 15-frame unit
//     loads in the host (keys 0, 8, 14 instead of 0, 8, 15).
//
// Fixtures under testdata/audit-node{,-loop,-pulse15} are produced by
// tovideo reports/audit-probe-export-{char,loop,pulse15}.mts.

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

func auditLoadChar(t *testing.T, store *task27Store, loader *videoapp.NodePackageLoader, atFrame int) *videoapp.NodeRef {
	t.Helper()
	return auditLoadNode(t, store, loader, "audit-node", atFrame)
}

func auditLoadNode(t *testing.T, store *task27Store, loader *videoapp.NodePackageLoader, dir string, atFrame int) *videoapp.NodeRef {
	t.Helper()
	manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
	require.NoError(t, err)
	bundleBytes, err := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
	require.NoError(t, err)
	var keys task27ManifestKeys
	require.NoError(t, json.Unmarshal(manifestBytes, &keys))
	store.objects[keys.ManifestKey] = manifestBytes
	store.objects[keys.BundleKey] = bundleBytes
	ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
	require.NoError(t, err)
	ref.AtFrame = afIntPtr(atFrame)
	_, err = loader.Load(t.Context(), ref)
	require.NoError(t, err)
	return ref
}

func auditCharIR(t *testing.T, store *task27Store, loader *videoapp.NodePackageLoader, count int) *videoapp.IR {
	t.Helper()
	elements := make([]videoapp.Element, 0, count)
	for i := 0; i < count; i++ {
		ref := auditLoadChar(t, store, loader, 0)
		elements = append(elements, videoapp.Element{
			ID: fmt.Sprintf("char-%d", i+1), Type: videoapp.ElementNode,
			X: float64(40 + i*250), Y: 160, W: 240, H: 220, Node: ref,
		})
	}
	return &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: 1280, Height: 540, DurationSec: 3},
		Script:        "audit node effect",
		Elements:      elements,
	}
}

// bbox of "character blue" pixels inside a canvas region.
type auditBBox struct{ minX, maxX, minY, count int }

func auditBlueBBox(img image.Image, x0, y0, x1, y1 int) auditBBox {
	out := auditBBox{minX: -1, maxX: -1, minY: -1}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			// #4a90e2 body: blue clearly above red; anti-aliased edges count.
			if int(b>>8) > int(r>>8)+50 && int(b>>8) > int(g>>8)+10 {
				if out.minY < 0 {
					out.minY = y
				}
				out.count++
				if out.minX < 0 || x < out.minX {
					out.minX = x
				}
				if x > out.maxX {
					out.maxX = x
				}
			}
		}
	}
	return out
}

func TestAudit_NodeHostCapabilities(t *testing.T) {
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}

	t.Run("write gate", func(t *testing.T) {
		// (a) animations on a node element are rejected.
		ir := auditCharIR(t, store, loader, 1)
		at := 30
		ir.Elements[0].Animations = []videoapp.ElementAnimation{{
			ID: "an-move", Type: "move", AtFrame: &at, DurationFrames: 15,
			From: &videoapp.Point{X: 40, Y: 160}, To: &videoapp.Point{X: 40, Y: 120},
		}}
		err := videoapp.Validate(ir)
		require.Error(t, err)
		t.Logf("node + animations => %v", err)

		// (b) an effect targeted at the node element is accepted.
		ir = auditCharIR(t, store, loader, 2)
		ir.Effects = []videoapp.Effect{{
			ID: "fx-pulse", Type: "pulse", TargetElementID: "char-2", AtFrame: &at,
			Params: json.RawMessage(`{"scale":1.3}`),
		}}
		require.NoError(t, videoapp.Validate(ir))
		t.Logf("node + targeted pulse effect => accepted")

		// (c) element / effect budgets.
		ir = auditCharIR(t, store, loader, 201)
		err = videoapp.Validate(ir)
		require.Error(t, err)
		t.Logf("201 node elements => %v", err)

		ir = auditCharIR(t, store, loader, 1)
		for i := 0; i < 129; i++ {
			f := i
			ir.Effects = append(ir.Effects, videoapp.Effect{
				ID: fmt.Sprintf("fx-%d", i), Type: "pulse", TargetElementID: "char-1", AtFrame: &f,
				Params: json.RawMessage(`{"scale":1.1}`),
			})
		}
		err = videoapp.Validate(ir)
		require.Error(t, err)
		t.Logf("129 effects => %v", err)
	})

	t.Run("real render", func(t *testing.T) {
		ir := auditCharIR(t, store, loader, 5)
		at := 30
		ir.Effects = []videoapp.Effect{{
			ID: "fx-pulse", Type: "pulse", TargetElementID: "char-2", AtFrame: &at,
			Params: json.RawMessage(`{"scale":1.3}`),
		}}
		require.NoError(t, videoapp.Validate(ir))

		resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
			return store.Open(ctx, key)
		}}
		html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
		require.NoError(t, err)

		enabled := true
		rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1})
		require.NoError(t, err)
		defer rt.Close()
		rend, err := rt.Renderer()
		require.NoError(t, err)

		kept := map[int]bool{29: true, 35: true, 65: true}
		actual := map[int][]byte{}
		err = rend.RenderFrames(t.Context(),
			capx.Doc{HTML: string(html), TimelineID: "main"},
			capx.FrameSpec{Width: 1280, Height: 540, FPS: 30, DurationFrames: 70},
			func(_ context.Context, frame capx.Frame) error {
				if kept[frame.Index] {
					actual[frame.Index] = frame.PNG
				}
				return nil
			})
		require.NoError(t, err)
		require.Len(t, actual, 3)
		_ = os.MkdirAll("audit-node", 0o755)
		for f, png := range actual {
			_ = os.WriteFile(filepath.Join("audit-node", fmt.Sprintf("actual-F%03d.png", f)), png, 0o644)
		}

		width := func(m auditBBox) int {
			if m.count == 0 {
				return 0
			}
			return m.maxX - m.minX + 1
		}
		frame29 := map[string]auditBBox{}
		frame35 := map[string]auditBBox{}
		for _, f := range []int{29, 35, 65} {
			img := task27DecodePNG(t, actual[f])
			// The target is measured in its full window; untargeted characters are
			// measured on their body only (node x+40..x+200), so the scaled
			// neighbour's overflow cannot contaminate the control.
			leftOf := func(i int) int { return 40 + i*250 }
			regions := map[string][4]int{}
			for i := 0; i < 5; i++ {
				x := leftOf(i)
				if i == 1 {
					// [x-40, x+280] holds the 1.3x-scaled body (306..514) but neither
					// neighbouring body (<=240 and >=580).
					regions[fmt.Sprintf("char-%d", i+1)] = [4]int{x - 40, 60, x + 280, 480}
				} else {
					regions[fmt.Sprintf("char-%d", i+1)] = [4]int{x + 36, 60, x + 204, 480}
				}
			}
			for id, r := range regions {
				bb := auditBlueBBox(img, r[0], r[1], r[2], r[3])
				if f == 29 {
					frame29[id] = bb
				}
				if f == 35 {
					frame35[id] = bb
				}
				t.Logf("F%03d %s: blue width=%d count=%d", f, id, width(bb), bb.count)
				if f != 65 {
					require.Greaterf(t, bb.count, 20000, "F%d %s must paint", f, id)
				} else {
					require.Zerof(t, bb.count, "F%d %s must be hidden once frameCount (60) is exhausted", f, id)
				}
			}
		}
		// Before the effect every character has the same native size.
		for id := range frame29 {
			require.InDeltaf(t, width(frame29["char-1"]), width(frame29[id]), 3, "F029 %s native width", id)
		}
		// Untargeted characters do not move between the two frames.
		for _, id := range []string{"char-1", "char-3", "char-4", "char-5"} {
			require.InDeltaf(t, width(frame29[id]), width(frame35[id]), 3, "F035 %s must be unaffected", id)
		}
		// The host pulse visibly scales only its target.
		require.Greaterf(t, width(frame35["char-2"]), width(frame35["char-1"])+40,
			"host pulse effect must visibly scale the targeted node element")

		// A unit that bakes its own loop into ONE multi-key track (a pack-registered
		// motion preset, Intent v5, no core change) keeps bouncing in the host for
		// as long as its own window lasts -- without any host effect or repetition.
		t.Run("loop track inside the node", func(t *testing.T) {
			const w, h = 240, 260
			elements := make([]videoapp.Element, 0, 5)
			for i := 0; i < 5; i++ {
				ref := auditLoadNode(t, store, loader, "audit-node-loop", 0)
				elements = append(elements, videoapp.Element{
					ID: fmt.Sprintf("loop-%d", i+1), Type: videoapp.ElementNode,
					X: float64(40 + i*250), Y: 140, W: w, H: h, Node: ref,
				})
			}
			ir := &videoapp.IR{
				SchemaVersion: videoapp.IRSchemaVersion,
				Meta:          videoapp.Meta{FPS: 30, Width: 1280, Height: 540, DurationSec: 4},
				Script:        "audit loop node",
				Elements:      elements,
			}
			require.NoError(t, videoapp.Validate(ir))
			resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
				return store.Open(ctx, key)
			}}
			html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
			require.NoError(t, err)
			enabled := true
			rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1})
			require.NoError(t, err)
			defer rt.Close()
			rend, err := rt.Renderer()
			require.NoError(t, err)
			kept := map[int]bool{0: true, 8: true, 15: true, 23: true}
			actual := map[int][]byte{}
			err = rend.RenderFrames(t.Context(),
				capx.Doc{HTML: string(html), TimelineID: "main"},
				capx.FrameSpec{Width: 1280, Height: 540, FPS: 30, DurationFrames: 24},
				func(_ context.Context, frame capx.Frame) error {
					if kept[frame.Index] {
						actual[frame.Index] = frame.PNG
					}
					return nil
				})
			require.NoError(t, err)
			_ = os.MkdirAll("audit-node-loop", 0o755)
			for f, png := range actual {
				_ = os.WriteFile(filepath.Join("audit-node-loop", fmt.Sprintf("actual-F%03d.png", f)), png, 0o644)
			}
			// top edge (first blue row) of every body on every sampled frame
			top := map[int][5]int{}
			for _, f := range []int{0, 8, 15, 23} {
				img := task27DecodePNG(t, actual[f])
				var edges [5]int
				for i := 0; i < 5; i++ {
					bb := auditBlueBBox(img, 40+i*250+40, 0, 40+i*250+200, 540)
					require.Greaterf(t, bb.count, 20000, "F%d loop-%d must paint", f, i+1)
					edges[i] = bb.minY
				}
				top[f] = edges
				t.Logf("F%03d body top edges: %v", f, edges)
			}
			for i := 0; i < 5; i++ {
				require.Equalf(t, top[0][i], top[15][i], "loop-%d rests at the same height on beats 0 and 1", i+1)
				require.InDeltaf(t, top[0][i]-top[8][i], 24, 2, "loop-%d rises ~24px at the beat peak", i+1)
				require.InDeltaf(t, top[0][i]-top[23][i], 24, 2, "loop-%d rises again at the next beat peak", i+1)
			}
		})

		// Core and host now agree on the renderable domain: the compiler clamps the
		// closing key from 15 to 14, so the host loader accepts the built-in pulse
		// on a 15-frame unit and never sees a key at/after frameCount.
		t.Run("core clamps what the host loader accepts", func(t *testing.T) {
			dir := filepath.Join("audit-node-pulse15")
			manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
			require.NoError(t, err)
			bundleBytes, err := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
			require.NoError(t, err)
			var keys task27ManifestKeys
			require.NoError(t, json.Unmarshal(manifestBytes, &keys))
			store.objects[keys.ManifestKey] = manifestBytes
			store.objects[keys.BundleKey] = bundleBytes
			ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
			require.NoError(t, err)
			ref.AtFrame = afIntPtr(0)
			loaded, err := loader.Load(t.Context(), ref)
			require.NoError(t, err)

			frameCount := loaded.Bundle.Artifact.Motion.FrameCount
			require.Equal(t, 15, frameCount)
			require.NotEmpty(t, loaded.Bundle.Artifact.Motion.Tracks)
			for _, track := range loaded.Bundle.Artifact.Motion.Tracks {
				require.NotEmpty(t, track.Keys)
				frames := make([]int, 0, len(track.Keys))
				for _, key := range track.Keys {
					require.GreaterOrEqual(t, key.Frame, 0)
					require.Lessf(t, key.Frame, frameCount, "%s key frame", track.Target)
					frames = append(frames, key.Frame)
				}
				t.Logf("track %s keys=%v", track.Target, frames)
			}
		})
	})
}
