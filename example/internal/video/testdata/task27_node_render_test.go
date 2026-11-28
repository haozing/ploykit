//go:build capx

package l1

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// Task 27: the real capx path — projected HTML with an embedded node package
// is rendered by headless Chrome and compared with the TypeScript reference
// backend frame set. Cross-rasterizer pixels are informational; the gate is a
// bounded MAE plus structural pixel-count parity, not byte identity.

type task27Store struct {
	objects map[string][]byte
}

func newTask27Store() *task27Store { return &task27Store{objects: map[string][]byte{}} }

func task27SHA(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (s *task27Store) Put(_ context.Context, key, _ string, r io.Reader) (storagex.Object, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return storagex.Object{}, err
	}
	s.objects[key] = data
	return storagex.Object{Key: key, Size: int64(len(data)), SHA256: task27SHA(data)}, nil
}

func (s *task27Store) Open(_ context.Context, key string) (io.ReadCloser, storagex.Object, error) {
	data, ok := s.objects[key]
	if !ok {
		return nil, storagex.Object{}, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(data)), storagex.Object{Key: key, Size: int64(len(data)), SHA256: task27SHA(data)}, nil
}

func (s *task27Store) List(context.Context, string) ([]storagex.Object, error) { return nil, nil }
func (s *task27Store) Delete(context.Context, string) error                    { return nil }
func (s *task27Store) DeleteMulti(context.Context, ...string) error            { return nil }
func (s *task27Store) URL(key string) string                                   { return "/api/video/files/" + key }
func (s *task27Store) Presign(context.Context, string, time.Duration) (string, error) {
	return "", nil
}

type task27ManifestKeys struct {
	ManifestKey  string   `json:"manifestKey"`
	BundleKey    string   `json:"bundleKey"`
	FontFamilies []string `json:"fontFamilies"`
}

func task27DecodePNG(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	return img
}

// task27MAE composites the reference over black (the browser stage color) and
// returns the mean absolute RGB error plus non-black pixel counts.
func task27MAE(reference, actual image.Image) (mae float64, refInk, actualInk int) {
	rb := reference.Bounds()
	ab := actual.Bounds()
	if rb.Dx() != ab.Dx() || rb.Dy() != ab.Dy() {
		return 1e9, 0, 0
	}
	var sum float64
	for y := 0; y < rb.Dy(); y++ {
		for x := 0; x < rb.Dx(); x++ {
			rr, rg, rbValue, _ := reference.At(rb.Min.X+x, rb.Min.Y+y).RGBA()
			ar, ag, abValue, _ := actual.At(ab.Min.X+x, ab.Min.Y+y).RGBA()
			// Reference RGBA() is alpha-premultiplied, i.e. already composited
			// over black; the browser stage also paints black.
			cr := float64(rr)
			cg := float64(rg)
			cb := float64(rbValue)
			sum += absDiff(cr, float64(ar)) + absDiff(cg, float64(ag)) + absDiff(cb, float64(abValue))
			if cr+cg+cb > 3*2000 {
				refInk++
			}
			if ar+ag+abValue > 3*2000 {
				actualInk++
			}
		}
	}
	total := float64(rb.Dx() * rb.Dy() * 3)
	return sum / total / 257, refInk, actualInk
}

func absDiff(a, b float64) float64 {
	if a > b {
		return a - b
	}
	return b - a
}

