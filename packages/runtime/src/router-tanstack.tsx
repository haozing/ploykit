// TanStack Router adapter for @ploykit/runtime — the version-pinned fragility
// surface. Everything that couples ploykit's rendering contract to TanStack
// Router's non-public internals lives in THIS file and nowhere else, so a
// TanStack upgrade that renames an internal fails one test, not every product
// (PoC verdict "fragility register" item 1).
//
// Provenance: every internal touched here was verified against
// @tanstack/react-router 1.170.45 (+ @tanstack/router-core 1.171.38) by the
// renderx QuickJS PoC at D:\code\_tmp\tanstack-poc (VERDICT.md: GO with
// conditions, 2026-10-19). The pin in package.json is the lesson from that
// PoC: do not widen it to a caret without re-running the renderx gate.
//
// Why a sync populate instead of `await router.load()` (PoC verdict): the
// renderx engine never pumps QuickJS pending jobs between evals, and
// router.load() commits its matches in promise continuations — a non-awaited
// load() strands them forever and RouterProvider renders an empty shell. For
// loader-less routes, matchRoutes() initializes every match with status
// "success" synchronously (routeNeedsLoad() === false), so we replicate
// loadServerRoute's final commit block (router-core load-server.js) directly.
//
// This module is imported ONLY by consumers that chose TanStack Router
// (mirroring @ploykit/runtime/router-react-router); the main barrel stays
// router-agnostic.
import { createElement, Fragment, useEffect, useRef, useSyncExternalStore } from 'react'
import {
  createMemoryHistory,
  createBrowserHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
  useRouterState,
} from '@tanstack/react-router'
import type { ErrorRouteComponent, NotFoundRouteComponent } from '@tanstack/react-router'
import type { ReactElement } from 'react'
import type { PageSpec, RouteAssembler } from './routes'

// ---------------------------------------------------------------------------
// Version pin + internals contract (the fragility register)
// ---------------------------------------------------------------------------

/**
 * The exact @tanstack/react-router version the renderx PoC validated.
 * package.json declares it as a peerDependency pinned to this value (no
 * caret); as a peer the consumer supplies the single copy (two copies mean
 * two React contexts, and every useRouter/useLocation call goes null). The
 * runtime test asserts both the constant and the manifest so an accidental
 * widen fails CI instead of production.
 */
export const TANSTACK_PINNED_VERSION = '1.170.45'

/**
 * Structural view of the router internals populateSync relies on. These are
 * NOT documented API (they mirror loadServerRoute's commit block); the pin
 * above plus the renderx gate guard them. If a TanStack upgrade renames any
 * of these, populateSync throws here — a single, loud, typed failure point.
 */
interface TanstackRouterInternals {
  latestLocation: { href: string; pathname: string }
  matchRoutes(loc: unknown): Array<{ routeId: string; status: string; route: object }>
  batch(fn: () => void): void
  stores: {
    location: { set(v: unknown): void }
    status: { set(v: string): void }
    resolvedLocation: { set(v: unknown): void }
    setMatches(matches: unknown[]): void
  }
  _committed: unknown[]
}

/**
 * Synchronous match-commit (PoC entry-server.tsx populateSync, verbatim
 * shape, plus the status coercion described below).
 *
 * The renderx contract: data comes from Go Loaders, never from JS route
 * loaders, so there is nothing to fetch before the first render and every match
 * must commit as "success".
 *
 * That contract needs AN ACTIVE COERCION once lazy components carry a
 * `preload` hook: router-core computes `status = routeNeedsLoad(route) ?
 * "pending" : "success"`, and `routeNeedsLoad` counts
 * `options.component.preload` as a reason to load. A lazyPage therefore flips
 * every one of its matches to "pending", Match renders the pending branch
 * (no pendingComponent → nothing), and the page is blank with the route's chunk
 * never even requested. Forcing "success" restores the pre-split behaviour:
 * the component renders, React sees the lazy() thunk, the Suspense boundary in
 * Matches catches it, and the chunk loads through the normal path.
 */
