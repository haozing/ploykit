// Does canonicalization change the picture? Rasterize the author's SVG and its
// canonical form with ONE rasterizer and compare the PNGs byte for byte.
//
//   node node-compiler/node_modules/tsx/dist/cli.mjs scripts/verify-canonical-raster.mts <svg> [<svg> ...]
//   node node-compiler/node_modules/tsx/dist/cli.mjs scripts/verify-canonical-raster.mts reports/free-scene-samples/*.svg
//
// This is the acceptance test for free-scene-sanitize. "Same semantics, same
// hash" cannot be judged by the sanitizer's own parser — it reads its own
// output and is blind to whatever it dropped. A rasterizer is the judge:
// identical bytes mean the canonical bytes say exactly what the author said.
// (Nine real bugs got past the unit tests and were found only this way.)
//
// resvg is kept at arm's length. It ABORTS THE PROCESS on some legal input (an
// element far off-canvas that carries opacity: a Rust panic, not a catchable
// error), so each picture is drawn in a child process and an abort comes back
// as a result. This script used to call resvg directly, and on such an input
// it died with a backtrace instead of reporting.
//
// resvg is loaded CommonJS on purpose: importing @resvg/resvg-js by name from
// an ESM/tsx file fails with "the document does not have a root node", which
// looks like a broken SVG and sends the search the wrong way.
import { spawnSync } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { basename, dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { sanitizeSvg } from '../free-scene-sanitize/dist/index.js';

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const OUT = join(ROOT, 'artifacts', 'canonical-raster');
const WIDTH = 1280;

type Picture = { kind: 'png'; png: Buffer } | { kind: 'abort'; tail: string };

/**
 * Draws one SVG at WIDTH px in a child process (this file, run with
 * --raster-one). Never throws: an abort is returned as a result.
 */
function rasterIsolated(svg: string): Picture {
  // The tsx CLI resolves from THIS tree's install (scripts/.. -> node_modules),
  // wherever npm hoists it — never a machine-specific absolute path. The child
  // is isolated on purpose: resvg panics kill the process, and a panic in here
  // would take the whole scan down (see memory: resvg in a subprocess).
  const tsxCli = join(dirname(fileURLToPath(import.meta.url)), '..', 'node_modules', 'tsx', 'dist', 'cli.mjs');
  const run = spawnSync(process.execPath, [
    tsxCli,
    import.meta.filename, '--raster-one', String(WIDTH),
  ], { input: Buffer.from(svg, 'utf8'), maxBuffer: 64 * 1024 * 1024, timeout: 120_000 });
  // The child writes the PNG to stdout; a note to stderr names an abort.
  if (run.status === 0 && run.stdout.length > 0) return { kind: 'png', png: run.stdout };
  const text = `${run.stderr?.toString('utf8') ?? ''}${run.stdout?.toString('utf8') ?? ''}`;
  const lines = text.split('\n').filter((line) => /panicked|called|unwrap|None|Error/iu.test(line));
  return { kind: 'abort', tail: (lines.length > 0 ? lines.join(' | ') : `rasterizer exited ${run.status}`).slice(0, 240) };
}

// ---- the child: read one SVG from stdin, write one PNG to stdout -------------
if (process.argv[2] === '--raster-one') {
  const require = createRequire(join(ROOT, 'measurement-resvg', 'package.json'));
  const { Resvg } = require('@resvg/resvg-js') as {
    Resvg: new (svg: string, options?: unknown) => { render(): { asPng(): Buffer } };
  };
  const width = Number(process.argv[3] ?? WIDTH);
  // A Buffer, decoded by hand: reading fd 0 with an encoding fails on
  // Windows with ERR_UNKNOWN_ENCODING.
  const svg = readFileSync(0).toString('utf8');
  process.stdout.write(new Resvg(svg, { fitTo: { mode: 'width', value: width } }).render().asPng());
  process.exit(0);
}

const files = process.argv.slice(2);
if (files.length === 0) {
  console.log('usage: verify-canonical-raster.mts <svg> [<svg> ...]');
  process.exit(2);
}

mkdirSync(OUT, { recursive: true });
let failed = 0;
let aborted = 0;
for (const file of files) {
  const source = readFileSync(file, 'utf8');
  const result = sanitizeSvg(source);
  const name = basename(file);
  if (!result.ok) {
    failed += 1;
    console.log(`REJECTED ${name}: ${result.errors.slice(0, 3).map((error) => `${error.code}@${error.line}:${error.column}`).join(', ')}`);
    continue;
  }
  const original = rasterIsolated(source);
  const canonical = rasterIsolated(result.svg);
  if (original.kind === 'abort' || canonical.kind === 'abort') {
    // Not a verdict about the sanitizer. The author's own input aborts the
    // rasterizer, or the canonical form does; either way no picture was
    // compared — the gate fails because the check could not complete.
    aborted += 1;
    const which = original.kind === 'abort' ? 'author' : 'canonical';
    const bad = original.kind === 'abort' ? original : canonical;
    if (bad.kind === 'abort') {
      console.log(`ABORTED  ${name.padEnd(26)} the rasterizer aborted on the ${which} input: ${bad.tail}`);
    }
    continue;
  }
  const identical = original.png.equals(canonical.png);
  if (!identical) {
    failed += 1;
    const stem = name.replace(/\.svg$/u, '');
    writeFileSync(join(OUT, `${stem}-original.png`), original.png);
    writeFileSync(join(OUT, `${stem}-canonical.png`), canonical.png);
  }
  console.log(`${identical ? 'IDENTICAL' : 'DIFFERENT'}  ${name.padEnd(26)} original=${original.png.length}B canonical=${canonical.png.length}B hash=${result.hash.slice(0, 12)}${identical ? '' : `  -> see ${OUT}`}`);
}
console.log('');
console.log(`${files.length} file(s), ${files.length - failed - aborted} identical, ${failed} different or rejected, ${aborted} not comparable (the rasterizer aborted)`);
process.exitCode = failed === 0 && aborted === 0 ? 0 : 1;
