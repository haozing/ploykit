// Unit tests for tools/check-template-release.mjs (offline; no npm/network/Go).
// Run: node --test tools/check-template-release.test.mjs
import test from 'node:test'
import assert from 'node:assert/strict'
import { existsSync, readFileSync, statSync } from 'node:fs'
import { join } from 'node:path'

import {
  checkUiContentExtras,
  collectTemplateImports,
  loadReleaseState,
  localOverrideReason,
  resolvePackageExport,
  satisfiesCaret,
  validateExportsInPack,
  validateImportsAgainstExports,
  validateTemplatePackage,
} from './check-template-release.mjs'

const uiExports = {
  '.': { development: './src/index.ts', types: './dist/index.d.ts', default: './dist/index.js' },
  './pages/content/content-extras': {
    development: './src/pages/content/content-extras.tsx',
    types: './dist/pages/content/content-extras.d.ts',
    default: './dist/pages/content/content-extras.js',
  },
  './pages/content/content-props': {
    development: './src/pages/content/content-props.ts',
    types: './dist/pages/content/content-props.d.ts',
    default: './dist/pages/content/content-props.js',
  },
  './pages/*': {
    development: './src/pages/*.tsx',
    types: './dist/pages/*.d.ts',
    default: './dist/pages/*.js',
  },
  './tailwind.css': { default: './tailwind.css' },
}

const uiPackFiles = new Set([
  'package.json',
  'src/index.ts',
  'dist/index.js',
  'dist/index.d.ts',
  'src/pages/content/content-extras.tsx',
  'dist/pages/content/content-extras.js',
  'dist/pages/content/content-extras.d.ts',
  'src/pages/content/content-props.ts',
  'dist/pages/content/content-props.js',
  'dist/pages/content/content-props.d.ts',
  'src/pages/content/ContentEntry.tsx',
  'dist/pages/content/ContentEntry.js',
  'dist/pages/content/ContentEntry.d.ts',
  'tailwind.css',
])

