// TanStack Router adapter for @ploykit/runtime — the version-pinned fragility
// surface. Everything that couples ploykit's rendering contract to TanStack
// Router's non-public internals lives in THIS file and nowhere else, so a
// TanStack upgrade that renames an internal fails one test, not every product
// (PoC verdict "fragility register" item 1).
//
// Provenance: every internal touched here was verified against
// @tanstack/react-router 1.170.45 (+ @tanstack/router-core 1.171.38) by the
// renderx QuickJS PoC (GO with conditions, 2026-10-19). The pin in
// package.json is the lesson from that PoC: do not widen it to a caret
// without re-running the renderx gate.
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
 *
 * Contract:
 * - 200 with a JSON object body → the page's props.
 * - 204 / 404 → `undefined` (page has no loader / page not found): a settled
 *   answer that the caller caches and stops retrying.
 * - Any other non-2xx or a network/JSON failure → throws, so the caller can
 *   retry on a later navigation instead of branding the page permanently
 *   prop-less after one transient blip.
 */
export function createPropsLoader(endpoint: string = PROPS_ENDPOINT): LoadPageProps {
  return async (pathname) => {
    const sep = endpoint.includes('?') ? '&' : '?'
    const res = await fetch(`${endpoint}${sep}path=${encodeURIComponent(pathname)}`, {
      headers: { Accept: 'application/json' },
      credentials: 'same-origin',
    })
    if (res.status === 204 || res.status === 404) return undefined
    if (!res.ok) {
      throw new Error(`[ploykit/runtime] props fetch failed for ${pathname}: HTTP ${res.status}`)
    }
    const body = (await res.json()) as { props?: unknown }
    return body && typeof body.props === 'object' && body.props !== null
      ? (body.props as Record<string, unknown>)
      : undefined
  }
}

/** Canonical cache key for one rendered page: the pathname. Parameter routes
 * share one pageId (`/blog/a` and `/blog/b` are both `blog-post`), so keying
 * by pageId alone replays the previous article's props (and its
 * canonical/og/JSON-LD) on the new URL. The search string is deliberately NOT
 * part of the key: props are loaded per pathname (`LoadPageProps(pathname)`,
 * renderx.PropsHandler reads only `?path=`), so a query-only change reuses the
 * cached props instead of blanking the page and refetching the identical body. */
function propsKey(pathname: string): string {
  return pathname
}

/** Split the recorded location string into pathname and search (`?…`, no hash). */
function splitLocation(location: string): { pathname: string; search: string } {
  const noHash = location.split('#')[0] ?? ''
  const q = noHash.indexOf('?')
  if (q < 0) return { pathname: noHash || '/', search: '' }
  return { pathname: noHash.slice(0, q) || '/', search: noHash.slice(q) }
}

/** pathname(+search) → props store: hydrated props are the initial values;
 * SPA navigation tops it up through loadProps. Route components subscribe with
 * useSyncExternalStore, so props arriving after navigation re-render in place,
 * independent of TanStack's loader/hydration path. Initial render/hydration is
 * byte-identical to before: getServerSnapshot reads the same initial map. */
interface PagePropsStore {
  get(key: string): object | undefined
  subscribe(listener: () => void): () => void
  ensure(pageId: string, key: string, pathname: string, load: LoadPageProps): void
}