func TestTask27_NodeEmbed_CapxRenderMatchesReference(t *testing.T) {
	// ---- fixture: verified package + real font binding ----
	manifestBytes, err := os.ReadFile(filepath.Join("task27-node", "node.manifest.json"))
	require.NoError(t, err)
	var keys task27ManifestKeys
	require.NoError(t, json.Unmarshal(manifestBytes, &keys))
	bundleBytes, err := os.ReadFile(filepath.Join("task27-node", "node.bundle.json"))
	require.NoError(t, err)
	fontBytes, err := os.ReadFile(filepath.Join("..", "app", "assets", "fonts", "notosanssc-vf-subset.woff2"))
	require.NoError(t, err)
	fontKey := "video/ws-demo/fonts/noto.woff2"
	store := newTask27Store()
	store.objects[keys.ManifestKey] = manifestBytes
	store.objects[keys.BundleKey] = bundleBytes
	store.objects[fontKey] = fontBytes

	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
	require.NoError(t, err)
	ref.AtFrame = afIntPtr(0)
	ref.Fonts = []videoapp.NodeFontBinding{{
		ArtifactFamily: keys.FontFamilies[0],
		Key:            fontKey,
		Family:         "Noto Sans SC Sub",
		SHA256:         task27SHA(fontBytes),
	}}
	_, err = loader.Load(t.Context(), ref)
	require.NoError(t, err)

	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: 960, Height: 540, DurationSec: 3.0},
		Script:        "task27 node embed",
		Elements: []videoapp.Element{{
			ID: "node-embed", Type: videoapp.ElementNode, X: 0, Y: 0, W: 960, H: 540, Node: ref,
		}},
	}
	require.NoError(t, videoapp.Validate(ir))

	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return store.Open(ctx, key)
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)
	require.Contains(t, string(html), "NodeConsumer")
	require.NoError(t, os.WriteFile(filepath.Join("task27-node", "projected.html"), html, 0o644))

	// ---- capx: real headless Chrome ----
	enabled := true
	rt, err := capx.New(capx.Config{
		Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1,
	})
	require.NoError(t, err)
	defer rt.Close()
	require.True(t, rt.Available())
	rend, err := rt.Renderer()
	require.NoError(t, err)

	kept := map[int]bool{0: true, 44: true, 89: true}
	actual := map[int][]byte{}
	err = rend.RenderFrames(t.Context(),
		capx.Doc{HTML: string(html), TimelineID: "main"},
		capx.FrameSpec{Width: 960, Height: 540, FPS: 30, DurationFrames: 90},
		func(_ context.Context, frame capx.Frame) error {
			if kept[frame.Index] {
				actual[frame.Index] = frame.PNG
			}
			return nil
		})
	require.NoError(t, err)
	require.Len(t, actual, 3)

	artifactDir := filepath.Join("task27-node")
	require.NoError(t, os.MkdirAll(artifactDir, 0o755))
	referenceFiles := map[int]string{0: "ref-first.png", 44: "ref-mid.png", 89: "ref-last.png"}
	for _, frame := range []int{0, 44, 89} {
		require.NoError(t, os.WriteFile(filepath.Join(artifactDir, fmt.Sprintf("actual-F%03d.png", frame)), actual[frame], 0o644))
		refBytes, rerr := os.ReadFile(filepath.Join(artifactDir, referenceFiles[frame]))
		require.NoError(t, rerr)
		mae, refInk, actualInk := task27MAE(task27DecodePNG(t, refBytes), task27DecodePNG(t, actual[frame]))
		t.Logf("F%03d: MAE=%.2f/255 refInk=%d actualInk=%d", frame, mae, refInk, actualInk)
		require.Lessf(t, mae, 12.0, "F%d: cross-rasterizer MAE must stay bounded", frame)
		require.Greater(t, actualInk, 1000, "F%d: browser frame must paint content", frame)
		ratio := float64(actualInk) / float64(task27Max(refInk, 1))
		require.Greaterf(t, ratio, 0.75, "F%d: ink coverage too low", frame)
		require.Lessf(t, ratio, 1.25, "F%d: ink coverage too high", frame)
	}
	require.NotEqual(t, actual[0], actual[89], "first and last frames must differ")

	// ---- real MP4 through the same capx frame stream ----
	mp4Path := filepath.Join(artifactDir, "out.mp4")
	require.NoError(t, task27RenderMP4(t, t.Context(), rt, string(html),
		capx.FrameSpec{Width: 960, Height: 540, FPS: 30, DurationFrames: 90}, mp4Path))
	info, statErr := os.Stat(mp4Path)
	require.NoError(t, statErr)
	require.Greater(t, info.Size(), int64(10_000), "encoded MP4 must contain real frames")
	t.Logf("MP4: %s (%d bytes)", mp4Path, info.Size())
}

func task27RenderMP4(t *testing.T, ctx context.Context, rt *capx.Runtime, html string, spec capx.FrameSpec, outPath string) error {
	t.Helper()
	videoOut, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer videoOut.Close()
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	fw := capx.NewFrameWriter(pw)
	rend, err := rt.Renderer()
	if err != nil {
		pr.Close()
		pw.Close()
		return err
	}
	encodeDone := make(chan error, 1)
	go func() {
		encodeErr := rt.EncodePNGStream(ctx, videoOut, spec, pr, capx.EncodeOptions{CRF: 18, Preset: "medium"})
		pr.Close()
		encodeDone <- encodeErr
	}()
	renderErr := rend.RenderFrames(ctx, capx.Doc{HTML: html, TimelineID: "main"}, spec,
		func(_ context.Context, frame capx.Frame) error {
			return fw.WriteFrame(frame.PNG)
		})
	if closeErr := pw.Close(); closeErr != nil && renderErr == nil {
		renderErr = closeErr
	}
	if encodeErr := <-encodeDone; encodeErr != nil && renderErr == nil {
		renderErr = encodeErr
	}
	return renderErr
}

func task27Max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
