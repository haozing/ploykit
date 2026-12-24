package renderx

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/haozing/ploykit/platform/storagex"

	"golang.org/x/sync/singleflight"
)

const (
	DefaultMemPages = 1024
	DefaultTTL      = time.Hour

	// refreshRetryAfter is how long a failed background rebuild waits before
	// the next attempt, so a page whose render keeps failing is not retried on
	// every request that finds its stale copy.
	refreshRetryAfter = time.Minute

	// DefaultRefreshTimeout bounds one background rebuild: a queued engine
	// slot plus the render itself.
	DefaultRefreshTimeout = 30 * time.Second

	// DefaultLoadTimeout bounds one foreground load when CacheConfig.LoadTimeout
	// is unset: the singleflight leader's Loader queries plus the render, run
	// on a detached-but-bounded context (see GetOrLoadHit).
	DefaultLoadTimeout = 30 * time.Second

	// diskSweepCheckEvery is the number of disk writes between two checks of
	// whether the disk layer is due for a sweep.
	diskSweepCheckEvery = 128

	// notBeforeMemory caps the failed-refresh backoff map; expired entries are
	// pruned whenever the map is written and the oldest deadlines are dropped
	// above this cap.
	notBeforeMemory = 4096
)

type CacheEntry struct {
	HTML        []byte    `json:"html"`
	PropsSHA256 string    `json:"props_sha256"`
	BuiltAt     time.Time `json:"built_at"`
	BuildID     string    `json:"build_id"`
}

type CacheConfig struct {
	BuildID  string
	MemPages int
	TTL      time.Duration
	// MaxStale turns on stale-while-revalidate: a request that finds the entry
	// expired but no older than TTL + MaxStale is answered with that copy at
	// once while exactly one background rebuild refreshes it, so no visitor
	// after the first pays for a cold render. It is opt-in because it changes
	// what may be served: a page that disappeared keeps answering for the
	// first request after expiry, until the rebuild finds it gone and evicts
	// it. An entry older than TTL + MaxStale is ignored and the request
	// renders on the spot, as without this option. 0 keeps the original
	// behavior (an expired entry is a miss).
	MaxStale time.Duration
	// RefreshTimeout bounds one background rebuild. 0 keeps
	// DefaultRefreshTimeout.
	RefreshTimeout time.Duration
	// LoadTimeout bounds one foreground (on-the-spot) load — the Loader
	// queries and render executed by the singleflight leader. The leader runs
	// detached from the caller's cancellation so one client disconnect does
	// not abort a render that concurrent waiters share, but the request
	// deadline must not disappear altogether: without a ceiling a slow
	// Loader holds its DB connection and render goroutine forever. 0 keeps
	// DefaultLoadTimeout.
	LoadTimeout time.Duration
	// DiskMaxAge is how long a disk entry survives without being rewritten
	// before the sweep deletes it. An entry is only ever read while it is
	// fresh or stale-serveable, so anything older is garbage a crawler left
	// behind; without the sweep the directory only shrinks on a rebuild
	// (17k entries / 1.5 GB after one day of crawling on a 2-core host).
	// 0 keeps TTL + MaxStale; a negative value turns the sweep off.
	DiskMaxAge time.Duration
	// DiskSweepInterval is the minimum time between two sweeps, which walk
	// the cache directory. 0 keeps five minutes.
	DiskSweepInterval time.Duration
	// Warn receives asynchronous failures that never fail a request: disk-layer
	// write failures (the entry is then memory-only) and background rebuild
	// failures (the stale copy keeps serving). nil discards them.
	Warn func(error)
	Disk *storagex.LocalBackend
}