function escapeRegExp(s) {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

function packHas(x, suffix) {
  if (suffix === undefined) return uiPackFiles.has(x)
  for (const f of uiPackFiles) {
    if (f.startsWith(x) && f.endsWith(suffix) && f.length >= x.length + suffix.length) return true
  }
  return false
}

test('resolvePackageExport resolves exact, pattern, and root subpaths', () => {
  const exact = resolvePackageExport(uiExports, '@ploykit/ui', '@ploykit/ui/pages/content/content-extras')
  assert.equal(exact.key, './pages/content/content-extras')
  assert.equal(exact.wildcard, '')
  assert.equal(exact.pattern, false)

  const pattern = resolvePackageExport(uiExports, '@ploykit/ui', '@ploykit/ui/pages/content/ContentEntry')
  assert.equal(pattern.key, './pages/*')
  assert.equal(pattern.wildcard, 'content/ContentEntry')
  assert.equal(pattern.pattern, true)

  const root = resolvePackageExport(uiExports, '@ploykit/ui', '@ploykit/ui')
  assert.equal(root.key, '.')

  const css = resolvePackageExport(uiExports, '@ploykit/ui', '@ploykit/ui/tailwind.css')
  assert.equal(css.key, './tailwind.css')

  assert.equal(resolvePackageExport(uiExports, '@ploykit/ui', '@ploykit/other'), null)
  assert.equal(resolvePackageExport(undefined, '@ploykit/ui', '@ploykit/ui'), null)
})

test('satisfiesCaret checks caret ranges for released and future versions', () => {
  assert.equal(satisfiesCaret('2.15.0', '^2.15.0'), true)
  assert.equal(satisfiesCaret('2.15.1', '^2.15.0'), true)
  assert.equal(satisfiesCaret('2.14.0', '^2.15.0'), false)
  assert.equal(satisfiesCaret('3.0.0', '^2.15.0'), false)
  assert.equal(satisfiesCaret('0.10.4', '^0.10.4'), true)
  assert.equal(satisfiesCaret('0.11.0', '^0.10.4'), false)
})

test('localOverrideReason flags local dependency protocols and paths', () => {
  assert.match(localOverrideReason('file:../packages/ui'), /local/)
  assert.match(localOverrideReason('link:../ui'), /local/)
  assert.match(localOverrideReason('workspace:*'), /local/)
  assert.match(localOverrideReason('portal:../ui'), /local/)
  assert.match(localOverrideReason('/abs/path/ui'), /local/)
  assert.match(localOverrideReason('C:\\repo\\packages\\ui'), /local/)
  assert.match(localOverrideReason('../packages/ui'), /local/)
  assert.equal(localOverrideReason('^2.15.0'), null)
  assert.equal(localOverrideReason('19.3.0'), null)
})

test('validateImportsAgainstExports resolves template UI imports and fails on missing targets', () => {
  const count = validateImportsAgainstExports({
    packageName: '@ploykit/ui',
    exportsMap: uiExports,
    imports: new Set([
      '@ploykit/ui',
      '@ploykit/ui/pages/content/content-extras',
      '@ploykit/ui/pages/content/ContentEntry',
      '@ploykit/ui/tailwind.css',
    ]),
    hasFile: packHas,
    label: 'fixture',
  })
  assert.equal(count, 4)

  assert.throws(
    () =>
      validateImportsAgainstExports({
        packageName: '@ploykit/ui',
        exportsMap: uiExports,
        imports: new Set(['@ploykit/ui/pages/content/missing']),
        hasFile: packHas,
        label: 'fixture',
      }),
    /missing from the package artifact/,
  )

  assert.throws(
    () =>
      validateImportsAgainstExports({
        packageName: '@ploykit/ui',
        exportsMap: { '.': { default: './dist/index.js' } },
        imports: new Set(['@ploykit/ui/pages/content/content-extras']),
        hasFile: packHas,
        label: 'fixture',
      }),
    /no matching entry/,
  )
})

test('checkUiContentExtras requires an explicit export with dev/types/default files', () => {
  checkUiContentExtras({ exportsMap: uiExports, hasFile: packHas, label: 'fixture' })

  const wildcardOnly = { './pages/*': uiExports['./pages/*'] }
  assert.throws(
    () => checkUiContentExtras({ exportsMap: wildcardOnly, hasFile: packHas, label: 'fixture' }),
    /no explicit "\.\/pages\/content\/content-extras" entry/,
  )

  const missingFileSet = new Set([...uiPackFiles].filter((f) => !f.includes('content-extras')))
  assert.throws(
    () =>
      checkUiContentExtras({
        exportsMap: uiExports,
        hasFile: (x) => missingFileSet.has(x),
        label: 'fixture',
      }),
    /missing from the package artifact/,
  )
})

test('validateExportsInPack validates every export target and pattern', () => {
  validateExportsInPack({ packageName: '@ploykit/ui', exportsMap: uiExports, hasFile: packHas, label: 'fixture' })

  const missing = new Set([...uiPackFiles].filter((f) => f !== 'dist/pages/content/content-props.js'))
  assert.throws(
    () =>
      validateExportsInPack({
        packageName: '@ploykit/ui',
        exportsMap: uiExports,
        hasFile: (x) => missing.has(x),
        label: 'fixture',
      }),
    /missing from the package artifact/,
  )
})

test('repository manifests match versions.json and lockfile', () => {
  const state = loadReleaseState()
  assert.match(state.versions.template, /^\d+\.\d+\.\d+$/)
  const ui = state.packages.get('@ploykit/ui')
  const uiRange = state.versions.npm['@ploykit/ui']
  assert.equal(uiRange, `^${ui.version}`)
  assert.equal(state.lock.packages['packages/ui'].version, ui.version)
  assert.equal(state.lock.packages['node_modules/@ploykit/ui'].resolved, 'packages/ui')
  assert.equal(typeof ui.pkg.exports['./pages/content/content-extras'], 'object')
  assert.ok(existsSync(state.historyDir) && statSync(state.historyDir).isDirectory())
  assert.ok(existsSync(state.historyArchive) && statSync(state.historyArchive).size > 0)

  for (const rel of [
    'templates/site/web/package.json',
    'templates/_embedded/site/web/package.json',
    `cmd/ploykit/embedded/history/${state.versions.template}/web/package.json`,
  ]) {
    const pkg = JSON.parse(readFileSync(join(state.root, rel), 'utf8'))
    validateTemplatePackage(pkg, state, rel)
  }
})

test('validateTemplatePackage rejects stale ranges and local overrides', () => {
  const state = loadReleaseState()
  const deps = { ...state.versions.npm }
  const staleRange = '^0.0.1'
  assert.notEqual(staleRange, deps['@ploykit/ui'])
  assert.throws(
    () => validateTemplatePackage({ dependencies: { ...deps, '@ploykit/ui': staleRange } }, state, 'fixture'),
    new RegExp(
      `dependencies\\[@ploykit\\/ui\\] = "${escapeRegExp(staleRange)}", want "${escapeRegExp(deps['@ploykit/ui'])}"`,
    ),
  )
  assert.throws(
    () =>
      validateTemplatePackage(
        { dependencies: { ...deps, '@ploykit/ui': 'file:../packages/ui' } },
        state,
        'fixture',
      ),
    /local protocol/,
  )
  assert.throws(
    () =>
      validateTemplatePackage(
        { dependencies: deps, overrides: { '@ploykit/ui': 'workspace:*' } },
        state,
        'fixture',
      ),
    /local protocol/,
  )
})

test('template source imports content-extras and content-props from @ploykit/ui', () => {
  const imports = collectTemplateImports()
  const ui = imports.get('@ploykit/ui')
  assert.ok(ui, 'template should import @ploykit/ui')
  assert.ok(ui.has('@ploykit/ui/pages/content/content-extras'))
  assert.ok(ui.has('@ploykit/ui/pages/content/content-props'))
  assert.ok(ui.has('@ploykit/ui/pages/content/ContentEntry'))
  assert.ok(ui.has('@ploykit/ui/tailwind.css'), 'CSS @import entries must be collected too')
})

test('satisfiesCaret applies npm prerelease precedence rules', () => {
  assert.equal(satisfiesCaret('2.15.0-beta.1', '^2.15.0'), false)
  assert.equal(satisfiesCaret('2.15.0', '^2.15.0-beta.1'), true)
  assert.equal(satisfiesCaret('2.15.0-beta.2', '^2.15.0-beta.1'), true)
  assert.equal(satisfiesCaret('2.15.0-alpha.9', '^2.15.0-beta.1'), false)
  assert.equal(satisfiesCaret('2.16.0-beta.1', '^2.15.0-beta.1'), false)
})

test('nested exports conditions are resolved recursively', () => {
  const nested = {
    '.': {
      import: { types: './dist/index.d.ts', default: './dist/index.js' },
      require: { default: './dist/index.cjs' },
    },
  }
  const count = validateImportsAgainstExports({
    packageName: '@ploykit/ui',
    exportsMap: nested,
    imports: new Set(['@ploykit/ui']),
    hasFile: (p) => p === 'dist/index.js' || p === 'dist/index.d.ts' || p === 'dist/index.cjs',
    label: 'fixture',
  })
  assert.equal(count, 1)
  const missing = new Set(['dist/index.js', 'dist/index.cjs'])
  assert.throws(
    () =>
      validateExportsInPack({
        packageName: '@ploykit/ui',
        exportsMap: nested,
        hasFile: (p) => missing.has(p),
        label: 'fixture',
      }),
    /dist\/index\.d\.ts/,
  )
})
