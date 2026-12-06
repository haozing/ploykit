// Command nativematrix drives the REAL native compile lane for the component
// library acceptance matrix (tovideo/scripts/verify-component-library.mts,
// delivery audit R-09).
//
// The matrix script used to give native entries a contract check and a
// pseudo-variant "(go-lane) status=pass" — no compile, no pixels. Native
// components compile inside the Go host (template.Apply), so the matrix
// drives that host: one JSON job per stdin line, one JSON result per stdout
// line, each job running the production pipeline end to end —
//
//	ComponentService.CreateVariant → native compiler adapter → artifacts
//	verified → GoReviewer evidence (contact sheet + motion strip + key
//	frames through the capture bridge)
//
// on an in-memory repository and a temporary object store. The evidence the
// reviewer produced IS the variant's golden set; it is copied to the job's
// output directory and reported with its sha256, so a visual verdict can be
// bound to the exact pixels.
//
// It lives under cmd/ — not next to the adapters — on purpose: it builds the
// capture runtime itself (videorender.NewWiring), and the architecture gate
// forbids adapters/ from importing the render package (composition happens in
// cmd/app only).
//
// Capture needs the capx build and a Chrome binary:
//
//	go run -tags capx ./cmd/app/nativematrix
//
// with CAPX_CHROME_PATH set. Without either, the compile still runs and the
// result reports golden status "unavailable" with the reason — the matrix
// script decides whether that is acceptable for a given run.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/jackc/pgx/v5"

	videoreview "myproduct/internal/video/adapters/review"
	videotovideo "myproduct/internal/video/adapters/tovideo"
	videoapp "myproduct/internal/video/app"
	videorender "myproduct/internal/video/render"
)

// Job is one matrix cell (the script's JSON line).
type Job struct {
	DefinitionRef string `json:"definitionRef"`
	SourceFile    string `json:"sourceFile"`
	StyleName     string `json:"styleName"` // native theme key (ink|midnight|…)
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	FPS           int    `json:"fps"`
	Golden        bool   `json:"golden"`
	OutDir        string `json:"outDir"`
}

// Evidence is one evidence image copied to the output directory.
type Evidence struct {
	Name   string `json:"name"`
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// Result is one matrix cell's outcome.
type Result struct {
	OK                bool   `json:"ok"`
	Code              string `json:"code,omitempty"`
	Message           string `json:"message,omitempty"`
	SourceHash        string `json:"sourceHash,omitempty"`
	VariantHash       string `json:"variantHash,omitempty"`
	BundleHash        string `json:"bundleHash,omitempty"`
	BundleBytesSHA256 string `json:"bundleBytesSha256,omitempty"`
	CompileMs         int64  `json:"compileMs,omitempty"`
	// EvidenceMs is the time the reviewer spent photographing this cell
	// (contact sheet + motion strip + key frames through Chrome). It is the
	// PREVIEW-EVIDENCE cost the performance report separates from the compile
	// and from a full MP4 render (delivery audit r3, T3-11).
	EvidenceMs int64                  `json:"evidenceMs,omitempty"`
	Review     *videoapp.ReviewReport `json:"review,omitempty"`
	Snapshot   json.RawMessage        `json:"snapshot,omitempty"`
	Sidecar    json.RawMessage        `json:"sidecar,omitempty"`
	Evidence   []Evidence             `json:"evidence"`
	Golden     *Golden                `json:"golden,omitempty"`
	// ProcessMemoryBytes is the Go runtime's total memory obtained from the OS
	// (runtime.MemStats.Sys) — the native worker's footprint for this cell.
	ProcessMemoryBytes int64 `json:"processMemoryBytes,omitempty"`
}

// Golden is the pixel outcome of one cell.
type Golden struct {
	Status  string `json:"status"` // rendered | unavailable | failed | skipped
	Message string `json:"message,omitempty"`
}

func main() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 64<<20)
	// One JSON document per line; written whole so the parent never reads a
	// half result.
	write := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(os.Stdout, string(b))
		return err
	}
	for in.Scan() {
		if strings.TrimSpace(in.Text()) == "" {
			continue
		}
		var job Job
		res := Result{Evidence: []Evidence{}}
		if err := json.Unmarshal(in.Bytes(), &job); err != nil {
			res.Code, res.Message = "JOB_INVALID", err.Error()
		} else {
			res = run(job)
		}
		if err := write(res); err != nil {
			fmt.Fprintln(os.Stderr, "nativematrix: write result:", err)
			os.Exit(1)
		}
	}
}

