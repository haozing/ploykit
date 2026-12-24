// Every onset in a track, located one by one — no period assumed.
//
//   node onsets.mjs <in.wav> <fromSec> <toSec> <out.json>
//
// An onset is a step where the energy rises sharply and then falls back:
// a local peak of the energy derivative that stands clear of what is around
// it. Nothing here knows about tempo. What comes out is a list of times and
// how strong each rise was, so the beats can be picked from the list and the
// picking can be checked against the list.
//
// Two bands are read separately, because a kick and a snare are different
// events and a single "loudness" signal blurs them: LOW (below ~150 Hz, the
// kick) and MID (150 Hz – 2 kHz, the snare and the instruments' attack).
import { readFileSync, writeFileSync } from 'node:fs';

const RATE = 48000;
const [file, fromArg, toArg, outFile] = process.argv.slice(2);
const fromSec = Number(fromArg), toSec = Number(toArg);

const buf = readFileSync(file);
let pos = 12, ch = 0, data = null;
while (pos + 8 <= buf.length) {
  const id = buf.toString('ascii', pos, pos + 4), size = buf.readUInt32LE(pos + 4), b = pos + 8;
  if (id === 'fmt ') ch = buf.readUInt16LE(b + 2);
  if (id === 'data') { data = buf.subarray(b, b + size); break; }
  pos = b + size + (size & 1);
}
// Everything below counts FRAMES (one frame = ch samples); bytes are touched
// only here and at the one readInt16LE below. (A first version mixed the two —
// `from` in frames and `to` in bytes ÷ frame size — and the stretch came out
// negative.)
const framesTotal = Math.floor(data.length / (2 * ch));
const frame0 = Math.round(fromSec * RATE);
const frame1 = Math.min(Math.round(toSec * RATE), framesTotal);
const n = frame1 - frame0;
if (n <= 48000) throw new Error(`the stretch ${fromSec}..${toSec}s holds ${n} frames — nothing to read`);
const x = new Float64Array(n);
for (let i = 0; i < n; i++) {
  let s = 0;
  for (let c = 0; c < ch; c++) s += data.readInt16LE((frame0 + i) * ch * 2 + c * 2);
  x[i] = s / ch / 32768;
}

// Energy envelope per band at 2 ms steps.
const HOP = 96; // 2 ms
const steps = Math.floor(n / HOP) - 1;
function bandEnergy(lowpass) {
  // two one-pole filters: low-pass at `lowpass`, and (for the mid band) minus a slower one
  const out = new Float64Array(steps);
  let fast = 0, slow = 0;
  const kf = 1 - Math.exp(-2 * Math.PI * lowpass / RATE);
  const ks = 1 - Math.exp(-2 * Math.PI * 150 / RATE);
  for (let i = 0, s = 0; s < steps; s++) {
    let e = 0;
    const end = (s + 1) * HOP;
    for (; i < end; i++) {
      fast += kf * (x[i] - fast);
      slow += ks * (x[i] - slow);
      const v = fast - slow; // above 150 Hz for the mid band; for the low band `fast` itself is used below
      e += v * v;
    }
    out[s] = e;
  }
  return out;
}
const low = new Float64Array(steps);
{ // low band: a low-pass at 150 Hz, energy of that alone
  const k = 1 - Math.exp(-2 * Math.PI * 150 / RATE);
  let lp = 0;
  for (let i = 0, s = 0; s < steps; s++) {
    let e = 0;
    const end = (s + 1) * HOP;
    for (; i < end; i++) { lp += k * (x[i] - lp); e += lp * lp; }
    low[s] = e;
  }
}
const mid = bandEnergy(2500);

function onsetsOf(env, minGapSteps) {
  // the rise: how much louder than the recent average this step is
  const rise = new Float64Array(steps);
  let avg = 0;
  for (let s = 0; s < steps; s++) {
    rise[s] = Math.max(0, env[s] - avg);
    avg += (env[s] - avg) / 50; // ~100 ms running average
  }
  const sorted = [...rise].sort((a, b) => b - a);
  const floor = sorted[Math.floor(steps * 0.9)] || 1e-12; // the 90th percentile: "clearly above the background"
  const peaks = [];
  let last = -minGapSteps;
  for (let s = 1; s < steps - 1; s++) {
    if (rise[s] < floor * 1.5) continue;
    if (rise[s] < rise[s - 1] || rise[s] < rise[s + 1]) continue; // a local peak
    if (s - last < minGapSteps) { // too close to the previous one: keep the stronger
      const p = peaks[peaks.length - 1];
      if (rise[s] > p.strength) { p.step = s; p.strength = rise[s]; last = s; }
      continue;
    }
    peaks.push({ step: s, strength: rise[s] });
    last = s;
  }
  return peaks.map((p) => ({ t: fromSec + p.step * HOP / RATE, strength: p.strength }));
}

const lowOnsets = onsetsOf(low, 40);   // at least 80 ms apart
const midOnsets = onsetsOf(mid, 25);   // at least 50 ms apart
console.log(`${file} ${fromSec}..${toSec}s: ${lowOnsets.length} low-band onsets (kick), ${midOnsets.length} mid-band onsets (snare / attack)`);

// Inter-onset intervals: a real rhythm repeats a few of them.
function ioi(list, label) {
  const h = new Map();
  for (let i = 1; i < list.length; i++) {
    const d = list[i].t - list[i - 1].t;
    if (d > 1.2) continue;
    const k = (Math.round(d * 100) / 100).toFixed(2);
    h.set(k, (h.get(k) ?? 0) + 1);
  }
  const top = [...h.entries()].sort((a, b) => b[1] - a[1]).slice(0, 10);
  console.log(`  ${label}: most common gaps (s -> bpm if that gap were one beat):`);
  console.log('    ' + top.map(([k, v]) => `${k}s(${(60 / Number(k)).toFixed(0)}) x${v}`).join('  '));
}
ioi(lowOnsets, 'low ');
ioi(midOnsets, 'mid ');
console.log('  low-band onsets, first 40 (s): ' + lowOnsets.slice(0, 40).map((o) => o.t.toFixed(3)).join(' '));
console.log('  mid-band onsets, first 40 (s): ' + midOnsets.slice(0, 40).map((o) => o.t.toFixed(3)).join(' '));
writeFileSync(outFile, `${JSON.stringify({ fromSec, toSec, low: lowOnsets, mid: midOnsets }, null, 1)}\n`);