function populateSync(router: object): Array<{ routeId: string; status: string }> {
  const r = router as TanstackRouterInternals
  const next = r.latestLocation
  const matches = r.matchRoutes(next)
  // See the doc comment: prefetchable lazy components otherwise poison the
  // status. Assigning in place keeps the same match objects the store commits.
  for (const m of matches) m.status = 'success'
  r.batch(() => {
    r.stores.location.set(next)
    r.stores.status.set('idle')
    r._committed = matches
    r.stores.setMatches(matches)
    r.stores.resolvedLocation.set(next)
  })
  return matches
}

// ---------------------------------------------------------------------------
// Path translation: react-router syntax -> TanStack syntax
// ---------------------------------------------------------------------------

/**
 * Route paths in the route table are react-router-style string literals
 * (':param' segments, '*' splat) — they are the API contract with the Go
 * side (renderx Reconcile / prerender registry keys see the ORIGINAL strings,
 * so the framework never learns TanStack syntax). This translates a segment
 * chain to what createRoute({ path }) expects: ':name' -> '$name', '*' -> '$'
 * (TanStack's splat). Static segments pass through unchanged.
 */
function toTanstackPath(path: string): string {
  return path
    .split('/')
    .map((seg) => {
      if (seg.startsWith(':')) return '$' + seg.slice(1)
      if (seg === '*') return '$'
      return seg
    })
    .join('/')
}

// ---------------------------------------------------------------------------
// SSR location bootstrap
// ---------------------------------------------------------------------------

/**
 * Global key the SSR entry's `wrap` records the render location under, and
 * the assembler's mount component reads it from. Needed because
 * createSsrEntry builds the route element (table.routes) BEFORE calling
 * wrap(children, location) — the location is only available to the actual
 * React render, which happens after wrap. Single-threaded synchronous renders
 * (the renderx contract) make a per-render global safe; each engine instance
 * evaluates its own bundle copy, so pool instances cannot observe each
 * other's value.
 *
 * The marker's PRESENCE is also the SSR-mode switch for the mount component:
 * set -> memory-history router at the recorded location (SSR / tests);
 * unset -> real browser history at window.location (hydration / SPA). A
 * window sniff alone cannot draw this line (test environments have a window
 * too). SSR bundles and client bundles are separate JS contexts, so a
 * leftover marker in one cannot leak into the other.
 */
export const SSR_LOCATION_KEY = '__ploykit_tanstack_location__'

/** Record the location for the next SSR render (see SSR_LOCATION_KEY). */
export function setTanstackSsrLocation(location: string): void {
  ;(globalThis as Record<string, unknown>)[SSR_LOCATION_KEY] = location
}

/** Clear the SSR location marker (mode switch back to browser history). */
export function clearTanstackSsrLocation(): void {
  delete (globalThis as Record<string, unknown>)[SSR_LOCATION_KEY]
}

/** Returns the recorded SSR location, or null when unset (browser mode). */
function readSsrLocation(): string | null {
  const recorded = (globalThis as Record<string, unknown>)[SSR_LOCATION_KEY]
  return typeof recorded === 'string' && recorded ? recorded : null
}

// ---------------------------------------------------------------------------
// props-on-navigation (2026-11-23)
// ---------------------------------------------------------------------------

/**
 * Client-side props loader for SPA navigation. The initial harness payload
 * (`propsByPageId`, from the SSR props script) only covers the page that was
 * hydrated; navigating to another Loader-driven page used to hand it
 * `undefined` props (field report 2026-11-23: the homepage fell back to its
 * single-item mock template list after editor → home, and a refresh fixed it).
 * With `loadProps` configured, the framework fetches the missing props after
 * navigation and re-renders the route in place.
 *
 * Return the page's props object, or undefined when the page has no loader
 * (the caller treats it as settled: no retry, page renders its own empty state).
 */
export type LoadPageProps = (pathname: string) => Promise<Record<string, unknown> | undefined>