type LayeredCache struct {
	buildID        string
	ttl            time.Duration
	maxStale       time.Duration
	refreshTimeout time.Duration
	loadTimeout    time.Duration
	diskMaxAge     time.Duration
	diskSweep      time.Duration
	mem            *memCache
	disk           *storagex.LocalBackend
	// diskMu guards the disk pointer swap in PurgeForeign against concurrent
	// request goroutines using the backend (a tear on the interface value or a
	// RemoveAll racing a Put is otherwise a data race and loses entries).
	diskMu sync.RWMutex
	// root is the disk directory, fixed at construction: PurgeForeign swaps
	// the backend but never the directory, and the sweep reads it off the
	// request path.
	root string
	sf   singleflight.Group

	mu         sync.Mutex
	purgeHooks []func()
	refreshing map[string]struct{}  // paths with a background rebuild in flight
	notBefore  map[string]time.Time // paths whose last rebuild failed: no retry before this instant
	deletedSeq map[string]uint64    // invalidation sequence number of the latest Delete per path
	invalidSeq atomic.Uint64        // monotonic counter behind deletedSeq
	warn       func(error)

	puts      atomic.Int64
	lastSweep atomic.Int64 // UnixNano of the last sweep start
	sweeping  atomic.Bool
}

func NewLayeredCache(cfg CacheConfig) (*LayeredCache, error) {
	if cfg.BuildID == "" {
		return nil, errors.New("renderx: CacheConfig.BuildID 不能为空（buildId 版本化是缓存正确性的前提）")
	}
	pages := cfg.MemPages
	if pages <= 0 {
		pages = DefaultMemPages
	}
	ttl := cfg.TTL
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	maxStale := max(cfg.MaxStale, 0)
	refreshTimeout := cfg.RefreshTimeout
	if refreshTimeout <= 0 {
		refreshTimeout = DefaultRefreshTimeout
	}
	loadTimeout := cfg.LoadTimeout
	if loadTimeout <= 0 {
		loadTimeout = DefaultLoadTimeout
	}
	// A disk entry is readable while fresh or stale-serveable and nothing
	// rewrites an entry nobody requests, so that span is also its useful life.
	diskMaxAge := cfg.DiskMaxAge
	if diskMaxAge == 0 {
		diskMaxAge = ttl + max(maxStale, 0)
	}
	diskSweep := cfg.DiskSweepInterval
	if diskSweep <= 0 {
		diskSweep = 5 * time.Minute
	}
	root := ""
	if cfg.Disk != nil {
		root = cfg.Disk.Root
	}
	return &LayeredCache{
		buildID:        cfg.BuildID,
		ttl:            ttl,
		maxStale:       maxStale,
		refreshTimeout: refreshTimeout,
		loadTimeout:    loadTimeout,
		diskMaxAge:     diskMaxAge,
		diskSweep:      diskSweep,
		mem:            newMemCache(pages),
		disk:           cfg.Disk,
		root:           root,
		refreshing:     map[string]struct{}{},
		notBefore:      map[string]time.Time{},
		deletedSeq:     map[string]uint64{},
		warn:           cfg.Warn,
	}, nil
}

const buildMarker = "_build.marker"

// diskEntrySuffix marks cache-entry files on disk. Logical keys and directory
// namespaces collide in a flat filesystem: key "blog" (for /blog) and keys
// "blog/x" (for /blog/:slug, stored under directory "blog/") cannot coexist —
// whichever shape claims the name first silently breaks the other (Put fails
// → memory-only entry) and turns its Delete into "directory not empty"
// (field report: every /blog invalidation WARNed while articles were cached).
// Valid path segments never contain a dot, so a dotted suffix keeps entry
// files and segment-derived directories in disjoint namespaces. Unsuffixed
// files (pre-fix layout) are invisible to reads and listings and get wiped by
// the next PurgeForeign (boot with a new buildID).
const diskEntrySuffix = ".entry"

func diskKey(key string) string { return key + diskEntrySuffix }

// rootCacheKey is the logical cache key for "/". It carries "~", a character
// validCacheSegment rejects, so no real path's path[1:] can ever collide with
// it (the old "index.html" key collided with /index.html and made the two
// URLs alias one memory slot and one disk file).
const rootCacheKey = "~root"

// maxCacheKeyLen keeps diskKey(key)+".meta.json" inside storagex.ValidKey's
// 512-byte ceiling (LocalBackend validates the sidecar path too).
const maxCacheKeyLen = 512 - len(diskEntrySuffix) - len(".meta.json")

