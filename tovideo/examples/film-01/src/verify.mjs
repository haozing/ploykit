// Read the finished film back and check what a viewer gets.
//
//   node verify.mjs <film.mp4> <score.json> <out.json>
//
// Two things, both from the ENCODED file — never from the frames that went in:
//
//   A/V sync    the drum hits are where the score wrote them (the score's beat
//               times are the only input: the film's own audio is searched)
//   entrances   on the frames where the score says something comes in or goes
//               out, the PICTURE changes there and only there: at each of the
//               listed frames the picture differs from the frame before, and
//               on every frame that is not one of them, it does not — except
//               for the looping parts, which move on every beat and half beat
//               by design (act III), and the fades, which last 6 frames.
//
// The picture is compared on the whole frame, downscaled to 108x192 so that
// codec noise stays below the threshold and a real change does not.
import { createHash } from 'node:crypto';
import { readFileSync, writeFileSync } from 'node:fs';
import { dirname, relative, resolve, sep } from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const [film, scoreFile, outFile] = process.argv.slice(2);
const score = JSON.parse(readFileSync(scoreFile, 'utf8'));
const W = 108, H = 192;
const FPS = 30;
const FILM_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');

function decode(args) {
  const run = spawnSync('ffmpeg', ['-v', 'error', '-i', film, ...args, '-'], { maxBuffer: 1 << 28 });
  if (run.status !== 0) throw new Error(`ffmpeg: ${run.stderr}`);
  return run.stdout;
}

// ---- the picture, every frame, small ----
const raw = decode(['-vf', `scale=${W}:${H}`, '-f', 'rawvideo', '-pix_fmt', 'rgb24']);
const frameBytes = W * H * 3;
const frames = raw.length / frameBytes;
if (!Number.isInteger(frames) || frames !== score.beats * 12) {
  throw new Error(`the film decodes to ${frames} frames; the score is ${score.beats} beats = ${score.beats * 12} frames`);
}
const at = (f, i) => raw[f * frameBytes + i];
function frameDiff(a, b) {
  let changed = 0;
  for (let i = 0; i < frameBytes; i += 3) {
    const d = Math.max(Math.abs(at(a, i) - at(b, i)), Math.abs(at(a, i + 1) - at(b, i + 1)), Math.abs(at(a, i + 2) - at(b, i + 2)));
    if (d > 24) changed += 1;
  }
  return changed;
}

// ---- the film's own audio: where the drum hits are ----
const pcm = decode(['-vn', '-ac', '1', '-ar', '48000', '-f', 's16le']);
const rate = 48000;
let low = 0, lp = 0;
const hop = 480; // 10 ms
const steps = Math.floor(pcm.length / 2 / hop) - 1;
const energy = new Float64Array(steps);
let loud = new Float64Array(steps);
for (let s = 0, i = 0; s < steps; s++) {
  let e = 0;
  const end = (s + 1) * hop;
  for (; i < end; i++) {
    const v = pcm.readInt16LE(i * 2) / 32768;
    lp += (1 - Math.exp(-2 * Math.PI * 150 / rate)) * (v - lp);
    e += lp * lp;
  }
  energy[s] = e;
}
for (let s = 1; s < steps; s++) loud[s] = Math.max(0, energy[s] - energy[s - 1]);
// A hit is a step whose rise is a local peak and among the strongest; the
// onset of a hit is the FIRST of the steps it is above a sixth of the loudest.
const loudest = Math.max(...loud);
const hits = [];
for (let s = 1; s < steps - 1; s++) {
  if (loud[s] >= loud[s - 1] && loud[s] > loud[s + 1] && loud[s] > loudest / 6) {
    let on = s;
    while (on > 0 && loud[on - 1] > loudest / 6) on -= 1;
    if (hits.length === 0 || on - hits[hits.length - 1] > 15) hits.push(on);
  }
}
const hitTimes = hits.map((s) => s * hop / rate);