/** Endpoint convention paired with Go-side renderx.PropsHandler. */
export const PROPS_ENDPOINT = '/__renderx/props'

/**
 * Fetch-based LoadPageProps against a mount of renderx.PropsHandler.
 * Non-2xx (204 = page has no loader), non-object bodies and network errors
 * all resolve to undefined — a props fetch must never take the page down.
 */
export function createPropsLoader(endpoint: string = PROPS_ENDPOINT): LoadPageProps {
  return async (pathname) => {
    try {
      const res = await fetch(`${endpoint}?path=${encodeURIComponent(pathname)}`, {
        headers: { Accept: 'application/json' },
        credentials: 'same-origin',
      })
      if (!res.ok) return undefined
      const body = (await res.json()) as { props?: unknown }
      return body && typeof body.props === 'object' && body.props !== null
        ? (body.props as Record<string, unknown>)
        : undefined
    } catch {
      return undefined
    }
  }
}

/** pageId → props store: hydrated props are the initial values; SPA navigation
 * tops it up through loadProps. Route components subscribe with
 * useSyncExternalStore, so props arriving after navigation re-render in place,
 * independent of TanStack's loader/hydration path. Initial render/hydration is
 * byte-identical to before: getServerSnapshot reads the same initial map. */
interface PagePropsStore {
  get(pageId: string): object | undefined
  subscribe(listener: () => void): () => void
  ensure(pageId: string, pathname: string, load: LoadPageProps): void
}

function createPagePropsStore(initial?: Record<string, unknown>): PagePropsStore {
  const props = new Map<string, object>()
  if (initial) {
    for (const [pageId, value] of Object.entries(initial)) {
      if (value && typeof value === 'object') props.set(pageId, value as object)
    }
  }
  // settled: fetched-but-empty or failed — never retry on every navigation.
  const settled = new Set<string>()
  const inflight = new Set<string>()
  const listeners = new Set<() => void>()
  const notify = () => {
    for (const listener of listeners) listener()
  }
  return {
    get: (pageId) => props.get(pageId),
    subscribe(listener) {
      listeners.add(listener)
      return () => {
        listeners.delete(listener)
      }
    },
    ensure(pageId, pathname, load) {
      if (props.has(pageId) || settled.has(pageId) || inflight.has(pageId)) return
      inflight.add(pageId)
      load(pathname)
        .then((next) => {
          inflight.delete(pageId)
          if (next && typeof next === 'object') {
            props.set(pageId, next)
            notify()
          } else {
            settled.add(pageId)
          }
        })
        .catch((err) => {
          inflight.delete(pageId)
          settled.add(pageId)
          console.error('[ploykit/runtime] loadProps(%s) 失败：%o', pathname, err)
        })
    },
  }
}

/** Watches SPA navigation and tops up missing Loader props. The initial
 * location (the hydrated page, whose props came from the props script) is
 * skipped — only real navigations trigger a fetch. */
function PropsNavBridge({
  store,
  pages,
  loadProps,
  initialPageId,
}: {
  store: PagePropsStore
  pages: ReadonlyArray<PageSpec>
  loadProps: LoadPageProps
  initialPageId: string | null
}) {
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  useEffect(() => {
    const pageId = matchTanstackPage(pathname, pages)
    if (!pageId || pageId === initialPageId) return
    store.ensure(pageId, pathname, loadProps)
  }, [pathname, pages, store, loadProps, initialPageId])
  return null
}

// ---------------------------------------------------------------------------
// The mount component: router construction at render time
// ---------------------------------------------------------------------------

interface TanstackRouterMountProps {
  pages: ReadonlyArray<PageSpec>
  propsByPageId?: Record<string, unknown>
  /** Product providers mounted inside the router context (InnerWrap). */
  wrapInRouter?: (children: ReactElement) => ReactElement
  /** SPA 导航补 props（见文件上方 props-on-navigation 注释）。 */
  loadProps?: LoadPageProps
  /** 路由渲染错误兜底；不传保持 TanStack 默认（英文调试风，产品应覆盖）。 */
  defaultErrorComponent?: ErrorRouteComponent
  /** 无匹配路由兜底；产品用 '/*' 兜底路由时无需此项。 */
  defaultNotFoundComponent?: NotFoundRouteComponent
}

