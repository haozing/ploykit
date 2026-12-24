//go:build capx

// snapshot.go implements the Snapshotter bridge (video_snapshot_frame MCP
// tool, agent 的视觉反馈回路) over the capx Runtime. It is one of the
// capx-tagged files (render_pipeline.go, snapshot.go, probe.go,
// ../../capx_runtime.go) that import platform/capx — keeping the default build
// free of the chromedp dependency tree.
//
// 单帧渲染语义：capx 的 seek 是任意跳转（tl.pause(t, false) + 双 rAF flush，
// D-01 修复后回调在 seek 中也触发），帧 i 的画面只取决于 (doc, spec, i)。
// 复用 Renderer.RenderFrames(DurationFrames: frame+1) 逐帧推进到目标帧、
// onFrame 命中目标帧时捕获后以哨兵错误中止——seek 直跳与逐帧到目标帧的截帧
// 语义完全一致，且走与整片渲染相同的代码路径（投影/D-01 语义单一来源）；
// 哨兵中止保证不产生后续帧开销（本路径无编码器，逐帧推进只是 DOM seek），
// 300 帧（10s@30fps）内秒级完成。
package render

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/haozing/ploykit/platform/capx"

	videoapp "myproduct/internal/video/app"
)

// errSnapshotCaptured is the sentinel onFrame error for the walk fallback: it
// stops RenderFrames right after the last target frame is captured (the PNG
// bytes are already in hand). capx wraps onFrame errors with
// fmt.Errorf("...: %w"), so errors.Is unwraps back to this sentinel
// deterministically.
var errSnapshotCaptured = errors.New("snapshot: target frame captured (intentional abort)")

// snapshotCache is the LRU + TTL cache keyed by the projected document's
// content digest plus geometry (see snapshotCacheKey). 命中即 cached:true——
// agent 反复看同一帧零成本。容量 32 张、TTL 5 分钟：任何输入变化都会改变
// 摘要，旧条目永远命不中（靠 TTL 兜底回收），所以不需要主动失效。
type snapshotCache struct {
	mu      sync.Mutex
	maxEnt  int
	ttl     time.Duration
	tick    uint64 // 单调序号：Windows time.Now() 粒度粗，LRU 用计数器不用时钟
	entries map[string]snapshotCacheEntry
}

type snapshotCacheEntry struct {
	res      *SnapshotResult
	cachedAt time.Time
	lastTick uint64
}

func newSnapshotCache() *snapshotCache {
	return &snapshotCache{maxEnt: 32, ttl: 5 * time.Minute, entries: map[string]snapshotCacheEntry{}}
}

// snapshotCacheKey identifies a capture by the bytes that produced it.
//
// The identity component is a digest of the projected HTML — the document IS
// the frame, so two entries can only collide when their documents are
// byte-identical. This is deliberate defence in depth: the previous key used
// the caller-supplied project version (every project starts at 1), so one
// tenant's frame was served to another under the process-wide cache
// (delivery audit P0). Scope and FPS are folded in as well: scope catches
// caller bugs in logs/tests, FPS matters because frame N is at t=N/fps.
// Scale is part of the identity too: the same frame at 0.5× is a different
// bitmap (freefilm P0-6).
func snapshotCacheKey(doc SnapshotDoc, spec SnapshotSpec) string {
	sum := sha256.Sum256(doc.HTML)
	// Scale 0 means 1:1 (SnapshotSpec doc), so 0 and 1 are the same bitmap
	// geometry and must share one cache key (the batch writer used to drop
	// Scale entirely and write a separate "x0" entry that no Scale=1 reader
	// ever hit).
	scale := spec.Scale
	if scale == 0 {
		scale = 1
	}
	return doc.CacheScope + "|" + doc.TimelineID + "|" +
		hexDigest(sum[:16]) + "|" +
		strconv.Itoa(spec.Frame) + "|" + strconv.Itoa(spec.Width) + "x" + strconv.Itoa(spec.Height) +
		"|fps" + strconv.Itoa(spec.FPS) + "|x" + strconv.FormatFloat(scale, 'g', -1, 64)
}

// hexDigest renders b as lowercase hex without pulling in encoding/hex (the
// tag-free surface of this package keeps a deliberately thin import set).
func hexDigest(b []byte) string {
	const hexdigits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, hexdigits[c>>4], hexdigits[c&0x0f])
	}
	return string(out)
}

