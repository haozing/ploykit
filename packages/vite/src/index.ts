/**
 * A matcher for a Rollup module id. Strings are substring matches; regular
 * expressions are tested against the id after normalizing Windows separators.
 */
export type ChunkMatcher = string | RegExp

/** Rollup's second manualChunks argument (module graph accessors). */
export interface ManualChunksMeta {
  getModuleInfo: (id: string) => unknown
  getModuleIds: () => IterableIterator<string>
}

/** The subset of Rollup's manualChunks function contract this package needs. */
export type ManualChunksFn = (
  id: string,
  meta?: ManualChunksMeta,
) => string | undefined | null | void

type RollupManualChunks =
  | ManualChunksFn
  | Record<string, string[]>

export interface PloykitChunksOptions {
  /**
   * Chunk name for the React runtime (react, react-dom, scheduler,
   * use-sync-external-store). Default "react"; false disables the group.
   */
  reactChunk?: string | false
  /**
   * Chunk name for lucide-react. Default "lucide"; false disables the group.
   */
  lucideChunk?: string | false
  /**
   * Extra chunk groups, checked in insertion order. The React/lucide groups
   * always win, so a broad "vendor" matcher cannot capture them and create a
   * chunk cycle.
   */
  groups?: Record<string, ChunkMatcher[]>
  /**
   * App-local modules imported by both the entry and lazy routes. Put them in
   * a separate chunk so a lazy page never has to import the entry chunk
   * (entry -> page dynamic + page -> entry static is the cycle that leaves
   * TanStack lazy routes pending forever).
   */
  shared?: ChunkMatcher[]
  /** Chunk name for `shared`. Default "shared". */
  sharedChunk?: string
}

/**
 * Packages that must resolve to a single copy. React and TanStack Router/
 * Query are peer dependencies of the framework, so they are present at the
 * consumer root; framework/product packages that are not peers are
 * intentionally absent (deduping a package that is not installed at the
 * project root makes Vite fail to resolve it).
 */
export const PLOYKIT_DEDUPE = [
  'react',
  'react-dom',
  'react/jsx-runtime',
  'react/jsx-dev-runtime',
  '@tanstack/react-query',
  '@tanstack/react-router',
]

// Deliberately anchored to package directories. `id.includes('react')` also
// matches react-dom, @tanstack/react-router, @base-ui/react and lucide-react;
// grouping those into the React chunk makes it import vendor code while vendor
// imports React, and React's CJS wrapper then runs before `exports` exists
// ("Cannot set properties of undefined (setting 'Activity')").
const REACT_RUNTIME = [
  /\/node_modules\/react\//,
  /\/node_modules\/react-dom\//,
  /\/node_modules\/scheduler\//,
  /\/node_modules\/use-sync-external-store\//,
]

const LUCIDE = /\/node_modules\/lucide-react\//

function normalizeId(id: string): string {
  return id.replace(/\\/g, '/')
}

function matches(matcher: ChunkMatcher, id: string): boolean {
  if (typeof matcher === 'string') {
    return id.includes(normalizeId(matcher))
  }
  matcher.lastIndex = 0
  return matcher.test(id)
}

/**
 * The framework chunk policy. Returns undefined for everything else on
 * purpose: Rollup can then place route-only code in the route chunk and shared
 * code in a shared chunk. A catch-all `return 'vendor'` defeats route-level
 * splitting and is the other half of the chunk-cycle failure mode.
 */
export function ploykitChunks(options: PloykitChunksOptions = {}): ManualChunksFn {
  const reactChunk = options.reactChunk ?? 'react'
  const lucideChunk = options.lucideChunk ?? 'lucide'
  const sharedChunk = options.sharedChunk ?? 'shared'
  const groups = Object.entries(options.groups ?? {})

  return (rawId) => {
    const id = normalizeId(rawId)
    if (reactChunk !== false && REACT_RUNTIME.some((re) => re.test(id))) {
      return reactChunk
    }
    if (lucideChunk !== false && LUCIDE.test(id)) {
      return lucideChunk
    }
    for (const [chunk, matchers] of groups) {
      if (matchers.some((matcher) => matches(matcher, id))) return chunk
    }
    if (options.shared?.some((matcher) => matches(matcher, id))) {
      return sharedChunk
    }
    return undefined
  }
}