/**
 * Builds the route tree + router at RENDER time (not module scope, not
 * assemble time):
 * - SSR: one render = one router, constructed inside the synchronous render
 *   exactly like the PoC's __ploykit_render__ (per-render construction, no
 *   state bleed between renders on a pool instance — PoC longevity assertion).
 *   Mode is signaled by setTanstackSsrLocation (the entry's `wrap`).
 * - Client: the same component runs once before hydrateRoot/createRoot, with
 *   a REAL browser history so TanStack owns SPA navigation and the URL bar.
 *
 * populateSync seeds the match chain synchronously on BOTH sides: on the
 * server because of the sandbox's no-pending-jobs contract; on the client so
 * the FIRST client render sees the same matches the server rendered
 * (otherwise hydration would pair server HTML with an empty match tree and
 * blow up). Transitioner's layout-effect load() re-runs afterwards on the
 * client's normal async path and converges to the same result.
 */
function TanstackRouterMount({
  pages,
  propsByPageId,
  wrapInRouter,
  loadProps,
  defaultErrorComponent,
  defaultNotFoundComponent,
}: TanstackRouterMountProps) {
  const ssrLocation = readSsrLocation()
  const location = ssrLocation ?? window.location.pathname + window.location.search + window.location.hash

  // props store：SSR 每渲染一份、客户端整个会话一份。首屏 props 来自 props
  // 脚本；SPA 导航的缺口由 loadProps 补齐（见文件上方注释）。
  const storeRef = useRef<PagePropsStore | null>(null)
  if (!storeRef.current) storeRef.current = createPagePropsStore(propsByPageId)
  const propsStore = storeRef.current
  const initialPageId = matchTanstackPage(location.split('?')[0] ?? '/', pages)

  const rootRoute = createRootRoute({
    component: () => createElement(Outlet),
  })

  const pageRoutes = pages.map((p) => {
    // The route component must be a lambda (it closes over propsByPageId), and a
    // lambda has no `preload`. TanStack's prefetch path looks for exactly
    // `route.options.component.preload` (router-core's routeNeedsLoad +
    // load-client's preloadComponent), so without forwarding it a lazyPage's
    // chunk can never be warmed — `defaultPreload: 'intent'` would silently do
    // nothing. Forward the hook and keep the reference so hovering a link
    // downloads the target route's chunk before the click.
    const page = p.component as typeof p.component & { preload?: () => void }
    const RouteComponent = () => {
      const pageProps = useSyncExternalStore(
        propsStore.subscribe,
        () => propsStore.get(p.pageId),
        () => propsStore.get(p.pageId),
      )
      return createElement(page, pageProps)
    }
    if (page.preload) {
      ;(RouteComponent as typeof RouteComponent & { preload?: () => void }).preload = page.preload
    }
    return createRoute({
      getParentRoute: () => rootRoute,
      path: toTanstackPath(p.path),
      component: RouteComponent,
    })
  })

  const routeTree = rootRoute.addChildren(pageRoutes)

  const router = createRouter({
    routeTree,
    history: ssrLocation
      ? createMemoryHistory({ initialEntries: [location] })
      : createBrowserHistory(),
    stringifySearch: rawStringifySearch,
    parseSearch: rawParseSearch,
    // Prefetch a route's JS on hover/focus of a link pointing at it. Without
    // this the split graph costs a request chain per navigation: HTML → entry
    // chunk → (only then) the route chunk, because the browser cannot know
    // which dynamic import a URL maps to until the entry has executed
    // (measured gap: ~137ms locally, one extra round trip on a real network).
    // 'intent' rather than 'render' keeps it off the critical path: nothing is
    // fetched for links the user never approaches.
    defaultPreload: 'intent',
    // 路由渲染错误的兜底组件。TanStack 默认是英文调试风的
    // "Something went wrong! Show Error"——field report 2026-11-23：blog 详情页
    // 裸崩（缺空态）时用户只看到这一句话，产品传自己的 PageError 覆盖。
    defaultErrorComponent,
    // 无匹配路由的兜底组件（产品通常用 '/*' 兜底路由；本项留给直接用
    // TanStack notFound 语义的消费方）。
    defaultNotFoundComponent,
    // Product providers that need the router context (useLocation/useNavigate
    // inside them) mount here — inside RouterProvider's context, around the
    // rendered match tree. props-on-nav 的桥也挂在这里（需要在 router 上下文
    // 内订阅 location），且要在产品 provider 内部之前——两者互不依赖。
    InnerWrap:
      loadProps || wrapInRouter
        ? ({ children }: { children: ReactElement }) => {
            const inner = loadProps
              ? createElement(
                  Fragment,
                  null,
                  createElement(PropsNavBridge, {
                    store: propsStore,
                    pages,
                    loadProps,
                    initialPageId,
                  }),
                  children,
                )
              : children
            return wrapInRouter ? wrapInRouter(inner) : inner
          }
        : undefined,
  })

  // [hydration parity，fragility register +1] Matches.js (1.170.45) 在客户端
  // 会给 MatchesInner 额外套一层根 Suspense（`(isServer ?? router.isServer)
  // || router.ssr ? MatchesInner : Suspense(...)` 的 else 分支），而 SSR 沙箱
  // （isServer server 变体）直通 MatchesInner。两侧因此只共享 Outlet 根路由
  // 那一对 `<!--$-->` 标记：客户端两层边界里，内层配不到服务端标记 →
  // React 19 判失配、#418 整树客户端重建 —— 预渲染 DOM 全部作废，LCP 退化为
  // 「等整条 JS 链执行完」（shuijing 生产实锤 2026-10-27：LCP 3.9s / element
  // render delay 2.5s，DEV React diff 指认 `<Suspense>` vs `<div>`）。
  //
  // 修法 = Matches 的 SSR 分支开关走 router.ssr 实例属性（注意不是
  // options.ssr——模块级 isServer=false 在客户端把 `isServer ?? router.isServer`
  // 短路，options 不参与；官方只在自己的 hydrate() 里赋 `{ manifest }`，但那条
  // 路需要 window.$_TSR 引导数据，与我们的 Go loader + props 脚本数据面无关）。
  // 两侧都赋：真实 SSR 沙箱 isServer=true 本就直通（赋值是无操作级保险），
  // 客户端（水合/SPA）靠它消除多余边界；同模块测试环境（无 isServer 别名）
  // 两侧也因此同构。manifest:undefined 对齐 Router 类型声明，同形于官方赋值；
  // Scripts/HeadContent 两个 `router.ssr?.manifest` 消费点本框架从不渲染。副作用
  // 面已全量枚举：canWrapInSuspense 在 root 路由两侧本就同为 false；MatchInner
  // 的 pending 分支只在 status pending 时触达（populateSync 强制 success，异步
  // 导航时 root 路由无 loader 也不受影响）。
  router.ssr = { manifest: undefined }

  populateSync(router)

  return createElement(RouterProvider, { router })
}

