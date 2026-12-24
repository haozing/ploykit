#!/usr/bin/env node
// Release gate for the site template's published dependency contract.
//
// P1-08 regression: template 0.1.4 imports @ploykit/ui/pages/content/content-extras
// (and the new content-props helpers). The published @ploykit/ui@2.14.0 lacked
// them, so a non-local `ploykit new-site` succeeded while the generated site
// failed at npm install / Vite build. Local monorepo builds used `--local` and
// workspace source, hiding the broken release path.
//
// Modes:
//   node tools/check-template-release.mjs
//   node tools/check-template-release.mjs --offline   (default)
//     Offline, no registry/network required (run after `npm run build`):
//       - versions.json ranges equal ^<workspace package version>
//       - templates/site, templates/_embedded/site and the history snapshot
//         manifests use those ranges and no local (file:/link:/workspace:) specs
//       - package-lock.json workspace entries match package.json versions
//       - @ploykit/ui exports "./pages/content/content-extras" with existing
//         development/types/default targets and the new content helpers ship
//       - `npm pack --dry-run --json` for every workspace package contains every
//         export target, each template @ploykit/* import resolves, and the UI
//         tarball includes content-extras files
//       - `ploykit new-site` (WITHOUT --local) generates a site whose package.json
//         pins versions.json ranges with no local overrides and whose go.mod pins
//         the published Go module with no replace directive
//
//   node tools/check-template-release.mjs --registry   (post-publish / release)
//     Runs all offline checks, then:
//       - `npm view @ploykit/<pkg>@<version>` (and the UI range) must resolve
//       - `npm pack @ploykit/ui@<version> --dry-run --json` must include the
//         content-extras files and expose every template UI import
//       - the non-local generated site is installed and built against the
//         registry in an isolated temp directory (`npm install && npm run build`),
//         validating no workspace symlink and no local file: override
//       - `go mod tidy && go build ./...` when Go is available (disable with
//         --skip-go)
//
// Release workflow usage:
//   - `publish` job (pre-publish):  node tools/check-template-release.mjs --offline
//   - `published-site` job (post-publish, after registry propagation):
//       node tools/check-template-release.mjs --registry
//
// Flags: --offline --registry --keep --skip-go
import { spawnSync } from 'node:child_process'
import {
  existsSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  realpathSync,
  rmSync,
  statSync,
} from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, isAbsolute, join, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..')

class GateError extends Error {}

function fail(msg) {
  throw new GateError(msg)
}

function readJSON(path, label = path) {
  let text
  try {
    text = readFileSync(path, 'utf-8')
  } catch (err) {
    fail(`${label}: cannot read (${err.message})`)
  }
  try {
    return JSON.parse(text)
  } catch (err) {
    fail(`${label}: invalid JSON (${err.message})`)
  }
}

// Spawn npm through the npm-cli.js shipped next to the running node — no
// shell, no .cmd EINVAL, no path quoting issues on any platform.
function npmCliPath() {
  const exec = process.execPath
  const candidates =
    process.platform === 'win32'
      ? [join(dirname(exec), 'node_modules', 'npm', 'bin', 'npm-cli.js')]
      : [join(dirname(dirname(exec)), 'lib', 'node_modules', 'npm', 'bin', 'npm-cli.js')]
  for (const c of candidates) if (existsSync(c)) return c
  return null
}

const npmCli = npmCliPath()

function runCmd(cmd, args, cwd, label, opts = {}) {
  const r = spawnSync(cmd, args, {
    cwd,
    encoding: 'utf-8',
    env: { ...process.env, ...(opts.env || {}) },
    timeout: opts.timeout || 180_000,
  })
  if (r.error || r.status !== 0) {
    const detail = [r.error ? String(r.error.message || r.error) : '', String(r.stderr || ''), String(r.stdout || '')]
      .filter(Boolean)
      .join('\n')
      .trim()
      .split('\n')
      .slice(-12)
      .join('\n')
    const hint = opts.hint ? `\n${opts.hint}` : ''
    fail(`${label} failed (exit ${r.status ?? 'error'}):\n${detail}${hint}`)
  }
  return String(r.stdout || '')
}

function runNpm(args, cwd, label, opts = {}) {
  if (npmCli) {
    return runCmd(process.execPath, [npmCli, ...args], cwd, label, opts)
  }
  // Fallback (unusual layouts): route through cmd.exe on Windows.
  const r = spawnSync('npm', args, {
    cwd,
    encoding: 'utf-8',
    shell: process.platform === 'win32',
    timeout: opts.timeout || 180_000,
  })
  if (r.error || r.status !== 0) {
    const detail = [r.error ? String(r.error.message || r.error) : '', String(r.stderr || ''), String(r.stdout || '')]
      .filter(Boolean)
      .join('\n')
      .trim()
      .split('\n')
      .slice(-12)
      .join('\n')
    fail(`${label} failed (exit ${r.status ?? 'error'}):\n${detail}${opts.hint ? `\n${opts.hint}` : ''}`)
  }
  return String(r.stdout || '')
}

function parseJSONOutput(text, label) {
  const raw = String(text || '').trim()
  try {
    return JSON.parse(raw)
  } catch {
    // npm occasionally prefixes notices even with --silent; take the JSON span.
    const start = Math.min(
      ...[raw.indexOf('['), raw.indexOf('{')].filter((i) => i >= 0).concat([raw.length]),
    )
    const endArr = raw.lastIndexOf(']')
    const endObj = raw.lastIndexOf('}')
    const end = Math.max(endArr, endObj)
    if (start < end) {
      try {
        return JSON.parse(raw.slice(start, end + 1))
      } catch {
        /* fall through */
      }
    }
    fail(`${label}: expected JSON output, got:\n${raw.split('\n').slice(-6).join('\n')}`)
  }
}

