// Rewrite extensionless relative imports in built ESM output to explicit
// .js — tsc with moduleResolution "bundler" does not add extensions, but a
// package.json "type": "module" requires them for Node's native ESM loader
// (orkome upgrade report, Issue 2). Idempotent; skips bare specifiers, URLs,
// asset suffixes with their own extension and already-suffixed paths.
//
// Specifier ranges come from es-module-lexer (a Vite build dependency already
// in the lockfile), so comments and string literals are never rewritten and
// side-effect imports (`import "./x"`) are handled too.
import { existsSync, readdirSync, readFileSync, writeFileSync, statSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { init, parse } from 'es-module-lexer'

// Non-JS resource suffixes that must keep their extension untouched.
const ASSET_EXTENSIONS = new Set([
  '.json', '.css', '.scss', '.svg', '.wasm', '.png', '.jpg', '.jpeg', '.gif',
  '.webp', '.avif', '.ico', '.woff', '.woff2', '.ttf', '.otf', '.txt', '.xml',
  '.map', '.html',
])
const JS_EXTENSIONS = new Set(['.js', '.mjs', '.cjs'])
const TS_TO_JS = new Map([
  ['.ts', '.js'], ['.tsx', '.js'], ['.mts', '.mjs'], ['.cts', '.cjs'],
])

function lastSegment(pathname) {
  return pathname.replace(/\/+$/, '').split('/').pop() ?? ''
}

function extensionOf(pathname) {
  const last = lastSegment(pathname)
  const dot = last.lastIndexOf('.')
  if (dot <= 0) return ''
  return last.slice(dot).toLowerCase()
}

function rewriteSpecifier(spec, file) {
  const i = spec.search(/[?#]/)
  const pathname = i === -1 ? spec : spec.slice(0, i)
  const suffix = i === -1 ? '' : spec.slice(i)
  const ext = extensionOf(pathname)
  if (JS_EXTENSIONS.has(ext)) return spec
  const tsReplacement = TS_TO_JS.get(ext)
  if (tsReplacement) {
    return pathname.slice(0, -ext.length) + tsReplacement + suffix
  }
  // Any other explicit suffix (.css, .json, .svg, ...) is a real resource
  // specifier: appending .js would corrupt it (and break `?raw`-style queries).
  if (ext && ASSET_EXTENSIONS.has(ext)) return spec
  if (ext) return spec // unknown explicit suffix: do not guess
  const cleaned = pathname.replace(/\/+$/, '')
  const abs = resolve(dirname(file), cleaned)
  const dirIndex = existsSync(abs) && statSync(abs).isDirectory()
  return `${cleaned}${dirIndex ? '/index' : ''}.js${suffix}`
}

export async function rewriteSource(src, file) {
  await init
  const [imports] = parse(src)
  // Apply replacements from the end so earlier offsets stay valid.
  const edits = []
  for (const imp of imports) {
    if (typeof imp.n !== 'string') continue
    if (!(imp.n.startsWith('./') || imp.n.startsWith('../'))) continue
    let start = imp.s
    let end = imp.e
    const first = src[start]
    const last = src[end - 1]
    if ((first === '"' || first === "'" || first === '`') && last === first) {
      start++
      end--
    }
    const rawSpec = src.slice(start, end)
    if (rawSpec !== imp.n) continue // escapes/complexity: leave untouched
    const next = rewriteSpecifier(rawSpec, file)
    if (next !== rawSpec) edits.push({ start, end, next, rawSpec })
  }
  edits.sort((a, b) => b.start - a.start)
  let out = src
  for (const e of edits) {
    out = out.slice(0, e.start) + e.next + out.slice(e.end)
  }
  return { out, count: edits.length }
}

export async function rewriteDir(root) {
  const files = []
  ;(function walk(dir) {
    for (const e of readdirSync(dir)) {
      const p = join(dir, e)
      if (statSync(p).isDirectory()) walk(p)
      else if (p.endsWith('.js')) files.push(p)
    }
  })(root)
  let rewritten = 0
  for (const f of files.sort()) {
    const src = readFileSync(f, 'utf-8')
    const { out, count } = await rewriteSource(src, f)
    if (out !== src) writeFileSync(f, out)
    rewritten += count
  }
  return { rewritten, fileCount: files.length }
}

async function main(argv) {
  const root = argv[2]
  if (!root) {
    console.error('usage: node fix-esm-extensions.mjs <dist-dir>')
    return 1
  }
  const { rewritten, fileCount } = await rewriteDir(root)
  console.log(`fix-esm-extensions: rewrote ${rewritten} relative imports in ${fileCount} files`)
  return 0
}

const isMain =
  process.argv[1] &&
  resolve(process.argv[1]) === fileURLToPath(import.meta.url)

if (isMain) {
  main(process.argv).then(
    (code) => {
      process.exitCode = code
    },
    (err) => {
      console.error(`fix-esm-extensions: ${err?.stack || err}`)
      process.exitCode = 1
    },
  )
}