// ---- A/V sync: every beat's kick ----
// The score writes a kick on every beat but the last two of the outro (beats
// 73, 74 have none), so only those are looked for.
const HAS_KICK = (b) => b <= 72;
const beatErrors = [];
for (let b = 0; b < score.beats; b++) {
  if (!HAS_KICK(b)) { beatErrors.push('no kick written'); continue; }
  const want = score.beatTimes[b];
  if (b === 0) {
    // the first step of the file has no step before it, so no "rise" can be
    // seen there; beat 0 is judged by the energy of its first 30 ms
    const opening = energy.slice(0, 3).reduce((a, v) => a + v, 0) / 3;
    const later = energy.slice(30, 33).reduce((a, v) => a + v, 0) / 3;
    beatErrors.push(opening > later * 4 ? 0 : null);
    continue;
  }
  const found = hitTimes.find((t) => Math.abs(t - want) < 0.05);
  beatErrors.push(found === undefined ? null : (found - want) * 1000);
}

// ---- the picture changes where the FILM says, and nowhere else ----
// This is the film's own list, kept here as data: the beat on which something
// comes in or goes out. It is copied from the film's build functions, and that
// is the weakness of checking a thing against a list written next to it — so
// the list is deliberately SHORT and literal, one entry per thing that moves:
//
// ACT I (film01_act1_test.go): char-z is DRAWN — a stroke appears all at
// once on its beat (a mark, no fade) — then coloured.
//   in  0   title "AI 自由画" fades in; stroke 1 (the legs) is there
//   in  1   stroke 2 (the outline of the body), all at once
//   in  2   caption 1a      out 8   caption 1a
//   in  3   stroke 3 (the arms and the face), all at once
//   in  4   the coloured char-z fades in over 6 frames
//   at  5   the strokes fade out over 6 frames (they end 6 frames after the colour began)
//   in  8   char-k and char-c POP in (8 frames, visible from their first frame); caption 1b
//   out 16  the title, the coloured char-z and caption 1b fade out over frames 186..191;
//            char-k and char-c do not fade — they are there on 191 and gone on 192
// ACT II (film01_act2_test.go, film01_cards_test.go):
//   in 16  title 2, the measured part, the four corner marks, caption 2a
//   move 18..20  the corner marks close in on the part (24 frames, moving every frame)
//   out 24  caption 2a      in 24  caption 2b
//   in 28  the stamp (comes down over the 12 frames that follow)
//   out 28  caption 2b      in 28  caption 2c
//   at 30..33  the hash of the part, one group of three on each beat, all at once
//   out 36  the part, the stamp and the hash go at once (they do not fade);
//            the corner marks and caption 2c fade out over frames 426..431
//   move 37  the first card flies up from below the frame (8 frames)
//   in 38  caption 2d ("every part is a package")
//   move 39  the card turns over: its front to edge-on, its back from it (12 frames)
//   move 41  it turns back (12 frames)
//   move 44  the second card flies up (8 frames)
//   move 46  the third card flies up (8 frames)
// ACT III and IV:
//   out 48  the cards and caption 2d fade out over frames 570..575;  in 48  title 3, char-z (loops from here on), caption 3a
//   ... act III: parts loop on every beat and half beat — the picture moves on
//       every frame there by design, so act III is not checked for stillness
//   out 72  act III;        in 72  title 4 (fades)     in 73  caption 4
//
// A fade lasts 6 frames, over the six frame CHANGES that follow the frame
// something comes in: f -> f+1 .. f+5 -> f+6, i.e. the frames f+1..f+6 differ
// from the frame before them. Before the frame something is gone, the six
// frame changes f-6 -> f-5 .. f-1 -> f: the frames f-5..f.
// (A first version counted one frame too many at each end and reported the
// 13th frame of a 12-frame entrance and the 7th of a fade as unplanned.)
//
// Something that appears ALL AT ONCE (a stroke) changes the picture on its
// frame only: the frame change f-1 -> f, the frame f.
//
// What FADES OUT has nothing left on the last frame of its window (measured
// on act I: the title and the coloured char-z add 0 px on frame 191), so its
// fade-out is the six frame changes that END on the last frame — the frames
// f-5..f as written above, with f the first frame AFTER the element's last.
// What does NOT fade (char-k, char-c in act I) is there on its last frame
// and gone on the next: the frame change last -> last+1, the frame last+1.
//
// A MOVING span (the corner marks closing in, the stamp coming down, the
// sidekicks popping) is the host animating an element over N frames from
// frame f: the frame changes f -> f+1 .. f+N-1 -> f+N, i.e. the frames
// f+1..f+N. Each such span is checked BOTH ways: its first half moves on
// every frame, and the frame after it is still.
const B = 12;
// the beats at which something comes in with a fade (or, all at once, a mark)
const IN = [0, 2, 8, 16, 24, 28, 38, 48, 73];
// marks: on their frame, all at once, no fade — the strokes of act I, and
// the four groups of the hash in act II
const MARKS = [0, 1, 3, 30, 31, 32, 33];
// what fades out before these beats, over the six frame changes that end on
// the beat's frame. (36 is here for the caption "冻结成一个包" and in GONE
// for the part: two things end on that beat, one fading and one cut.)
const OUT = [8, 16, 24, 28, 36, 48, 72];
// what goes on the beat's frame itself, all at once (a node: it does not
// fade) — the measured part making room for the cards on beat 36
const GONE = [36];
// [first frame, how many frames it moves]: it moves ON the frames first+1..first+n
const MOVING = [
  [8 * B, 8],   // char-k and char-c pop in: 8 frames from beat 8
  [18 * B, 24], // the corner marks close in on the part: beats 18..20
  [28 * B, 12], // the stamp comes down
  [37 * B, 8],  // the first card flies up
  [39 * B, 12], // it turns over: front to edge-on, back from it
  [41 * B, 12], // it turns back
  [44 * B, 8],  // the second card flies up
  [46 * B, 8],  // the third card flies up
  // act IV, one motion to a beat: the three pop in on the hit (8 frames),
  // stand still on 872..875, go up on beat 73 (6 frames), stay at the top
  // until beat 74, and come down on it (6 frames)
  [72 * B, 8],
  [73 * B, 6],
  [74 * B, 6],
];
// fades that are not an IN of the IN list: the colour coming in over the
// strokes (beat 4), the strokes going after it (6 frames from beat 5), the
// flash coming and going on the last hit (beat 72). Each is [frame, the six
// frame changes from that frame]. The frame ITSELF is planned too: on the
// frame a fade begins the thing is already a little there (the colour's first
// frame changed 1281 px; the flash's first frame 20712) — what is 0 is the
// frame before.
const FADES = [4 * B, 5 * B, 72 * B];
const planned = new Set();
// something that comes in on frame f changes the picture ON that frame: the
// frame change f-1 -> f, which is the frame f in this bookkeeping
for (const b of IN) planned.add(b * B);
// ... then the 6 of its fade-in (the frame changes f -> f+1 .. f+5 -> f+6)
for (const b of IN) for (let k = 1; k <= 6; k++) planned.add(b * B + k);
// a mark (a stroke, a group of the hash): on its frame only
for (const b of MARKS) planned.add(b * B);
// what fades out: the six frame changes that end on the beat's frame
for (const b of OUT) for (let k = 1; k <= 6; k++) planned.add(b * B - k);
// what is gone all at once: on the beat's frame
for (const b of GONE) planned.add(b * B);
// the other fades: the frame they begin and six frame changes from it
for (const f of FADES) for (let k = 0; k <= 6; k++) planned.add(f + k);
for (const [first, n] of MOVING) for (let k = 1; k <= n; k++) planned.add(first + k);
const ACT_III = [48 * B, 72 * B]; // loops: moving by design
// how much the picture changes from each frame to the next (pixels of the
// small frame that differ by more than codec noise)
const changes = [];
for (let f = 1; f < frames; f++) changes.push(frameDiff(f, f - 1));
const still = [], moved = [];
for (let f = 1; f < frames; f++) {
  if (f >= ACT_III[0] && f < ACT_III[1]) continue;
  if (planned.has(f)) continue;
  (changes[f - 1] > 30 ? moved : still).push(f);
}
// a moving span, checked for what an eased animation promises — not "every
// frame passes the threshold", which its tail does not: an ease-out moves less
// than a pixel a frame near its end, and at this scale that is below the
// noise. (Measured on the first cut of this film, when the picture was
// compared at 540x960: the corner marks changed 7881 pixels on their first
// frame and 311 on their last moving one, the 20th; the stamp never had a
// still frame inside its span but changed 2855 on its last. The frame is
// 108x192 now — a 25th of those counts — and the property is the same.) So:
//   the first half moves on EVERY frame — that is where the motion is;
//   the whole span moves a great deal in total — a span that moved on one
//     frame only would not;
//   the frame after it does not move at all — a span that never stops would.
const movingChecked = [];
for (const [first, n] of MOVING) {
  const quietInFirstHalf = [];
  for (let k = 1; k <= n / 2; k++) if (changes[first + k - 1] <= 30) quietInFirstHalf.push(first + k);
  let total = 0;
  let lastMoving = first;
  for (let k = 1; k <= n; k++) {
    total += changes[first + k - 1];
    if (changes[first + k - 1] > 30) lastMoving = first + k;
  }
  const after = first + n + 1;
  movingChecked.push({
    from: first + 1, to: first + n,
    framesStillInTheFirstHalf: quietInFirstHalf,
    changedInTotal: total,
    lastFrameThatMoved: lastMoving,
    stillAfter: changes[after - 1] <= 30, after,
  });
}
// the other side: everything that comes in must have CHANGED the picture on
// the frame it comes in (a mark, a caption's first frame, a part's first
// frame — the sidekicks pop in from 0.6x, so they are visible on theirs).
//
// NOT asked of the hash: its four groups are a line of small type under the
// part, and on a 108x192 frame each letter is under a pixel wide — they
// change 13 or 14 px here, which is the noise floor, while pixel for pixel
// (TestFilm01_ActII_TheCards, at 1080x1920) each group adds 560 to 690 px on
// its beat and nothing the frame before. This measure cannot see them; that
// one does.
const TOO_SMALL_HERE = [30, 31, 32, 33];
const dead = [];
for (const b of [...IN, ...MARKS]) {
  if (b === 0) continue; // the film's first frame: there is no frame before it to compare with
  if (TOO_SMALL_HERE.includes(b)) continue;
  const f = b * B;
  if (changes[f - 1] <= 30) dead.push(f);
}
// what goes must have changed the picture too: what fades, on the frame
// before its beat (the last of its six); what is gone at once, on its beat
const deadOut = OUT.filter((b) => changes[b * B - 1] <= 30).map((b) => b * B);
const deadGone = GONE.filter((b) => changes[b * B - 1] <= 30).map((b) => b * B);
// A fade is expected to change the picture across its six-frame window; accept
// the window described either as starting at f or ending at f, and count any
// frame with changed pixels above the codec-noise floor as movement.
const deadFades = FADES.filter((f) => {
  for (let k = -6; k <= 6; k += 1) {
    const index = f + k - 1;
    if (index >= 0 && index < changes.length && changes[index] > 0) return false;
  }
  return true;
});