var cacheReservedNames = func() map[string]bool {
	m := map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true}
	for i := 1; i <= 9; i++ {
		m[fmt.Sprintf("COM%d", i)] = true
		m[fmt.Sprintf("LPT%d", i)] = true
	}
	return m
}()

// validCacheSegment reports whether one normalized path segment can be used
// verbatim in a cache key. It allows Unicode (static routes like /关于 are
// legal), rejects traversal and filesystem/URL-dangerous characters, and
// mirrors storagex.ValidKey's Windows-reserved/trailing-dot rules so a key
// accepted here never fails every disk Put/Delete later.
func validCacheSegment(seg string) bool {
	if seg == "" || seg == "." || seg == ".." {
		return false
	}
	if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
		return false
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if c <= 0x20 || c == 0x7f {
			return false
		}
		switch c {
		case '?', '#', '\\', ':', '%', '~':
			return false
		}
	}
	base := seg
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	return !cacheReservedNames[strings.ToUpper(base)]
}

// cacheKey maps a canonical path to its cache key: the path with the leading
// slash dropped ("/" → rootCacheKey). The query string is deliberately NOT
// part of the key — /blog?page=2 serves /blog's entry. Static pages are
// path-driven by design (route matching ignores the query too): pagination
// and filters must be path segments (/blog/page/:n), never query params.
// Segments must be filesystem-safe (see validCacheSegment); the key length is
// bounded so the disk backend accepts it.
func cacheKey(path string) (string, error) {
	if path == "/" {
		return rootCacheKey, nil
	}
	if !strings.HasPrefix(path, "/") || strings.HasSuffix(path, "/") || strings.Contains(path, "//") {
		return "", fmt.Errorf("%w: %q 不是规范化路径", ErrInvalidCacheKey, path)
	}
	for _, seg := range strings.Split(path[1:], "/") {
		if !validCacheSegment(seg) {
			return "", fmt.Errorf("%w: 路径段 %q 越出缓存键白名单", ErrInvalidCacheKey, seg)
		}
	}
	key := path[1:]
	if len(key) > maxCacheKeyLen {
		return "", fmt.Errorf("%w: 缓存键长度 %d 超过上限 %d", ErrInvalidCacheKey, len(key), maxCacheKeyLen)
	}
	return key, nil
}

func (c *LayeredCache) Get(ctx context.Context, path string) (CacheEntry, bool) {
	key, err := cacheKey(path)
	if err != nil {
		return CacheEntry{}, false
	}
	if ent, ok := c.mem.get(key); ok {
		if !c.expired(ent) {
			return ent, true
		}
	}
	c.diskMu.RLock()
	defer c.diskMu.RUnlock()
	if c.disk == nil {
		return CacheEntry{}, false
	}
	p := c.diskEntryPathUnlocked(key)
	f, err := os.Open(p)
	if err != nil {
		return CacheEntry{}, false
	}
	defer f.Close()
	var ent CacheEntry
	if err := json.NewDecoder(f).Decode(&ent); err != nil {
		// Corrupt entry: drop both the file and any legacy sidecar so the next
		// request renders fresh instead of failing on the same bytes forever.
		_ = f.Close()
		removeDiskEntryFiles(p)
		return CacheEntry{}, false
	}
	if ent.BuildID != c.buildID || c.expired(ent) {
		return CacheEntry{}, false
	}
	c.mem.put(key, ent)
	return ent, true
}

