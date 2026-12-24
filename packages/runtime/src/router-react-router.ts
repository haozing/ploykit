
import { createElement } from 'react'
import { matchRoutes, Route, Routes } from 'react-router'
import type { PageSpec, RouteAssembler } from './routes'


// Runtime implementation exclusive to react-router, all concentrated in this subpath
// (@ploykit/runtime/router-react-router). The main entry @ploykit/runtime's module
// graph stays router-agnostic: consumers such as TanStack Router can import the
// barrel directly, while RR consumers pull the assembler/matcher from here and inject them.


export function reactRouterAssembler(): RouteAssembler {
  return {
    assemble(pages, propsByPageId) {
      return createElement(
        Routes,
        null,
        pages.map((p) =>
          createElement(Route, {
            key: p.path,
            path: p.path,
            element: createElement(p.component, propsByPageId?.[p.pageId]),
          }),
        ),
      )
    },
  }
}


// react-router implementation of matchPage (for createClientEntry's matchPage option):
// use matchRoutes to match the current pathname against the client's own route table and
// return the leaf pageId. Path patterns are string literals and stay consistent on both
// sides after minification -- this is the basis of fix #17 (component names get minified, paths do not).
// Return null on no match (hydrate's fallback ladder takes over: embedded pageId -> warning).
export function matchRoutePage(pathname: string, pages: PageSpec[]): string | null {
  const matches = matchRoutes(
    pages.map((p) => ({ path: p.path, id: p.pageId })),
    pathname,
  )
  const leaf = matches && matches[matches.length - 1]
  return (leaf && leaf.route.id) || null
}
