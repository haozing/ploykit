// Shared ESM output checks for tools/esm-smoke.mjs and tools/tarball-smoke.mjs.
// Uses es-module-lexer (already installed as part of the Vite build chain) to
// find real import/export specifiers: comments and string literals can never
// produce false positives, and side-effect `import "./x"` forms are covered.
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { dirname, extname, join, relative, resolve } from 'node:path'
import { init, parse } from 'es-module-lexer'

let lexerReady = null
async function ensureLexer() {
  if (!lexerReady) lexerReady = init
  await lexerReady
}

export function isRelativeSpecifier(spec) {
  return typeof spec === 'string' && (spec.startsWith('./') || spec.startsWith('../'))
}

// Strip ?query and #hash so existence checks look at the real file.
export function splitSpecifier(spec) {
  const i = spec.search(/[?#]/)
  if (i === -1) return { pathname: spec, suffix: '' }
  return { pathname: spec.slice(0, i), suffix: spec.slice(i) }
}

export function hasExplicitExtension(pathname) {
  const last = pathname.replace(/\/+$/, '').split('/').pop() ?? ''
  // A leading dot alone ("./foo") is not an extension.
  const dot = last.lastIndexOf('.')
  return dot > 0 && dot < last.length - 1
}

// Analyze every .js file under `dir` and report:
//   bare    — relative specifiers with no explicit extension (invalid under
//             Node's native ESM loader),
//   missing — relative specifiers whose target file does not exist on disk.
export async function analyzeRelativeImports(dir) {
  await ensureLexer()
  const bare = []
  const missing = []
  const files = []
  ;(function walk(d) {
    for (const ent of readdirSync(d, { withFileTypes: true })) {
      const p = join(d, ent.name)
      if (ent.isDirectory()) walk(p)
      else if (ent.isFile() && ent.name.endsWith('.js')) files.push(p)
    }
  })(dir)
  for (const file of files.sort()) {
    const src = readFileSync(file, 'utf-8')
    const [imports] = parse(src)
    for (const imp of imports) {
      const spec = imp.n
      if (!isRelativeSpecifier(spec)) continue
      const { pathname } = splitSpecifier(spec)
      if (!hasExplicitExtension(pathname) || pathname.endsWith('/')) {
        bare.push(`${relative(dir, file)}: ${spec}`)
        continue
      }
      const target = resolve(dirname(file), pathname)
      if (!existsSync(target) || !statSync(target).isFile()) {
        missing.push(`${relative(dir, file)}: ${spec}`)
      }
    }
  }
  return { files, bare, missing }
}

// Node raises ERR_UNKNOWN_FILE_EXTENSION for any non-JS module suffix a bare
// loader cannot evaluate. Only known non-JS asset suffixes justify the static
// fallback (CSS side-effect imports are the expected case); a missing or
// uncompiled JS/TS file must fail the gate, never pass as "css import".
const NON_JS_ASSET_EXTENSIONS = new Set([
  '.css', '.scss', '.sass', '.less', '.styl',
  '.svg', '.png', '.jpg', '.jpeg', '.gif', '.webp', '.avif', '.ico',
  '.woff', '.woff2', '.ttf', '.otf', '.eot',
  '.wasm', '.json', '.txt', '.xml', '.map',
])

export function isNonJSAssetError(err) {
  if (!err || err.code !== 'ERR_UNKNOWN_FILE_EXTENSION') return false
  const msg = String(err.message || '')
  const quoted = /Unknown file extension "([^"]+)"/i.exec(msg)
  const ext = (quoted ? quoted[1] : extname(/\S+\.\w+/.exec(msg)?.[0] ?? '')).toLowerCase()
  return NON_JS_ASSET_EXTENSIONS.has(ext)
}

export function formatImportFailures(list, limit = 10) {
  return list.slice(0, limit).join('\n  ')
}