// ---------------------------------------------------------------------------
// Public assembler
// ---------------------------------------------------------------------------

/** Options of {@link tanstackAssembler}. */

// TanStack's default search serializer JSON-quotes digit-only strings
// (?mpage=%222%22); every react-router-era URL and every pagination surface
// expects ?mpage=2. The assembler wires the plain-string pair so ALL routers
// it creates round-trip query strings verbatim (the ui adapter's
// useSearchParamsCompat promises the same shape; keep both in sync).
export function rawStringifySearch(search: Record<string, unknown>): string {
  const params = new URLSearchParams()
  for (const [k, v] of Object.entries(search)) {
    if (v === undefined || v === null) continue
    params.set(k, String(v))
  }
  const s = params.toString()
  return s ? `?${s}` : ''
}

export function rawParseSearch(searchStr: string): Record<string, string> {
  const out: Record<string, string> = {}
  const s = searchStr.startsWith('?') ? searchStr.slice(1) : searchStr
  if (!s) return out
  // Deliberately NOT URLSearchParams.forEach / for..of: the renderx QuickJS
  // prelude shim implements only a subset (split-based decoding here matches
  // the shim's own semantics, '+' as space included) — the SSR bundle runs
  // this function inside the sandbox, where forEach does not exist.
  for (const pair of s.split('&')) {
    if (!pair) continue
    const eq = pair.indexOf('=')
    const rawK = eq < 0 ? pair : pair.slice(0, eq)
    const rawV = eq < 0 ? '' : pair.slice(eq + 1)
    out[decodeURIComponent(rawK.split('+').join(' '))] = decodeURIComponent(rawV.split('+').join(' '))
  }
  return out
}