func (c *LayeredCache) Put(ctx context.Context, path string, ent CacheEntry) error {
	key, err := cacheKey(path)
	if err != nil {
		return err
	}
	if ent.BuildID == "" {
		ent.BuildID = c.buildID
	}
	if ent.BuildID != c.buildID {
		return fmt.Errorf("%w: 条目 %s=%q，当前 %q", ErrBuildIDMismatch, path, ent.BuildID, c.buildID)
	}
	if ent.BuiltAt.IsZero() {
		ent.BuiltAt = time.Now()
	}
	c.mem.put(key, ent)
	body, err := json.Marshal(ent)
	if err != nil {
		return err
	}
	c.diskMu.RLock()
	disk := c.disk
	if disk == nil {
		c.diskMu.RUnlock()
		return nil
	}
	err = writeDiskEntry(c.diskEntryPathUnlocked(key), body)
	c.diskMu.RUnlock()
	if err == nil {
		c.maybeSweepDisk()
	}
	return err
}

// diskEntryPathUnlocked returns the on-disk path for one logical cache key.
// Callers hold diskMu and have already verified the disk layer exists. Keys
// passed here went through cacheKey, so every segment is filesystem-safe.
func (c *LayeredCache) diskEntryPathUnlocked(key string) string {
	return filepath.Join(c.disk.Root, filepath.FromSlash(diskKey(key)))
}

// writeDiskEntry writes one cache entry as a single file: temp sibling in the
// target directory then rename, so a concurrent reader sees the old complete
// entry or the new complete entry, never a half-written JSON body. The cache
// stores plain JSON bytes and does not use storagex's object sidecars, which
// doubled the file count and made a concurrent Open between the two writes
// log a spurious "written outside Put" warning.
func writeDiskEntry(p string, data []byte) error {
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// removeDiskEntryFiles removes the entry file and any legacy storagex sidecar
// left by older versions. Missing files are fine (concurrent delete/evict).
func removeDiskEntryFiles(p string) error {
	var errs []error
	for _, f := range []string{p, p + ".meta.json"} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (c *LayeredCache) GetOrLoad(ctx context.Context, path string, load func(context.Context) (CacheEntry, error)) (CacheEntry, error) {
	ent, _, err := c.GetOrLoadHit(ctx, path, load)
	return ent, err
}

// cacheLoadResult pairs the served entry with where it came from, so the
// singleflight leader and all its waiters report one consistent hit value.
type cacheLoadResult struct {
	ent CacheEntry
	hit bool
}

// GetOrLoadHit is GetOrLoad plus a hit report: hit=true when an existing cache
// entry was served — a fresh one (memory or disk), the singleflight replay
// path where a concurrent Put landed after this request's first check and the
// load never ran, or an expired copy handed out by stale-while-revalidate
// (tell them apart with Fresh). hit=false when the request was answered
// through the load path (this request's own load, or a coincident one it
// joined as a singleflight waiter). The X-Renderx-Tier response header is
// built on it.
func (c *LayeredCache) GetOrLoadHit(ctx context.Context, path string, load func(context.Context) (CacheEntry, error)) (CacheEntry, bool, error) {
	if _, err := cacheKey(path); err != nil {
		return CacheEntry{}, false, err
	}
	if ent, ok := c.Get(ctx, path); ok {
		return ent, true, nil
	}
	// Stale-while-revalidate: an expired copy within MaxStale answers at once
	// while exactly one background rebuild refreshes it.
	if c.maxStale > 0 {
		if ent, ok := c.GetStale(ctx, path); ok && time.Since(ent.BuiltAt) <= c.ttl+c.maxStale {
			c.refreshInBackground(path, load)
			return ent, true, nil
		}
	}
	// DoChan instead of Do: each waiter observes its own ctx, so a timed-out
	// request stops waiting on a slow shared render. The leader's load runs
	// detached from its caller (a disconnect must not cascade to waiters or
	// drop a result that is about to be cached) but bounded by LoadTimeout
	// so a wedged Loader cannot run without limit.
	ch := c.sf.DoChan(path, func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.loadTimeout)
		defer cancel()
		return c.loadOrReplay(loadCtx, path, load)
	})
	select {
	case r := <-ch:
		if r.Err != nil {
			return CacheEntry{}, false, r.Err
		}
		res := r.Val.(cacheLoadResult)
		return res.ent, res.hit, nil
	case <-ctx.Done():
		return CacheEntry{}, false, ctx.Err()
	}
}