function normalizeVersionOutput(value, label) {
  if (typeof value === 'string') return [value.trim()].filter(Boolean)
  if (Array.isArray(value)) return value.map((v) => String(v).trim()).filter(Boolean)
  if (value && typeof value === 'object') {
    const vals = Object.values(value).flat().map((v) => String(v).trim()).filter(Boolean)
    if (vals.length) return vals
  }
  fail(`${label}: unrecognized npm view output ${JSON.stringify(value)}`)
}

function parseSemver(value) {
  const m = /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$/.exec(String(value).trim())
  if (!m) return null
  return {
    major: Number(m[1]),
    minor: Number(m[2]),
    patch: Number(m[3]),
    pre: m[4] ? m[4].split('.') : [],
  }
}

function comparePrerelease(a, b) {
  if (a.length === 0 && b.length === 0) return 0
  if (a.length === 0) return 1 // release > prerelease
  if (b.length === 0) return -1
  for (let i = 0; i < Math.min(a.length, b.length); i++) {
    const x = a[i]
    const y = b[i]
    const xn = /^\d+$/.test(x)
    const yn = /^\d+$/.test(y)
    if (xn && yn) {
      if (Number(x) !== Number(y)) return Number(x) > Number(y) ? 1 : -1
    } else if (xn !== yn) {
      return xn ? -1 : 1 // numeric identifiers sort before alphanumeric
    } else if (x !== y) {
      return x > y ? 1 : -1
    }
  }
  if (a.length === b.length) return 0
  return a.length > b.length ? 1 : -1
}

function compareSemver(a, b) {
  const va = parseSemver(a)
  const vb = parseSemver(b)
  if (!va || !vb) return null
  for (const k of ['major', 'minor', 'patch']) {
    if (va[k] !== vb[k]) return va[k] > vb[k] ? 1 : -1
  }
  return comparePrerelease(va.pre, vb.pre)
}

export function satisfiesCaret(version, range) {
  const rawRange = String(range).trim()
  const m = /^\^v?(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)(?:\+[0-9A-Za-z.-]+)?$/.exec(rawRange)
  if (!m) return false
  const base = m[1]
  const vb = parseSemver(base)
  const vv = parseSemver(version)
  if (!vb || !vv) return false
  // npm semver: a prerelease version only satisfies a comparator set that
  // mentions a prerelease with the exact same [major,minor,patch] tuple.
  if (vv.pre.length > 0) {
    if (vb.pre.length === 0) return false
    if (vv.major !== vb.major || vv.minor !== vb.minor || vv.patch !== vb.patch) return false
  }
  const cmp = compareSemver(version, base)
  if (cmp === null || cmp < 0) return false
  if (vb.major > 0) return vv.major === vb.major
  if (vb.minor > 0) return vv.major === 0 && vv.minor === vb.minor
  return vv.major === 0 && vv.minor === 0 && compareSemver(version, base) === 0
}

export function localOverrideReason(value) {
  if (typeof value !== 'string') return null
  const v = value.trim()
  if (/^(?:file:|link:|portal:|workspace:)/i.test(v)) return `local protocol (${v})`
  if (isAbsolute(v) || /^[A-Za-z]:[\\/]/.test(v) || /^\.\.?([\\/]|$)/.test(v) || v.startsWith('/')) {
    return `local path (${v})`
  }
  return null
}

function assertNoLocalDepSpecs(pkg, label) {
  for (const section of ['dependencies', 'devDependencies', 'optionalDependencies', 'peerDependencies']) {
    const deps = pkg[section]
    if (!deps || typeof deps !== 'object') continue
    for (const [dep, spec] of Object.entries(deps)) {
      const reason = localOverrideReason(spec)
      if (reason) fail(`${label}: ${section}.${dep} uses ${reason}; published/template manifests must pin registry ranges`)
    }
  }
  for (const section of ['overrides', 'resolutions']) {
    const entries = pkg[section]
    if (!entries || typeof entries !== 'object') continue
    for (const [dep, spec] of Object.entries(entries)) {
      if (typeof spec === 'string') {
        const reason = localOverrideReason(spec)
        if (reason) fail(`${label}: ${section}.${dep} uses ${reason}`)
      } else if (spec && typeof spec === 'object') {
        const reason = localOverrideReason(spec['.'])
        if (reason) fail(`${label}: ${section}.${dep} uses ${reason}`)
      }
    }
  }
}

export function loadReleaseState(root = repoRoot) {
  const versions = readJSON(join(root, 'versions.json'), 'versions.json')
  if (!versions || typeof versions !== 'object') fail('versions.json: expected an object')
  if (!versions.template) fail('versions.json: missing template')
  if (typeof versions.template !== 'string' || !/^\d+\.\d+\.\d+$/.test(versions.template) || versions.template.includes('..')) {
    fail(`versions.json: template must be a plain semver like 0.1.6 (it becomes a path component under cmd/ploykit/embedded/history), got ${JSON.stringify(versions.template)}`)
  }
  if (!/^v\d+\.\d+\.\d+$/.test(String(versions.goModule || ''))) {
    fail(`versions.json: goModule must be v-prefixed semver, got ${JSON.stringify(versions.goModule)}`)
  }
  if (!versions.npm || typeof versions.npm !== 'object' || Object.keys(versions.npm).length === 0) {
    fail('versions.json: missing npm ranges')
  }

  const packagesDir = join(root, 'packages')
  const packageNames = readdirSync(packagesDir).filter((n) => existsSync(join(packagesDir, n, 'package.json')))
  const packages = new Map()
  for (const dirName of packageNames) {
    const dir = join(packagesDir, dirName)
    const pkgPath = join(dir, 'package.json')
    const pkg = readJSON(pkgPath, `packages/${dirName}/package.json`)
    if (!pkg.name || !pkg.version) fail(`packages/${dirName}/package.json: missing name or version`)
    packages.set(pkg.name, { dirName, dir, pkgPath, pkg, version: pkg.version })
  }
  for (const [name, range] of Object.entries(versions.npm)) {
    if (!name.startsWith('@ploykit/')) fail(`versions.json: npm entry ${name} is not @ploykit/*`)
    const info = packages.get(name)
    if (!info) fail(`versions.json: npm entry ${name} has no packages/* workspace package`)
    const want = `^${info.version}`
    if (range !== want) {
      fail(`versions.json: npm[${name}] = ${range}, want ${want} (packages/${info.dirName} version ${info.version})`)
    }
  }
  for (const name of packages.keys()) {
    if (!(name in versions.npm)) fail(`workspace package ${name} is missing from versions.json npm`)
  }

  const templateDir = join(root, 'templates', 'site')
  if (!existsSync(join(templateDir, 'go.mod'))) fail(`template directory missing: ${templateDir}`)
  const historyDir = join(root, 'cmd', 'ploykit', 'embedded', 'history', versions.template)
  const historyArchive = join(root, 'cmd', 'ploykit', 'embedded', 'history', `${versions.template}.tar.gz`)

  let lock = null
  const lockPath = join(root, 'package-lock.json')
  if (existsSync(lockPath)) {
    lock = readJSON(lockPath, 'package-lock.json')
  } else {
    fail('package-lock.json is missing')
  }

  return { root, versions, packages, templateDir, historyDir, historyArchive, lock }
}

