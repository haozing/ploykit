// Make every part of film 01, in one go, the way each was made.
//
//   node make-all.mjs              in place: over the parts the film uses
//   node make-all.mjs <directory>  into a directory, then compared with the
//                                  parts the film uses, file for file
//
// Every frozen PACKAGE of the film is one line below. The commands were not
// all kept while the film was being made; each was found again by making the
// part and comparing it with the package the film uses, byte for byte:
//
//   all but the three looping parts come out exactly the same;
//   the three looping parts (char-z, char-k, char-c) come out 0.07 to 0.28 px
//   wider (the earlier script rounded the width, this one rounds the height
//   and derives the width from it). The film uses the earlier ones. They are
//   the same picture on the stage (each loop is verified against pixels), so
//   the packages were not redone to chase a fraction of a pixel.
//
// Not everything on the stage is a package. Several things the film shows
// are DRAWINGS that the host places and moves (they go up as images:
// film01Stage.image / svgImage), made by their own scripts into parts/svg/:
//
//   node make-corners.mjs    the viewfinder's four corner marks, 112x112 each
//   node make-stamp.mjs      the stamp cut down to a square round its ring
//   node make-strokes.mjs    each character split into three line drawings,
//                            shown one beat at a time in act I
//   node make-face.mjs       the face of char-z alone (to check what covers
//                            it — a measurement aid, not shown)
//   node make-cards.mjs      the cards of act II, front and back, and the
//                            four groups of the hash
//   node make-flash.mjs      the flash on the last hit, the whole canvas
//
// And one package is not in the film either: stamp-act2 is the known answer
// of a test of the stage.
//
// A package of the backdrop comes in as many lengths as there are pages to
// put it on: a node must be as long as its package, and the host walks a page
// from its first frame to its last whatever frames are asked for, so a page
// is kept as short as what it holds allows — the whole film for the film, one
// act for a test of that act, and two frames for a probe that needs one.
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { DRAWINGS as DRAWINGS_DIR, HOST_PARTS } from './paths.mjs';

const HERE = fileURLToPath(new URL('.', import.meta.url));
const IN_USE = HOST_PARTS;
const FILES = ['scene.svg', 'node.manifest.json', 'node.bundle.json', 'part.json'];

// [script, args]
// make-part.mjs  <drawing> <motion> <targetHeight> [targetWidth] [beats] [part]
// make-still.mjs <part> <width> <height> [frames] [drawing]
const PARTS = [
  // act III: one solo each, 8 beats. A loop moves, so the part is frozen with
  // the loop's travel left around the drawing.
  ['make-part.mjs', ['char-z', 'bounce-strong', 880, 960, 8, 'char-z']],
  ['make-part.mjs', ['char-k', 'pulse', 880, 880, 8, 'char-k']],
  ['make-part.mjs', ['char-c', 'flash', 880, 960, 8, 'char-c']],
  // act I: the two that stand beside char-z. In the film they are put up as
  // IMAGES of these packages' drawings (the host pops them in), so what is
  // used is the drawing cut as here — not the motion they were frozen with.
  ['make-part.mjs', ['char-k', 'fade-in', 380, 520, 8, 'char-k-enter']],
  ['make-part.mjs', ['char-c', 'fade-in', 400, 420, 6, 'char-c-enter']],
  // act II: the part being measured, still. It stands there until the cards
  // come — 20 beats — and a node is as long as its package, so it is frozen
  // for exactly that.
  ['make-part.mjs', ['char-z', 'none', 880, 960, 20, 'char-z-measured']],
  // char-z as act I shows it: drawn stroke by stroke (the strokes are cut as
  // this part) and then coloured (this part's scene.svg, put up as an image).
  // It is not put up as a node anywhere.
  ['make-part.mjs', ['char-z', 'none', 880, 960, 32, 'char-z-act2']],
  // the backdrop, and the backdrops of the pages the film's acts are put on
  // for their tests: full-canvas stills of the film's own length, of an
  // act's, and of two frames
  ['make-still.mjs', ['stage', 1080, 1920, 900]],
  ['make-still.mjs', ['stage-act1w', 1080, 1920, 192, 'stage']],
  ['make-still.mjs', ['stage-act2w', 1080, 1920, 385, 'stage']],
  ['make-still.mjs', ['stage-act3w', 1080, 1920, 289, 'stage']],
  ['make-still.mjs', ['stage-act4w', 1080, 1920, 37, 'stage']],
  ['make-still.mjs', ['stage-tiny', 1080, 1920, 2, 'stage']],
  // the stamp as a package: not put up in the film (it goes up as an image
  // the host moves), kept as the known answer of
  // TestFilm01_ImageOnTheStage_MovesAsTold
  ['make-still.mjs', ['stamp-act2', 1080, 1920, 240, 'stamp']],
];

// Drawings the host places (made into parts/svg/, not into packages), and
// the files each one writes — said here, because the comparison below reads
// exactly these back. (It used to guess: everything that was not the corner
// marks was taken to write stamp-ring.svg, so for the strokes and the face it
// reported a line that was not theirs.)
const DRAWINGS = [
  ['make-corners.mjs', ['tl', 'tr', 'br', 'bl'].map((c) => `corner-${c}.svg`)],
  ['make-stamp.mjs', ['stamp-ring.svg']],
  ['make-strokes.mjs', ['char-z', 'char-k', 'char-c'].flatMap((c) => [1, 2, 3].map((i) => `${c}-stroke-${i}.svg`))],
  ['make-face.mjs', ['char-z-face.svg']],
  ['make-flash.mjs', ['flash.svg']],
  // the cards read the packages' manifests: in a comparison run they are
  // made from the packages made in that run (FILM01_PARTS_OUT), so that a
  // package that comes out different shows on its card
  ['make-cards.mjs', ['char-z-measured', 'char-k', 'char-c'].flatMap((p) => [`card-${p}-front.svg`, `card-${p}-back.svg`]).concat([0, 1, 2, 3].map((i) => `hash-${i}.svg`))],
];