export interface TanstackAssemblerOptions {
  /**
   * Wraps the rendered match tree inside the router context — where product
   * providers live when they (or their children) call useLocation /
   * useNavigate / useParams. Wired via TanStack's router `InnerWrap` option.
   * Must stay synchronous and side-effect-free: it runs during both SSR
   * renders and hydration.
   */
  wrapInRouter?: (children: ReactElement) => ReactElement
  /**
   * SPA 导航补 Loader props（见 LoadPageProps / createPropsLoader）。不传时
   * 行为与旧版逐字节一致：导航目标只能拿首屏 props，其余渲染空态。
   */
  loadProps?: LoadPageProps
  /**
   * 路由渲染错误的兜底组件。TanStack 默认组件是英文调试风的
   * "Something went wrong! Show Error"；产品应传入自己的错误页。
   */
  defaultErrorComponent?: ErrorRouteComponent
  /** 无匹配路由的兜底组件（多数产品用 '/*' 兜底路由，无需此项）。 */
  defaultNotFoundComponent?: NotFoundRouteComponent
}

/**
 * The TanStack Router RouteAssembler (the counterpart of
 * reactRouterAssembler in ./router-react-router). assemble() returns a mount
 * component that builds the router at render time — see TanstackRouterMount
 * for why the router cannot be built here (the SSR location is not an input
 * of the RouteAssembler seam).
 */
export function tanstackAssembler(opts?: TanstackAssemblerOptions): RouteAssembler {
  return {
    assemble(pages, propsByPageId) {
      return createElement(TanstackRouterMount, {
        pages,
        propsByPageId,
        wrapInRouter: opts?.wrapInRouter,
        loadProps: opts?.loadProps,
        defaultErrorComponent: opts?.defaultErrorComponent,
        defaultNotFoundComponent: opts?.defaultNotFoundComponent,
      })
    },
  }
}

// ---------------------------------------------------------------------------
// Public matcher (client matchPage)
// ---------------------------------------------------------------------------

/**
 * matchPage implementation for createClientEntry (the counterpart of
 * matchRoutePage): matches the pathname against the CLIENT's own route table
 * (path patterns are string literals — they survive minification, unlike the
 * component names pageId derives from) and returns the owning pageId, so the
 * hydration props script keys into the right page.
 *
 * Path patterns are the ORIGINAL table strings (':slug' syntax) — the same
 * values the SSR bundle's route JSON carries.
 *
 * Returns null when nothing but the root matched (hydrate's fallback ladder
 * takes over: embedded pageId -> warning).
 */