export function validateTemplatePackage(templatePkg, state, label) {
  if (!templatePkg || typeof templatePkg !== 'object') fail(`${label}: expected a package.json object`)
  assertNoLocalDepSpecs(templatePkg, label)
  const deps = templatePkg.dependencies || {}
  for (const [name, range] of Object.entries(state.versions.npm)) {
    if (deps[name] !== range) {
      fail(`${label}: dependencies[${name}] = ${JSON.stringify(deps[name])}, want ${JSON.stringify(range)}`)
    }
  }
  for (const dep of Object.keys(deps)) {
    if (dep.startsWith('@ploykit/') && !(dep in state.versions.npm)) {
      fail(`${label}: depends on ${dep} which is missing from versions.json`)
    }
  }
}

export function validateReleaseManifests(state) {
  const manifests = [
    'templates/site/web/package.json',
    'templates/_embedded/site/web/package.json',
    `cmd/ploykit/embedded/history/${state.versions.template}/web/package.json`,
  ]
  for (const rel of manifests) {
    const abs = join(state.root, rel)
    if (!existsSync(abs)) fail(`${rel}: missing template manifest`)
    validateTemplatePackage(readJSON(abs, rel), state, rel)
  }
  if (!existsSync(state.historyDir) || !statSync(state.historyDir).isDirectory()) {
    fail(`history snapshot dir missing for template ${state.versions.template}: ${relative(state.root, state.historyDir)}`)
  }
  if (!existsSync(state.historyArchive) || statSync(state.historyArchive).size === 0) {
    fail(`history snapshot archive missing/empty for template ${state.versions.template}: ${relative(state.root, state.historyArchive)}`)
  }
  // Template go.mod must keep the local replace for in-place development; the
  // generator drops it for non-local sites (asserted separately).
  const templateGoMod = readFileSync(join(state.templateDir, 'go.mod'), 'utf-8')
  if (!/^replace\s+github\.com\/haozing\/ploykit\s+=>/m.test(templateGoMod)) {
    fail('templates/site/go.mod: expected the in-place replace github.com/haozing/ploykit => ../.. directive')
  }

  // Root lockfile workspace entries must track the workspace versions.
  const lockPackages = state.lock.packages || {}
  for (const [name, info] of state.packages) {
    const entry = lockPackages[`packages/${info.dirName}`]
    if (!entry) fail(`package-lock.json: missing packages/${info.dirName} workspace entry`)
    if (entry.version !== info.version) {
      fail(
        `package-lock.json: packages/${info.dirName} version ${entry.version} != ${info.version} (run npm install --package-lock-only)`,
      )
    }
    const link = lockPackages[`node_modules/${name}`]
    if (!link) fail(`package-lock.json: missing node_modules/${name} workspace link entry`)
    if (link.resolved !== `packages/${info.dirName}` || link.link !== true) {
      fail(`package-lock.json: node_modules/${name} is not a workspace link to packages/${info.dirName}`)
    }
  }

  // UI content-extras export contract (P1-08). Disk/tarball target checks run
  // in validateLocalPackArtifacts (offline) and checkRegistryArtifacts (remote).
  const ui = state.packages.get('@ploykit/ui')
  if (!ui) fail('workspace is missing @ploykit/ui')
  const exp = ui.pkg.exports && ui.pkg.exports['./pages/content/content-extras']
  if (!exp || typeof exp !== 'object') {
    fail('@ploykit/ui package.json: exports is missing "./pages/content/content-extras" (content-extras must be explicitly exported)')
  }
  for (const cond of ['development', 'types', 'default']) {
    const target = exp[cond]
    if (typeof target !== 'string' || !target.startsWith('./')) {
      fail(`@ploykit/ui package.json: exports["./pages/content/content-extras"].${cond} must be a ./ path, got ${JSON.stringify(target)}`)
    }
  }
  return { manifestCount: manifests.length }
}

const CONTENT_EXTRAS_FILES = [
  'src/pages/content/content-extras.tsx',
  'dist/pages/content/content-extras.js',
  'dist/pages/content/content-extras.d.ts',
  'src/pages/content/content-props.ts',
  'dist/pages/content/content-props.js',
  'dist/pages/content/content-props.d.ts',
]
const CONTENT_EXTRAS_SYMBOLS = ['ContentFaqSection', 'ContentKeyFactsSection', 'ContentLastVerified']
const CONTENT_EXTRAS_PROPS_SYMBOLS = ['entryExtrasFromData']

function exportsSymbol(text, sym) {
  // Require a real export declaration/name binding, not just any substring.
  const patterns = [
    new RegExp(`\\bexport\\s+(?:declare\\s+)?(?:async\\s+)?(?:function|const|let|var|class|interface|type|enum)\\s+${sym}\\b`),
    new RegExp(`\\bexport\\s*\\{[^}]*\\b${sym}\\b[^}]*\\}`),
  ]
  return patterns.some((re) => re.test(text))
}

