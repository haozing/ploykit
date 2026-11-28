// Tempo of a track, read from the audio itself — in steps that can each be checked.
//
//   node tempo.mjs calib <bpm> <seconds> <out.wav>   write a click track of a KNOWN tempo
//   node tempo.mjs analyze <in.wav>                    estimate the tempo
//
// Two independent readings are reported for every file, and a file is only
// trusted when they agree:
//
//   autocorrelation   which lag makes the onset-strength signal line up with itself
//   phase fit         given a candidate period, do the strongest onsets sit at ONE phase
//
// The first detector written for this (a flux threshold of 1.5x the mean) found
// 1031 "onsets" in 56 s — noise, not beats — and its "most common interval"
// was 10 ms. So: calibrate on a known tempo first, and never report a number
// the calibration did not reproduce.
import { readFileSync, writeFileSync } from 'node:fs';

const RATE = 48000;
const HOP_MS = 10; // onset strength is sampled every 10 ms
const [mode, ...rest] = process.argv.slice(2);

function writeWav(mono) {
  const data = Buffer.alloc(mono.length * 2);
  for (let i = 0; i < mono.length; i++) data.writeInt16LE(Math.max(-32768, Math.min(32767, Math.round(mono[i] * 32767))), i * 2);
  const h = Buffer.alloc(44);
  h.write('RIFF', 0); h.writeUInt32LE(36 + data.length, 4); h.write('WAVE', 8); h.write('fmt ', 12);
  h.writeUInt32LE(16, 16); h.writeUInt16LE(1, 20); h.writeUInt16LE(1, 22); h.writeUInt32LE(RATE, 24);
  h.writeUInt32LE(RATE * 2, 28); h.writeUInt16LE(2, 32); h.writeUInt16LE(16, 34); h.write('data', 36); h.writeUInt32LE(data.length, 40);
  writeFileSync(rest[2], Buffer.concat([h, data]));
}

function readWav(file) {
  const buf = readFileSync(file);
  let pos = 12, ch = 0, rate = 0, data = null;
  while (pos + 8 <= buf.length) {
    const id = buf.toString('ascii', pos, pos + 4), size = buf.readUInt32LE(pos + 4), b = pos + 8;
    if (id === 'fmt ') { ch = buf.readUInt16LE(b + 2); rate = buf.readUInt32LE(b + 4); }
    if (id === 'data') { data = buf.subarray(b, b + size); break; }
    pos = b + size + (size & 1);
  }
  if (!data) throw new Error(`${file}: no data chunk`);
  const n = Math.floor(data.length / (2 * ch));
  const x = new Float64Array(n);
  for (let i = 0; i < n; i++) { let s = 0; for (let c = 0; c < ch; c++) s += data.readInt16LE((i * ch + c) * 2); x[i] = s / ch / 32768; }
  return { x, rate, seconds: n / rate };
}

/**
 * Onset strength: how much MORE energy there is in this 10 ms step than in
 * the last one, on the band where the beat lives. Negative changes count as
 * zero (a beat is a rise, not a fall). This is the signal every tempo below
 * is read from, so it is computed once and passed around.
 */
function onsetStrength(x, rate) {
  const hop = Math.round(rate * HOP_MS / 1000);
  const frames = Math.floor(x.length / hop) - 1;
  const energy = new Float64Array(frames);
  // one-pole band emphasis: subtract a slow average (removes the bass drone),
  // then keep what is left (the attack of drums and plucks)
  let slow = 0;
  for (let i = 0, f = 0; f < frames; f++) {
    let e = 0;
    const end = (f + 1) * hop;
    for (; i < end; i++) { slow += 0.002 * (x[i] - slow); const d = x[i] - slow; e += d * d; }
    energy[f] = Math.sqrt(e / hop);
  }
  const onset = new Float64Array(frames);
  for (let f = 1; f < frames; f++) onset[f] = Math.max(0, energy[f] - energy[f - 1]);
  return onset;
}

