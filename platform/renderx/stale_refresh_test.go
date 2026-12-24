package renderx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/haozing/ploykit/platform/storagex"
)

// ---------- engine: bounded acquire wait ----------

func TestEngineAcquireWaitIsBounded(t *testing.T) {
	p := newTestPool(t, PoolOptions{Size: 1, AcquireTimeout: 40 * time.Millisecond})
	ctx := context.Background()
	inst, err := p.acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if _, err := p.acquire(ctx); !errors.Is(err, ErrPoolBusy) {
		t.Fatalf("acquire on a busy pool error = %v, want ErrPoolBusy", err)
	}
	if waited := time.Since(started); waited > 5*time.Second {
		t.Fatalf("acquire waited %s, want about AcquireTimeout", waited)
	}
	// An instance that never frees up must not be confused with a closed pool.
	p.release(inst)
	if _, err := p.Render(ctx, "page", "/", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("render after the instance was released: %v", err)
	}
}

func TestEngineAcquireWaitHonoursCancelledContext(t *testing.T) {
	p := newTestPool(t, PoolOptions{Size: 1, AcquireTimeout: time.Minute})
	ctx, cancel := context.WithCancel(context.Background())
	inst, err := p.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := p.acquire(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("acquire error = %v, want the context error", err)
	}
	p.release(inst)
}

// ---------- cache: stale-while-revalidate ----------

