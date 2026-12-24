
import type { ReactElement } from 'react'
import { createRoot, hydrateRoot } from 'react-dom/client'
import { installDomCompatGuard } from './dom-compat'
import { matchPageByPath } from './match'
import type { PageSpec, RouteTable } from './routes'


export const PROPS_SCRIPT_ID = '__PLOYKIT_PROPS__'


export function serializeProps(props: unknown): string {
  return JSON.stringify(props ?? null).replace(/</g, '\\u003c')
}

export interface HydratePayload {
  pageId: string
  props: unknown
}

// This package does not depend on vite (not even in devDependencies). The DEV probe
// reads through a local intersection-type assertion and deliberately avoids `declare global` --
// that would collide with the consumer's vite/client type declaration
// (ImportMeta.env: ImportMetaEnv) when merging the same-named member. Cache only import.meta
// itself and read .env at the call site: vitest's import.meta.env is a mutable proxy
// (vi.stubEnv must still work after import), so snapshotting .env at module top level freezes
// the values. Under vite semantics the dev server is true and a production build is false; non-vite consumers bundling see `import.meta.env` as undefined -> falsy, so the assertion stays off.
const importMeta = import.meta as ImportMeta & {
  readonly env?: { readonly DEV?: boolean }
}

// Dev-time pageId drift assertion (audit §3.5-1): both route tables derive pageId
// independently (the SSR bundle and the client bundle are two separate builds, and
// component names/displayNames may differ between them -- typically production
// compression mangles only the client side, or component renames are not synced
// on both sides), so a drifted props script embeds an SSR pageId the client table cannot find.
// The hydration fallback ladder already matches props by pathname, so props are not
// lost and the drift has zero symptoms in the browser -- but it means the "embedded pageId"
// fallback track is completely broken (if pathname matching also misses -- basename-style
// URLs, non-standard pattern syntax -- the page silently loses props), and drift during dev
// is almost always a naming accident (Login vs RegisterPage typo) rather than a legitimate
// compression effect (the latter happens only in production builds). So we log it once
// with console.error only under import.meta.env.DEV (vite semantics: true on the dev
// server, false in production builds; non-vite consumers have the key undefined -> falsy,
// no false positives), naming both pageIds and the fix (align component names/displayName on both sides, or pass lazyPage's name argument).
// It only makes sense to say "drifted but recovered" when ladder level 2 matches (pathname match succeeded) -- level 3 means pageIds already matched, and level 4 (both missing) has its own hydration-miss event, so don't repeat it here.
function warnPageIdDriftIfDev(pathname: string, hydrated: HydratePayload, matchedPageId: string): void {
  if (!importMeta.env?.DEV) return
  console.error(
    '[ploykit/runtime] pageId 漂移：SSR props 脚本内嵌 pageId "%s" 不在客户端路由表中，pathname "%s" 经路径匹配解析到 "%s"。' +
      'props 本次已按路径匹配送达，但内嵌 pageId 兜底轨已失效（pathname 也匹配不上时会静默丢 props）。' +
      '请把两侧路由表的组件名/displayName 对齐（lazyPage(name, ...) 的 name 参数两侧传同一字面量）。',
    hydrated.pageId,
    pathname,
    matchedPageId,
  )
}


export function readPropsScript(doc: Document = document): HydratePayload | null {
  const el = doc.getElementById(PROPS_SCRIPT_ID)
  if (!el || !el.textContent) return null
  const pageId = el.getAttribute('data-page-id')
  if (!pageId) return null
  let parsed: unknown
  try {
    parsed = JSON.parse(el.textContent)
  } catch (err) {
    
    
    
    
    
    
    console.error('[ploykit/runtime] props script JSON 解析失败，回退 SPA 挂载', err)
    return null
  }
  
  
  
  
  return { pageId, props: parsed ?? undefined }
}

export interface ClientEntryOptions {

  routes: RouteTable

  mount: (children: ReactElement) => ReactElement

  container?: HTMLElement | null