const outArg = process.argv[2];
const out = outArg ?? IN_USE;
if (outArg) {
  const resolvedOut = resolve(outArg);
  const protectedPaths = new Set([resolve(HERE), resolve(IN_USE), resolve(DRAWINGS_DIR), resolve(process.cwd())]);
  if (resolvedOut === resolve(resolvedOut, '..') || protectedPaths.has(resolvedOut)) {
    throw new Error(`refusing to use ${resolvedOut} as an output directory`);
  }
  if (existsSync(resolvedOut) && readdirSync(resolvedOut).length > 0) {
    throw new Error(`refusing to delete non-empty directory ${resolvedOut}`);
  }
  rmSync(resolvedOut, { recursive: true, force: true });
}
mkdirSync(out, { recursive: true });

let failed = 0;
for (const [script, args] of PARTS) {
  const name = script === 'make-still.mjs' ? args[0] : args[5];
  const r = spawnSync(process.execPath, [join(HERE, script), ...args.map(String)], {
    encoding: 'utf8',
    env: { ...process.env, FILM01_PARTS_OUT: out },
  });
  const last = (r.stdout ?? '').trim().split('\n').pop() ?? '';
  const ok = r.status === 0;
  if (!ok) failed++;
  console.log(`${ok ? 'ok    ' : 'FAILED'} ${name.padEnd(20)} ${last.slice(0, 140)}`);
}

// The drawings the host places. They are written straight into parts/svg/,
// where the stage reads them, and they are deterministic: each is made once
// more over the ones in use, and every file it writes must come out byte for
// byte what it was — that is what is checked, and a file that comes out
// different is named.
//
// In a comparison run (a directory given) what was there is PUT BACK when a
// file comes out different. (It was not, and the run left two card fronts
// carrying the hash of the packages rebuilt into the directory — 0.28 px
// wider than the ones the film uses, so another hash — over the cards the
// film was rendered from. The film on disk was fine; the next rendering would
// not have been.) A comparison must not change what it compares.
//
// What makes a script pass is its exit status and nothing in its output: the
// lines are read for what they say. (Each line was required to begin with
// "ok" or "made", and make-strokes.mjs, which describes what it cut, failed
// with nine of nine files the same as they were.)
const SVG = DRAWINGS_DIR;
for (const [script, writes] of DRAWINGS) {
  const before = Object.fromEntries(writes.map((f) => [f, existsSync(join(SVG, f)) ? readFileSync(join(SVG, f), 'utf8') : null]));
  const r = spawnSync(process.execPath, [join(HERE, script)], {
    encoding: 'utf8',
    // in a comparison run the packages were made into `out`: the cards, which
    // read them, are pointed there too
    env: { ...process.env, FILM01_PARTS_OUT: outArg ?? IN_USE },
  });
  const lines = (r.stdout + r.stderr).trim().split('\n').filter((l) => !l.startsWith('[mcp]'));
  if (r.status !== 0) failed++;
  for (const l of lines) console.log(`${r.status === 0 ? 'ok    ' : 'FAILED'} ${script.padEnd(20)} ${l.slice(0, 120)}`);
  let same = 0;
  const changed = [];
  for (const f of writes) {
    if (before[f] === null) {
      changed.push(`${f} (did not exist before)`);
      // A comparison must not change what it compares: remove files the
      // script created that were not there before.
      if (outArg) rmSync(join(SVG, f), { force: true });
      continue;
    }
    if (before[f] === readFileSync(join(SVG, f), 'utf8')) same++;
    else {
      changed.push(f);
      if (outArg) writeFileSync(join(SVG, f), before[f]); // a comparison puts back what it found
    }
  }
  console.log(`       ${String(same).padStart(writes.length ? 2 : 0)} of ${writes.length} files the same as they were${changed.length ? ` — CHANGED: ${changed.join(', ')}${outArg ? ' (put back)' : ''}` : ''}`);
  if (changed.length) failed++;
}

if (outArg) {
  let same = 0, differ = 0, missing = 0, unexpectedDiffer = 0;
  // The three looping parts are documented to differ slightly from the frozen
  // packages the film uses; every other difference or missing file is a drift.
  const KNOWN_DRIFT = new Set(['char-z', 'char-k', 'char-c']);
  for (const dir of readdirSync(IN_USE).sort()) {
    if (!statSync(join(IN_USE, dir)).isDirectory()) continue;
    for (const f of FILES) {
      const a = join(IN_USE, dir, f), b = join(out, dir, f);
      if (!existsSync(b)) { missing++; console.log(`  missing: ${dir}/${f}`); continue; }
      if (readFileSync(a, 'utf8') === readFileSync(b, 'utf8')) same++;
      else {
        differ++;
        const known = KNOWN_DRIFT.has(dir) && f !== 'scene.svg';
        if (!known) unexpectedDiffer++;
        console.log(`  differs${known ? ' (known loop drift)' : ''}: ${dir}/${f}`);
      }
    }
  }
  console.log(`--- against the parts the film uses: ${same} files identical, ${differ} differ (${unexpectedDiffer} unexpected), ${missing} missing`);
  if (unexpectedDiffer > 0 || missing > 0) failed++;
}
process.exit(failed ? 1 : 0);