function validateUiLocalContentFiles(state) {
  const ui = state.packages.get('@ploykit/ui')
  const uiSymbols = [
    ['src/pages/content/content-extras.tsx', CONTENT_EXTRAS_SYMBOLS],
    ['dist/pages/content/content-extras.js', CONTENT_EXTRAS_SYMBOLS],
    ['dist/pages/content/content-extras.d.ts', CONTENT_EXTRAS_SYMBOLS],
    ['src/pages/content/content-props.ts', CONTENT_EXTRAS_PROPS_SYMBOLS],
    ['dist/pages/content/content-props.js', CONTENT_EXTRAS_PROPS_SYMBOLS],
    ['dist/pages/content/content-props.d.ts', CONTENT_EXTRAS_PROPS_SYMBOLS],
  ]
  for (const cond of ['development', 'types', 'default']) {
    const target = ui.pkg.exports['./pages/content/content-extras'][cond]
    if (!existsSync(resolve(ui.dir, target))) {
      fail(
        `@ploykit/ui: export target ${target} missing on disk (${cond}); run npm run build -w @ploykit/ui before the release gate`,
      )
    }
  }
  for (const [rel, symbols] of uiSymbols) {
    const abs = join(ui.dir, rel)
    if (!existsSync(abs)) fail(`@ploykit/ui: ${rel} missing (run npm run build -w @ploykit/ui)`)
    const text = readFileSync(abs, 'utf-8')
    for (const sym of symbols) {
      if (!exportsSymbol(text, sym)) fail(`@ploykit/ui: ${rel} does not export ${sym}`)
    }
  }
}

export function resolvePackageExport(exportsMap, packageName, specifier) {
  if (!exportsMap || typeof exportsMap !== 'object') return null
  let subpath
  if (specifier === packageName) subpath = '.'
  else if (specifier.startsWith(`${packageName}/`)) subpath = `./${specifier.slice(packageName.length + 1)}`
  else return null

  if (Object.prototype.hasOwnProperty.call(exportsMap, subpath)) {
    return { key: subpath, value: exportsMap[subpath], wildcard: '', pattern: false }
  }
  let best = null
  for (const key of Object.keys(exportsMap)) {
    if (!key.includes('*')) continue
    const starAt = key.indexOf('*')
    const prefix = key.slice(0, starAt)
    const suffix = key.slice(starAt + 1)
    if (!subpath.startsWith(prefix) || !subpath.endsWith(suffix)) continue
    if (subpath.length < prefix.length + suffix.length) continue
    const wildcard = subpath.slice(prefix.length, subpath.length - suffix.length)
    if (!best || prefix.length > best.score) {
      best = { key, value: exportsMap[key], wildcard, score: prefix.length, pattern: true }
    }
  }
  if (!best) return null
  return { key: best.key, value: best.value, wildcard: best.wildcard, pattern: best.pattern }
}

function targetFor(value, condition) {
  if (typeof value === 'string') return value
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined
  if (Object.prototype.hasOwnProperty.call(value, condition)) {
    const t = targetFor(value[condition], condition)
    if (t) return t
  }
  // Node ESM resolves "default" and falls back to "import" when a package
  // advertises only standard condition keys.
  if (condition === 'default') {
    for (const key of ['default', 'import', 'node', 'browser', 'require']) {
      if (Object.prototype.hasOwnProperty.call(value, key)) {
        const t = targetFor(value[key], condition)
        if (t) return t
      }
    }
  }
  return undefined
}

function collectConditionTargets(value) {
  if (typeof value === 'string') return [value]
  if (!value || typeof value !== 'object' || Array.isArray(value)) return []
  return Object.values(value).flatMap(collectConditionTargets)
}

function resolveTarget(target, wildcard = '') {
  return target.includes('*') ? target.replaceAll('*', wildcard) : target
}

