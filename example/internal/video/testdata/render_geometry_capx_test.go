//go:build capx

package l1

// Real-render output geometry verification (remediation plan Task 2 Step 3,
// audit F-02). output_mode=scale must resample the WHOLE composition — the
// CSS viewport stays the authored canvas and only the captured bitmap scales
// — while an aspect-RATIO change is refused at submit with zero side effects.
//
// The three plan cases:
//
//	TestRenderGeometry_Half         1080x1920 → 540x960: four edge markers
//	                                complete, positions proportional, MP4 is
//	                                540x960. (The OLD behavior opened a
//	                                540x960 viewport and captured the
//	                                top-left corner — the bottom marker is
//	                                the discriminator.)
//	TestRenderGeometry_Double       1080x1920 → 2160x3840: upscaled, no
//	                                cropping, MP4 is 2160x3840.
//	TestRenderGeometry_AspectReject 1080x1920 → 1920x1080: SubmitRender
//	                                returns 400 E_VIDEO_RENDER_PARAMS_INVALID
//	                                and no quota/render row/river job lands.
//
// Node text cannot reflow under scale mode STRUCTURALLY: the CSS viewport
// (which is what every element — native or node bundle — lays out against)
// never changes, so the tests pin viewport invariance with native markers at
// known CSS coordinates; node-specific layout behavior is T7/T8/T10 scope.
//
// Run:
//
//	cd example && CAPX_TEST_CHROME='<chrome.exe>' \
//	  go test -tags capx ./internal/video/testdata -run 'TestRenderGeometry' -count=1

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

const (
	geomCanvasW = 1080
	geomCanvasH = 1920
)

// geomAccent / geomBG are the fixture's solid fills. Markers sit well inside
// their rectangles' centers so antialiasing at 0.5x/2x cannot perturb the
// sampled pixels.
var (
	geomAccent = [3]uint8{0xFF, 0xC5, 0x3D}
	geomBG     = [3]uint8{0x0F, 0x1C, 0x2E}
)

// geomMarker is one accent rectangle on the canvas, in CSS pixels.
type geomMarker struct {
	name string
	x, y float64
	w, h float64
}

func geomMarkers() []geomMarker {
	return []geomMarker{
		{name: "top", x: 480, y: 60, w: 120, h: 40},
		{name: "bottom", x: 480, y: 1820, w: 120, h: 40},
		{name: "left", x: 60, y: 940, w: 120, h: 40},
		{name: "right", x: 900, y: 940, w: 120, h: 40},
		// The proportionality probe: 25% across, 25% down — at 0.5x it must
		// land at (135,240), at 2x at (540,960).
		{name: "quarter", x: 270, y: 480, w: 120, h: 80},
	}
}

// geomIR is a valid static composition: full-canvas bg + the five accent
// markers. No animations — every frame is identical, so single-frame captures
// carry the whole assertion.
func geomIR(t *testing.T) *videoapp.IR {
	t.Helper()
	els := []videoapp.Element{{
		ID: "bg", Type: videoapp.ElementShape, Color: "#0F1C2E",
		X: 0, Y: 0, W: geomCanvasW, H: geomCanvasH, Z: 0,
	}}
	for _, m := range geomMarkers() {
		els = append(els, videoapp.Element{
			ID: "mark_" + m.name, Type: videoapp.ElementShape, Color: "#FFC53D",
			X: m.x, Y: m.y, W: m.w, H: m.h, Z: 2,
		})
	}
	ir := &videoapp.IR{
		Meta:     videoapp.Meta{FPS: 30, Width: geomCanvasW, Height: geomCanvasH, DurationSec: 0.5},
		Script:   "几何缩放夹具：四边标记 + 比例探针。",
		Elements: els,
	}
	require.NoError(t, videoapp.Validate(ir))
	return ir
}

// geomHTML projects the fixture IR exactly the way the render pipeline does.
func geomHTML(t *testing.T, ir *videoapp.IR) []byte {
	t.Helper()
	store := newTask27Store()
	resolver := videoapp.DataURIResolver{
		Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
			return store.Open(ctx, key)
		},
	}
	html, err := videoapp.NewProjector(resolver).HTML(t.Context(), ir, "")
	require.NoError(t, err)
	return html
}

// geomRuntime builds a one-instance capx runtime on the real Chrome.
func geomRuntime(t *testing.T) *capx.Runtime {
	t.Helper()
	enabled := true
	rt, err := capx.New(capx.Config{
		Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = rt.Close() })
	return rt
}