export function matchTanstackPage(pathname: string, pages: ReadonlyArray<PageSpec>): string | null {
  const rootRoute = createRootRoute({ component: () => null })
  const pageRoutes = pages.map((p) =>
    createRoute({
      getParentRoute: () => rootRoute,
      path: toTanstackPath(p.path),
      component: () => null,
    }),
  )

  const router = createRouter({
    routeTree: rootRoute.addChildren(pageRoutes),
    history: createMemoryHistory({ initialEntries: [pathname] }),
    stringifySearch: rawStringifySearch,
    parseSearch: rawParseSearch,
  })

  // route ids are assigned during processRouteTree (inside createRouter), so
  // the routeId -> pageId map must be built AFTER construction.
  const pageIdByRouteId = new Map<string, string>()
  pageRoutes.forEach((route, i) => pageIdByRouteId.set(route.id, pages[i]!.pageId))

  const matches = populateSync(router)
  // Walk from the leaf up: the deepest match that is one of OUR page routes.
  // (The root route itself is always matches[0] with routeId '__root__'.)
  for (let i = matches.length - 1; i >= 0; i--) {
    const hit = pageIdByRouteId.get(matches[i]!.routeId)
    if (hit) return hit
  }
  return null
}

// ---------------------------------------------------------------------------
// renderx sandbox affordances (constants mirrored by the Go render pipeline)
// ---------------------------------------------------------------------------

/**
 * QuickJS prelude addendum the renderx sandbox needs before a TanStack SSR
 * bundle can evaluate (PoC poc/prelude.go, shims 7 + 8):
 *
 * - URLSearchParams: router-core qss.js constructs one during EVERY router
 *   construction (parseLocation -> decode). The renderx DefaultPrelude has no
 *   URLSearchParams. Minimal but spec-shaped: '+ as space' on parse, repeat
 *   keys preserved, entries() returns a plain array (iterable in QuickJS
 *   without custom Symbol.iterator plumbing).
 * - AbortController: matchRoutesInternal constructs one per match; on the
 *   synchronous render path .signal/.abort() are only touched by the async
 *   load pipeline, which never runs — a construct-only stub suffices.
 *
 * Gated with typeof checks exactly like the rest of the DefaultPrelude, so a
 * future QuickJS that grows real Web APIs is untouched. Concatenate AFTER
 * renderx.DefaultPrelude (PoolOptions.Prelude = DefaultPrelude + this).
 *
 * FRAMEWORK NOTE: this string is mirrored into Go (example/internal/webrender)
 * because Go builds the engine prelude. If renderx grows a first-class
 * TanStack affordance, that mirror should become the framework's copy and
 * this constant should reference it — today the TS constant is canonical and
 * the Go side carries a drifted-on-purpose comment pointing here.
 */