// get returns the cached capture or nil (miss/expired).
func (c *snapshotCache) get(k string) *SnapshotResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	if !ok {
		return nil
	}
	if time.Since(e.cachedAt) > c.ttl {
		delete(c.entries, k)
		return nil
	}
	c.tick++
	e.lastTick = c.tick
	c.entries[k] = e
	return e.res
}

// put stores one capture, evicting the least-recently-used entry beyond the
// capacity bound.
func (c *snapshotCache) put(k string, res *SnapshotResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tick++
	c.entries[k] = snapshotCacheEntry{res: res, cachedAt: time.Now(), lastTick: c.tick}
	if len(c.entries) <= c.maxEnt {
		return
	}
	// O(n) LRU victim scan — n ≤ 33, cheaper than a heap. lastTick 单调且
	// 无并列（每次 get/put 都递增），victim 完全确定。
	victim := ""
	var oldest uint64
	first := true
	for key, e := range c.entries {
		if first || e.lastTick < oldest {
			victim, oldest, first = key, e.lastTick, false
		}
	}
	delete(c.entries, victim)
}

// capxSnapshotter captures the requested frames via Runtime.Renderer(),
// seeking DIRECTLY to each target (freefilm P1-8/P0-7).
//
// It used to walk 0..N with RenderFrames — ~250 ms per frame of pure waste
// (the walk's earlier frames are never looked at), so a late-frame snapshot
// took half a minute and a runaway preview could hold the pool instance for
// many minutes after its client had gone. Seek-determinism is by
// construction (see the package comment) and is pinned by capx's
// TestSeekFrames_MatchesSequentialWalk; the RenderFrames walk remains as the
// fallback for renderers that do not implement FrameSeeker.
type capxSnapshotter struct {
	rt RenderRuntime
}

// pngDimensions reads the IHDR chunk — the honest pixel size of the captured
// bitmap. With Scale != 1 the output dims are Chrome's rounding of
// viewport×dsf, which the caller should not have to re-derive.
func pngDimensions(png []byte) (int, int, error) {
	// PNG signature (8) + length (4) + "IHDR" (4) then big-endian w/h.
	if len(png) < 24 || !bytes.HasPrefix(png, []byte("\x89PNG\r\n\x1a\n")) {
		return 0, 0, errors.New("snapshot: not a PNG")
	}
	if string(png[12:16]) != "IHDR" {
		return 0, 0, errors.New("snapshot: PNG without IHDR first chunk")
	}
	w := int(png[16])<<24 | int(png[17])<<16 | int(png[18])<<8 | int(png[19])
	h := int(png[20])<<24 | int(png[21])<<16 | int(png[22])<<8 | int(png[23])
	return w, h, nil
}

// captureSpec is the capx.FrameSpec for a snapshot: canvas-sized viewport,
// requested scale, no duration constraint beyond "must cover the targets".
func captureSpec(spec SnapshotSpec, lastFrame int) capx.FrameSpec {
	return capx.FrameSpec{
		Width: spec.Width, Height: spec.Height, Scale: spec.Scale,
		FPS: spec.FPS, DurationFrames: spec.DurationFrames,
	}
}

// captureFrames seeks straight to the listed frames (or walks to them when
// the renderer has no FrameSeeker), collecting PNGs in order.
func captureFrames(ctx context.Context, s capxSnapshotter, doc SnapshotDoc, spec SnapshotSpec, frames []int) (map[int]capx.Frame, error) {
	renderer, err := s.rt.Renderer()
	if err != nil {
		return nil, err
	}
	spec2 := captureSpec(spec, frames[len(frames)-1])
	got := map[int]capx.Frame{}
	if seeker, ok := renderer.(capx.FrameSeeker); ok {
		err := seeker.SeekFrames(ctx, capx.Doc{HTML: string(doc.HTML), TimelineID: doc.TimelineID}, spec2, frames,
			func(_ context.Context, f capx.Frame) error {
				got[f.Index] = f
				return nil
			})
		if err != nil {
			return nil, err
		}
		return got, nil
	}
	// Fallback: the old walk-0..last (byte-identical semantics, just slower).
	want := map[int]bool{}
	for _, f := range frames {
		want[f] = true
	}
	last := frames[len(frames)-1]
	renderErr := renderer.RenderFrames(ctx,
		capx.Doc{HTML: string(doc.HTML), TimelineID: doc.TimelineID},
		capx.FrameSpec{
			Width: spec.Width, Height: spec.Height, Scale: spec.Scale, FPS: spec.FPS,
			DurationFrames: last + 1,
		},
		func(_ context.Context, f capx.Frame) error {
			if want[f.Index] {
				got[f.Index] = f
			}
			if f.Index == last {
				return errSnapshotCaptured
			}
			return nil
		})
	if renderErr != nil && !errors.Is(renderErr, errSnapshotCaptured) {
		return nil, renderErr
	}
	return got, nil
}

