# @ploykit/runtime

React SSR / prerender bridge: `hydrate` (client hydration), `server` (streaming render), `routes` (the `routeTable` contract) and `browser` helpers.

## Router stack binding (compile-time, non-optional peer)

`react-router` is a **value import** (`Routes` / `Route` participate in runtime rendering in `routes.ts`), not a type-only dependency — `react-router: ^7` in `peerDependencies` is therefore mandatory: installing this package requires react-router.

**Products using their own router stack** (e.g. @tanstack/react-router) **must not install this package**: consume `@ploykit/client` (request layer) and `@ploykit/hooks` (state layer) directly; both have zero dependency on the router stack. The correct response to the "missing peer react-router" install warning is not installing this package, not adding an unused router stack.

## Browser compatibility and structured data

- `installDomCompatGuard()` (root entry export): automatic browser translation can move text nodes out of React's node tree, making commit-phase `removeChild`/`insertBefore` throw `NotFoundError` (React #11538). The guard turns parent-mismatch calls into safe no-ops; it is idempotent and a no-op under SSR / QuickJS. `createClientEntry` installs it automatically; custom `createRoot` entries call it once explicitly.
- JSON-LD: `emitDirective('head', [{ tag: 'script', attrs: { type: 'application/ld+json' }, children: '<json>' }])` upserts a singleton on the browser side (hydration adopts the SSR element, SPA navigation replaces `textContent` in place, empty content removes it), matching renderx's head allowlist exception; day-to-day use `useJsonLd()` from `@ploykit/hooks`.
