import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ploykitVite } from './index'

// These are real Vite builds, not hook-shape assertions: the two regressions
// this file guards (object-form package resolution and the manualChunks meta
// argument) only reproduce when Rollup actually resolves and assigns modules.
const pkgRoot = fileURLToPath(new URL('..', import.meta.url))
const cleanups: string[] = []

function fixture(entry: string): string {
  const dir = mkdtempSync(join(pkgRoot, '.build-test-'))
  cleanups.push(dir)
  writeFileSync(join(dir, 'entry.js'), entry)
  return dir
}

async function buildWith(manualChunks: unknown) {
  const dir = fixture(
    "import { cva } from 'class-variance-authority'\nexport const badge = cva('badge')\nconsole.log(badge)\n",
  )
  const result = (await build({
    configFile: false,
    root: dir,
    logLevel: 'silent',
    plugins: [ploykitVite()],
    build: {
      write: false,
      minify: false,
      rollupOptions: {
        input: join(dir, 'entry.js'),
        output: { manualChunks },
      },
    },
  })) as { output: Array<{ type: string; fileName: string; isEntry?: boolean; imports?: string[] }> }
  const chunks = result.output.filter((item) => item.type === 'chunk')
  const entryChunk = chunks.find((chunk) => chunk.isEntry)
  if (!entryChunk) throw new Error('entry chunk missing')
  return { chunks, entryChunk }
}

afterEach(() => {
  for (const dir of cleanups.splice(0)) rmSync(dir, { recursive: true, force: true })
})

describe('@ploykit/vite real Rollup builds', () => {
  it(
    'keeps package-name object grouping working',
    async () => {
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
      const { chunks, entryChunk } = await buildWith({
        vendor: ['class-variance-authority'],
      })
      warn.mockRestore()

      const vendor = chunks.find((chunk) => chunk.fileName.includes('/vendor-'))
      expect(vendor).toBeDefined()
      expect(entryChunk.imports).toContain(vendor?.fileName)
    },
    30_000,
  )

  it(
    'forwards getModuleInfo/getModuleIds to a function matcher',
    async () => {
      const { chunks, entryChunk } = await buildWith((id: string, meta: any) => {
        if (!meta || typeof meta.getModuleInfo !== 'function') {
          throw new Error('manualChunks meta was not forwarded')
        }
        return id.includes('class-variance-authority') ? 'vendor' : undefined
      })

      const vendor = chunks.find((chunk) => chunk.fileName.includes('/vendor-'))
      expect(vendor).toBeDefined()
      expect(entryChunk.imports).toContain(vendor?.fileName)
    },
    30_000,
  )
})