// capture is the process-wide capture bridge (one Chrome pool per worker
// process; built once, reused by every job).
var (
	captureOnce sync.Once
	capture     videoapp.Snapshotter
	captureErr  error
)

func snapshotter() (videoapp.Snapshotter, error) {
	captureOnce.Do(func() {
		enabled := true
		rt, err := capx.New(capx.Config{
			Enabled:    &enabled,
			ChromePath: os.Getenv("CAPX_CHROME_PATH"),
			FFMpegPath: os.Getenv("CAPX_FFMPEG_PATH"),
		})
		if err != nil {
			captureErr = err
			return
		}
		capture = videorender.NewWiring(videorender.RenderRuntimeOf(rt), true).Snapshot
		if capture == nil {
			captureErr = errors.New("capture bridge unavailable: build the helper with -tags capx")
		}
	})
	return capture, captureErr
}

// timingReviewer measures the EVIDENCE-capture span of the review port
// without changing what the production reviewer does (delivery audit r3,
// T3-11: preview evidence is its own cost class, not folded into compile).
type timingReviewer struct {
	inner videoapp.EvidenceReviewer
	mu    sync.Mutex
	ms    int64
}

func (t *timingReviewer) add(d time.Duration) {
	t.mu.Lock()
	t.ms += d.Milliseconds()
	t.mu.Unlock()
}

func (t *timingReviewer) elapsedMs() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ms
}

func (t *timingReviewer) ReviewComponent(ctx context.Context, ws string, v *videoapp.ComponentVariant) (*videoapp.ReviewReport, error) {
	start := time.Now()
	report, err := t.inner.ReviewComponent(ctx, ws, v)
	t.add(time.Since(start))
	return report, err
}

func (t *timingReviewer) ReviewScene(ctx context.Context, ws, projectID string, ir *videoapp.IR, spec *videoapp.SceneSpec) (*videoapp.ReviewReport, error) {
	start := time.Now()
	report, err := t.inner.ReviewScene(ctx, ws, projectID, ir, spec)
	t.add(time.Since(start))
	return report, err
}

func (t *timingReviewer) ReviewRender(ctx context.Context, ws, renderID, outputKey string, durationSec float64) (*videoapp.ReviewReport, error) {
	start := time.Now()
	report, err := t.inner.ReviewRender(ctx, ws, renderID, outputKey, durationSec)
	t.add(time.Since(start))
	return report, err
}

