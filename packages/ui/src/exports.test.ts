import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { describe, expect, it } from 'vitest'

// npm/vitest run this package with its own directory as cwd.
const pkgRoot = process.cwd()
const pkg = JSON.parse(readFileSync(join(pkgRoot, 'package.json'), 'utf-8')) as {
  exports: Record<string, unknown>
}

function walk(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const full = join(dir, name)
    return statSync(full).isDirectory() ? walk(full) : [full]
  })
}

describe('@ploykit/ui subpath exports', () => {
  it('covers every page module that the .tsx wildcard cannot resolve', () => {
    // `./pages/*` points development consumers at *.tsx. A page helper shipped
    // as *.ts (currently pages/admin/shared.ts) needs an exact export or the
    // development condition resolves to a file that does not exist.
    const tsPages = walk(join(pkgRoot, 'src', 'pages'))
      .filter((file) => file.endsWith('.ts') && !file.endsWith('.d.ts'))
      .filter((file) => !file.includes('__tests__') && !file.includes('.test.'))
    for (const file of tsPages) {
      const id = relative(join(pkgRoot, 'src'), file).replace(/\\/g, '/').replace(/\.ts$/, '')
      expect(pkg.exports[`./${id}`], `missing exact export for @ploykit/ui/${id}`).toBeTruthy()
    }
  })

  it('keeps the page and layout wildcards declaration-based', () => {
    expect(pkg.exports['./pages/*']).toBeTruthy()
    expect(pkg.exports['./layouts/*']).toBeTruthy()
    expect(pkg.exports['./components/*']).toBeTruthy()
  })
})