function createPagePropsStore(
  initial?: Record<string, unknown>,
  initialKey?: string,
  initialPageId?: string | null,
): PagePropsStore {
  const props = new Map<string, object>()
  if (initial && initialKey && initialPageId) {
    const value = initial[initialPageId]
    // Hydrated props belong to the initial location only; caching them under
    // pageId would replay them on another parameter instance.
    if (value && typeof value === 'object') props.set(initialKey, value as object)
  }
  // settled: fetched-but-empty or failed. A failed key stays retryable on the
  // next visit; a no-loader key is final for the session.
  const settled = new Set<string>()
  const failed = new Set<string>()
  const inflight = new Set<string>()
  const listeners = new Set<() => void>()
  const notify = () => {
    for (const listener of listeners) listener()
  }
  return {
    get: (key) => props.get(key),
    subscribe(listener) {
      listeners.add(listener)
      return () => {
        listeners.delete(listener)
      }
    },
    ensure(_pageId, key, pathname, load) {
      // Cache/inflight isolation is per URL key: concurrent navigations between
      // two parameter instances must not let the older response win the slot.
      if (props.has(key) || inflight.has(key)) return
      if (settled.has(key) && !failed.has(key)) return
      inflight.add(key)
      load(pathname)
        .then((next) => {
          inflight.delete(key)
          failed.delete(key)
          if (next && typeof next === 'object') {
            props.set(key, next)
          } else {
            settled.add(key)
          }
          notify()
        })
        .catch((err) => {
          inflight.delete(key)
          // A transient network/5xx stays retryable on the next visit, but the
          // route must not stay blank while the user sits on it: release the
          // page with undefined props (its own empty state) and notify.
          failed.add(key)
          settled.add(key)
          console.error('[ploykit/runtime] loadProps(%s) failed: %o', pathname, err)
          notify()
        })
    },
  }
}

/** Watches SPA navigation and tops up missing Loader props. Only the initial
 * hydrated location is skipped (its props came from the props script) — every
 * later navigation (including returning to the same pageId with a different
 * parameter or back to the initial route) is fetched by URL key. */
function PropsNavBridge({
  store,
  pages,
  loadProps,
  initialKey,
}: {
  store: PagePropsStore
  pages: ReadonlyArray<PageSpec>
  loadProps: LoadPageProps
  initialKey: string | null
}) {
  const current = useRouterState({ select: (s) => s.location.pathname })
  const skippedInitial = useRef(false)
  useEffect(() => {
    const pathname = current
    const key = propsKey(pathname)
    const pageId = matchTanstackPage(pathname, pages)
    if (!pageId) return
    if (!skippedInitial.current) {
      skippedInitial.current = true
      if (key === initialKey) return
    }
    store.ensure(pageId, key, pathname, loadProps)
  }, [current, pages, store, loadProps, initialKey])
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
  /** Fills props on SPA navigation (see the props-on-navigation notes at the top of this file). */
  loadProps?: LoadPageProps
  /** Route render error fallback; omit to keep TanStack default (English debug UI; products should override). */
  defaultErrorComponent?: ErrorRouteComponent
  /** No-match route fallback; unnecessary when the product defines a '/*' catch-all route. */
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
  const initial = splitLocation(location)
  const initialKey = propsKey(initial.pathname)
  const initialPageId = matchTanstackPage(initial.pathname, pages)

  // props store: one per SSR render, one per client session. Initial props come from the
  // props script; missing SPA navigations are filled by loadProps (see notes above).
  const storeRef = useRef<PagePropsStore | null>(null)
  if (!storeRef.current) storeRef.current = createPagePropsStore(propsByPageId, initialKey, initialPageId)
  const propsStore = storeRef.current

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
      const key = useRouterState({ select: (s) => propsKey(s.location.pathname) })
      const pageProps = useSyncExternalStore(
        propsStore.subscribe,
        () => propsStore.get(key),
        () => propsStore.get(key),
      )
      // Render with undefined props while a loader-backed key is pending or
      // failed: the page owns its loading/empty state. Returning null here
      // caused a permanent blank screen when a props fetch failed (the route
      // never re-rendered after the rejected promise settled).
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
    // Fallback component for route render errors. TanStack default is the English
    // debug-style "Something went wrong! Show Error" — field report 2026-11-23: blog
    // detail pages crashed bare (missing empty state) and users only saw that sentence;
    // products pass their own PageError to override.
    defaultErrorComponent,
    // Fallback component for no-match routes (products usually use a '/*' catch-all
    // route; this is for consumers using TanStack notFound semantics directly).
    defaultNotFoundComponent,
    // Product providers that need the router context (useLocation/useNavigate
    // inside them) mount here — inside RouterProvider's context, around the
    // rendered match tree. The props-on-nav bridge is also mounted here (it needs to
    // subscribe to location within router context) and must sit before product
    // providers — the two do not depend on each other.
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
                    initialKey,
                  }),
                  children,
                )
              : children
            return wrapInRouter ? wrapInRouter(inner) : inner
          }
        : undefined,
  })

  // [hydration parity, fragility register +1] Matches.js (1.170.45) wraps
  // MatchesInner in an extra root Suspense on the client
  // (`(isServer ?? router.isServer) || router.ssr ? MatchesInner : Suspense(...)`),
  // while the SSR sandbox (isServer server variant) renders MatchesInner directly.
  // The two sides therefore only share the Outlet root route's pair of `<!--$-->`
  // markers: on the client the inner boundary cannot match the server marker, so
  // React 19 treats it as a mismatch and rebuilds the whole tree (#418), wiping the
  // prerendered DOM and regressing LCP to "wait for the whole JS chain" (shuijing
  // production field report 2026-10-27: LCP 3.9s / element render delay 2.5s; DEV
  // React diff pointed at `<Suspense>` vs `<div>`).
  //
  // Fix: drive Matches' SSR branch from the router.ssr instance property (not
  // options.ssr — module-level isServer=false short-circuits
  // `isServer ?? router.isServer` on the client, and options is not consulted; the
  // official hydrate() only assigns `{ manifest }`, but that path requires
  // window.$_TSR bootstrap data and is unrelated to our Go loader + props script
  // data plane). Set it on both sides: the real SSR sandbox has isServer=true so
  // the assignment is a no-op safeguard; the client (hydration/SPA) relies on it to
  // drop the extra boundary; same-module test environments (no isServer alias) are
  // isomorphic as well. manifest:undefined matches the Router type declaration,
  // mirroring the official assignment; the Scripts/HeadContent consumers of
  // `router.ssr?.manifest` are never rendered by this framework. Side-effect
  // inventory: canWrapInSuspense is already false on both root routes; MatchInner's
  // pending branch is only reachable when status is pending (populateSync forces
  // success; async navigation is unaffected because the root route has no loader).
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