function composeChunks(
  ours: ManualChunksFn,
  theirs: RollupManualChunks | undefined,
): RollupManualChunks {
  if (!theirs) return ours
  if (typeof theirs === 'function') {
    // Forward Rollup's module graph accessors: user matchers legitimately call
    // meta.getModuleInfo()/getModuleIds(). Calling theirs(id) alone throws on
    // those matchers and is a hard build failure.
    return (id, meta) => ours(id, meta) ?? theirs(id, meta) ?? undefined
  }
  // Object form is left untouched by withPolicy (see below); this branch is
  // only a type-level fallback.
  return theirs
}

interface PolicyResult {
  output: Record<string, unknown>
  objectFormPreserved: boolean
}

function withPolicy(
  output: Record<string, unknown>,
  policy: ManualChunksFn,
): PolicyResult {
  const theirs = output.manualChunks as RollupManualChunks | undefined
  // Rollup's object form resolves package names (e.g. { vendor: ['clsx'] })
  // itself before assigning chunks. Converting it to an id lookup would
  // silently disable those groups, so preserve the original object and let
  // Rollup keep its resolution semantics.
  if (theirs && typeof theirs === 'object') {
    return { output: { ...output }, objectFormPreserved: true }
  }
  return {
    output: {
      ...output,
      manualChunks: composeChunks(policy, theirs),
    },
    objectFormPreserved: false,
  }
}

/**
 * The structural plugin contract. Deliberately does not import Vite's Plugin
 * type in the public signature: file-linked monorepos can have two Vite
 * copies, and two nominal Plugin types are not assignable even when the
 * versions match. Vite accepts this shape structurally.
 */
export interface PloykitVitePlugin {
  name: string
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  config: (...args: any[]) => any
}

/**
 * Vite plugin that applies the ploykit chunk policy and dedupe list.
 * Function-form consumer manualChunks is composed after the framework policy
 * (Rollup's module-graph meta is forwarded). Object-form manualChunks is
 * preserved untouched — Rollup resolves package names itself and rewriting it
 * would silently break those groups — and the framework grouping is skipped
 * with an explicit warning.
 */
export function ploykitVite(options: PloykitChunksOptions = {}): PloykitVitePlugin {
  const policy = ploykitChunks(options)
  return {
    name: 'ploykit-vite',
    config(config: Record<string, any>) {
      const resolve = (config.resolve ??= {})
      resolve.dedupe = [...new Set([...(resolve.dedupe ?? []), ...PLOYKIT_DEDUPE])]

      const build = (config.build ??= {})
      const rollupOptions = (build.rollupOptions ??= {})
      const output = rollupOptions.output
      const apply = (item: Record<string, unknown>) => {
        const result = withPolicy(item, policy)
        if (result.objectFormPreserved) {
          console.warn(
            '[ploykit-vite] manualChunks object form detected: preserving it untouched ' +
              '(Rollup resolves package names itself). The React/lucide chunk policy is ' +
              'disabled for this output; use a function matcher or ploykitChunks() if you ' +
              'want the framework grouping.',
          )
        }
        return result.output
      }

      // Mutate the incoming config in place and return the same object: Vite's
      // config-hook runner merges a returned object with mergeConfig, whose
      // array strategy concatenates. Returning a fresh output array would turn
      // N outputs into 2N (the original N without the chunk policy plus the
      // patched N), and duplicate dedupe entries; returning `config` itself
      // makes Vite skip the merge.
      if (Array.isArray(output)) {
        for (let i = 0; i < output.length; i++) {
          output[i] = apply(output[i] as Record<string, unknown>)
        }
      } else {
        rollupOptions.output = apply((output ?? {}) as Record<string, unknown>)
      }
      return config
    },
  }
}
