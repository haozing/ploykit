
import { type ComponentType, type ReactElement } from 'react'


export type RenderMode = 'static' | 'csr'


/**
 * "Does this server-rendered HTML still need JS afterwards" -- a second axis
 * orthogonal to render.
 *
 * - `load` (default): inject the props script + client entry and hydrate in the
 *   browser (current behavior).
 * - `none`: inject neither; the HTML is final and the page ships zero JS. Only valid
 *   for `render: 'static'` (CSR pages have no hydration concept, so declaring none
 *   means they never mount -- a configuration error).
 *
 * The criterion is "what does hydration buy": purely presentational, stateless pages
 * whose navigation is just <a href> (landing pages / declarative content pages) only
 * gain route interception from hydration at the cost of the whole client entry bundle;
 * as soon as a page uses useState/useEffect/onClick, it must be `load`.
 */
export type HydrateMode = 'none' | 'load'


export interface RouteSpec {

  component: ComponentType<any>

  render?: RenderMode

  hydrate?: HydrateMode
}


export type RouteTableInput = Record<string, RouteSpec>


export interface PageSpec {
  path: string

  pageId: string
  render: RenderMode
  hydrate: HydrateMode
  component: ComponentType<any>
}


// Route-tree assembly seam (router-agnostic): routeTable only handles pageId
// derivation and the route source of truth; "how to assemble pages into a renderable
// element tree" is injected by the consumer. The react-router implementation lives in
// the @ploykit/runtime/router-react-router subpath (reactRouterAssembler); consumers
// of other routers such as TanStack Router implement this interface themselves -- that
// the main entry's module graph free of any concrete router (orkome: TanStack consumers could not even enter the hooks barrel, because the runtime value import was infected by react-router).
export interface RouteAssembler {

  // Assemble the full route tree; propsByPageId injects props into the corresponding page
  // component by pageId (the SSR/hydration data channel, see hydrate.ts). minwin: no call site
  // needs single-page assembly today, so there is no pageElement -- add it when needed (minimal wins).
  assemble(pages: PageSpec[], propsByPageId?: Record<string, unknown>): ReactElement
}


export interface RouteTable {
  pages: PageSpec[]

  routes(propsByPageId?: Record<string, unknown>): ReactElement

  toJSON(): string
}



const CAMEL_BOUNDARY = /([a-z0-9])([A-Z])/g

function kebab(s: string): string {
  return s
    .replace(CAMEL_BOUNDARY, '$1-$2')
    .replace(/[^a-zA-Z0-9-]+/g, '-')
    .replace(/-{2,}/g, '-')
    .replace(/^-+|-+$/g, '')
    .toLowerCase()
}

function componentName(c: ComponentType<any>): string {




  return (c && (c.displayName || c.name)) || ''
}


function pathSlug(path: string): string {
  return kebab(path.split('/').filter((s) => s && !s.startsWith(':')).join('-')) || 'root'
}

// assembler is required (no default implementation): a default would statically import
// react-router and re-couple the main entry's module graph to a concrete router -- contradicting the purpose of this seam; RR consumers pass it explicitly.
// reactRouterAssembler（@ploykit/runtime/router-react-router）。
export function routeTable(input: RouteTableInput, assembler: RouteAssembler): RouteTable {

  const pages: PageSpec[] = []
  const used = new Set<string>()
  for (const [path, spec] of Object.entries(input)) {
    const render = spec.render ?? 'csr'
    const hydrate = spec.hydrate ?? 'load'
    // Configuration errors explode while building the table (build/start failure) instead
    // of being deferred to render time: CSR pages have no hydration anyway, and declaring none only produces a page that never mounts.
    if (hydrate === 'none' && render !== 'static') {
      throw new Error(
        `[ploykit/runtime] 路由 ${path} 声明了 hydrate: 'none' 但 render=${render}；` +
          `只有 render: 'static' 的页面可以跳过水合（CSR 页必须挂载才有内容）`,
      )
    }
    const base = kebab(componentName(spec.component)) || pathSlug(path) || 'page'
    let pageId = base
    for (let n = 2; used.has(pageId); n++) pageId = `${base}-${n}`
    used.add(pageId)
    pages.push({ path, pageId, render, hydrate, component: spec.component })
  }

  return {
    pages,
    routes(propsByPageId) {
      return assembler.assemble(pages, propsByPageId)
    },
    toJSON() {
      return JSON.stringify(pages.map(({ path, pageId, render, hydrate }) => ({ path, pageId, render, hydrate })))
    },
  }
}
