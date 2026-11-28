// The score of film 01: 30 s at 150 bpm, written sample by sample.
//
//   node score.mjs <out.wav> <out.json>
//
// Why written and not generated with ffmpeg's filters: every note is placed
// by the code below, at beat * 0.4 s, so the beat IS known — not estimated.
// That is what lets the film be cut on it and the cut be verified afterwards.
//
// 150 bpm at 30 fps is 12 frames a beat and 6 a half beat: both whole frames.
// (120 bpm has 7.5 frames a half beat, so a loop's peak would fall between
// frames.) 30 s = 75 beats = 18 bars + 3 beats; the last 3 are the outro.
//
// Structure — the music tells the same story the picture will:
//
//   bars  1– 4   beats  0–15   INTRO     kick on the beat + hats, a rising pad
//   bars  5–12   beats 16–47   BUILD     bass enters, clap on 2 and 4, chords
//   bars 13–17   beats 48–71   FULL      everything, chords change every bar
//   beat  72–74  beats 72–74   OUTRO     one last hit and a held chord
import { writeFileSync } from 'node:fs';

const [outWav, outJson] = process.argv.slice(2);
const RATE = 48000;
const BPM = 150;
const FPS = 30;
const BEAT = 60 / BPM; // 0.4 s
const BEATS = 75;
const SECONDS = BEATS * BEAT; // 30 s exactly
const N = Math.round(SECONDS * RATE);

const left = new Float64Array(N);
const right = new Float64Array(N);

let seed = 20261126;
const rnd = () => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed / 0x7fffffff * 2 - 1; };

/** Add a mono sound into the stereo buffers at time t (s), spread by pan (-1..1). */
function place(t, pan, fn, gain = 1) {
  const start = Math.round(t * RATE);
  const l = Math.cos((pan + 1) * Math.PI / 4) * gain;
  const r = Math.sin((pan + 1) * Math.PI / 4) * gain;
  for (let i = 0; start + i < N; i++) {
    const v = fn(i / RATE);
    if (v === null) break;
    left[start + i] += v * l;
    right[start + i] += v * r;
  }
}

// ---- instruments (each returns null once it has gone silent) ----
function kick() { let phase = 0; return (t) => { if (t > 0.32) return null; phase += (48 + 110 * Math.exp(-t * 36)) / RATE; return Math.sin(2 * Math.PI * phase) * Math.exp(-t * 11); }; }
function snare() { return (t) => { if (t > 0.2) return null; const noise = rnd() * Math.exp(-t * 38); const tone = Math.sin(2 * Math.PI * 190 * t) * Math.exp(-t * 28) * 0.5; return (noise * 0.7 + tone) * 0.8; }; }
function hat(open) { const decay = open ? 28 : 110; return (t) => { if (t > (open ? 0.16 : 0.06)) return null; return rnd() * Math.exp(-t * decay) * 0.33; }; }
function clap() { return (t) => { if (t > 0.2) return null; let v = 0; for (const d of [0, 0.011, 0.022]) v += (t >= d ? rnd() * Math.exp(-(t - d) * 90) : 0); return v * 0.5; }; }
function bass(freq, len) { let phase = 0; return (t) => { if (t > len) return null; phase += freq / RATE; const env = Math.min(1, t * 200) * Math.exp(-t * 3); return (Math.sin(2 * Math.PI * phase) * 0.8 + Math.sin(4 * Math.PI * phase) * 0.2) * env; }; }
function pad(freqs, len) { const ph = freqs.map(() => rnd() * 6.28); const detune = freqs.map((f) => [f * 0.996, f, f * 1.004]); return (t) => { if (t > len) return null; const attack = Math.min(1, t / 0.25), release = Math.min(1, (len - t) / 0.3); let v = 0; for (let k = 0; k < freqs.length; k++) for (const f of detune[k]) { ph[k] += f / RATE; v += Math.sin(2 * Math.PI * ph[k]); } return v / (freqs.length * 3) * attack * release; }; }
function pluck(freq) { let phase = 0; return (t) => { if (t > 0.5) return null; phase += freq / RATE; return Math.sin(2 * Math.PI * phase) * Math.exp(-t * 9) * 0.5; }; }

// ---- harmony: A minor, a progression that lifts and resolves ----
const HZ = (semitonesFromA2) => 110 * 2 ** (semitonesFromA2 / 12);
const CHORDS = [ // [bass semitones from A2, chord tones as semitones from that bass]
  [0, [12, 15, 19]], // A minor
  [3, [12, 16, 19]], // C major
  [5, [12, 16, 19]], // D minor
  [7, [12, 16, 19]], // E major
  [-2, [12, 15, 19]], // G major
  [0, [12, 15, 19]], // A minor
  [5, [12, 16, 19]], // D minor
  [7, [12, 16, 19]], // E major
];
const chordAt = (bar) => CHORDS[bar % CHORDS.length];