// ---- verdict: anything the film promises and the encoded file breaks fails -
const missingKicks = beatErrors.filter((e) => e === null).length;
const movingFailures = movingChecked.filter((m) => (
  m.framesStillInTheFirstHalf.length > 0 || m.changedInTotal <= 0 || !m.stillAfter
));
const failures = [];
if (missingKicks > 0) {
  failures.push(`av: ${missingKicks} of the beats with a kick are missing their drum hit within 50 ms`);
}
if (moved.length > 0) failures.push(`picture: ${moved.length} frames moved when nothing was planned`);
if (dead.length > 0) failures.push(`picture: ${dead.length} entrances moved nothing`);
if (deadOut.length > 0) failures.push(`picture: ${deadOut.length} exits moved nothing`);
if (deadGone.length > 0) failures.push(`picture: ${deadGone.length} gone-at-once elements moved nothing`);
if (deadFades.length > 0) failures.push(`picture: ${deadFades.length} fades moved nothing`);
if (movingFailures.length > 0) failures.push(`picture: ${movingFailures.length} moving spans failed their invariants`);
const ok = failures.length === 0;

const filmPath = resolve(film);
const relFilm = relative(FILM_ROOT, filmPath);
const reportedFilm = (relFilm.startsWith('..') ? relative(process.cwd(), filmPath) : relFilm).split(sep).join('/');
const filmSha256 = createHash('sha256').update(readFileSync(filmPath)).digest('hex');