// Fresh reports whether an entry returned with hit=true is still within the
// TTL; false means it was an expired copy served while a background rebuild
// runs.
func (c *LayeredCache) Fresh(ent CacheEntry) bool {
	return !c.expired(ent)
}

// loadOrReplay is the singleflight closure body: re-check the cache first (a
// concurrent writer may have filled it since the caller's outer check — the
// re-check finds it, the load is skipped, hit=true), otherwise run the load
// and write the result through (hit=false). A failed disk write only costs the
// disk copy; it is reported, never returned.
func (c *LayeredCache) loadOrReplay(ctx context.Context, path string, load func(context.Context) (CacheEntry, error)) (cacheLoadResult, error) {
	if ent, ok := c.Get(ctx, path); ok {
		return cacheLoadResult{ent: ent, hit: true}, nil
	}
	// A load that was in flight when the path was invalidated must not write
	// its pre-invalidation result back. Order is decided by a counter, not by
	// clock readings, which can tie within one tick.
	seq := c.invalidSeq.Load()
	ent, err := load(ctx)
	if err != nil {
		return cacheLoadResult{}, err
	}
	if c.deletedSince(path, seq) {
		return cacheLoadResult{ent: ent, hit: false}, nil
	}
	if perr := c.Put(ctx, path, ent); perr != nil {
		c.warnDisk(fmt.Errorf("renderx: 页面 %s 写入磁盘缓存层失败，仅保留内存副本: %w", path, perr))
	}
	return cacheLoadResult{ent: ent, hit: false}, nil
}

// refreshInBackground starts one background rebuild of path unless one is
// already running or the previous one failed recently. The rebuild joins the
// same singleflight group as on-the-spot renders, so a request that cannot be
// served a stale copy waits for it instead of rendering the page twice.
func (c *LayeredCache) refreshInBackground(path string, load func(context.Context) (CacheEntry, error)) {
	now := time.Now()
	c.mu.Lock()
	if _, running := c.refreshing[path]; running {
		c.mu.Unlock()
		return
	}
	if deadline, ok := c.notBefore[path]; ok {
		if now.Before(deadline) {
			c.mu.Unlock()
			return
		}
		delete(c.notBefore, path)
	}
	c.refreshing[path] = struct{}{}
	c.mu.Unlock()

	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.refreshing, path)
			c.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), c.refreshTimeout)
		defer cancel()
		_, err, _ := c.sf.Do(path, func() (any, error) {
			return c.loadOrReplay(ctx, path, load)
		})
		notFound := errors.Is(err, ErrPageNotFound)
		c.mu.Lock()
		warn, failure := c.warn, error(nil)
		if err != nil && !notFound {
			finishedAt := time.Now()
			c.pruneNotBeforeLocked(finishedAt)
			c.notBefore[path] = finishedAt.Add(refreshRetryAfter)
			failure = fmt.Errorf("renderx: 页面 %s 后台刷新失败，继续提供过期副本: %w", path, err)
		} else {
			delete(c.notBefore, path)
		}
		c.mu.Unlock()
		if notFound {
			// The page is gone: stop serving the copy that was just handed out.
			if key, kerr := cacheKey(path); kerr == nil {
				_ = c.deleteKey(ctx, key, path)
			}
			return
		}
		if failure != nil && warn != nil {
			warn(failure)
		}
	}()
}

// pruneNotBeforeLocked drops expired backoff entries and caps the map so a
// crawler hitting permanently failing URLs cannot grow it without bound.
func (c *LayeredCache) pruneNotBeforeLocked(now time.Time) {
	for p, deadline := range c.notBefore {
		if !now.Before(deadline) {
			delete(c.notBefore, p)
		}
	}
	if len(c.notBefore) < notBeforeMemory {
		return
	}
	type entry struct {
		path     string
		deadline time.Time
	}
	entries := make([]entry, 0, len(c.notBefore))
	for p, d := range c.notBefore {
		entries = append(entries, entry{p, d})
	}
	slices.SortFunc(entries, func(a, b entry) int { return a.deadline.Compare(b.deadline) })
	drop := len(entries) / 2
	for _, e := range entries[:drop] {
		delete(c.notBefore, e.path)
	}
}