// geomCapture renders ONE frame at spec and returns the decoded bitmap.
func geomCapture(t *testing.T, rt *capx.Runtime, html []byte, spec capx.FrameSpec) image.Image {
	t.Helper()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	var png []byte
	require.NoError(t, rend.RenderFrames(t.Context(),
		capx.Doc{HTML: string(html), TimelineID: "main"}, spec,
		func(_ context.Context, f capx.Frame) error {
			if f.Index == 0 {
				png = f.PNG
			}
			return nil
		}))
	require.NotEmpty(t, png, "frame 0 was not captured")
	return task27DecodePNG(t, png)
}

// geomEncode renders two frames and pushes them through the production
// encoder path (FrameWriter → EncodePNGStream), then probes the MP4.
func geomEncode(t *testing.T, rt *capx.Runtime, html []byte, spec capx.FrameSpec) (int, int) {
	t.Helper()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	var frames [][]byte
	require.NoError(t, rend.RenderFrames(t.Context(),
		capx.Doc{HTML: string(html), TimelineID: "main"}, spec,
		func(_ context.Context, f capx.Frame) error {
			frames = append(frames, f.PNG)
			return nil
		}))
	require.Len(t, frames, spec.DurationFrames)

	path := filepath.Join(t.TempDir(), "geometry.mp4")
	out, err := os.Create(path)
	require.NoError(t, err)
	pr, pw := io.Pipe()
	fw := capx.NewFrameWriter(pw)
	encDone := make(chan error, 1)
	go func() {
		encDone <- rt.EncodePNGStream(t.Context(), out, spec, pr, capx.EncodeOptions{})
		_ = pr.Close()
	}()
	for _, f := range frames {
		require.NoError(t, fw.WriteFrame(f))
	}
	require.NoError(t, pw.Close())
	require.NoError(t, <-encDone)
	require.NoError(t, out.Close())

	res, err := probeMP4(t.Context(), ffmpegPath(t), ffprobePath(), path)
	require.NoError(t, err)
	return res.info.Width, res.info.Height
}

func geomSize(t *testing.T, img image.Image) (int, int) {
	t.Helper()
	b := img.Bounds()
	return b.Dx(), b.Dy()
}

