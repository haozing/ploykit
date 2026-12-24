package renderx

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func ExpandPath(pattern string, params Params) (string, bool) {
	segs := strings.Split(pattern, "/")
	out := make([]string, len(segs))
	for i, s := range segs {
		if strings.HasPrefix(s, ":") {
			v, ok := params[s[1:]]
			if !ok || !ValidParamValue(v) {
				return "", false
			}
			out[i] = v
			continue
		}
		out[i] = s
	}
	return strings.Join(out, "/"), true
}

const defaultRefreshTimeout = 30 * time.Second

type Service struct {
	Cache    *LayeredCache
	Renderer Renderer
	Routes   []RouteSpec
	BuildID  string
	Assets   ViteAssets
	Lang     string
	LangFor  func(path string) string
	Registry *Registry

	Warn func(format string, args ...any)

	RefreshTimeout time.Duration

	// refreshMu/refreshing deduplicates overlapping background rebuilds for
	// the same path when content changes arrive in bursts.
	refreshMu  sync.Mutex
	refreshing map[string]struct{}

	// embedDead is the tombstone set shared with the handler's embedded
	// prerender layer: go:embed FS is read-only, so runtime invalidation
	// records paths here and the handler's embedPage consults the set before
	// serving a snapshot (hit = serve as a miss, fall through to cache/render,
	// whose Delete Invalidate performed directly). The set lives in memory
	// only — the next build (fresh process) starts empty and its snapshots are
	// authoritative again. Set by Handler; a hand-constructed Service leaves
	// it nil and invalidation stays cache-only, as in v0.15.0.
	embedDead *embedTombstone
}

// embedTombstone is the delete set layered over a read-only go:embed FS.
// Entries are concrete paths ("/works/my-bracelet") or parameterized patterns
// ("/works/:slug", recorded by pattern-wide invalidation); a lookup matches
// either form. Pattern semantics reuse Match, so a tombstoned "/works/:slug"
// covers every "/works/<slug>" the embed layer could serve.
type embedTombstone struct {
	mu       sync.Mutex
	exact    map[string]bool
	patterns []string
}

func newEmbedTombstone() *embedTombstone {
	return &embedTombstone{exact: map[string]bool{}}
}

func (t *embedTombstone) add(pathOrPattern string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if hasParams(pathOrPattern) {
		for _, p := range t.patterns {
			if p == pathOrPattern {
				return
			}
		}
		t.patterns = append(t.patterns, pathOrPattern)
		return
	}
	t.exact[pathOrPattern] = true
}

func (t *embedTombstone) has(path string) bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.exact[path] {
		return true
	}
	for _, p := range t.patterns {
		if _, ok := Match(p, path); ok {
			return true
		}
	}
	return false
}

func (s *Service) registry() *Registry {
	if s.Registry != nil {
		return s.Registry
	}
	return defaultReg()
}

func (s *Service) warnf(format string, args ...any) {
	if s.Warn != nil {
		s.Warn(format, args...)
		return
	}
	log.Printf(format, args...)
}

