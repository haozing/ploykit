// Tests for tools/lib/esm-scan.mjs, tools/fix-esm-extensions.mjs and the
// static-fallback classification used by tools/esm-smoke.mjs / tarball-smoke.mjs.
// Run: node --test tools/esm-smoke.test.mjs
import test from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

import { rewriteSource } from './fix-esm-extensions.mjs'
import { analyzeRelativeImports, isNonJSAssetError } from './lib/esm-scan.mjs'

test('analyzeRelativeImports finds bare and missing specifiers, skips comments/strings', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'esm-scan-'))
  try {
    mkdirSync(join(dir, 'nested'), { recursive: true })
    writeFileSync(join(dir, 'ok.js'), 'export const ok = 1\n')
    writeFileSync(join(dir, 'style.css'), 'body{}\n')
    writeFileSync(
      join(dir, 'entry.js'),
      [
        '// import "./commented";',
        'const fake = "import \\"./in-string\\""',
        'import "./style.css"',
        'import { ok } from "./ok.js"',
        'import "./missing.js"',
        'import "./bare"',
        'export * from "./nested"',
      ].join('\n'),
    )
    writeFileSync(join(dir, 'nested', 'index.js'), 'export const n = 1\n')
    const res = await analyzeRelativeImports(dir)
    assert.ok(res.bare.some((b) => b.includes('./bare')), JSON.stringify(res))
    assert.ok(res.bare.some((b) => b.includes('./nested')), JSON.stringify(res))
    assert.ok(res.missing.some((m) => m.includes('./missing.js')), JSON.stringify(res))
    assert.ok(!res.missing.some((m) => m.includes('./commented')), JSON.stringify(res))
    assert.ok(!res.missing.some((m) => m.includes('./in-string')), JSON.stringify(res))
    assert.ok(!res.missing.some((m) => m.includes('./ok.js')), JSON.stringify(res))
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})

test('isNonJSAssetError only accepts known non-JS asset suffixes', () => {
  assert.equal(
    isNonJSAssetError({ code: 'ERR_UNKNOWN_FILE_EXTENSION', message: 'Unknown file extension ".css" for /x/a.js' }),
    true,
  )
  assert.equal(
    isNonJSAssetError({ code: 'ERR_UNKNOWN_FILE_EXTENSION', message: 'Unknown file extension ".svg" for /x/a.js' }),
    true,
  )
  assert.equal(
    isNonJSAssetError({ code: 'ERR_UNKNOWN_FILE_EXTENSION', message: 'Unknown file extension ".ts" for /x/a.js' }),
    false,
  )
  assert.equal(isNonJSAssetError({ code: 'ERR_MODULE_NOT_FOUND', message: 'x' }), false)
})

test('fix-esm-extensions rewrites only real specifiers and preserves assets/queries', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'fix-esm-'))
  try {
    mkdirSync(join(dir, 'sub'), { recursive: true })
    writeFileSync(join(dir, 'sub', 'index.js'), 'export const x = 1\n')
    writeFileSync(join(dir, 'util.js'), 'export const u = 1\n')
    const file = join(dir, 'entry.js')
    const src = [
      'import "./side";',
      'import { u } from "./util";',
      'import { x } from "./sub";',
      'export * from "./re";',
      'const lit = "use from \'./literal\'";',
      '// comment from "./commented"',
      'const dyn = import("./dyn");',
      'import logo from "./logo.svg";',
      'import data from "./data.json?raw";',
      'import typed from "./types.ts";',
    ].join('\n')
    const { out, count } = await rewriteSource(src, file)
    assert.equal(count, 6)
    assert.match(out, /import "\.\/side\.js"/)
    assert.match(out, /from "\.\/util\.js"/)
    assert.match(out, /from "\.\/sub\/index\.js"/)
    assert.match(out, /from "\.\/re\.js"/)
    assert.match(out, /import\("\.\/dyn\.js"\)/)
    assert.match(out, /from "\.\/types\.js"/)
    assert.match(out, /const lit = "use from '\.\/literal'"/)
    assert.match(out, /\/\/ comment from "\.\/commented"/)
    assert.match(out, /from "\.\/logo\.svg"/)
    assert.match(out, /from "\.\/data\.json\?raw"/)
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})
