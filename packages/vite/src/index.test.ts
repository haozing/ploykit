import { describe, expect, it, vi } from 'vitest'
import { resolveConfig } from 'vite'
import { PLOYKIT_DEDUPE, ploykitChunks, ploykitVite } from './index'

const reactId = '/repo/node_modules/react/index.js'
const reactDomId = '/repo/node_modules/react-dom/client.js'
const schedulerId = '/repo/node_modules/scheduler/index.js'
const lucideId = '/repo/node_modules/lucide-react/dist/esm/lucide-react.mjs'

describe('ploykitChunks', () => {
  it('groups only the React runtime into the react chunk', () => {
    const chunks = ploykitChunks()
    expect(chunks(reactId)).toBe('react')
    expect(chunks(reactDomId)).toBe('react')
    expect(chunks(schedulerId)).toBe('react')
  })

  it('does not capture React-dependent packages', () => {
    const chunks = ploykitChunks()
    expect(chunks('/repo/node_modules/@tanstack/react-router/dist/esm/router.js')).toBeUndefined()
    expect(chunks('/repo/node_modules/@base-ui/react/index.js')).toBeUndefined()
    expect(chunks('/repo/node_modules/react-is/index.js')).toBeUndefined()
  })

  it('groups lucide separately', () => {
    expect(ploykitChunks()(lucideId)).toBe('lucide')
    expect(ploykitChunks({ lucideChunk: false })(lucideId)).toBeUndefined()
  })

  it('normalizes Windows ids', () => {
    expect(ploykitChunks()('C:\\repo\\node_modules\\react\\index.js')).toBe('react')
    expect(ploykitChunks()('C:\\repo\\node_modules\\lucide-react\\dist\\x.mjs')).toBe('lucide')
  })

  it('supports explicit groups and shared modules', () => {
    const chunks = ploykitChunks({
      groups: { tanstack: [/\/node_modules\/@tanstack\//] },
      shared: [/\/web\/src\/(api-|lib\/)/],
    })
    expect(chunks('/repo/node_modules/@tanstack/react-router/dist/x.js')).toBe('tanstack')
    expect(chunks('/repo/web/src/api-client.ts')).toBe('shared')
    expect(chunks('/repo/web/src/lib/format.ts')).toBe('shared')
    expect(chunks('/repo/web/src/pages/SitesPage.tsx')).toBeUndefined()
  })

  it('never lets a user group capture the React runtime', () => {
    const chunks = ploykitChunks({ groups: { vendor: [/\/node_modules\//] } })
    expect(chunks(reactId)).toBe('react')
    expect(chunks('/repo/node_modules/lodash/index.js')).toBe('vendor')
  })

  it('returns undefined by default so Rollup can split routes', () => {
    expect(ploykitChunks()('/repo/web/src/pages/SitesPage.tsx')).toBeUndefined()
  })
})

describe('ploykitVite', () => {
  function configOf(userConfig: Record<string, unknown>) {
    const plugin = ploykitVite({ shared: [/\/src\/(api-|lib\/)/] })
    const hook = plugin.config
    if (typeof hook !== 'function') throw new Error('config hook is not a function')
    return hook.call({}, userConfig as never, {
      command: 'build',
      mode: 'production',
    }) as {
      resolve: { dedupe: string[] }
      build: { rollupOptions: { output: { manualChunks: unknown } } }
    }
  }

  it('adds the framework dedupe list', () => {
    const config = configOf({ resolve: { dedupe: ['custom'] } })
    expect(config.resolve.dedupe).toEqual(expect.arrayContaining(['custom', ...PLOYKIT_DEDUPE]))
  })

  it('runs the framework policy before a user function matcher', () => {
    const config = configOf({
      build: {
        rollupOptions: {
          output: {
            manualChunks: (id: string) => (id.includes('react') ? 'vendor' : undefined),
          },
        },
      },
    })
    const manualChunks = config.build.rollupOptions.output.manualChunks as (
      id: string,
      meta?: unknown,
    ) => string | undefined
    expect(manualChunks(reactId)).toBe('react')
    expect(manualChunks(lucideId)).toBe('lucide')
    expect(manualChunks('/repo/node_modules/@tanstack/react-router/x.js')).toBe('vendor')
    expect(manualChunks('/repo/src/api-client.ts')).toBe('shared')
  })

  it('forwards Rollup module graph context to a user function matcher', () => {
    const config = configOf({
      build: {
        rollupOptions: {
          output: {
            manualChunks: (id: string, meta?: { getModuleInfo?: unknown }) => {
              if (typeof meta?.getModuleInfo !== 'function') throw new Error('missing meta')
              return id.includes('vendor-dep') ? 'vendor' : undefined
            },
          },
        },
      },
    })
    const manualChunks = config.build.rollupOptions.output.manualChunks as (
      id: string,
      meta?: unknown,
    ) => string | undefined
    expect(() =>
      manualChunks('/repo/node_modules/vendor-dep/index.js', {
        getModuleInfo: () => null,
        getModuleIds: () => [][Symbol.iterator](),
      }),
    ).not.toThrow()
    expect(
      manualChunks('/repo/node_modules/vendor-dep/index.js', {
        getModuleInfo: () => null,
        getModuleIds: () => [][Symbol.iterator](),
      }),
    ).toBe('vendor')
  })

  it('preserves the Rollup object form instead of breaking package-name resolution', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const objectForm = { vendor: ['class-variance-authority'] }
    const config = configOf({
      build: { rollupOptions: { output: { manualChunks: objectForm } } },
    })
    expect(config.build.rollupOptions.output.manualChunks).toBe(objectForm)
    expect(warn).toHaveBeenCalledWith(expect.stringContaining('manualChunks object form'))
    warn.mockRestore()
  })

  it('applies to every output of a multi-output build', () => {
    const config = configOf({
      build: {
        rollupOptions: {
          output: [{ format: 'es' }, { format: 'cjs' }],
        },
      },
    })
    const outputs = config.build.rollupOptions.output as unknown as Array<{
      manualChunks: (id: string) => string | undefined
    }>
    expect(outputs).toHaveLength(2)
    expect(outputs[0].manualChunks(reactId)).toBe('react')
    expect(outputs[1].manualChunks(reactId)).toBe('react')
  })

  it('does not duplicate outputs or dedupe entries through Vite resolveConfig', async () => {
    const resolved = await resolveConfig(
      {
        configFile: false,
        logLevel: 'silent',
        plugins: [ploykitVite()],
        resolve: { dedupe: ['custom'] },
        build: {
          rollupOptions: {
            output: [
              { format: 'es', entryFileNames: 'es/[name].js' },
              { format: 'cjs', entryFileNames: 'cjs/[name].js' },
            ],
          },
        },
      },
      'build',
      'production',
    )
    const outputs = resolved.build.rollupOptions.output as unknown as Array<{
      format: string
      manualChunks?: unknown
    }>
    expect(outputs).toHaveLength(2)
    expect(outputs.map((o) => o.format)).toEqual(['es', 'cjs'])
    for (const item of outputs) {
      expect(typeof item.manualChunks).toBe('function')
    }
    const dedupe = resolved.resolve.dedupe ?? []
    expect(new Set(dedupe).size).toBe(dedupe.length)
    expect(dedupe).toEqual(expect.arrayContaining(['custom', ...PLOYKIT_DEDUPE]))
  })
})