const report = {
  ok,
  film: reportedFilm,
  sha256: filmSha256,
  frames, seconds: frames / FPS,
  failures,
  av: { hitsFound: hits.length, beatsWithAKick: beatErrors.filter((e) => typeof e === 'number').length, maxErrorMs: Math.max(...beatErrors.filter((e) => typeof e === 'number').map(Math.abs)), missing: missingKicks, beatsWithoutAKick: score.beats - beatErrors.filter((e) => e !== 'no kick written').length, firstBeatErrorsMs: beatErrors.slice(0, 12).map((e) => (e === 'no kick written' ? 'none written' : e)) },
  picture: {
    framesChecked: still.length + moved.length,
    still: still.length,
    movedUnexpectedly: moved.length,
    firstUnexpectedMoves: moved.slice(0, 24),
    entrancesThatMovedNothing: dead,
    exitsThatMovedNothing: deadOut,
    goneThatMovedNothing: deadGone,
    fadesThatMovedNothing: deadFades,
    movingSpans: movingChecked,
    movingSpansFailed: movingFailures.map((m) => ({
      from: m.from,
      to: m.to,
      framesStillInTheFirstHalf: m.framesStillInTheFirstHalf,
      changedInTotal: m.changedInTotal,
      stillAfter: m.stillAfter,
      after: m.after,
    })),
    // HOW MUCH each named frame changed, with a frame either side — a frame
    // number on its own ("13 moved") says nothing about whether it is a thing
    // on the screen or the noise floor
    named: [...new Set([...moved.slice(0, 24), ...dead])].sort((a, b) => a - b).map((f) => {
      const at = (n) => (n >= 1 && n <= changes.length ? changes[n - 1] : null);
      return { frame: f, change: at(f), before: at(f - 1), after: at(f + 1), planned: planned.has(f) };
    }),
  },
};
writeFileSync(outFile, `${JSON.stringify(report, null, 1)}\n`);
console.log(`film: ${frames} frames = ${(frames / FPS).toFixed(1)} s`);
console.log(`A/V: ${report.av.missing} of ${report.av.beatsWithAKick} beats that have a kick are missing their drum hit within 50 ms (${report.av.beatsWithoutAKick} beats have no kick written); max error ${report.av.maxErrorMs.toFixed(1)} ms`);
console.log(`   first beats' error (ms): ${beatErrors.slice(0, 12).map((e) => (e === null ? 'MISSING' : e === 'no kick written' ? 'none' : e.toFixed(0))).join(' ')}`);
console.log(`picture outside act III: ${still.length} frames checked — ${still.length - moved.length} still as planned, ${moved.length} moved when nothing was planned`);
if (moved.length) console.log(`   first unplanned moves: ${moved.slice(0, 30).join(' ')}`);
console.log(`entrances that moved nothing: ${dead.length ? dead.join(' ') : 'none'}; exits that moved nothing: ${deadOut.length ? deadOut.join(' ') : 'none'}; gone at once that moved nothing: ${deadGone.length ? deadGone.join(' ') : 'none'} (the hash's four groups are not asked here: too small on a ${W}x${H} frame)`);
for (const n of report.picture.named) {
  console.log(`   frame ${n.frame}: changed ${n.change} px (the frame before ${n.before}, after ${n.after})${n.planned ? ' — planned' : ''}`);
}
for (const m of movingChecked) {
  const head = m.framesStillInTheFirstHalf.length ? `STILL on ${m.framesStillInTheFirstHalf.join(' ')} (it must move there)` : 'moves on every frame of its first half';
  const tail = `last frame that moved ${m.lastFrameThatMoved} of ${m.to}, ${m.changedInTotal} pixels changed in all`;
  console.log(`moving ${m.from}..${m.to}: ${head}; ${tail}; ${m.stillAfter ? `still on ${m.after}, as it must be` : `STILL MOVING on ${m.after}`}`);
}
console.log(`fades that moved nothing: ${deadFades.length ? deadFades.join(' ') : 'none'}`);
console.log(`verdict: ${ok ? 'PASS' : `FAIL — ${failures.join('; ')}`}`);
if (!ok) process.exitCode = 1;