// ---- the arrangement ----
const events = [];
for (let beat = 0; beat < BEATS; beat++) {
  const t = beat * BEAT;
  const bar = Math.floor(beat / 4), inBar = beat % 4;
  const [root, tones] = chordAt(bar);
  const full = beat >= 48, build = beat >= 16 && beat < 48, intro = beat < 16;

  // OUTRO (beats 72–74): one hit on 72, then a held chord that fades to the end.
  if (beat >= 72) {
    if (beat === 72) {
      events.push({ beat, what: 'kick' }); place(t, 0, kick(), 1);
      events.push({ beat, what: 'crash' }); place(t, 0, hat(true), 0.9);
      events.push({ beat, what: 'chord (held to the end)' }); place(t, 0, pad(tones.map((s) => HZ(root + s)), SECONDS - t), 0.9);
    }
    continue;
  }

  // KICK: every beat from the first bar — the pulse the picture is cut to.
  events.push({ beat, what: 'kick' }); place(t, 0, kick(), 0.95);

  // HATS: off-beats (the "and") — the half-beat, where the loops peak.
  events.push({ beat, what: 'hat', half: true }); place(t + BEAT / 2, 0.35, hat(false), intro ? 0.7 : 1);
  if (build || full) events.push({ beat, what: 'hat' }), place(t, -0.35, hat(false), 0.8);

  // BASS: a note on the beat and one on the "and" of 2 and 4.
  if (build || full) {
    const f = HZ(root);
    events.push({ beat, what: 'bass' }); place(t, 0, bass(f, BEAT * 0.9), 0.75);
    if (inBar === 1 || inBar === 3) { events.push({ beat, what: 'bass', half: true }); place(t + BEAT / 2, 0, bass(f, BEAT * 0.4), 0.6); }
  }

  // CLAP on 2 and 4 once the build starts.
  if ((build || full) && (inBar === 1 || inBar === 3)) { events.push({ beat, what: 'clap' }); place(t, 0.1, clap(), 0.8); }

  // CHORDS: a pad per bar; in the full section also a pluck on every beat.
  if (inBar === 0) { events.push({ beat, what: 'pad' }); place(t, -0.2, pad(tones.map((s) => HZ(root + s + 12)), BEAT * 4), intro ? 0.5 : 0.8); }
  if (full) { events.push({ beat, what: 'pluck' }); place(t, 0.5, pluck(HZ(root + tones[beat % 3] + 24)), 0.55); }

  // A rising sweep across the last bar of the intro and of the build: the cue that a section starts.
  if (beat === 12 || beat === 44) {
    let phase = 0;
    place(t, 0, (s) => { const u = s / (BEAT * 4); if (u >= 1) return null; phase += (200 + 1400 * u * u) / RATE; return Math.sin(2 * Math.PI * phase) * u * 0.18; }, 1);
  }
}

// ---- master: soft clip, normalise to a sane level, fade the very end ----
let peak = 0;
for (let i = 0; i < N; i++) { left[i] = Math.tanh(left[i] * 1.2); right[i] = Math.tanh(right[i] * 1.2); peak = Math.max(peak, Math.abs(left[i]), Math.abs(right[i])); }
const gain = 0.72 / peak;
const fadeFrom = Math.round((SECONDS - 0.35) * RATE);
const pcm = Buffer.alloc(N * 4);
for (let i = 0; i < N; i++) {
  const fade = i > fadeFrom ? (N - i) / (N - fadeFrom) : 1;
  pcm.writeInt16LE(Math.round(Math.max(-1, Math.min(1, left[i] * gain * fade)) * 32767), i * 4);
  pcm.writeInt16LE(Math.round(Math.max(-1, Math.min(1, right[i] * gain * fade)) * 32767), i * 4 + 2);
}
const header = Buffer.alloc(44);
header.write('RIFF', 0); header.writeUInt32LE(36 + pcm.length, 4); header.write('WAVE', 8); header.write('fmt ', 12);
header.writeUInt32LE(16, 16); header.writeUInt16LE(1, 20); header.writeUInt16LE(2, 22); header.writeUInt32LE(RATE, 24);
header.writeUInt32LE(RATE * 4, 28); header.writeUInt16LE(4, 32); header.writeUInt16LE(16, 34); header.write('data', 36); header.writeUInt32LE(pcm.length, 40);
writeFileSync(outWav, Buffer.concat([header, pcm]));

const count = (what) => events.filter((e) => e.what === what).length;
writeFileSync(outJson, `${JSON.stringify({
  madeBy: 'examples/film-01/src/score.mjs', bpm: BPM, fps: FPS, framesPerBeat: 60 / BPM * FPS, beatSeconds: BEAT,
  beats: BEATS, bars: Math.floor(BEATS / 4), seconds: SECONDS,
  sections: { intro: [0, 15], build: [16, 47], full: [48, 71], outro: [72, 74] },
  beatTimes: Array.from({ length: BEATS }, (_, b) => b * BEAT),
  halfBeatTimes: Array.from({ length: BEATS }, (_, b) => b * BEAT + BEAT / 2),
  events: { kick: count('kick'), hat: count('hat'), bass: count('bass'), clap: count('clap'), pad: count('pad'), pluck: count('pluck') },
}, null, 1)}\n`);
console.log(`score: ${BPM} bpm, ${BEATS} beats = ${SECONDS} s, ${60 / BPM * FPS} frames a beat`);
console.log(`events: ${Object.entries({ kick: count('kick'), hat: count('hat'), bass: count('bass'), clap: count('clap'), pad: count('pad'), pluck: count('pluck') }).map(([k, v]) => `${k} x${v}`).join(', ')}`);
console.log(`sections (beats): intro 0-15, build 16-47, full 48-71, outro 72-74`);
