
export type {
  DirectiveKind,
  DirectivePayload,
  Directive,
  HeadEntry,
  StatusPayload,
  PloykitHost,
} from './types'
export { emitDirective } from './browser'
export { installDomCompatGuard } from './dom-compat'


// The route source of truth and the hydration/SSR entry factories are router-agnostic:
// this barrel imports no concrete router. The react-router assembler/matcher lives in the
// @ploykit/runtime/router-react-router subpath (reactRouterAssembler / matchRoutePage) and is injected explicitly by RR consumers.
// matchPageByPath is the zero-router-dependency default matcher (the second rung of the
// hydration fallback ladder), so it is safe to export from this barrel.
export type {
  RenderMode,
  HydrateMode,
  RouteSpec,
  RouteTableInput,
  PageSpec,
  RouteAssembler,
  RouteTable,
} from './routes'
export { matchPageByPath } from './match'
export { lazyPage } from './lazy'
export type { SsrEntryOptions, SsrEntry } from './server'
export type { ClientEntryOptions, HydratePayload } from './hydrate'
