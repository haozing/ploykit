// Mark the beats by hand — and prove each mark against the audio.
//
//   node mark.mjs <onsets.json> <out.json> <t1> <t2> <t3> ...
//
// The beats were READ OFF A SPECTROGRAM (ffmpeg showspectrumpic of 0..8 s:
// fifteen narrow spikes at the bottom, about 0.49 s apart). Reading a picture
// gets a time to about ±20 ms, which is not good enough for a film (a frame
// is 33 ms). So every mark is then SNAPPED to the nearest onset the detector
// found (onsets.mjs, calibrated on a 128 bpm click track), and what happened
// is printed for each: the mark, the onset it snapped to, how far it moved,
// and how strong that onset is. A mark that had to move far, or that snapped
// to something weak, is a mark to look at again — not a beat to trust.
//
// No period is assumed. If the music's tempo drifts, these times drift with it.
import { readFileSync, writeFileSync } from 'node:fs';

const [onsetsFile, outFile, ...markArgs] = process.argv.slice(2);
const { low, mid } = JSON.parse(readFileSync(onsetsFile, 'utf8'));
const marks = markArgs.map(Number);

const SNAP_MS = 60; // a mark further than this from any onset was misread
const rows = [];
for (const t of marks) {
  // nearest onset in either band
  const nearest = (list) => list.reduce((best, o) => (Math.abs(o.t - t) < Math.abs(best.t - t) ? o : best), list[0]);
  const lo = nearest(low), mi = nearest(mid);
  const pick = Math.abs(lo.t - t) <= Math.abs(mi.t - t) ? { ...lo, band: 'low' } : { ...mi, band: 'mid' };
  const moved = (pick.t - t) * 1000;
  rows.push({ read: t, beat: pick.t, movedMs: moved, band: pick.band, strength: pick.strength });
}
const strengths = rows.map((r) => r.strength);
const medianStrength = [...strengths].sort((a, b) => a - b)[Math.floor(strengths.length / 2)];

console.log('  #   read off the picture   snapped to   moved    band   onset strength');
rows.forEach((r, i) => {
  const flag = Math.abs(r.movedMs) > SNAP_MS ? '  <-- FAR: read again' : r.strength < medianStrength * 0.3 ? '  <-- WEAK: read again' : '';
  console.log(`  ${String(i + 1).padStart(2)}   ${r.read.toFixed(3).padStart(14)} s      ${r.beat.toFixed(3).padStart(7)} s   ${r.movedMs >= 0 ? '+' : ''}${r.movedMs.toFixed(0).padStart(4)} ms   ${r.band.padStart(4)}    ${(r.strength * 1e4).toFixed(1).padStart(6)}${flag}`);
});
const beats = rows.map((r) => r.beat);
console.log('\n  gaps between consecutive beats (s):');
const gaps = beats.slice(1).map((b, i) => b - beats[i]);
console.log('    ' + gaps.map((g) => g.toFixed(3)).join('  '));
const mean = gaps.reduce((a, b) => a + b, 0) / gaps.length;
const spread = Math.max(...gaps) - Math.min(...gaps);
console.log(`  mean gap ${mean.toFixed(4)} s = ${(60 / mean).toFixed(1)} bpm; spread ${spread.toFixed(3)} s (${(spread / mean * 100).toFixed(1)}% of a beat)`);
console.log(`  from beat 1 to beat ${beats.length}: ${(beats[beats.length - 1] - beats[0]).toFixed(3)} s over ${beats.length - 1} beats`);
writeFileSync(outFile, `${JSON.stringify({ beats, meanGap: mean, bpm: 60 / mean, spread, rows }, null, 1)}\n`);
