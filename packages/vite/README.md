# @ploykit/vite

Vite integration layer: packages React/lucide chunk grouping, dependency dedupe, and product shared-module grouping into a reusable preset, so products do not have to hand-write `manualChunks` and risk chunk cycles.

## Why it exists

Vite's `manualChunks` matches module ids. A common but dangerous pattern is:

```ts
manualChunks(id) {
  if (id.includes('react')) return 'react'   // wrong
  if (id.includes('node_modules')) return 'vendor'
}
```

`id.includes('react')` also matches `react-dom`, `@tanstack/react-router`, `@base-ui/react`, `lucide-react`, `react-is`, and so on. The `react` chunk then contains packages that depend on `vendor`, while `vendor` depends on React — a chunk cycle. Rollup's initialization order is scrambled and React's CJS wrapper runs before `exports` exists, which fails in the browser with:

```
Cannot set properties of undefined (setting 'Activity')
```

`Activity` is a React 19 export, not a lucide icon. This is not React refusing to split — the matcher is too broad.

Another common issue is putting **all** `node_modules` into a single `vendor` chunk:

```ts
if (id.includes('node_modules')) return 'vendor'  // wrong: breaks route-level splitting
```

Every page chunk then depends on one large chunk, eliminating route-level code-splitting benefits; if a page also statically imports a business module that only lives in the entry, it creates an `entry -> page` / `page -> entry` cycle and TanStack lazy routes stay pending forever.

## Usage

```ts
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import { ploykitVite } from '@ploykit/vite'

export default defineConfig({
  plugins: [
    react(),
    ploykitVite({
      // Product modules imported by both the entry and lazy pages; put them in
      // a dedicated shared chunk so a page chunk never imports the entry.
      shared: [/\/src\/(api-|lib\/)/],
    }),
  ],
})
```

The plugin does three things:

1. Merges the framework's singleton packages (React, React JSX runtime, TanStack Router/Query) into `resolve.dedupe`. Only these peer dependencies are listed: deduping a package not installed at the project root makes Vite fail to resolve it.
2. `manualChunks` puts only the **exact** React runtime (`react` / `react-dom` / `scheduler` / `use-sync-external-store`) into `react`, and `lucide-react` into `lucide`.
3. Every other module returns `undefined` so Rollup can split by entry/route automatically; modules matching `shared` go into a dedicated `shared` chunk.

React/lucide rules run **before** a consumer's function-form `manualChunks`, so even an old broad matcher left in a product cannot pull React into a vendor cycle. Rollup's second `manualChunks` argument `{ getModuleInfo, getModuleIds }` is forwarded untouched.

Object-form `manualChunks` (`{ vendor: ['clsx'] }`) is **left untouched**: Rollup resolves package names to modules and assigns chunks itself, and converting it to an id lookup would silently disable those groups. When object form is detected the plugin prints an explicit warning and skips React/lucide grouping; use a function matcher or `ploykitChunks()` if you want framework grouping.

## API

### `ploykitVite(options?)`

Returns a Vite `Plugin` that injects dedupe and the chunk policy through the `config` hook. Supports multiple outputs (`build.rollupOptions.output` as an array).

### `ploykitChunks(options?)`

Pure function returning a `manualChunks` function. Use it when composing manually with an existing config:

```ts
import { ploykitChunks } from '@ploykit/vite'

export default defineConfig({
  build: {
    rollupOptions: {
      output: {
        manualChunks: ploykitChunks({ shared: [/\/src\/shared\//] }),
      },
    },
  },
})
```

### Options

| Option | Default | Description |
|---|---|---|
| `reactChunk` | `'react'` | React runtime chunk name; `false` disables it |
| `lucideChunk` | `'lucide'` | lucide-react chunk name; `false` disables it |
| `groups` | `{}` | Extra groups, `Record<chunkName, Matcher[]>`; React/lucide win |
| `shared` | `[]` | Product modules shared by the entry and lazy routes |
| `sharedChunk` | `'shared'` | Chunk name for the `shared` group |

A `Matcher` is a string (substring match, Windows paths normalized) or a regular expression.

### `PLOYKIT_DEDUPE`

The framework's singleton package list (React runtime + TanStack Router/Query). Spread it when writing your own `resolve.dedupe`; append product packages (for example `@ploykit/ui`, zod) as needed.

## Verification boundaries

- The preset only keeps the chunk graph safe; first-load size still depends on route-level lazy loading in the product. Fully static imports across all pages still produce a large entry chunk.
- `shared` paths must cover product modules imported by both the entry and lazy pages. Missing one can still create a `page -> entry` cycle.
- Object-form `manualChunks` keeps its original semantics but skips framework grouping; the plugin warns instead of silently rewriting it.
- Do not fall back to `id.includes('react')` or `id.includes('node_modules')`; add extra groups with `groups` so framework rules run first.

## Build

```bash
npm run build -w @ploykit/vite   # tsc -> dist + ESM extension fix
npm test -w @ploykit/vite
```

## Release and example boundary

`@ploykit/vite@0.1.0` was manually released on 2026-12-07 (the `0.0.0-stage` entry in the registry version list is the placeholder npm reserves for new packages; `latest` points at 0.1.0). Trusted publishers are configured and the release loop in `release.yml` includes `vite` (an unchanged version is skipped automatically by the `npm view` check). `example/web` wires `ploykitVite()` and imports routes/pages through `@ploykit/ui/...` subpaths: the entry chunk went from 685KB to 452KB, React runtime (226KB) and lucide (30KB) became separate chunks, and the build no longer warns about chunks over 500KB.

**`shared` is intentionally disabled in example (measured result)**: the example's landing and blog pages are `render: 'static'` synchronous imports, so their component graphs are in the initial bundle anyway; moving all `@ploykit/ui` components into `shared` raised first load from 452KB to 796KB (admin-only components loaded eagerly). Lazy chunks statically importing the entry did not produce a pending lazy route under the "entry evaluates first" ordering. Products that actually hit a `page -> entry` cycle keeping TanStack lazy routes pending should add targeted `shared` matchers as described in "Verification boundaries".