func (s *Service) Invalidate(ctx context.Context, pattern string, params Params) error {
	if s.Cache == nil {
		return errors.New("renderx: Service 未配置 Cache")
	}
	var errs []error
	for _, pat := range s.registry().AffectedPatterns(pattern) {
		if err := s.invalidatePattern(ctx, pat, params); err != nil {
			// Keep invalidating the remaining dependents: a single disk delete
			// failure must not leave the home page and other reverse deps stale.
			errs = append(errs, fmt.Errorf("renderx: 失效 %q（源于 %q）: %w", pat, pattern, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) invalidatePattern(ctx context.Context, pattern string, params Params) error {
	// Every branch mirrors its cache-delete target onto the embed tombstone,
	// so runtime invalidation reaches the embedded snapshot layer too —
	// without this a deleted resource kept serving its embed page (zombie
	// page) until the next build.
	if !hasParams(pattern) {
		s.embedDead.add(pattern)
		return s.Cache.Delete(ctx, pattern)
	}
	if loc, ok := ExpandPath(pattern, params); ok {
		s.embedDead.add(loc)
		return s.Cache.Delete(ctx, loc)
	}
	s.embedDead.add(pattern)
	_, err := s.Cache.EvictMatching(ctx, func(key string) bool {
		_, mok := Match(pattern, keyPath(key))
		return mok
	})
	return err
}

func (s *Service) Refresh(ctx context.Context, pattern string, params Params) error {
	if err := s.Invalidate(ctx, pattern, params); err != nil {
		return err
	}
	paths, err := s.expandAffected(ctx, pattern, params)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return nil
	}
	budget := s.RefreshTimeout
	if budget <= 0 {
		budget = defaultRefreshTimeout
	}
	go func() {
		bg, cancel := context.WithTimeout(context.Background(), budget)
		defer cancel()
		for _, p := range paths {
			if bg.Err() != nil {
				return
			}
			if !s.beginRefresh(p) {
				continue
			}
			s.rerender(bg, p)
			s.endRefresh(p)
		}
	}()
	return nil
}

func (s *Service) beginRefresh(path string) bool {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	if s.refreshing == nil {
		s.refreshing = map[string]struct{}{}
	}
	if _, busy := s.refreshing[path]; busy {
		return false
	}
	s.refreshing[path] = struct{}{}
	return true
}

func (s *Service) endRefresh(path string) {
	s.refreshMu.Lock()
	delete(s.refreshing, path)
	s.refreshMu.Unlock()
}

func (s *Service) expandAffected(ctx context.Context, pattern string, params Params) ([]string, error) {
	var paths []string
	seen := map[string]bool{}
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	keys := s.Cache.Keys()
	for _, pat := range s.registry().AffectedPatterns(pattern) {
		if !hasParams(pat) {
			add(pat)
			continue
		}
		if loc, ok := ExpandPath(pat, params); ok {
			add(loc)
			continue
		}
		if fn, err := s.registry().LookupPaths(pat); err == nil {
			instances, err := fn(ctx)
			if err != nil {
				s.warnf("renderx: Refresh 枚举 %q 失败（跳过该来源）: %v", pat, err)
			} else {
				for _, pp := range instances {
					if loc, ok := ExpandPath(pat, pp.Params); ok {
						add(loc)
					}
				}
			}
		}
		for _, key := range keys {
			if loc := keyPath(key); !seen[loc] {
				if _, mok := Match(pat, loc); mok {
					add(loc)
				}
			}
		}
	}
	sort.Strings(paths)
	return paths, nil
}

func (s *Service) rerender(ctx context.Context, path string) {
	rt, params, ok := matchStatic(staticRoutes(s.Routes), path)
	if !ok {
		s.warnf("renderx: Refresh 跳过 %s（不在 static 路由表）", path)
		return
	}
	props, err := propsForRoute(ctx, s.registry(), rt.Path, params)
	if err != nil {
		s.warnf("renderx: Refresh 取数 %s 失败: %v", path, err)
		return
	}
	ent, err := RenderOnce(ctx, s.Renderer, rt.PageID, path, props,
		chooseLang(s.Lang, s.LangFor, path), s.Assets, rt.Hydrate)
	if err != nil {
		s.warnf("renderx: Refresh 重渲染 %s 失败: %v", path, err)
		return
	}
	ent.BuildID = s.BuildID
	if err := s.Cache.Put(ctx, path, ent); err != nil {
		s.warnf("renderx: Refresh 写缓存 %s 失败: %v", path, err)
	}
}

var globalService atomic.Pointer[Service]

// RegisterService installs the process-wide service targeted by the
// package-level Invalidate/Refresh helpers. There is a single slot: with more
// than one Handler in a process, the helpers only reach the most recently
// constructed one — hold a *Service (or the Service passed to RegisterService)
// and call its methods to invalidate a specific instance.
func RegisterService(s *Service) { globalService.Store(s) }

// Invalidate invalidates through the globally registered Service (see
// RegisterService: single slot, last Handler wins).
func Invalidate(ctx context.Context, pattern string, params Params) error {
	s := globalService.Load()
	if s == nil {
		return errors.New("renderx: 全局服务未注册（先 Handler 挂载或 RegisterService）")
	}
	return s.Invalidate(ctx, pattern, params)
}

// Refresh refreshes through the globally registered Service (see
// RegisterService: single slot, last Handler wins).
func Refresh(ctx context.Context, pattern string, params Params) error {
	s := globalService.Load()
	if s == nil {
		return errors.New("renderx: 全局服务未注册（先 Handler 挂载或 RegisterService）")
	}
	return s.Refresh(ctx, pattern, params)
}