function autocorrelationPeaks(onset, minMs, maxMs) {
  const out = [];
  for (let lagMs = minMs; lagMs <= maxMs; lagMs += HOP_MS) {
    const lag = Math.round(lagMs / HOP_MS);
    let s = 0;
    for (let f = lag; f < onset.length; f++) s += onset[f] * onset[f - lag];
    out.push([lagMs, s / (onset.length - lag)]);
  }
  const max = Math.max(...out.map((o) => o[1]));
  const peaks = [];
  for (let i = 1; i < out.length - 1; i++) {
    if (out[i][1] >= out[i - 1][1] && out[i][1] >= out[i + 1][1] && out[i][1] > max * 0.5) peaks.push(out[i]);
  }
  return peaks.sort((a, b) => b[1] - a[1]).map(([lag, c]) => ({ lagMs: lag, bpm: 60000 / lag, strength: c / max }));
}

/**
 * Phase fit: for a period p (in steps), fold every onset onto its position in
 * the cycle and add up the strength there. A real beat puts most of the
 * strength on ONE phase (a sharp peak); a wrong period smears it. Returns how
 * concentrated the folded profile is (1 = all in one step) and the best phase.
 */
function phaseFit(onset, periodMs) {
  const period = periodMs / HOP_MS;
  const bins = 20;
  const profile = new Float64Array(bins);
  for (let f = 0; f < onset.length; f++) profile[Math.floor(((f / period) % 1) * bins) % bins] += onset[f];
  const total = profile.reduce((a, b) => a + b, 0) || 1;
  const peak = Math.max(...profile);
  // concentration: share of the strength in the best bin and its two neighbours
  const i = profile.indexOf(peak);
  const near = profile[(i + bins - 1) % bins] + peak + profile[(i + 1) % bins];
  return { concentration: near / total, phaseMs: (i / bins) * periodMs };
}

function analyze(file) {
  const { x, rate, seconds } = readWav(file);
  const onset = onsetStrength(x, rate);
  const peaks = autocorrelationPeaks(onset, 250, 1000).slice(0, 8);
  console.log(`${file}: ${seconds.toFixed(2)} s`);
  console.log('  autocorrelation peaks (period -> bpm, strength, phase fit):');
  for (const p of peaks) {
    const fit = phaseFit(onset, p.lagMs);
    console.log(`    ${p.lagMs} ms  ${p.bpm.toFixed(1).padStart(6)} bpm   strength ${p.strength.toFixed(2)}   phase concentration ${fit.concentration.toFixed(2)}  at ${fit.phaseMs.toFixed(0)} ms`);
  }
  // The beat is the SMALLEST period among the strong peaks whose phase is
  // sharp: autocorrelation peaks at 2 and 4 beats as well as at 1.
  const sharp = peaks.filter((p) => p.strength > 0.8 && phaseFit(onset, p.lagMs).concentration > 0.25);
  const beat = sharp.sort((a, b) => a.lagMs - b.lagMs)[0];
  if (beat) {
    const fit = phaseFit(onset, beat.lagMs);
    console.log(`  -> beat ${beat.bpm.toFixed(1)} bpm (period ${beat.lagMs} ms), first beat near ${fit.phaseMs.toFixed(0)} ms + n x ${beat.lagMs}`);
  } else {
    console.log('  -> no sharp, strong period found');
  }
  return { beat, onset };
}

if (mode === 'calib') {
  const bpm = Number(rest[0]), secs = Number(rest[1]);
  const n = Math.round(secs * RATE), x = new Float64Array(n), period = 60 / bpm;
  // a drum-like click every beat, on a bed of quiet noise so the detector is not handed a trivially clean signal
  let seed = 12345;
  const rnd = () => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed / 0x7fffffff * 2 - 1; };
  for (let i = 0; i < n; i++) {
    const t = i / RATE, inBeat = t % period;
    x[i] = (inBeat < 0.03 ? Math.sin(2 * Math.PI * 180 * inBeat) * Math.exp(-inBeat * 120) : 0) + rnd() * 0.02;
  }
  writeWav(x);
  console.log(`wrote a click track: exactly ${bpm} bpm, ${secs} s -> ${rest[2]}`);
} else if (mode === 'analyze') {
  analyze(rest[0]);
} else {
  console.error('usage: tempo.mjs calib <bpm> <seconds> <out.wav> | analyze <in.wav>');
  process.exit(2);
}
