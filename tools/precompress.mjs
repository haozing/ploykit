#!/usr/bin/env node
/**
 * Generate brotli sidecars for the built frontend.
 *
 * Why a build step and not runtime compression: Go's standard library ships
 * neither a brotli encoder nor a brotli decoder, so runtime brotli means a
 * third-party dependency plus per-request CPU. Static sidecars need no Go-side
 * codec at all: the server writes the prebuilt bytes with `Content-Encoding:
 * br`, and the browser decodes them. At build time the bytes are already final
 * and `-q 11` is affordable — measured 171KB → 144KB on the example's entry
 * chunk versus gzip -9.
 *
 * Only text-like assets are compressed: brotli on an already-compressed format
 * (woff2, png, jpg) spends build time to produce a larger file.
 *
 * Usage: node tools/precompress.mjs [--force] <dir>
 * Idempotent: skips a sidecar whose mtime is >= its source mtime. Pass --force
 * when source mtimes are preserved or fixed (cp -p / deterministic builds), or
 * run a clean build so changed sources get a newer mtime.
 */
import { existsSync } from 'node:fs'
import { readdir, readFile, stat, writeFile, rm } from 'node:fs/promises'
import { join, extname } from 'node:path'
import { brotliCompressSync, constants } from 'node:zlib'

const COMPRESSIBLE = new Set([
  '.js', '.mjs', '.css', '.html', '.json', '.svg', '.txt', '.xml', '.map',
])

const args = process.argv.slice(2)
const force = args.includes('--force')
const root = args.find((a) => !a.startsWith('--'))
if (!root) {
  console.error('usage: node tools/precompress.mjs [--force] <dir>')
  process.exit(2)
}

let written = 0
let skippedFresh = 0
let skippedIncompressible = 0
let removedOrphans = 0
let savedBytes = 0
let originalBytes = 0

async function walk(dir) {
  const entries = await readdir(dir, { withFileTypes: true })
  for (const entry of entries) {
    const full = join(dir, entry.name)
    if (entry.isDirectory()) {
      await walk(full)
      continue
    }
    if (!entry.isFile()) continue
    if (entry.name.endsWith('.br')) {
      // Orphan/irrelevant sidecar: no compressible source beside it.
      const srcName = entry.name.slice(0, -3)
      const srcFull = join(dir, srcName)
      const compressible = COMPRESSIBLE.has(extname(srcName).toLowerCase())
      let hasSource = false
      if (compressible) {
        try {
          hasSource = (await stat(srcFull)).isFile()
        } catch {
          hasSource = false
        }
      }
      if (!compressible || !hasSource) {
        await rm(full, { force: true })
        removedOrphans++
      }
      continue
    }
    if (!COMPRESSIBLE.has(extname(entry.name).toLowerCase())) continue

    const sidecar = full + '.br'
    const src = await stat(full)
    let sidecarStat
    try {
      sidecarStat = await stat(sidecar)
    } catch {
      sidecarStat = null
    }
    if (!force && sidecarStat && sidecarStat.mtimeMs >= src.mtimeMs) {
      skippedFresh++
      continue
    }

    const data = await readFile(full)
    const out = brotliCompressSync(data, {
      params: {
        [constants.BROTLI_PARAM_QUALITY]: 11,
        [constants.BROTLI_PARAM_SIZE_HINT]: data.length,
      },
    })
    // A sidecar larger than the source would be served to br clients for no
    // gain; drop it so the identity file is used. `rm` is not optional: an
    // older sidecar can still be sitting there (a repeated run without a
    // rebuild, or a file that used to compress), and leaving it in place means
    // the server keeps serving stale brotli bytes for the current URL.
    if (out.length >= data.length) {
      if (existsSync(sidecar)) await rm(sidecar, { force: true })
      skippedIncompressible++
      continue
    }
    await writeFile(sidecar, out)
    written++
    originalBytes += data.length
    savedBytes += data.length - out.length
  }
}

await walk(root)
console.log(
  `precompress: wrote ${written} sidecar(s), skipped ${skippedFresh} fresh + ${skippedIncompressible} incompressible, ` +
    `removed ${removedOrphans} orphan(s); ` +
    `${(originalBytes / 1024).toFixed(0)}KB -> ${((originalBytes - savedBytes) / 1024).toFixed(0)}KB ` +
    `(${originalBytes ? ((savedBytes / originalBytes) * 100).toFixed(0) : 0}% smaller)`,
)
