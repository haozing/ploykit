import { createElement, type ComponentType, type ReactElement } from 'react'

/**
 * Page handle for route-level code splitting: wraps a dynamic import into a
 * component that can go straight into the route table, so the browser downloads
 * its chunk only when the route is actually entered.
 *
 * Why we need this instead of plain `React.lazy`:
 *
 * - **Stable pageId**. `routeTable()` derives pageId from the component name
 *   (`BlogPost` -> `blog-post`), while `React.lazy()` returns an object with no
 *   `name`; without `displayName` every lazy page would degrade to an anonymous
 *   name with `-2/-3` suffixes, decoupling pageId from component identity and
 *   robbing Go-side reconciliation and props injection of a readable anchor.
 * - **Preloadable**. Under `defaultPreload: 'intent'`, TanStack Router calls
 *   `route.options.component.preload()` (router-core's routeNeedsLoad recognizes
 *   this hook) and waits on its return value for preloading to finish. React.lazy
 *   exposes no preload entry point, so we add one and memoize the import promise,
 *   letting preload and first render share the same network request.
 * - **Retryable on failure**. React.lazy permanently caches a rejection on its
 *   payload; later renders throw the cached error without calling the loader
 *   again -- a single transient network failure dooms the route for the whole
 *   session and makes the error boundary's Retry useless. Here we own the loading
 *   state machine: on rejection we throw the error to the error boundary once,
 *   then reset the state to idle, so an error-boundary reset / re-entering the
 *   route really calls load() again.
 *
 * Constraint (documented rather than enforced at runtime): lazy pages are only for
 * `render: 'csr'`. Pages with `render: 'static'` render synchronously in the SSR
 * sandbox, and renderToString will not wait for a promise -- static pages must stay
 * sync imports (the platform side asserts against suspended markers in the output).
 */

/**
 * Chunk-fetch failure self-healing (deploy-window recovery).
 *
 * Scenario: a new deploy rotates and deletes the old hashed chunks; a tab left
 * open on an old session first enters a lazy route when the `import()` chunk is
 * gone, or the request hits a binary restart window (reverse proxy 502 / connection
 * reset). The browser reports "Failed to fetch dynamically imported module", the
 * error boundary takes over -- the user faces a hard failure and must manually
 * reload to recover.
 *
 * Self-healing: once a "fetch-type" failure (not a module evaluation error) is
 * recognized, the whole page calls `location.reload()` once. The reload gets the
 * new shell (guaranteed fresh HTML when the server sets `Cache-Control: no-cache`),
 * referencing the new chunk hashes, and the route loads normally -- usually before
 * the error boundary can paint.
 *
 * Loop protection: sessionStorage records the last reload timestamp; another
 * failure within the cooldown window does not reload again (the origin really is
 * broken or the network is down, and reloading would loop forever; hand the error
 * to the error boundary to report). If sessionStorage is unavailable (private mode
 * etc.), degrade to not reloading.
 *
 * Why inside lazyPage rather than a global `vite:preloadError` listener: every
 * route-level dynamic import in the app goes through here (including TanStack
 * intent preload -- the preload path swallows errors, but the inner catch fires
 * first so the reload still happens), with no new public API; failures that do not
 * look like "Failed to fetch ..." (module evaluation errors etc.) do not match and
 * do not reload, and are reported by the error boundary.
 */
const CHUNK_FETCH_ERROR_RE =
  /failed to fetch dynamically imported module|importing a module script failed|error loading dynamically imported module/i
const RELOAD_AT_KEY = 'ploykit:lazyPage:chunkReloadAt'
const RELOAD_COOLDOWN_MS = 10_000

function isChunkFetchError(err: unknown): boolean {
  return err instanceof Error && CHUNK_FETCH_ERROR_RE.test(err.message)
}

function reloadForChunkFetchError(): void {
  if (typeof window === 'undefined') return
  try {
    // null (never reloaded) must fall into the "reloadable" branch -- Number(null) is 0 and finite,
    // so calling Number() directly would misjudge the first failure as inside the cooldown (a boundary case exposed by tests).
    const raw = window.sessionStorage.getItem(RELOAD_AT_KEY)
    const prev = raw === null ? NaN : Number(raw)
    if (Number.isFinite(prev) && Date.now() - prev < RELOAD_COOLDOWN_MS) return
    window.sessionStorage.setItem(RELOAD_AT_KEY, String(Date.now()))
  } catch {
    // sessionStorage unavailable (private mode / storage disabled): do not reload; the error boundary handles it
    return
  }
  window.location.reload()
}

export type LazyPageComponent<P = any> = ComponentType<P> & {
  displayName?: string
  /** Warm the route chunk (TanStack `defaultPreload: 'intent'`). Never rejects. */
  preload: () => Promise<unknown>
}

interface ModuleState {
  status: 'idle' | 'pending' | 'ready' | 'error'
  promise?: Promise<{ default: ComponentType<any> }>
  module?: { default: ComponentType<any> }
  error?: unknown
}

export function lazyPage(
  name: string,
  load: () => Promise<{ default: ComponentType<any> }>,
): LazyPageComponent {
  let state: ModuleState = { status: 'idle' }

  const start = () => {
    if (state.status === 'pending' && state.promise) return state.promise
    if (state.status === 'ready' && state.module) return Promise.resolve(state.module)
    const promise = load()
      .then((mod) => {
        state = { status: 'ready', module: mod }
        return mod
      })
      .catch((err: unknown) => {
        state = { status: 'error', error: err }
        // Self-healing precedes error propagation: the reload instruction fires here, then the error goes to the error boundary.
        if (isChunkFetchError(err)) reloadForChunkFetchError()
        throw err
      })
    state = { status: 'pending', promise }
    return promise
  }

  function LazyPage(props: Record<string, unknown>): ReactElement {
    if (state.status === 'ready' && state.module) {
      return createElement(state.module.default, props)
    }
    if (state.status === 'error') {
      const err = state.error
      // Reset AFTER this render unwinds so the throw still reaches the error
      // boundary, while the next mount (boundary reset / route re-entry)
      // starts a fresh load instead of replaying the cached error forever.
      Promise.resolve().then(() => {
        if (state.status === 'error') state = { status: 'idle' }
      })
      throw err
    }
    if (state.status === 'idle') start()
    // Suspense protocol: yield the in-flight promise.
    throw state.promise
  }
  LazyPage.displayName = name
  // Return the promise so TanStack's preload path can wait for completion; swallow errors
  // here (preload is best-effort; the real failure is thrown during render and handed
  // to the error boundary, so throwing early here only creates one unhandled rejection nobody consumes).
  ;(LazyPage as LazyPageComponent).preload = () =>
    start().catch(() => {
      // A failed preload must not poison the next render: no render has
      // surfaced this error yet, so reset instead of replaying it from cache.
      // The render path then starts a fresh load (an intent preload that hit a
      // blip must not turn the following click into an error-boundary flash).
      if (state.status === 'error') state = { status: 'idle' }
      return undefined
    })
  return LazyPage as LazyPageComponent
}