func run(job Job) Result {
	start := time.Now()
	res := Result{Evidence: []Evidence{}}
	if job.DefinitionRef == "" || job.SourceFile == "" || job.StyleName == "" || job.Width <= 0 || job.Height <= 0 || job.FPS <= 0 {
		return Result{OK: false, Code: "JOB_INVALID", Message: "definitionRef, sourceFile, styleName, width, height and fps are required", Evidence: []Evidence{}}
	}
	inputs, err := os.ReadFile(job.SourceFile)
	if err != nil {
		return Result{OK: false, Code: "SOURCE_UNREADABLE", Message: err.Error(), Evidence: []Evidence{}}
	}
	// The native source file IS the inputs document (component-library
	// native/*.json); the library's own source.json fixtures carry this
	// context, so the matrix compiles under the same identity inputs.
	source := videoapp.ComponentSource{
		WorkspaceID:   "library",
		DefinitionRef: job.DefinitionRef,
		Kind:          videoapp.ComponentNative,
		Inputs:        inputs,
		Context: videoapp.SourceContext{
			AlgorithmSetVersion: "studio-default@4",
			Seed:                42,
			Assets:              json.RawMessage(`{}`),
			Measurements:        json.RawMessage(`{}`),
		},
	}
	style := videoapp.StyleProfile{Name: job.StyleName, Version: "1"}
	viewport := videoapp.Viewport{Width: float64(job.Width), Height: float64(job.Height)}

	tmp, err := os.MkdirTemp("", "nativematrix-*")
	if err != nil {
		return Result{OK: false, Code: "TMPDIR", Message: err.Error(), Evidence: []Evidence{}}
	}
	defer os.RemoveAll(tmp)
	store, err := storagex.NewLocal(filepath.Join(tmp, "store"))
	if err != nil {
		return Result{OK: false, Code: "STORE", Message: err.Error(), Evidence: []Evidence{}}
	}
	repo := newMemRepo()
	svc := videoapp.NewComponentService(repo, videotovideo.NewCompiler(store, videotovideo.Config{}), store, memAudit{})
	snap, snapErr := snapshotter()
	var evidenceTiming *timingReviewer
	res.Golden = &Golden{Status: "skipped"}
	if job.Golden {
		if snapErr != nil {
			res.Golden = &Golden{Status: "unavailable", Message: snapErr.Error()}
		} else {
			timed := &timingReviewer{inner: &videoreview.GoReviewer{Snapshots: snap, Store: store}}
			svc = svc.WithReviewer(timed)
			evidenceTiming = timed
		}
	}
	principal := &webx.Principal{UserID: "library-matrix", WorkspaceID: "library", Source: webx.SourceSession}
	variant, cerr := svc.CreateVariant(context.Background(), principal, source, style, viewport, job.FPS)
	res.CompileMs = time.Since(start).Milliseconds()
	if evidenceTiming != nil {
		res.EvidenceMs = evidenceTiming.elapsedMs()
	}
	if cerr != nil {
		code := "NATIVE_COMPILE_FAILED"
		var we *webx.Error
		if errors.As(cerr, &we) && we.Code != "" {
			code = we.Code
		}
		res.OK, res.Code, res.Message = false, code, cerr.Error()
		return res
	}
	res.OK = true
	res.SourceHash, res.VariantHash = variant.SourceHash, variant.VariantHash
	res.BundleHash, res.BundleBytesSHA256 = variant.BundleHash, variant.BundleBytesSHA256
	var report videoapp.ReviewReport
	_ = json.Unmarshal(variant.Review, &report)
	res.Review = &report
	snapshotBytes, _ := storagexRead(store, variant.BundleKey)
	res.Snapshot = snapshotBytes
	sidecarBytes, _ := storagexRead(store, variant.ManifestKey)
	res.Sidecar = sidecarBytes

	if job.Golden && res.Golden.Status == "skipped" {
		images, verr := videoapp.LoadEvidence(context.Background(), store, variant)
		switch {
		case verr != nil:
			status := "failed"
			if errors.Is(verr, videoapp.ErrReviewEvidenceMissing) {
				status = "unavailable"
			}
			res.Golden = &Golden{Status: status, Message: verr.Error()}
		case len(images) == 0:
			res.Golden = &Golden{Status: "unavailable", Message: "the reviewer produced no evidence"}
		default:
			if err := os.MkdirAll(job.OutDir, 0o755); err != nil {
				res.Golden = &Golden{Status: "failed", Message: err.Error()}
				break
			}
			names := make([]string, 0, len(images))
			byName := map[string]videoapp.EvidenceImage{}
			for _, img := range images {
				names = append(names, img.Name)
				byName[img.Name] = img
			}
			sort.Strings(names)
			failed := ""
			for _, name := range names {
				img := byName[name]
				file := filepath.Join(job.OutDir, name+".png")
				if err := os.WriteFile(file, img.PNG, 0o644); err != nil {
					failed = err.Error()
					break
				}
				res.Evidence = append(res.Evidence, Evidence{
					Name: name, File: file, SHA256: img.SHA256, Bytes: len(img.PNG),
					Width: pngWidth(img.PNG), Height: pngHeight(img.PNG),
				})
			}
			if failed != "" {
				res.Golden = &Golden{Status: "failed", Message: failed}
			} else {
				res.Golden = &Golden{Status: "rendered"}
			}
		}
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	res.ProcessMemoryBytes = int64(ms.Sys)
	return res
}

// storagexRead reads one stored object (nil when absent).
func storagexRead(store storagex.Store, key string) ([]byte, error) {
	if key == "" {
		return nil, nil
	}
	rc, _, err := store.Open(context.Background(), key)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// pngWidth / pngHeight read the IHDR of a PNG (the evidence is always PNG).
func pngWidth(png []byte) int {
	if len(png) < 24 {
		return 0
	}
	return int(png[16])<<24 | int(png[17])<<16 | int(png[18])<<8 | int(png[19])
}

func pngHeight(png []byte) int {
	if len(png) < 24 {
		return 0
	}
	return int(png[20])<<24 | int(png[21])<<16 | int(png[22])<<8 | int(png[23])
}

// --- the in-memory repository + audit doubles (matrix-local, no DB) ---------

type memRepo struct {
	mu       sync.Mutex
	sources  map[string]*videoapp.ComponentSource
	variants map[string]*videoapp.ComponentVariant
}

func newMemRepo() *memRepo {
	return &memRepo{sources: map[string]*videoapp.ComponentSource{}, variants: map[string]*videoapp.ComponentVariant{}}
}

func (r *memRepo) PutSource(_ context.Context, s *videoapp.ComponentSource) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	stored := *s
	if stored.ID == "" {
		stored.ID = "src-" + stored.SourceHash[:12]
	}
	r.sources[stored.WorkspaceID+"|"+stored.SourceHash] = &stored
	s.ID = stored.ID
	return nil
}

func (r *memRepo) Source(_ context.Context, ws, hash string) (*videoapp.ComponentSource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.sources[ws+"|"+hash]; ok {
		out := *s
		return &out, nil
	}
	return nil, videoapp.ErrNotFound
}

func (r *memRepo) PutVariant(_ context.Context, v *videoapp.ComponentVariant) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := v.WorkspaceID + "|" + v.VariantHash
	if existing, ok := r.variants[key]; ok {
		v.ID = existing.ID
		return nil
	}
	if v.ID == "" {
		v.ID = "var-" + v.VariantHash[:12]
	}
	stored := *v
	r.variants[key] = &stored
	return nil
}