// SetWarn replaces the sink for asynchronous failures (see CacheConfig.Warn).
func (c *LayeredCache) SetWarn(warn func(error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.warn = warn
}

func (c *LayeredCache) warnDisk(err error) {
	c.mu.Lock()
	warn := c.warn
	c.mu.Unlock()
	if warn != nil {
		warn(err)
	}
}

// maybeSweepDisk launches a disk sweep once enough writes have accumulated
// since the last check and DiskSweepInterval has passed. At most one sweep
// runs at a time.
func (c *LayeredCache) maybeSweepDisk() {
	if c.root == "" || c.diskMaxAge < 0 {
		return
	}
	if c.puts.Add(1)%diskSweepCheckEvery != 0 {
		return
	}
	if !c.sweeping.CompareAndSwap(false, true) {
		return
	}
	if time.Since(time.Unix(0, c.lastSweep.Load())) < c.diskSweep {
		c.sweeping.Store(false)
		return
	}
	c.lastSweep.Store(time.Now().UnixNano())
	go func() {
		defer c.sweeping.Store(false)
		if _, err := c.sweepDisk(time.Now().Add(-c.diskMaxAge)); err != nil {
			c.warnDisk(fmt.Errorf("renderx: 磁盘缓存层清理失败: %w", err))
		}
	}()
}

// sweepDisk removes entries, their sidecars and leftover upload temporaries
// last written before cutoff, then the directories that empties. The build
// marker and the poison list live in the same directory and are left alone.
func (c *LayeredCache) sweepDisk(cutoff time.Time) (int, error) {
	var (
		dirs    []string
		removed int
	)
	err := filepath.WalkDir(c.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) { // raced with a Delete or PurgeForeign
				return nil
			}
			return err
		}
		if d.IsDir() {
			if p != c.root {
				dirs = append(dirs, p)
			}
			return nil
		}
		name := d.Name()
		if name == buildMarker || name == poisonFileName {
			return nil
		}
		if !strings.HasSuffix(name, diskEntrySuffix) &&
			!strings.HasSuffix(name, diskEntrySuffix+".meta.json") &&
			!strings.HasPrefix(name, ".upload-") &&
			!strings.HasPrefix(name, ".meta-") {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			if errors.Is(ierr, os.ErrNotExist) {
				return nil
			}
			return ierr
		}
		if info.ModTime().After(cutoff) {
			return nil
		}
		if rerr := os.Remove(p); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return rerr
		}
		removed++
		return nil
	})
	// Children sort after their parents, so reverse order empties a subtree
	// bottom-up; a directory that still has content simply fails to remove.
	slices.Sort(dirs)
	slices.Reverse(dirs)
	for _, dir := range dirs {
		_ = os.Remove(dir)
	}
	return removed, err
}

