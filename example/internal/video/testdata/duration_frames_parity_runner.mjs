// Host/timeline frame-count parity (2026-11-25).
//
// The host computes a render's frame count with DurationFrames (Go,
// service.go). The projected page computes it AGAIN in timeline-builder.js,
// and the two must agree to the frame or every node window ends one frame
// late/early. Both snap float noise before ceiling; if either side changes
// its tolerance or formula, this harness fails.
//
// It evaluates the REAL snapToInteger from timeline-builder.js — extracted
// from the source text, not re-typed here — so an edit to the builder that
// drifts from Go is caught even though the full builder needs gsap + a DOM.
//
// Reads "frame-count-vectors.json" from stdin:
//   { tolerance: number, vectors: [{ frames, durationSec, fps }] }
// Prints one JSON line: { ok, checked, mismatches: [...] }
'use strict';

import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const builderPath = path.join(here, '..', 'app', 'timeline-builder.js');
const source = fs.readFileSync(builderPath, 'utf8');

// --- extract the real snap code from the builder ----------------------------
// Anchored on the exact declarations; if the builder is refactored so these
// anchors move, fail loudly instead of silently testing nothing.
const tolMatch = /var FRAME_SNAP = ([0-9.eE+-]+);/u.exec(source);
const fnStart = source.indexOf('function snapToInteger(value) {');
if (tolMatch === null || fnStart === -1) {
  throw new Error('timeline-builder.js: FRAME_SNAP / snapToInteger not found — update this harness');
}
const fnEnd = source.indexOf('\n  }\n', fnStart);
if (fnEnd === -1) throw new Error('timeline-builder.js: snapToInteger end not found');
const fnText = source.slice(fnStart, fnEnd + '\n  }'.length);

const sandbox = {};
vm.createContext(sandbox);
vm.runInContext(`var FRAME_SNAP = ${tolMatch[1]};\n${fnText}`, sandbox);
if (typeof sandbox.snapToInteger !== 'function') {
  throw new Error('snapToInteger did not evaluate to a function');
}

// This is exactly the builder's expression for the frame count.
function builderDurationFrames(durationSec, fps) {
  return Math.max(1, Math.ceil(sandbox.snapToInteger(durationSec * fps)));
}

// --- vectors ----------------------------------------------------------------
const input = JSON.parse(fs.readFileSync(0, 'utf8'));
const mismatches = [];
let checked = 0;
for (const vector of input.vectors) {
  const got = builderDurationFrames(vector.durationSec, vector.fps);
  checked += 1;
  if (got !== vector.frames) {
    mismatches.push({ frames: vector.frames, fps: vector.fps, durationSec: vector.durationSec, builder: got });
  }
}

const out = {
  ok: mismatches.length === 0,
  tolerance: Number(tolMatch[1]),
  expectedTolerance: input.tolerance,
  toleranceMatches: Number(tolMatch[1]) === input.tolerance,
  checked,
  mismatches: mismatches.slice(0, 10),
};
console.log(JSON.stringify(out));
if (!out.ok || !out.toleranceMatches) process.exit(1);