// geomExpectColor asserts the pixel at (x,y) is within ±12 of want.
func geomExpectColor(t *testing.T, img image.Image, x, y int, want [3]uint8, what string) {
	t.Helper()
	if !(image.Point{x, y}.In(img.Bounds())) {
		t.Fatalf("%s: sample point (%d,%d) outside %v", what, x, y, img.Bounds())
	}
	r, g, b, _ := img.At(x, y).RGBA()
	got := [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
	for i := 0; i < 3; i++ {
		d := int(got[i]) - int(want[i])
		if d < 0 {
			d = -d
		}
		if d > 12 {
			t.Fatalf("%s at (%d,%d): got RGB %v, want ~%v", what, x, y, got, want)
		}
	}
}

// geomAssertScaledLayout pins the scale-mode contract on a captured bitmap:
// exact target size, all four edge markers complete (nothing cropped off the
// edges), the proportionality probe at its scaled position, and the canvas
// background intact at the corners (no letterboxing).
func geomAssertScaledLayout(t *testing.T, img image.Image, scale float64) {
	t.Helper()
	w, h := geomSize(t, img)
	wantW, wantH := int(float64(geomCanvasW)*scale), int(float64(geomCanvasH)*scale)
	if w != wantW || h != wantH {
		t.Fatalf("capture = %dx%d, want %dx%d", w, h, wantW, wantH)
	}
	for _, m := range geomMarkers() {
		cx := int((m.x + m.w/2) * scale)
		cy := int((m.y + m.h/2) * scale)
		geomExpectColor(t, img, cx, cy, geomAccent, "marker "+m.name)
	}
	geomExpectColor(t, img, 5, 5, geomBG, "top-left corner")
	geomExpectColor(t, img, w-6, h-6, geomBG, "bottom-right corner")
}

// TestRenderGeometry_Half: 1080x1920 → 540x960 (plan Task 2 Step 3 case 1).
func TestRenderGeometry_Half(t *testing.T) {
	ir := geomIR(t)
	dec, err := videoapp.ResolveGeometry(ir, videoapp.RenderParams{
		OutputMode: videoapp.OutputScale, Width: 540, Height: 960,
	})
	require.NoError(t, err)
	require.Equal(t, geomCanvasW, dec.ViewportW, "the CSS viewport must stay the authored canvas")
	require.Equal(t, geomCanvasH, dec.ViewportH)
	require.InDelta(t, 0.5, dec.Scale, 1e-12)
	ew, eh := dec.OutputDimensions()
	require.Equal(t, 540, ew)
	require.Equal(t, 960, eh)

	rt := geomRuntime(t)
	html := geomHTML(t, ir)

	spec := capx.FrameSpec{
		Width: dec.ViewportW, Height: dec.ViewportH, Scale: dec.Scale,
		FPS: ir.Meta.FPS, DurationFrames: 1,
	}
	geomAssertScaledLayout(t, geomCapture(t, rt, html, spec), 0.5)

	encW, encH := geomEncode(t, rt, html, spec)
	require.Equal(t, 540, encW, "encoded MP4 width")
	require.Equal(t, 960, encH, "encoded MP4 height")
}

// TestRenderGeometry_Double: 1080x1920 → 2160x3840 (plan case 2) — the whole
// canvas upscales, nothing crops, the MP4 is 2160x3840.
func TestRenderGeometry_Double(t *testing.T) {
	ir := geomIR(t)
	dec, err := videoapp.ResolveGeometry(ir, videoapp.RenderParams{
		OutputMode: videoapp.OutputScale, Width: 2160, Height: 3840,
	})
	require.NoError(t, err)
	require.InDelta(t, 2.0, dec.Scale, 1e-12)

	rt := geomRuntime(t)
	html := geomHTML(t, ir)

	spec := capx.FrameSpec{
		Width: dec.ViewportW, Height: dec.ViewportH, Scale: dec.Scale,
		FPS: ir.Meta.FPS, DurationFrames: 1,
	}
	geomAssertScaledLayout(t, geomCapture(t, rt, html, spec), 2.0)

	encW, encH := geomEncode(t, rt, html, spec)
	require.Equal(t, 2160, encW, "encoded MP4 width")
	require.Equal(t, 3840, encH, "encoded MP4 height")
}

// ---- AspectReject: the service-level submit gate with side-effect counts ----

type geomQuotaRecorder struct{ consumes int }

func (q *geomQuotaRecorder) ConsumeWithTx(context.Context, pgx.Tx, string, string, int64, time.Time, string) error {
	q.consumes++
	return nil
}
func (q *geomQuotaRecorder) ReleaseTx(context.Context, pgx.Tx, string, string, int64, string) error {
	return nil
}
func (q *geomQuotaRecorder) Release(context.Context, string, string, int64, time.Time) error {
	return nil
}

// IsIdemReplay / Period ride the QuotaPort since Task 17; the recorder never
// sees a duplicate consume in this suite and mirrors the month period shape.
func (q *geomQuotaRecorder) IsIdemReplay(error) bool { return false }
func (q *geomQuotaRecorder) Period(now time.Time) string {
	return now.Format("2006-01")
}

func (q *geomQuotaRecorder) ConsumeWithWalletTx(_ context.Context, _ pgx.Tx, req videoapp.QuotaCombinedConsumeRequest) (videoapp.QuotaCombinedConsumeResult, error) {
	q.consumes++
	return videoapp.QuotaCombinedConsumeResult{
		WorkspaceID: req.WorkspaceID, Key: req.Key, Amount: req.Amount,
		PlanAmount: req.Amount, Policy: req.Policy,
	}, nil
}

func (q *geomQuotaRecorder) ReleaseCombined(context.Context, videoapp.QuotaCombinedReleaseRequest) (videoapp.QuotaCombinedReleaseResult, error) {
	return videoapp.QuotaCombinedReleaseResult{}, nil
}

func (q *geomQuotaRecorder) CreditBalance(context.Context, string, string, time.Time) (videoapp.QuotaCreditBalance, error) {
	return videoapp.QuotaCreditBalance{Available: 1}, nil
}

func (q *geomQuotaRecorder) PlanCode(context.Context, string) (string, error) { return "free", nil }

func (q *geomQuotaRecorder) Remaining(context.Context, string, string, time.Time) (videoapp.QuotaStatus, error) {
	return videoapp.QuotaStatus{Unlimited: true, Mode: videoapp.QuotaLimitModeHard}, nil
}

type geomEnqueuer struct{ inserts int }

func (e *geomEnqueuer) InsertTx(context.Context, pgx.Tx, any, *river.InsertOpts) error {
	e.inserts++
	return nil
}

type geomMembership struct{}

func (geomMembership) IsMember(context.Context, string, string) (bool, error) { return true, nil }
func (geomMembership) RoleOf(context.Context, string, string) (string, bool, error) {
	return "member", true, nil
}

type geomCap struct{}

func (geomCap) CapAvailable() bool { return true }

type geomEnv struct {
	pool    *pgxpool.Pool
	svc     *videoapp.ProjectService
	userID  string
	wsID    string
	quota   *geomQuotaRecorder
	enqueue *geomEnqueuer
}

// geomDBEnv bootstraps the submit-gate environment on TEST_DATABASE_URL
// (skipped when unset — same lane convention as service_db_test.go).
func geomDBEnv(t *testing.T) *geomEnv {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping submit-gate integration case")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."), "framework migration chain")
	// Product chain through the real engine too (full-stem bookkeeping, like
	// boot): every package sharing a test database must speak the same
	// schema_migrations vocabulary (delivery audit R-12).
	require.NoError(t, pgmigrate.Up(ctx, pool, os.DirFS("../../../cmd/app/migrations"), "."), "product migration chain 1001+")

	uniq := time.Now().UnixNano()
	var uid string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'geometry test') RETURNING id`,
		fmt.Sprintf("geometry-%d@test.local", uniq)).Scan(&uid))
	var wsID string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, $2, $3) RETURNING id`,
		fmt.Sprintf("geometry-%d", uniq), "geometry", uid).Scan(&wsID))
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM workspace WHERE id = $1`, wsID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, uid)
	})

	quota, enqueue := &geomQuotaRecorder{}, &geomEnqueuer{}
	svc := videoapp.NewProjectService(pool, videoapp.Ports{
		Membership: geomMembership{},
		Quota:      quota,
		Enqueue:    enqueue,
		Cap:        geomCap{},
	}, nil)
	return &geomEnv{pool: pool, svc: svc, userID: uid, wsID: wsID, quota: quota, enqueue: enqueue}
}

// TestRenderGeometry_AspectReject: 1080x1920 → 1920x1080 (plan case 3) —
// the submit is a 400 E_VIDEO_RENDER_PARAMS_INVALID and NOTHING lands: no
// quota consumption, no render row, no river job. A control inherit submit
// proves the gate is the geometry, not a broken environment.
func TestRenderGeometry_AspectReject(t *testing.T) {
	env := geomDBEnv(t)
	ctx := t.Context()
	p := &webx.Principal{UserID: env.userID, WorkspaceID: env.wsID, Source: webx.SourceSession}

	pr, err := env.svc.Create(ctx, p, "几何拒绝")
	require.NoError(t, err)
	require.Equal(t, geomCanvasW, pr.IR.Meta.Width)
	require.Equal(t, geomCanvasH, pr.IR.Meta.Height)

	// Pure decision: the aspect change demands a SceneSpec recompile.
	_, gerr := videoapp.ResolveGeometry(pr.IR, videoapp.RenderParams{Width: 1920, Height: 1080})
	require.Error(t, gerr)
	require.True(t, videoapp.SceneReflowRequired(gerr))

	// Control: the inherit submit goes through (row + quota + job).
	ctl, err := env.svc.SubmitRender(ctx, p, pr.ID, videoapp.RenderParams{}, nil, "")
	require.NoError(t, err)
	require.Equal(t, 1, env.quota.consumes)
	require.Equal(t, 1, env.enqueue.inserts)

	// The aspect-overriding submit is rejected with zero NEW side effects.
	r, err := env.svc.SubmitRender(ctx, p, pr.ID, videoapp.RenderParams{Width: 1920, Height: 1080}, nil, "")
	require.Error(t, err)
	require.Nil(t, r)
	var we *webx.Error
	require.True(t, errors.As(err, &we), "err %v must surface as a webx.Error", err)
	require.Equal(t, 400, we.Status)
	require.Equal(t, "E_VIDEO_RENDER_PARAMS_INVALID", we.Code)
	require.Equal(t, 1, env.quota.consumes, "rejected submit must not consume quota again")
	require.Equal(t, 1, env.enqueue.inserts, "rejected submit must not enqueue a river job")

	var rows int
	require.NoError(t, env.pool.QueryRow(ctx,
		`SELECT count(*) FROM video_render WHERE workspace_id = $1 AND id <> $2`,
		env.wsID, ctl.ID).Scan(&rows))
	require.Zero(t, rows, "rejected submit must not create a video_render row")
}