func (s capxSnapshotter) Snapshot(ctx context.Context, doc SnapshotDoc, spec SnapshotSpec) (*SnapshotResult, error) {
	cr := rtOf(s.rt)
	if cr == nil || !cr.Available() {
		return nil, ErrSnapshotNotConfigured
	}
	got, err := captureFrames(ctx, s, doc, spec, []int{spec.Frame})
	if err != nil {
		return nil, err
	}
	f, ok := got[spec.Frame]
	if !ok {
		// Should not happen (the seek/walk contract guarantees the target),
		// but fail closed rather than hand back a zero PNG.
		return nil, errors.New("video snapshot: capture loop produced no frame")
	}
	w, h, derr := pngDimensions(f.PNG)
	if derr != nil {
		return nil, derr
	}
	return &SnapshotResult{
		PNG:            f.PNG,
		Width:          w,
		Height:         h,
		Frame:          f.Index,
		DurationFrames: spec.DurationFrames,
	}, nil
}

// SnapshotMulti captures every frame in frames from ONE projection session
// (video_preview_frames)：文档投影与浏览器起页只付一次，逐帧直跳 seek 是
// 唯一的逐帧成本——这正是多帧批量眼相对 N 次单帧调用的全部收益。帧序
// （frame N 的像素只取决于 (doc, spec, N)）与单帧路径 byte-identical，走
// 同一条投影/D-01 语义单一来源。
func (s capxSnapshotter) SnapshotMulti(ctx context.Context, doc SnapshotDoc, base SnapshotSpec, frames []int) ([]SnapshotResult, error) {
	cr := rtOf(s.rt)
	if cr == nil || !cr.Available() {
		return nil, ErrSnapshotNotConfigured
	}
	if len(frames) == 0 {
		return []SnapshotResult{}, nil
	}
	// Dedupe + sort the capture targets: the walk visits each frame once,
	// then results are returned in the caller's order (including duplicates)
	// to honor the SnapshotMulti contract.
	seen := make(map[int]bool, len(frames))
	targets := make([]int, 0, len(frames))
	for _, f := range frames {
		if seen[f] {
			continue
		}
		seen[f] = true
		targets = append(targets, f)
	}
	sortInts(targets)
	got, err := captureFrames(ctx, s, doc, base, targets)
	if err != nil {
		return nil, err
	}
	byFrame := make(map[int]SnapshotResult, len(targets))
	for _, f := range targets {
		fc, ok := got[f]
		if !ok {
			// Should not happen (every target is covered), but fail closed
			// rather than hand back a zero PNG.
			return nil, errors.New("video snapshot: multi capture missing frame " + strconv.Itoa(f))
		}
		w, h, derr := pngDimensions(fc.PNG)
		if derr != nil {
			return nil, derr
		}
		byFrame[f] = SnapshotResult{
			PNG:            fc.PNG,
			Width:          w,
			Height:         h,
			Frame:          fc.Index,
			DurationFrames: base.DurationFrames,
		}
	}
	out := make([]SnapshotResult, 0, len(frames))
	for _, f := range frames {
		res, ok := byFrame[f]
		if !ok {
			return nil, errors.New("video snapshot: multi capture missing frame " + strconv.Itoa(f))
		}
		out = append(out, res)
	}
	return out, nil
}

// sortInts is sort.Ints minus the import (this file keeps its dependency
// surface minimal).
func sortInts(a []int) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// cachedSnapshotter wraps any Snapshotter with the content-keyed cache.
type cachedSnapshotter struct {
	inner Snapshotter
	cache *snapshotCache
}

func (c cachedSnapshotter) Snapshot(ctx context.Context, doc SnapshotDoc, spec SnapshotSpec) (*SnapshotResult, error) {
	if doc.CacheScope == "" {
		return c.inner.Snapshot(ctx, doc, spec)
	}
	k := snapshotCacheKey(doc, spec)
	if hit := c.cache.get(k); hit != nil {
		cached := *hit
		cached.Cached = true
		return &cached, nil
	}
	res, err := c.inner.Snapshot(ctx, doc, spec)
	if err != nil {
		return nil, err
	}
	c.cache.put(k, res)
	return res, nil
}