func (r *memRepo) Variant(_ context.Context, ws, id string) (*videoapp.ComponentVariant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range r.variants {
		if v.WorkspaceID == ws && v.ID == id {
			out := *v
			return &out, nil
		}
	}
	return nil, videoapp.ErrNotFound
}

func (r *memRepo) VariantByHash(_ context.Context, ws, hash string) (*videoapp.ComponentVariant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v, ok := r.variants[ws+"|"+hash]; ok {
		out := *v
		return &out, nil
	}
	return nil, videoapp.ErrNotFound
}

// ReviewAndPublish mirrors the PostgreSQL store's guarded transition.
func (r *memRepo) ReviewAndPublish(_ context.Context, ws, hash string, status string, review json.RawMessage, override string) (*videoapp.ComponentVariant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, ok := r.variants[ws+"|"+hash]
	if !ok {
		return nil, videoapp.ErrNotFound
	}
	switch status {
	case videoapp.VariantStatusDraft:
		if len(review) > 0 && stored.Status == videoapp.VariantStatusDraft {
			stored.Review = append(json.RawMessage(nil), review...)
		}
	case videoapp.VariantStatusPublished, videoapp.VariantStatusRejected:
		if stored.Status == videoapp.VariantStatusDraft {
			if status == videoapp.VariantStatusPublished {
				if err := videoapp.ReviewAllowsPublish(review); err != nil {
					return nil, err
				}
			}
			stored.Status = status
			stored.Review = append(json.RawMessage(nil), review...)
			stored.ReviewOverrideReason = override
		} else if stored.Status != status {
			return nil, fmt.Errorf("variant %s is %s, cannot apply %s", hash, stored.Status, status)
		}
	default:
		return nil, fmt.Errorf("unknown status %q", status)
	}
	out := *stored
	return &out, nil
}

type memAudit struct{}

func (memAudit) Record(context.Context, *string, string, string, string, string, map[string]any) {}
func (memAudit) RecordTx(context.Context, pgx.Tx, *string, string, string, string, string, map[string]any) error {
	return nil
}