func newSWRCache(t *testing.T, ttl, maxStale time.Duration) *LayeredCache {
	t.Helper()
	c, err := NewLayeredCache(CacheConfig{BuildID: "b1", MemPages: 16, TTL: ttl, MaxStale: maxStale, RefreshTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// waitNoRefresh blocks until no background rebuild of path is in flight.
func waitNoRefresh(t *testing.T, c *LayeredCache, path string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		_, running := c.refreshing[path]
		c.mu.Unlock()
		if !running {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("background rebuild did not finish")
}

func TestCacheStaleWhileRevalidate(t *testing.T) {
	const path = "/blog/a"
	c := newSWRCache(t, 20*time.Millisecond, time.Hour)
	ctx := context.Background()
	var (
		loads   atomic.Int32
		entered = make(chan struct{})
		release = make(chan struct{})
	)
	load := func(context.Context) (CacheEntry, error) {
		n := loads.Add(1)
		if n == 2 {
			// The rebuild announces itself, then waits so several stale
			// requests pile up behind it.
			close(entered)
			<-release
		}
		return CacheEntry{HTML: []byte(fmt.Sprintf("fresh-%d", n))}, nil
	}

	ent, hit, err := c.GetOrLoadHit(ctx, path, load)
	if err != nil || hit || string(ent.HTML) != "fresh-1" {
		t.Fatalf("cold GetOrLoadHit = (%+v, %v, %v)", ent, hit, err)
	}
	time.Sleep(30 * time.Millisecond)

	// Expired: every request gets the old copy at once, flagged as not fresh,
	// while a single rebuild runs behind them.
	for i := 0; i < 5; i++ {
		ent, hit, err = c.GetOrLoadHit(ctx, path, load)
		if err != nil || !hit || string(ent.HTML) != "fresh-1" || c.Fresh(ent) {
			t.Fatalf("stale GetOrLoadHit #%d = (%+v, hit=%v, fresh=%v, err=%v)", i, ent, hit, c.Fresh(ent), err)
		}
	}
	<-entered
	if got := loads.Load(); got != 2 {
		t.Fatalf("stale requests started %d rebuilds, want 1", got-1)
	}
	close(release)
	waitNoRefresh(t, c, path)
	ent, hit, err = c.GetOrLoadHit(ctx, path, load)
	if err != nil || !hit || !c.Fresh(ent) || string(ent.HTML) != "fresh-2" {
		t.Fatalf("GetOrLoadHit after the rebuild = (%+v, hit=%v, fresh=%v, err=%v)", ent, hit, c.Fresh(ent), err)
	}
	if got := loads.Load(); got != 2 {
		t.Fatalf("load ran %d times, want 2", got)
	}
}

func TestCacheStaleBeyondMaxStaleRendersOnTheSpot(t *testing.T) {
	c := newSWRCache(t, 20*time.Millisecond, 20*time.Millisecond)
	ctx := context.Background()
	// Put keeps a non-zero BuiltAt, which ages the entry past TTL + MaxStale.
	if err := c.Put(ctx, "/blog/old", CacheEntry{HTML: []byte("ancient"), BuiltAt: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	var loads int
	ent, hit, err := c.GetOrLoadHit(ctx, "/blog/old", func(context.Context) (CacheEntry, error) {
		loads++
		return CacheEntry{HTML: []byte("rendered")}, nil
	})
	if err != nil || hit || string(ent.HTML) != "rendered" || loads != 1 {
		t.Fatalf("GetOrLoadHit beyond MaxStale = (%+v, hit=%v, err=%v, loads=%d), want an on-the-spot render", ent, hit, err, loads)
	}
}

func TestCacheExpiredEntryIsAMissWithoutMaxStale(t *testing.T) {
	c := newMemOnlyCache(t, "b1", 16, 20*time.Millisecond)
	ctx := context.Background()
	if err := c.Put(ctx, "/blog/a", CacheEntry{HTML: []byte("old")}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	var loads int
	ent, hit, err := c.GetOrLoadHit(ctx, "/blog/a", func(context.Context) (CacheEntry, error) {
		loads++
		return CacheEntry{HTML: []byte("new")}, nil
	})
	if err != nil || hit || string(ent.HTML) != "new" || loads != 1 {
		t.Fatalf("GetOrLoadHit on an expired entry = (%+v, hit=%v, err=%v, loads=%d), want a blocking render", ent, hit, err, loads)
	}
}

func TestCacheRefreshFailureKeepsStaleAndBacksOff(t *testing.T) {
	const path = "/blog/a"
	c := newSWRCache(t, 20*time.Millisecond, time.Hour)
	var warns []string
	c.SetWarn(func(err error) { warns = append(warns, err.Error()) })
	ctx := context.Background()
	var loads atomic.Int32
	load := func(context.Context) (CacheEntry, error) {
		if loads.Add(1) == 1 {
			return CacheEntry{HTML: []byte("old")}, nil
		}
		return CacheEntry{}, errors.New("render blew up")
	}
	if _, _, err := c.GetOrLoadHit(ctx, path, load); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	ent, hit, err := c.GetOrLoadHit(ctx, path, load)
	if err != nil || !hit || string(ent.HTML) != "old" {
		t.Fatalf("stale GetOrLoadHit = (%+v, hit=%v, err=%v)", ent, hit, err)
	}
	waitNoRefresh(t, c, path)
	// The failed rebuild is reported and not retried on the very next request.
	if len(warns) != 1 || !strings.Contains(warns[0], "后台刷新失败") {
		t.Fatalf("warns = %q, want one background failure report", warns)
	}
	if _, _, err := c.GetOrLoadHit(ctx, path, load); err != nil {
		t.Fatal(err)
	}
	if got := loads.Load(); got != 2 {
		t.Fatalf("failed rebuild retried immediately: load ran %d times, want 2", got)
	}
}

func TestCacheRefreshNotFoundEvicts(t *testing.T) {
	const path = "/blog/gone"
	c := newSWRCache(t, 20*time.Millisecond, time.Hour)
	ctx := context.Background()
	var loads atomic.Int32
	load := func(context.Context) (CacheEntry, error) {
		if loads.Add(1) == 1 {
			return CacheEntry{HTML: []byte("stale")}, nil
		}
		return CacheEntry{}, fmt.Errorf("blog: %w", ErrPageNotFound)
	}
	if _, _, err := c.GetOrLoadHit(ctx, path, load); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	// The one request that races the rebuild still gets the old copy.
	if ent, hit, err := c.GetOrLoadHit(ctx, path, load); err != nil || !hit || string(ent.HTML) != "stale" {
		t.Fatalf("stale GetOrLoadHit = (%+v, hit=%v, err=%v)", ent, hit, err)
	}
	waitNoRefresh(t, c, path)
	if _, ok := c.GetStale(ctx, path); ok {
		t.Fatal("a page the rebuild found gone must be evicted, not served stale again")
	}
	if _, _, err := c.GetOrLoadHit(ctx, path, load); !errors.Is(err, ErrPageNotFound) {
		t.Fatalf("GetOrLoadHit after eviction error = %v, want ErrPageNotFound", err)
	}
}

func TestCacheDeleteDuringRefreshDiscardsTheResult(t *testing.T) {
	const path = "/blog/a"
	c := newSWRCache(t, 20*time.Millisecond, time.Hour)
	ctx := context.Background()
	var (
		loads   atomic.Int32
		entered = make(chan struct{})
		release = make(chan struct{})
	)
	load := func(context.Context) (CacheEntry, error) {
		n := loads.Add(1)
		if n == 2 {
			close(entered)
			<-release
		}
		return CacheEntry{HTML: []byte(fmt.Sprintf("v%d", n))}, nil
	}
	if _, _, err := c.GetOrLoadHit(ctx, path, load); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if _, hit, err := c.GetOrLoadHit(ctx, path, load); err != nil || !hit {
		t.Fatalf("stale GetOrLoadHit = (hit=%v, err=%v)", hit, err)
	}
	// Invalidated while the rebuild's load is in flight: its result is
	// discarded. (A load that had not started yet would read post-Delete data,
	// which is exactly what should be cached.)
	<-entered
	if err := c.Delete(ctx, path); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitNoRefresh(t, c, path)
	if _, ok := c.Get(ctx, path); ok {
		t.Fatal("rebuild that started before Delete wrote its result back")
	}
	if _, ok := c.GetStale(ctx, path); ok {
		t.Fatal("stale copy survived Delete")
	}
	// A request after the invalidation runs its own load instead of joining
	// the one that was in flight.
	if _, hit, err := c.GetOrLoadHit(ctx, path, load); err != nil || hit || loads.Load() != 3 {
		t.Fatalf("GetOrLoadHit after Delete = (hit=%v, err=%v, loads=%d), want a fresh load", hit, err, loads.Load())
	}
}

// ---------- handler: tier and busy status ----------

func TestHandlerStaleTierWhileRefreshing(t *testing.T) {
	reg := newHandlerTestReg()
	cache := newSWRCache(t, 20*time.Millisecond, time.Hour)
	fr := newStubRenderer(handlerTestRoutes(), func(call int, pageID, location string, props json.RawMessage) (string, *DirectiveSink, error) {
		return "<main>ok</main>", titleSink("ok"), nil
	})
	h := Handler(HandlerDeps{Cache: cache, Renderer: fr, Routes: handlerTestRoutes(), BuildID: "b1", Registry: reg})

	if resp := get(t, h, "/blog/hello"); resp.Header.Get(HeaderTier) != TierRender {
		t.Fatalf("first response tier = %q, want render", resp.Header.Get(HeaderTier))
	}
	time.Sleep(30 * time.Millisecond)
	resp := get(t, h, "/blog/hello")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stale response status = %d", resp.StatusCode)
	}
	if tier, cc := resp.Header.Get(HeaderTier), resp.Header.Get("Cache-Control"); tier != TierStale || cc != DefaultCacheControl {
		t.Fatalf("stale response tier/cache-control = %q / %q, want %q / %q", tier, cc, TierStale, DefaultCacheControl)
	}
	waitNoRefresh(t, cache, "/blog/hello")
	if resp := get(t, h, "/blog/hello"); resp.Header.Get(HeaderTier) != TierCache {
		t.Fatalf("response tier after the rebuild = %q, want cache", resp.Header.Get(HeaderTier))
	}
}

func TestHandlerPoolBusyIsRetryableNotAnErrorPage(t *testing.T) {
	reg := newHandlerTestReg()
	fr := newStubRenderer(handlerTestRoutes(), func(call int, pageID, location string, props json.RawMessage) (string, *DirectiveSink, error) {
		return "", nil, fmt.Errorf("page: %w", ErrPoolBusy)
	})
	h := Handler(HandlerDeps{Cache: newMemOnlyCache(t, "b1", 16, time.Minute), Renderer: fr,
		Routes: handlerTestRoutes(), BuildID: "b1", Registry: reg})
	resp := get(t, h, "/blog/hello")
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("busy response = %d Retry-After=%q, want 503 with Retry-After", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if resp.Header.Get(HeaderTier) != TierError {
		t.Fatalf("busy response tier = %q, want error", resp.Header.Get(HeaderTier))
	}
	// A busy pool is not the page's fault: it is not poisoned, so the next
	// request renders again.
	if n := fr.count(); n != 1 {
		t.Fatalf("render count = %d, want 1", n)
	}
	get(t, h, "/blog/hello")
	if n := fr.count(); n != 2 {
		t.Fatalf("render count after a second request = %d, want 2 (not poisoned)", n)
	}
}

// ---------- cache: disk sweep and write failures ----------

func TestDiskSweepRemovesOnlyOldEntries(t *testing.T) {
	root := t.TempDir()
	disk, err := storagex.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewLayeredCache(CacheConfig{BuildID: "b1", MemPages: 16, TTL: time.Hour, Disk: disk})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, p := range []string{"/blog/a", "/sites/x.com", "/deep/nest/b"} {
		if err := c.Put(ctx, p, CacheEntry{HTML: []byte(p)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{buildMarker, poisonFileName, "blog/.upload-leftover"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Legacy sidecars from older storagex-backed caches must still be swept and
	// must not leave orphans behind; current writes produce a single .entry file.
	for _, name := range []string{"blog/a.entry.meta.json", "sites/x.com.entry.meta.json"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte("legacy"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * time.Hour)
	for _, name := range []string{"blog/a.entry", "blog/a.entry.meta.json", "blog/.upload-leftover", "sites/x.com.entry"} {
		if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(name)), old, old); err != nil {
			t.Fatal(err)
		}
	}

	removed, err := c.sweepDisk(time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if removed != 4 {
		t.Fatalf("removed %d files, want 4 (old entry, its sidecar, a leftover upload, one old entry)", removed)
	}
	for _, name := range []string{"sites/x.com.entry.meta.json", "deep/nest/b.entry", buildMarker, poisonFileName} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(name))); err != nil {
			t.Errorf("%s should have been kept: %v", name, err)
		}
	}
	// The directory the sweep emptied is gone; one that still has content stays.
	if _, err := os.Stat(filepath.Join(root, "blog")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("emptied directory should have been removed, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "sites")); err != nil {
		t.Errorf("directory with a remaining file should have been kept: %v", err)
	}
}

func TestDiskSweepRunsAfterEnoughWrites(t *testing.T) {
	root := t.TempDir()
	disk, err := storagex.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewLayeredCache(CacheConfig{
		BuildID: "b1", MemPages: 16, TTL: time.Hour, DiskMaxAge: time.Hour, DiskSweepInterval: time.Millisecond, Disk: disk,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Put(ctx, "/blog/old", CacheEntry{HTML: []byte("old")}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(root, "blog", "old.entry"), old, old); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < diskSweepCheckEvery+1; i++ {
		if err := c.Put(ctx, fmt.Sprintf("/blog/n%d", i), CacheEntry{HTML: []byte("n")}); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(root, "blog", "old.entry")); errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("sweep did not remove the expired disk entry")
}

func TestCacheReportsDiskWriteFailures(t *testing.T) {
	root := t.TempDir()
	disk, err := storagex.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	var (
		mu    sync.Mutex
		warns []string
	)
	c, err := NewLayeredCache(CacheConfig{BuildID: "b1", MemPages: 16, TTL: time.Hour, Disk: disk,
		Warn: func(err error) {
			mu.Lock()
			defer mu.Unlock()
			warns = append(warns, err.Error())
		}})
	if err != nil {
		t.Fatal(err)
	}
	// Replace the directory with a file: every disk write now fails.
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root, []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	ent, hit, err := c.GetOrLoadHit(context.Background(), "/blog/a", func(context.Context) (CacheEntry, error) {
		return CacheEntry{HTML: []byte("served")}, nil
	})
	if err != nil || hit || string(ent.HTML) != "served" {
		t.Fatalf("GetOrLoadHit with a broken disk layer = (%+v, hit=%v, err=%v), want the rendered entry", ent, hit, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(warns) != 1 || !strings.Contains(warns[0], "写入磁盘缓存层失败") {
		t.Fatalf("warns = %q, want one disk write failure report", warns)
	}
}