  // OPTIONAL override for pathname → owning pageId resolution. The built-in
  // default (matchPageByPath) already understands the standard routeTable /
  // PageSpec pattern syntax (`:param` and a trailing `*`), so products do not
  // need to wire a matcher at all. Pass an override only when the router's
  // route semantics differ from that syntax or when the URL does not spell
  // the bare route path (e.g. an app base path): the consumer implementation
  // (react-router's matchRoutePage, TanStack's matchTanstackPage, or a custom
  // one) runs FIRST and its non-null result wins. A null result falls through
  // to the default matcher, then to the embedded-pageId fallback.
  matchPage?: (pathname: string, pages: PageSpec[]) => string | null
}

// Resolve the page that owns the SSR payload. The ladder, in order:
//
// 1. Consumer `matchPage` override (non-null result wins).
// 2. Default `matchPageByPath`: route path patterns are string literals, so
//    they survive client-bundle minification and are identical in the SSR and
//    client bundles — unlike pageIds derived from component display names,
//    which production minification mangles in the client bundle only (pageId
//    is derived from component display names via routeTable). Matching the
//    current URL against the client table itself therefore works by default,
//    with no router library and no consumer wiring.
// 3. Legacy embedded-pageId keying: for non-minified bundles (or setups where
//    the URL does not spell the bare route path) the client pageId still
//    agrees with the SSR-embedded one.
// 4. Genuine mismatch: emit a structured `ploykit:hydration-miss` browser
//    event (for server-side/monitoring capture) plus one console.error, then
//    mount WITHOUT props. Loader-driven pages — pages that render only their
//    loader props and never fetch client-side — render EMPTY in this case;
//    that is exactly why the event exists (a console-only signal is invisible
//    outside the browser).
function propsForHydration(
  table: RouteTable,
  hydrated: HydratePayload,
  matchPage?: (pathname: string, pages: PageSpec[]) => string | null,
  doc?: Document,
): Record<string, unknown> | undefined {
  const pathname = doc?.defaultView?.location?.pathname ?? window.location.pathname
  if (matchPage) {
    const pageId = matchPage(pathname, table.pages)
    // Only accept an override result that actually names a page in this
    // table — otherwise the props would silently vanish (no route reads the
    // key) instead of falling through to the matcher/embedded ladder and the
    // hydration-miss event.
    if (pageId && table.pages.some((p) => p.pageId === pageId)) {
      return { [pageId]: hydrated.props }
    }
  }
  const defaultPageId = matchPageByPath(pathname, table.pages)
  if (defaultPageId) {
    if (defaultPageId !== hydrated.pageId && !table.pages.some((p) => p.pageId === hydrated.pageId)) {
      warnPageIdDriftIfDev(pathname, hydrated, defaultPageId)
    }
    return { [defaultPageId]: hydrated.props }
  }
  if (table.pages.some((p) => p.pageId === hydrated.pageId)) {
    return { [hydrated.pageId]: hydrated.props }
  }
  console.error(
    '[ploykit/runtime] props script present but no route matched "%s" (embedded pageId "%s" not in the client route table); mounting without props — loader-driven pages will render empty; dispatched "ploykit:hydration-miss" for monitoring',
    pathname,
    hydrated.pageId,
  )
  if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
    if (typeof CustomEvent !== 'undefined') {
      window.dispatchEvent(
        new CustomEvent('ploykit:hydration-miss', {
          detail: { pathname: window.location.pathname, embeddedPageId: hydrated.pageId },
        }),
      )
    }
  }
  return undefined
}

export function createClientEntry({
  routes: table,
  mount,
  container,
  matchPage,
}: ClientEntryOptions): void {
  installDomCompatGuard()
  const rootEl = container ?? document.getElementById('root')
  if (!rootEl) throw new Error('[ploykit/runtime] 未找到挂载点 #root')
  const doc = rootEl.ownerDocument ?? document
  const hydrated = readPropsScript(doc)
  if (hydrated) {

    hydrateRoot(rootEl, mount(table.routes(propsForHydration(table, hydrated, matchPage, doc))))
    return
  }

  createRoot(rootEl).render(mount(table.routes()))
}
