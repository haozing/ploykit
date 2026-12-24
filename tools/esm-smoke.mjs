// Local-dist smoke: the built dist must load under Node's native ESM loader
// (the type: module contract). Run after build: node tools/esm-smoke.mjs <pkg-root>.
// Reads exports['.'].default (or exports['.'] / pkg.main) from package.json,
// imports that file, and fails with the offending specifier on the first
// broken relative import.
//
// Packages whose dist carries non-JS side-effect imports (css) cannot do a
// live load under Node — for those the check falls back to a static scan of
// the entry directory asserting every relative specifier is explicitly
// extensioned AND points at a file that exists on disk.
//
// This is a local diagnostic; the release gate is tools/tarball-smoke.mjs.
import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import {
  analyzeRelativeImports,
  formatImportFailures,
  isNonJSAssetError,
} from './lib/esm-scan.mjs'

const rawArg = process.argv[2]
if (!rawArg) {
  console.error('usage: node esm-smoke.mjs <package-root>')
  process.exit(1)
}
const pkgDir = resolve(rawArg)
const pkg = JSON.parse(readFileSync(resolve(pkgDir, 'package.json'), 'utf-8'))
const rootExport = pkg.exports?.['.']
const entry =
  (typeof rootExport === 'string'
    ? rootExport
    : rootExport?.default ?? rootExport?.import ?? rootExport?.node) ?? pkg.main
if (!entry) {
  console.error(`esm-smoke: ${pkg.name}: no entry point found`)
  process.exit(1)
}

async function staticCheck() {
  const dir = dirname(resolve(pkgDir, entry))
  const { bare, missing } = await analyzeRelativeImports(dir)
  if (bare.length > 0 || missing.length > 0) {
    console.error(`esm-smoke FAIL: ${pkg.name}: relative import problems in ${dir}:`)
    if (bare.length > 0) {
      console.error(`  extensionless relative imports:\n  ${formatImportFailures(bare)}`)
    }
    if (missing.length > 0) {
      console.error(`  relative imports whose target file is missing:\n  ${formatImportFailures(missing)}`)
    }
    process.exit(1)
  }
  console.log(`esm-smoke: ${pkg.name} relative imports all explicit and present (live load N/A: non-JS side-effect import)`)
}

const entryAbs = resolve(pkgDir, entry)
try {
  const m = await import(pathToFileURL(entryAbs).href)
  console.log(`esm-smoke: ${pkg.name} loads under native ESM (${Object.keys(m).length} exports)`)
} catch (e) {
  if (isNonJSAssetError(e)) {
    await staticCheck()
  } else {
    console.error(`esm-smoke FAIL: ${pkg.name}: ${e.code || ''} ${String(e.message).split('\n')[0]}`)
    process.exit(1)
  }
}
