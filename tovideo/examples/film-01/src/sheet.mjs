// A contact sheet of the film: chosen frames, each numbered, in rows.
//
//   node src/sheet.mjs [film.mp4] [out.png]
//
// The frames are CHOSEN BY NUMBER, not by a frame-rate expression: each one
// is extracted on its own (ffmpeg -vf select=eq(n\,N)), so that the frame in
// a tile IS the frame its label says. (A rate-based extraction was worked
// out by hand once, and the count came out wrong.)
//
// The tiles are small (270x480: a quarter), with the frame number written in
// the corner. Nothing here is a measurement — it is what is looked at after
// the numbers say the picture is right, and before they do.
import { spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const film = process.argv[2] ?? 'out/film-01.mp4';
const out = process.argv[3] ?? 'contact-sheet.png';
const COLS = 6, TW = 270, TH = 480;

// one beat is 12 frames. What is new in the third round is what is chosen:
// the strokes, the colour, the pop, the viewfinder, the stamp, the hash, the
// cards (in flight, turned, turned back, up), the three solos, the flash, the
// jump, the landing, the end. (486 and not 480: 480 is the frame the card is
// edge-on on its turn back — a sliver, on a sheet.)
export const FRAMES = [
  0, 12, 36, 54, 96, 104,       // act I: the strokes, the colour, the pop
  216, 240, 348, 366, 446, 468, // act II: the viewfinder closing in, the stamp, the hash, a card in flight, the back of it
  486, 556, 600, 672, 744, 816, // the card turned back, the three up, and act III
  864, 866, 872, 880, 894, 899, // act IV: the flash, the pop, standing, the top of the jump, landed, the end
];

const dir = mkdtempSync(join(tmpdir(), 'film01-sheet-'));
const files = [];
for (const n of FRAMES) {
  const f = join(dir, `F${String(n).padStart(4, '0')}.png`);
  const r = spawnSync('ffmpeg', ['-hide_banner', '-loglevel', 'error', '-y', '-i', film,
    '-vf', `select=eq(n\\,${n}),scale=${TW}:${TH},pad=${TW + 4}:${TH + 4}:2:2:color=0x303030,drawtext=fontfile='C\\:/Windows/Fonts/arial.ttf':text='F${n}':x=8:y=8:fontsize=26:fontcolor=0x00ff66:box=1:boxcolor=0x000000aa`,
    '-frames:v', '1', f], { encoding: 'utf8' });
  if (r.status !== 0 || r.stderr.trim()) throw new Error(`frame ${n}: ${r.stderr.trim()}`);
  files.push(f);
}
// the rows are joined first and the sheet from the rows: a long chain of
// hstack/vstack in one filter was where the hand-typed version went wrong
const rows = [];
for (let i = 0; i < files.length; i += COLS) {
  const row = files.slice(i, i + COLS);
  const f = join(dir, `row${rows.length}.png`);
  const r = spawnSync('ffmpeg', ['-hide_banner', '-loglevel', 'error', '-y',
    ...row.flatMap((x) => ['-i', x]),
    '-filter_complex', row.map((_, k) => `[${k}:v]`).join('') + `hstack=inputs=${row.length}[v]`,
    '-map', '[v]', '-frames:v', '1', f], { encoding: 'utf8' });
  if (r.status !== 0 || r.stderr.trim()) throw new Error(`row ${rows.length}: ${r.stderr.trim()}`);
  rows.push(f);
}
const r = spawnSync('ffmpeg', ['-hide_banner', '-loglevel', 'error', '-y',
  ...rows.flatMap((x) => ['-i', x]),
  '-filter_complex', rows.map((_, k) => `[${k}:v]`).join('') + `vstack=inputs=${rows.length}[v]`,
  '-map', '[v]', '-frames:v', '1', out], { encoding: 'utf8' });
if (r.status !== 0 || r.stderr.trim()) throw new Error(`sheet: ${r.stderr.trim()}`);
rmSync(dir, { recursive: true, force: true });
writeFileSync(out.replace(/\.png$/, '') + '.frames.txt', `${FRAMES.join('\n')}\n`);
console.log(`ok ${out}: ${FRAMES.length} frames in ${rows.length} rows of ${COLS}, each ${TW}x${TH}`);