// SnapshotMulti applies the per-frame cache to the batch path: hits skip the
// projection walk entirely (all-hit = zero browser work), a miss batch goes
// through the inner bridge once and every captured frame lands in the cache
// (a later single-frame call on the same document then hits). The inner
// snapshotter is typed as the minimal Snapshotter interface, so a non-multi
// inner falls back to the per-frame loop (semantics identical, used only by
// test doubles).
func (c cachedSnapshotter) SnapshotMulti(ctx context.Context, doc SnapshotDoc, base SnapshotSpec, frames []int) ([]SnapshotResult, error) {
	inner, hasMulti := any(c.inner).(SnapshotMulti)
	if !hasMulti {
		inner = MultiFor(c.inner)
	}
	if doc.CacheScope == "" {
		return inner.SnapshotMulti(ctx, doc, base, frames)
	}
	out := make([]SnapshotResult, 0, len(frames))
	// misses maps each frame to EVERY output position that needs it, so a
	// duplicate requested frame fills all its slots (the old single-index map
	// left earlier duplicates with an empty PNG but no error).
	misses := map[int][]int{}
	for _, f := range frames {
		spec := base
		spec.Frame = f
		if hit := c.cache.get(snapshotCacheKey(doc, spec)); hit != nil {
			cached := *hit
			cached.Cached = true
			out = append(out, cached)
			continue
		}
		misses[f] = append(misses[f], len(out))
		out = append(out, SnapshotResult{Frame: f})
	}
	if len(misses) == 0 {
		return out, nil
	}
	missFrames := make([]int, 0, len(misses))
	for f := range misses {
		missFrames = append(missFrames, f)
	}
	sortInts(missFrames)
	fresh, err := inner.SnapshotMulti(ctx, doc, base, missFrames)
	if err != nil {
		return nil, err
	}
	freshByFrame := make(map[int]SnapshotResult, len(fresh))
	for _, res := range fresh {
		freshByFrame[res.Frame] = res
		spec := base
		spec.Frame = res.Frame
		c.cache.put(snapshotCacheKey(doc, spec), &res)
	}
	for f, positions := range misses {
		res, ok := freshByFrame[f]
		if !ok {
			return nil, errors.New("video snapshot: multi capture missing frame " + strconv.Itoa(f))
		}
		for _, pos := range positions {
			out[pos] = res
		}
	}
	return out, nil
}

// NewCapxSnapshotter builds the runtime-backed cached snapshot bridge over
// an injected runtime (capx build; Task 17: instance injection — the
// composition root hands the value straight to the MCP Deps, no global
// slot). Returns the app.Snapshotter contract so the adapter never imports
// this package.
func NewCapxSnapshotter(rt RenderRuntime) videoapp.Snapshotter {
	return cachedSnapshotter{inner: capxSnapshotter{rt: rtOf(rt)}, cache: newSnapshotCache()}
}

// rtOf narrows the RenderRuntime interface back to *capx.Runtime (the only
// production implementation; a foreign implementation yields nil and the
// bridge degrades to ErrSnapshotNotConfigured like an inert runtime).
func rtOf(rt RenderRuntime) *capx.Runtime {
	if cr, ok := rt.(*capx.Runtime); ok {
		return cr
	}
	return nil
}

// runtimeFrameExtractor is the 成品抽帧 half of the bridge (video_render_
// frames): capx.ExtractFrameAt pipes one lossless PNG from the encoded MP4
// straight into memory — the encoded truth the IR snapshots cannot show
// (burned/soft subtitles, muxing, compression artifacts). Constructed via
// NewRuntimeFrameExtractor (render_pipeline.go) over the same injected
// runtime the pipeline uses.
type runtimeFrameExtractor struct{ rt RenderRuntime }

// available reports whether the injected runtime is the real capx one and
// its probes came back healthy.
func (e runtimeFrameExtractor) available() bool {
	cr, ok := e.rt.(*capx.Runtime)
	return ok && cr != nil && cr.Available()
}

func (e runtimeFrameExtractor) ExtractFrame(ctx context.Context, videoPath string, sec float64) ([]byte, error) {
	if !e.available() {
		return nil, ErrFrameExtractNotConfigured
	}
	var buf bytes.Buffer
	if err := e.rt.ExtractFrameAt(ctx, videoPath, sec, &buf); err != nil {
		return nil, err
	}
	if buf.Len() == 0 {
		// ffmpeg produced zero frames at this seek point (sec past the end
		// of the stream): report it rather than hand back an empty image.
		return nil, errors.New("video render frames: no frame at that time (past the end of the output?)")
	}
	return buf.Bytes(), nil
}