export const PRELUDE_SHIMS = `
// ---- tanstack-router addendum (@ploykit/runtime/router-tanstack, PoC 2026-10-19) ----
// URLSearchParams: router-core qss.js decode/encode runs at every router
// construction (parseLocation). QuickJS has no Web Encoding API.
if (typeof globalThis.URLSearchParams === 'undefined') {
  globalThis.URLSearchParams = function URLSearchParams(init) {
    var self = this;
    self._m = new Map();
    function appendRaw(k, v) { var a = self._m.get(k) || []; a.push(String(v)); self._m.set(k, a); }
    self._appendRaw = appendRaw;
    if (typeof init === 'string') {
      var s = init.charAt(0) === '?' ? init.slice(1) : init;
      if (s) {
        s.split('&').forEach(function (pair) {
          if (!pair) return;
          var parts = pair.split('=');
          // '+' as space via split/join (NOT a regex literal): the Go render
          // pipeline mirrors this string as a raw-string literal, where a
          // backslash would double up and silently change the regex semantics.
          var k = decodeURIComponent((parts[0] || '').split('+').join(' '));
          var v = decodeURIComponent((parts[1] || '').split('+').join(' '));
          appendRaw(k, v);
        });
      }
    } else if (init && typeof init === 'object') {
      Object.keys(init).forEach(function (k) { appendRaw(k, init[k]); });
    }
  };
  globalThis.URLSearchParams.prototype.set = function (k, v) { this._m.set(k, [String(v)]); };
  globalThis.URLSearchParams.prototype.append = function (k, v) { this._appendRaw(k, v); };
  globalThis.URLSearchParams.prototype.get = function (k) {
    var vs = this._m.get(k);
    return vs && vs.length ? vs[0] : null;
  };
  globalThis.URLSearchParams.prototype.getAll = function (k) {
    var vs = this._m.get(k);
    return vs ? vs.slice() : [];
  };
  globalThis.URLSearchParams.prototype.has = function (k) { return this._m.has(k); };
  globalThis.URLSearchParams.prototype.delete = function (k) { this._m.delete(k); };
  globalThis.URLSearchParams.prototype.keys = function () {
    var out = [];
    this._m.forEach(function (vs, k) { out.push(k); });
    return out;
  };
  globalThis.URLSearchParams.prototype.values = function () {
    var out = [];
    this._m.forEach(function (vs, k) { vs.forEach(function (v) { out.push(v); }); });
    return out;
  };
  globalThis.URLSearchParams.prototype.forEach = function (fn, thisArg) {
    var self = this;
    this._m.forEach(function (vs, k) { vs.forEach(function (v) { fn.call(thisArg, v, k, self); }); });
  };
  globalThis.URLSearchParams.prototype.sort = function () {
    var self = this;
    var keys = [];
    this._m.forEach(function (vs, k) { keys.push(k); });
    keys.sort();
    var sorted = new Map();
    keys.forEach(function (k) { sorted.set(k, self._m.get(k)); });
    this._m = sorted;
  };
  globalThis.URLSearchParams.prototype.entries = function () {
    // plain array: iterable in QuickJS without custom Symbol.iterator plumbing
    var out = [];
    this._m.forEach(function (vs, k) { vs.forEach(function (v) { out.push([k, v]); }); });
    return out;
  };
  globalThis.URLSearchParams.prototype.toString = function () {
    var out = [];
    this._m.forEach(function (vs, k) { vs.forEach(function (v) { out.push(encodeURIComponent(k) + '=' + encodeURIComponent(v)); }); });
    return out.join('&');
  };
}
// AbortController: router-core matchRoutesInternal() constructs one per match;
// on the synchronous render path only the (never-running) async load pipeline
// touches .signal/.abort().
if (typeof globalThis.AbortController === 'undefined') {
  globalThis.AbortController = function AbortController() {
    this.signal = {
      aborted: false,
      reason: undefined,
      onabort: null,
      throwIfAborted: function () {},
      addEventListener: function () {},
      removeEventListener: function () {},
      dispatchEvent: function () { return false; },
    };
  };
  globalThis.AbortController.prototype.abort = function (reason) {
    this.signal.aborted = true;
    this.signal.reason = reason;
  };
}
// ---- end tanstack-router addendum ----
`

/**
 * esbuild aliases the SSR bundle build needs on top of
 * renderx.DefaultSSRAliases (PoC build.js):
 *
 * '@tanstack/router-core/isServer' -> the SERVER variant. With the default
 * (client, isServer=false) variant, `isServer ?? this.isServer` short-circuits
 * on the non-nullish false and evaluates `window?.origin` -> ReferenceError in
 * the QuickJS sandbox (window is deliberately never defined). The server
 * variant statically folds to isServer=true, so all browser probes are
 * dead-code eliminated or short-circuited, and Matches renders MatchesInner
 * without the Transitioner (which would call the forbidden async load()).
 * NOTE: the plain-default (client) resolution is the only broken one — the
 * 'development' variant (isServer = undefined) would also work via the same
 * fallthrough to `typeof document === "undefined"`.
 *
 * The value is a package-relative specifier: resolvable from any directory
 * that can resolve '@tanstack/router-core' itself. The Go render pipeline
 * mirrors this pair with an absolute node_modules path (see
 * example/internal/webrender).
 */
export const ESBUILD_ALIASES: Record<string, string> = {
  '@tanstack/router-core/isServer': '@tanstack/router-core/dist/esm/isServer/server.js',
}