function normalizeTarget(target) {
  return String(target).replace(/^\.\//, '').replaceAll('\\', '/')
}

function validateTargetAgainst(target, wildcard, hasFile, label, specifier, condition) {
  const substituted = normalizeTarget(resolveTarget(target, wildcard))
  if (!hasFile(substituted)) {
    fail(`${label}: template import ${specifier} resolves ${condition} target ./${substituted}, which is missing from the package artifact`)
  }
}

export function validateImportsAgainstExports({ packageName, exportsMap, imports, hasFile, label }) {
  let count = 0
  for (const specifier of [...imports].sort()) {
    const resolved = resolvePackageExport(exportsMap, packageName, specifier)
    if (!resolved) {
      fail(`${label}: template imports ${specifier}, but ${packageName} exports has no matching entry (typeof exports=${typeof exportsMap})`)
    }
    const value = resolved.value
    const defaultTarget = targetFor(value, 'default')
    if (!defaultTarget) {
      fail(`${label}: ${specifier} resolves to exports[${JSON.stringify(resolved.key)}] with no default target`)
    }
    validateTargetAgainst(defaultTarget, resolved.wildcard, hasFile, label, specifier, 'default')
    for (const condition of ['types', 'development']) {
      const target = targetFor(value, condition)
      if (target) {
        validateTargetAgainst(target, resolved.wildcard, hasFile, label, specifier, condition)
      }
    }
    count++
  }
  return count
}

export function validateExportsInPack({ packageName, exportsMap, hasFile, label }) {
  if (!exportsMap || typeof exportsMap !== 'object') {
    fail(`${label}: ${packageName} package.json has no exports map`)
  }
  for (const [key, value] of Object.entries(exportsMap)) {
    const targets = collectConditionTargets(value)
    if (targets.length === 0) {
      fail(`${label}: ${packageName} export ${key} has no string target`)
    }
    for (const target of targets) {
      const wildcard = key.includes('*')
      if (wildcard && target.includes('*')) {
        const star = target.indexOf('*')
        const prefix = normalizeTarget(target.slice(0, star))
        const suffix = target.slice(star + 1).replaceAll('\\', '/')
        // hasFile() is a predicate; enumerate via the optional matcher when provided.
        if (!hasFile(prefix, suffix)) {
          fail(`${label}: ${packageName} export ${key} (-> ${target}) matches no file in the package artifact`)
        }
      } else {
        const file = normalizeTarget(target)
        if (!hasFile(file)) {
          fail(`${label}: ${packageName} export ${key} (-> ${target}) is missing from the package artifact`)
        }
      }
    }
  }
}

export function checkUiContentExtras({ exportsMap, hasFile, label }) {
  const specifier = '@ploykit/ui/pages/content/content-extras'
  const explicit = exportsMap && exportsMap['./pages/content/content-extras']
  if (!explicit || typeof explicit !== 'object') {
    fail(`${label}: @ploykit/ui package.json exports has no explicit "./pages/content/content-extras" entry`)
  }
  const resolved = resolvePackageExport(exportsMap, '@ploykit/ui', specifier)
  if (!resolved) fail(`${label}: template import ${specifier} does not resolve in @ploykit/ui exports`)
  for (const condition of ['development', 'types', 'default']) {
    const target = targetFor(resolved.value, condition)
    if (!target) fail(`${label}: ${specifier} has no ${condition} export target`)
    validateTargetAgainst(target, resolved.wildcard, hasFile, label, specifier, condition)
  }
  for (const specifierProps of ['@ploykit/ui/pages/content/content-props']) {
    const propsResolved = resolvePackageExport(exportsMap, '@ploykit/ui', specifierProps)
    if (!propsResolved) fail(`${label}: template import ${specifierProps} does not resolve in @ploykit/ui exports`)
  }
}

// Strip // and /* */ comments while leaving string/template literals intact,
// so commented-out imports never count as real template dependencies.
function stripJSComments(src) {
  let out = ''
  let i = 0
  const n = src.length
  while (i < n) {
    const ch = src[i]
    if (ch === '"' || ch === "'" || ch === '`') {
      const quote = ch
      out += ch
      i++
      while (i < n) {
        const c = src[i]
        out += c
        i++
        if (c === '\\' && i < n) {
          out += src[i]
          i++
          continue
        }
        if (c === quote) break
      }
      continue
    }
    if (ch === '/' && src[i + 1] === '/') {
      const end = src.indexOf('\n', i)
      i = end === -1 ? n : end
      continue
    }
    if (ch === '/' && src[i + 1] === '*') {
      const end = src.indexOf('*/', i + 2)
      i = end === -1 ? n : end + 2
      continue
    }
    out += ch
    i++
  }
  return out
}

function stripCSSComments(src) {
  return src.replace(/\/\*[\s\S]*?\*\//g, ' ')
}

export function collectTemplateImports(root = repoRoot) {
  const webDir = join(root, 'templates', 'site', 'web')
  const byPackage = new Map()
  const files = []
  const codeExtRE = /\.(ts|tsx|js|jsx|mjs|cjs)$/
  function walk(dir) {
    for (const ent of readdirSync(dir, { withFileTypes: true })) {
      if (ent.name === 'node_modules' || ent.name === 'dist') continue
      const full = join(dir, ent.name)
      if (ent.isDirectory()) walk(full)
      else if (codeExtRE.test(ent.name) || ent.name.endsWith('.css')) files.push(full)
    }
  }
  walk(webDir)
  const re = /(?:(?:from\s+|import\s*\(\s*|import\s+|require\s*\(\s*)['"])(@ploykit\/[^'"]+)(['"])/g
  const cssRe = /@import\s+(?:url\(\s*)?['"](@ploykit\/[^'"]+)['"]/g
  const add = (spec) => {
    const pkgName = spec.startsWith('@') ? spec.split('/').slice(0, 2).join('/') : spec.split('/')[0]
    if (!byPackage.has(pkgName)) byPackage.set(pkgName, new Set())
    byPackage.get(pkgName).add(spec)
  }
  for (const file of files.sort()) {
    const raw = readFileSync(file, 'utf-8')
    if (file.endsWith('.css')) {
      const text = stripCSSComments(raw)
      for (const match of text.matchAll(cssRe)) add(match[1])
      continue
    }
    const text = stripJSComments(raw)
    for (const match of text.matchAll(re)) add(match[1])
  }
  return byPackage
}

function packFilesPredicate(files) {
  const hasExact = (p) => files.has(p)
  const pattern = (prefix, suffix) => {
    for (const f of files) {
      if (f.startsWith(prefix) && f.endsWith(suffix) && f.length >= prefix.length + suffix.length) return true
    }
    return false
  }
  const fn = (x, suffix) => (suffix === undefined ? hasExact(x) : pattern(x, suffix))
  return fn
}

function npmPackDryRun(args, cwd, label) {
  const out = runNpm(['pack', '--dry-run', '--json', '--silent', ...args], cwd, label)
  const parsed = parseJSONOutput(out, label)
  const item = Array.isArray(parsed) ? parsed[0] : parsed
  if (!item || !Array.isArray(item.files)) fail(`${label}: npm pack JSON has no files list`)
  return { item, files: new Set(item.files.map((f) => f.path)) }
}

export function validateLocalPackArtifacts(root, state, templateImports = collectTemplateImports(root)) {
  validateUiLocalContentFiles(state)
  let checkedImports = 0
  for (const [name, info] of state.packages) {
    const label = `local pack ${name}@${info.version}`
    const { item, files } = npmPackDryRun([`./packages/${info.dirName}`], root, label)
    if (item.name !== name) fail(`${label}: npm pack reported name ${JSON.stringify(item.name)}`)
    if (item.version !== info.version) {
      fail(`${label}: npm pack reported version ${item.version}, expected ${info.version}`)
    }
    const hasFile = packFilesPredicate(files)
    validateExportsInPack({
      packageName: name,
      exportsMap: info.pkg.exports,
      hasFile,
      label,
    })
    if (name === '@ploykit/ui') {
      checkUiContentExtras({ exportsMap: info.pkg.exports, hasFile, label })
      for (const required of CONTENT_EXTRAS_FILES.filter((f) => !f.startsWith('src/'))) {
        if (!files.has(required)) {
          fail(`${label}: tarball missing ${required} — published @ploykit/ui would break template ${state.versions.template}`)
        }
      }
      if (!files.has('src/pages/content/content-extras.tsx')) {
        fail(`${label}: tarball missing src/pages/content/content-extras.tsx — published @ploykit/ui would break template ${state.versions.template}`)
      }
    }
    const imports = templateImports.get(name)
    if (imports && imports.size > 0) {
      checkedImports += validateImportsAgainstExports({
        packageName: name,
        exportsMap: info.pkg.exports,
        imports,
        hasFile,
        label,
      })
    }
  }
  for (const pkgName of templateImports.keys()) {
    if (!state.packages.has(pkgName)) {
      fail(`template imports ${pkgName}, which is not an @ploykit/* workspace package`)
    }
  }
  return { packageCount: state.packages.size, checkedImports }
}

function runGo(root, args, label, opts = {}) {
  return runCmd('go', args, root, label, opts)
}

export function generateNonLocalSite(root, state, tmpRoot) {
  const siteDir = join(tmpRoot, 'site')
  const label = 'ploykit new-site (non-local)'
  runGo(root, ['run', './cmd/ploykit', 'new-site', siteDir, '--brief', 'tools/fixtures/site.yaml'], label, {
    hint: 'non-local new-site must generate from versions.json without --local; ensure Go is on PATH',
    timeout: 300_000,
  })

  const manifestPath = join(siteDir, '.ploykit-template.json')
  if (!existsSync(manifestPath)) fail(`${label}: .ploykit-template.json missing at ${manifestPath}`)
  const manifest = readJSON(manifestPath, `${label} .ploykit-template.json`)
  if (manifest.version !== state.versions.template) {
    fail(`${label}: manifest template version ${manifest.version} != versions.json template ${state.versions.template}`)
  }

  const pkgPath = join(siteDir, 'web', 'package.json')
  if (!existsSync(pkgPath)) fail(`${label}: generated web/package.json missing`)
  const pkg = readJSON(pkgPath, `${label} web/package.json`)
  assertNoLocalDepSpecs(pkg, `${label} web/package.json`)
  const deps = pkg.dependencies || {}
  for (const [name, range] of Object.entries(state.versions.npm)) {
    if (deps[name] !== range) {
      fail(`${label} web/package.json: dependencies[${name}] = ${JSON.stringify(deps[name])}, want ${JSON.stringify(range)}`)
    }
  }
  for (const dep of Object.keys(deps)) {
    if (dep.startsWith('@ploykit/') && !(dep in state.versions.npm)) {
      fail(`${label} web/package.json: depends on ${dep} which is missing from versions.json`)
    }
  }
  if (pkg.overrides || pkg.resolutions || pkg.workspaces) {
    fail(`${label} web/package.json: generated non-local package must not carry overrides/resolutions/workspaces`)
  }

  const goModPath = join(siteDir, 'go.mod')
  if (!existsSync(goModPath)) fail(`${label}: generated go.mod missing`)
  const goMod = readFileSync(goModPath, 'utf-8')
  const expectedReq = new RegExp(
    `^\\s*github\\.com/haozing/ploykit\\s+${state.versions.goModule.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s*$`,
    'm',
  )
  if (!expectedReq.test(goMod)) {
    fail(`${label}: go.mod does not pin github.com/haozing/ploykit ${state.versions.goModule}`)
  }
  if (/^\s*replace\s+github\.com\/haozing\/ploykit\b/m.test(goMod)) {
    fail(`${label}: non-local go.mod must not contain a replace directive for github.com/haozing/ploykit`)
  }
  if (/^\s*replace\b/m.test(goMod)) {
    fail(`${label}: non-local go.mod must not contain replace directives`)
  }
  const nodeModules = join(siteDir, 'web', 'node_modules')
  if (existsSync(nodeModules)) {
    fail(`${label}: generated site unexpectedly has web/node_modules before install (possible workspace reuse)`)
  }
  return { siteDir, webDir: join(siteDir, 'web'), pkgPath, goModPath, manifest }
}

function within(child, parent) {
  const rel = relative(parent, child)
  return rel !== '' && !rel.startsWith('..') && !isAbsolute(rel)
}

function checkInstalledUi(webDir, state, label) {
  const uiDir = join(webDir, 'node_modules', '@ploykit', 'ui')
  if (!existsSync(uiDir)) fail(`${label}: @ploykit/ui is not installed at ${uiDir}`)
  const st = lstatSync(uiDir)
  if (st.isSymbolicLink()) fail(`${label}: node_modules/@ploykit/ui is a symlink (workspace/local override leaked into non-local build)`)
  const realUi = realpathSync(uiDir)
  if (within(realUi, realpathSync(state.root))) {
    fail(`${label}: node_modules/@ploykit/ui resolves inside the ploykit checkout (${realUi}); non-local build must use the published registry package`)
  }
  const expected = state.packages.get('@ploykit/ui')
  const installedPkg = readJSON(join(uiDir, 'package.json'), `${label} installed @ploykit/ui/package.json`)
  if (installedPkg.name !== '@ploykit/ui') fail(`${label}: installed package name ${installedPkg.name}`)
  if (!satisfiesCaret(installedPkg.version, state.versions.npm['@ploykit/ui'])) {
    fail(
      `${label}: installed @ploykit/ui@${installedPkg.version} does not satisfy ${state.versions.npm['@ploykit/ui']} (expected published ${expected.version})`,
    )
  }
  const hasFile = (p) => existsSync(join(uiDir, p))
  checkUiContentExtras({
    exportsMap: installedPkg.exports,
    hasFile,
    label: `${label} installed @ploykit/ui@${installedPkg.version}`,
  })
  for (const [rel, symbols] of [
    ['src/pages/content/content-extras.tsx', CONTENT_EXTRAS_SYMBOLS],
    ['dist/pages/content/content-extras.js', CONTENT_EXTRAS_SYMBOLS],
    ['src/pages/content/content-props.ts', CONTENT_EXTRAS_PROPS_SYMBOLS],
    ['dist/pages/content/content-props.js', CONTENT_EXTRAS_PROPS_SYMBOLS],
  ]) {
    const abs = join(uiDir, rel)
    if (!existsSync(abs)) fail(`${label}: installed @ploykit/ui@${installedPkg.version} is missing ${rel}`)
    const text = readFileSync(abs, 'utf-8')
    for (const sym of symbols) {
      if (!exportsSymbol(text, sym)) {
        fail(`${label}: installed @ploykit/ui@${installedPkg.version} ${rel} does not export ${sym}`)
      }
    }
  }
  return installedPkg
}

function checkInstalledTemplateImports(webDir, state, templateImports, label) {
  let count = 0
  for (const [pkgName, imports] of templateImports) {
    const pkgDir = join(webDir, 'node_modules', ...pkgName.split('/'))
    if (!existsSync(pkgDir)) fail(`${label}: ${pkgName} is not installed under ${pkgDir}`)
    const installed = readJSON(join(pkgDir, 'package.json'), `${label} installed ${pkgName}/package.json`)
    const hasFile = (p) => existsSync(join(pkgDir, p))
    count += validateImportsAgainstExports({
      packageName: pkgName,
      exportsMap: installed.exports,
      imports,
      hasFile,
      label: `${label} installed ${pkgName}@${installed.version}`,
    })
  }
  return count
}

async function checkRegistryArtifacts(root, state, site, opts) {
  const tmpRoot = opts.tmpRoot
  const uiName = '@ploykit/ui'
  const uiRange = state.versions.npm[uiName]
  const uiExpected = state.packages.get(uiName).version

  // Every manifest npm package must be published at the manifest version.
  for (const [name, range] of Object.entries(state.versions.npm)) {
    const expected = state.packages.get(name).version
    const out = runNpm(['view', `${name}@${expected}`, 'version', '--json'], tmpRoot, `npm view ${name}@${expected}`, {
      hint: `published ${name}@${expected} not found (range ${range}); publish the release npm packages before running --registry`,
    })
    const versions = normalizeVersionOutput(parseJSONOutput(out, `npm view ${name}@${expected}`), `npm view ${name}@${expected}`)
    if (!versions.includes(expected)) {
      fail(`npm view ${name}@${expected}: resolved ${JSON.stringify(versions)} (expected ${expected})`)
    }
    if (name === uiName) {
      const rangeOut = runNpm(['view', `${name}@${range}`, 'version', '--json'], tmpRoot, `npm view ${name}@${range}`, {
        hint: `published ${name} satisfying ${range} not found; publish ${name}@${expected} before running --registry`,
      })
      const rangeVersions = normalizeVersionOutput(
        parseJSONOutput(rangeOut, `npm view ${name}@${range}`),
        `npm view ${name}@${range}`,
      )
      if (!rangeVersions.some((v) => satisfiesCaret(v, range))) {
        fail(`npm view ${name}@${range}: resolved ${JSON.stringify(rangeVersions)}, none satisfies ${range}`)
      }
    }
  }

  // Published UI tarball content check.
  const remotePack = npmPackDryRun([`${uiName}@${uiExpected}`], tmpRoot, `npm pack ${uiName}@${uiExpected} (registry)`)
  if (remotePack.item.name !== uiName || remotePack.item.version !== uiExpected) {
    fail(
      `npm pack ${uiName}@${uiExpected}: registry tarball is ${remotePack.item.name}@${remotePack.item.version}, expected ${uiName}@${uiExpected}`,
    )
  }
  const uiExportsOut = runNpm(
    ['view', `${uiName}@${uiExpected}`, 'exports', '--json'],
    tmpRoot,
    `npm view ${uiName}@${uiExpected} exports`,
  )
  const uiExports = parseJSONOutput(uiExportsOut, `npm view ${uiName}@${uiExpected} exports`)
  const remoteHasFile = packFilesPredicate(remotePack.files)
  checkUiContentExtras({
    exportsMap: uiExports,
    hasFile: remoteHasFile,
    label: `published ${uiName}@${uiExpected}`,
  })
  for (const required of CONTENT_EXTRAS_FILES.filter((f) => !f.startsWith('src/')).concat(['src/pages/content/content-extras.tsx'])) {
    if (!remotePack.files.has(required)) {
      fail(
        `published ${uiName}@${uiExpected} tarball is missing ${required}; template ${state.versions.template} imports ${uiName}/pages/content/content-extras — publish the UI bump first`,
      )
    }
  }
  validateExportsInPack({
    packageName: uiName,
    exportsMap: uiExports,
    hasFile: remoteHasFile,
    label: `published ${uiName}@${uiExpected}`,
  })
  const templateImports = collectTemplateImports(root)
  const uiImports = templateImports.get(uiName) || new Set()
  validateImportsAgainstExports({
    packageName: uiName,
    exportsMap: uiExports,
    imports: uiImports,
    hasFile: remoteHasFile,
    label: `published ${uiName}@${uiExpected}`,
  })

  // Full non-local install + build against the registry in an isolated temp site.
  const label = `non-local generated site (${site.siteDir})`
  const webDir = site.webDir
  if (existsSync(join(webDir, 'node_modules'))) {
    fail(`${label}: web/node_modules exists before install; aborting`)
  }
  if (within(webDir, root)) {
    fail(`${label}: temp site is inside the ploykit checkout; registry install would be polluted by workspaces`)
  }
  runNpm(['install', '--no-audit', '--no-fund', '--loglevel=error'], webDir, `${label}: npm install`, {
    hint: `non-local site npm install failed; check that all versions.json ranges (${JSON.stringify(state.versions.npm)}) are published and resolvable`,
    timeout: 600_000,
  })
  const installedUi = checkInstalledUi(webDir, state, label)
  const checkedInstalledImports = checkInstalledTemplateImports(webDir, state, templateImports, label)
  runNpm(['run', 'build'], webDir, `${label}: npm run build`, {
    hint:
      `non-local generated site web build failed against published packages. If the error references @ploykit/ui/pages/content/content-extras ` +
      `or a missing content-props helper, the published @ploykit/ui is stale (expected >= ${uiExpected} satisfying ${uiRange}) — publish it first.`,
    timeout: 600_000,
  })
  if (!existsSync(join(webDir, 'dist', 'index.html'))) {
    fail(`${label}: npm run build succeeded but web/dist/index.html is missing`)
  }
  let goBuilt = false
  if (!opts.skipGo) {
    const probe = spawnSync('go', ['version'], { encoding: 'utf-8' })
    if (!probe.error && probe.status === 0) {
      runCmd('go', ['mod', 'tidy'], site.siteDir, `${label}: go mod tidy (published ${state.versions.goModule})`, {
        hint: `Go module ${state.versions.goModule} may not be on proxy.golang.org yet; publish/tag the Go module before --registry`,
        timeout: 600_000,
      })
      runCmd('go', ['build', './...'], site.siteDir, `${label}: go build ./...`, {
        hint: `non-local generated site does not build against published ${state.versions.goModule}`,
        timeout: 600_000,
      })
      goBuilt = true
    } else {
      console.error('check-template-release: note: go not available — skipping go mod tidy/go build in registry mode')
    }
  }
  return {
    uiResolved: uiExpected,
    installedUiVersion: installedUi.version,
    checkedInstalledImports,
    goBuilt,
  }
}

function parseArgs(argv) {
  const opts = { registry: false, offline: false, keep: false, skipGo: false, skipSite: false, help: false }
  for (const arg of argv) {
    switch (arg) {
      case '--registry':
        opts.registry = true
        break
      case '--offline':
        opts.offline = true
        break
      case '--keep':
        opts.keep = true
        break
      case '--skip-go':
        opts.skipGo = true
        break
      case '--skip-site':
        opts.skipSite = true
        break
      case '-h':
      case '--help':
        opts.help = true
        break
      default:
        fail(`unknown argument ${arg} (expected --offline, --registry, --keep, --skip-go, --skip-site)`)
    }
  }
  if (opts.offline && opts.registry) fail('--offline and --registry are mutually exclusive')
  return opts
}

export async function runGate(argv = [], root = repoRoot) {
  const opts = parseArgs(argv)
  if (opts.help) {
    console.log(
      'usage: node tools/check-template-release.mjs [--offline|--registry] [--keep] [--skip-go] [--skip-site]',
    )
    return
  }
  const state = loadReleaseState(root)
  const ui = state.packages.get('@ploykit/ui')
  console.log(
    `check-template-release: template ${state.versions.template}, goModule ${state.versions.goModule}, @ploykit/ui ${ui.version} (range ${state.versions.npm['@ploykit/ui']})`,
  )
  const manifestInfo = validateReleaseManifests(state)
  console.log(`check-template-release: offline: ${manifestInfo.manifestCount} template manifests + lockfile match versions.json`)

  const templateImports = collectTemplateImports(root)
  const localArtifactsReady = ['@ploykit/ui', '@ploykit/runtime', '@ploykit/hooks', '@ploykit/vite', '@ploykit/client'].every(
    (name) => {
      const info = state.packages.get(name)
      return info && existsSync(join(info.dir, 'dist', 'index.js'))
    },
  )
  if (!opts.registry || localArtifactsReady) {
    const packInfo = validateLocalPackArtifacts(root, state, templateImports)
    console.log(
      `check-template-release: offline: ${packInfo.packageCount} local npm packs pass export/file checks; ${packInfo.checkedImports} template imports resolve`,
    )
  } else {
    console.error(
      'check-template-release: note: local workspace dist missing; skipping offline local-pack checks in --registry mode (remote published artifacts are checked instead)',
    )
  }

  const tmpRoot = mkdtempSync(join(tmpdir(), 'ploykit-template-release-'))
  try {
    let site = null
    if (!opts.skipSite) {
      site = generateNonLocalSite(root, state, tmpRoot)
      console.log(
        `check-template-release: offline: non-local new-site generated at ${site.siteDir} (pinned ranges, no local overrides/replace)`,
      )
    }
    if (opts.registry) {
      if (!site) {
        site = generateNonLocalSite(root, state, tmpRoot)
      }
      const reg = await checkRegistryArtifacts(root, state, { ...site, tmpRoot }, { ...opts, tmpRoot })
      console.log(
        `check-template-release: registry: @ploykit/* published, @ploykit/ui@${reg.installedUiVersion} tarball includes content-extras + resolves ${reg.checkedInstalledImports} template imports`,
      )
      console.log(
        `check-template-release: registry: non-local site npm install + npm run build passed${reg.goBuilt ? '; go mod tidy + go build passed' : ''}`,
      )
    }
    console.log('check-template-release: ok')
  } finally {
    if (!opts.keep) rmSync(tmpRoot, { recursive: true, force: true })
    else console.error(`check-template-release: kept temp site at ${tmpRoot} (--keep)`)
  }
}

export async function main(argv) {
  try {
    await runGate(argv)
  } catch (err) {
    if (err instanceof GateError) {
      console.error(`check-template-release FAIL: ${err.message}`)
    } else {
      console.error(`check-template-release FAIL: ${err && err.stack ? err.stack : err}`)
    }
    process.exitCode = 1
  }
}

const invokedDirectly =
  process.argv[1] &&
  resolve(process.argv[1]).toLowerCase() === fileURLToPath(import.meta.url).toLowerCase()
if (invokedDirectly) {
  await main(process.argv.slice(2))
}