/**
 * Decode one query-string component ('+' as space, percent-decoding) without
 * throwing on malformed escapes. A stray '%' or truncated UTF-8 sequence
 * (?q=100%, ?q=%E0%A4%A) must never take down the router render / SSR pass —
 * keep the raw text instead of throwing URIError.
 */
function safeDecodeComponent(raw: string): string {
  const s = raw.split('+').join(' ')
  try {
    return decodeURIComponent(s)
  } catch {
    return s
  }
}

function setOwn(out: Record<string, string>, key: string, value: string): void {
  // defineProperty instead of `out[key] = ...`: a `?__proto__=x` pair would hit
  // the inherited setter and silently vanish (or mutate the prototype) on a
  // plain object literal.
  Object.defineProperty(out, key, { value, enumerable: true, writable: true, configurable: true })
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
    setOwn(out, safeDecodeComponent(rawK), safeDecodeComponent(rawV))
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
   * Fills Loader props on SPA navigation (see LoadPageProps / createPropsLoader). When
   * omitted, behavior is byte-identical to the old path: navigation targets only have
   * initial props and render an empty state otherwise.
   */
  loadProps?: LoadPageProps
  /**
   * Fallback component for route render errors. The TanStack default is the English
   * debug-style "Something went wrong! Show Error"; products should pass their own
   * error page.
   */
  defaultErrorComponent?: ErrorRouteComponent
  /** No-match route fallback (most products use a '/*' catch-all route and need nothing here). */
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
    function safeDecode(s) { try { return decodeURIComponent(s); } catch (e) { return s; } }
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
          var k = safeDecode((parts[0] || '').split('+').join(' '));
          var v = safeDecode((parts[1] || '').split('+').join(' '));
          appendRaw(k, v);
        });
      }
    } else if (Array.isArray(init)) {
      // Sequence of [name, value] pairs (the other spec-shaped init form).
      init.forEach(function (pair) {
        if (pair && pair.length >= 2) appendRaw(pair[0], pair[1]);
      });
    } else if (init && typeof init === 'object') {
      // URLSearchParams (spec: copy its entries) must not be enumerated as a
      // plain object: its own enumerable internals would become query keys.
      if (typeof init.forEach === 'function') {
        init.forEach(function (v, k) { appendRaw(k, v); });
      } else {
        Object.keys(init).forEach(function (k) { appendRaw(k, init[k]); });
      }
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