func (c *LayeredCache) Delete(ctx context.Context, paths ...string) error {
	var errs []error
	for _, p := range paths {
		key, err := cacheKey(p)
		if err != nil {
			// Nothing can ever be cached under an invalid key; treat Delete as
			// a no-op rather than failing the whole invalidation batch.
			continue
		}
		if err := c.deleteKey(ctx, key, p); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// deleteKey drops one entry from both layers and invalidates its path (see
// noteDeleted).
func (c *LayeredCache) deleteKey(ctx context.Context, key, path string) error {
	c.noteDeleted(path)
	c.mem.delete(key)
	c.diskMu.RLock()
	defer c.diskMu.RUnlock()
	if c.disk == nil {
		return nil
	}
	if err := removeDiskEntryFiles(c.diskEntryPathUnlocked(key)); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// deletedMemory caps how many invalidations are remembered. A record only
// matters while a load for the same path is in flight, which lasts seconds, so
// the oldest half is dropped once the cap is reached.
const deletedMemory = 4096

// noteDeleted records that path was invalidated. A load still in flight for
// it cannot write its pre-invalidation result back (deletedSince), and the
// next GetOrLoad for it starts a fresh load instead of joining that older one.
func (c *LayeredCache) noteDeleted(path string) {
	seq := c.invalidSeq.Add(1)
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.notBefore, path)
	if len(c.deletedSeq) >= deletedMemory {
		floor := seq - deletedMemory/2
		for p, s := range c.deletedSeq {
			if s < floor {
				delete(c.deletedSeq, p)
			}
		}
	}
	c.deletedSeq[path] = seq
	c.sf.Forget(path)
}

// deletedSince reports whether path was invalidated after the invalidation
// sequence number seq was read.
func (c *LayeredCache) deletedSince(path string, seq uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deletedSeq[path] > seq
}

func (c *LayeredCache) GetStale(ctx context.Context, path string) (CacheEntry, bool) {
	key, err := cacheKey(path)
	if err != nil {
		return CacheEntry{}, false
	}
	if ent, ok := c.mem.peek(key); ok && ent.BuildID == c.buildID {
		return ent, true
	}
	c.diskMu.RLock()
	defer c.diskMu.RUnlock()
	if c.disk == nil {
		return CacheEntry{}, false
	}
	f, err := os.Open(c.diskEntryPathUnlocked(key))
	if err != nil {
		return CacheEntry{}, false
	}
	defer f.Close()
	var ent CacheEntry
	if err := json.NewDecoder(f).Decode(&ent); err != nil {
		return CacheEntry{}, false
	}
	if ent.BuildID != c.buildID {
		return CacheEntry{}, false
	}
	// Warm the memory layer for entries still inside the stale-serveable
	// window; a stale entry outside it stays disk-only so it cannot evict
	// fresh pages from the LRU.
	if c.maxStale > 0 && time.Since(ent.BuiltAt) <= c.ttl+c.maxStale {
		c.mem.put(key, ent)
	}
	return ent, true
}

func (c *LayeredCache) Keys() []string {
	set := map[string]bool{}
	for _, k := range c.mem.keys() {
		set[k] = true
	}
	if disk, err := c.diskKeys(); err == nil {
		for _, k := range disk {
			set[k] = true
		}
	}
	return sortedKeys(set)
}

func (c *LayeredCache) EvictMatching(ctx context.Context, match func(key string) bool) (int, error) {
	var (
		n    int
		errs []error
	)
	for _, k := range c.Keys() {
		if !match(k) {
			continue
		}
		if err := c.deleteKey(ctx, k, keyPath(k)); err != nil {
			errs = append(errs, err)
			continue
		}
		n++
	}
	return n, errors.Join(errs...)
}

// keyPath maps a cache key back to the canonical path it was derived from.
func keyPath(key string) string {
	if key == rootCacheKey {
		return "/"
	}
	return "/" + key
}

func (c *LayeredCache) diskRoot() string {
	c.diskMu.RLock()
	defer c.diskMu.RUnlock()
	if c.disk == nil {
		return ""
	}
	return c.disk.Root
}

func (c *LayeredCache) diskKeys() ([]string, error) {
	c.diskMu.RLock()
	defer c.diskMu.RUnlock()
	return c.diskKeysUnlocked()
}

func (c *LayeredCache) diskKeysUnlocked() ([]string, error) {
	if c.disk == nil {
		return nil, nil
	}
	root := c.disk.Root
	var keys []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		key := filepath.ToSlash(rel)
		if !strings.HasSuffix(key, diskEntrySuffix) {
			return nil // marker, sidecar, or a pre-suffix-layout entry — not a readable cache entry
		}
		keys = append(keys, strings.TrimSuffix(key, diskEntrySuffix))
		return nil
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return keys, nil
}

// clearEntries drops every cached page from both layers (used by the dev
// handler on rebuild: a new bundle must not keep serving old-bundle HTML from
// the disk layer after the memory layer was cleared).
func (c *LayeredCache) clearEntries(ctx context.Context) {
	c.mem.clear()
	c.diskMu.RLock()
	defer c.diskMu.RUnlock()
	if c.disk != nil {
		if keys, err := c.diskKeysUnlocked(); err == nil {
			for _, k := range keys {
				_ = removeDiskEntryFiles(c.diskEntryPathUnlocked(k))
			}
		}
	}
	c.mu.Lock()
	c.notBefore = map[string]time.Time{}
	c.mu.Unlock()
}

func (c *LayeredCache) addPurgeHook(fn func()) {
	if fn == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.purgeHooks = append(c.purgeHooks, fn)
}

func (c *LayeredCache) PurgeForeign(ctx context.Context, buildID string) error {
	if buildID != c.buildID {
		return fmt.Errorf("renderx: PurgeForeign 的 buildID %q 与缓存构造代号 %q 不一致（疑似清错代）", buildID, c.buildID)
	}
	c.mem.clear()
	c.diskMu.Lock()
	defer c.diskMu.Unlock()
	if c.disk == nil {
		c.runPurgeHooks()
		return nil
	}
	root := c.disk.Root
	markerPath := filepath.Join(root, buildMarker)
	if data, err := os.ReadFile(markerPath); err == nil {
		if string(data) == buildID {
			return nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if err := os.RemoveAll(root); err != nil {
		return err
	}
	nl, err := storagex.NewLocal(root)
	if err != nil {
		return err
	}
	c.disk = nl
	c.runPurgeHooks()
	return writeFileAtomic(markerPath, []byte(buildID), 0o644)
}

// runPurgeHooks resets per-generation cache state (the poison list lives in the
// Handler, which registers a clear callback) after a successful purge.
func (c *LayeredCache) runPurgeHooks() {
	c.mu.Lock()
	c.notBefore = map[string]time.Time{}
	hooks := append([]func(){}, c.purgeHooks...)
	c.mu.Unlock()
	for _, fn := range hooks {
		fn()
	}
}

// writeFileAtomic writes data to a sibling temp file and renames it over path,
// so a crash mid-write leaves the previous content (or nothing) rather than a
// truncated JSON/marker file.
func writeFileAtomic(path string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (c *LayeredCache) expired(ent CacheEntry) bool {
	return time.Since(ent.BuiltAt) > c.ttl
}

func PropsSHA256(propsJSON []byte) string {
	sum := sha256.Sum256(propsJSON)
	return hex.EncodeToString(sum[:])
}

type memCache struct {
	mu    sync.Mutex
	max   int
	ll    *list.List
	items map[string]*list.Element
}

type memItem struct {
	key string
	ent CacheEntry
}

func newMemCache(max int) *memCache {
	return &memCache{max: max, ll: list.New(), items: make(map[string]*list.Element, max)}
}

func (m *memCache) get(key string) (CacheEntry, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	el, ok := m.items[key]
	if !ok {
		return CacheEntry{}, false
	}
	m.ll.MoveToFront(el)
	return el.Value.(memItem).ent, true
}

func (m *memCache) put(key string, ent CacheEntry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if el, ok := m.items[key]; ok {
		el.Value = memItem{key, ent}
		m.ll.MoveToFront(el)
		return
	}
	m.items[key] = m.ll.PushFront(memItem{key, ent})
	for m.ll.Len() > m.max {
		oldest := m.ll.Back()
		if oldest == nil {
			break
		}
		m.ll.Remove(oldest)
		delete(m.items, oldest.Value.(memItem).key)
	}
}

func (m *memCache) delete(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if el, ok := m.items[key]; ok {
		m.ll.Remove(el)
		delete(m.items, key)
	}
}

func (m *memCache) peek(key string) (CacheEntry, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	el, ok := m.items[key]
	if !ok {
		return CacheEntry{}, false
	}
	return el.Value.(memItem).ent, true
}

func (m *memCache) keys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.items))
	for k := range m.items {
		out = append(out, k)
	}
	return out
}

func (m *memCache) clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ll.Init()
	m.items = make(map[string]*list.Element, m.max)
}
