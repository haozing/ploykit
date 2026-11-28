#!/usr/bin/env node
/**
 * Generate the cross-repo contract vectors.
 *
 *   node agent-surface/generate-vectors.mjs
 *
 * Both repositories consume these files:
 *   - tovideo/node-compiler/tests/shared-vectors.test.ts (TypeScript side)
 *   - ploykit  internal/video/app/testvectors/        (Go canonical + consumer)
 *
 * The TypeScript implementation is the contract owner: it produces the
 * expected values. The Go and consumer tests only ASSERT against them, so a
 * drift on either side fails a test instead of waiting for someone to remember
 * to re-run a parity check.
 *
 * Output is byte-deterministic: running this twice yields identical files.
 * Only public dist entry points are used.
 */
import { createHash } from 'node:crypto';
import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { stableStringify } from '../dist/index.js';
import { sampleMotionTrack } from '../dist/index.js';

const here = dirname(fileURLToPath(import.meta.url));
const OUT = join(here, 'vectors');

function sha256(text) {
  return createHash('sha256').update(text, 'utf8').digest('hex');
}

// ---------------------------------------------------------------------------
// Canonical JSON
// ---------------------------------------------------------------------------

/**
 * Every awkward case the two serialisers could disagree on. Each vector is a
 * raw JSON TEXT (not a JS value) so the number formatting is fixed by the
 * author, not by whatever the generator's engine happened to produce:
 * `10.000000000001` must stay spelled that way through both sides.
 */
const CANONICAL_CASES = [
  // key ordering, nesting
  { name: 'object-key-order', text: '{"z":1,"a":2,"m":3}' },
  { name: 'nested-key-order', text: '{"b":{"y":1,"x":2},"a":{"d":4,"c":3}}' },
  { name: 'deep-nesting', text: '{"a":{"b":{"c":{"d":{"e":{"f":[1,{"h":2,"g":3}]}}}}}}' },
  { name: 'numeric-like-keys-sort-as-strings', text: '{"10":1,"2":2,"1":3}' },
  // arrays keep order
  { name: 'array-order-preserved', text: '[3,1,2]' },
  { name: 'array-of-objects-key-order', text: '[{"b":1,"a":2},{"d":3,"c":4}]' },
  { name: 'nested-arrays', text: '[[1,2],[3,[4,[5]]]]' },
  // empties
  { name: 'empty-object', text: '{}' },
  { name: 'empty-array', text: '[]' },
  { name: 'empty-object-in-array', text: '[{},[]]' },
  { name: 'object-with-empty-values', text: '{"a":{},"b":[],"c":null}' },
  // scalars
  { name: 'null', text: 'null' },
  { name: 'true', text: 'true' },
  { name: 'false', text: 'false' },
  { name: 'number-zero', text: '0' },
  { name: 'negative-zero', text: '-0' },
  { name: 'integer', text: '42' },
  { name: 'negative-integer', text: '-42' },
  { name: 'float-noise', text: '10.000000000001' },
  { name: 'float-precision', text: '0.30000000000000004' },
  { name: 'float-trailing-zero-dropped', text: '1.500' },
  { name: 'small-float', text: '0.000001' },
  { name: 'large-integer-safe', text: '9007199254740991' },
  { name: 'large-integer-beyond-safe', text: '9007199254740993' },
  { name: 'exponent-form', text: '1e21' },
  { name: 'negative-exponent-form', text: '1e-7' },
  // strings
  { name: 'string-empty', text: '""' },
  { name: 'string-ascii', text: '"hello world"' },
  { name: 'string-quotes', text: '"say \\"hi\\""' },
  { name: 'string-backslash', text: '"a\\\\b"' },
  { name: 'string-control-chars', text: '"line1\\nline2\\ttab"' },
  { name: 'string-unicode-escape-in-source', text: '"\\u4e2d\\u6587"' },
  { name: 'string-cjk', text: '"中文测试"' },
  { name: 'string-emoji', text: '"👍🏽 🇨🇳"' },
  { name: 'string-combining-character', text: '"e\\u0301"' },
  { name: 'string-rtl', text: '"مرحبا"' },
  { name: 'string-surrogate-pair', text: '"\\ud83d\\ude00"' },
  { name: 'string-nul-escape', text: '"a\\u0000b"' },
  { name: 'string-key-needs-escaping', text: '{"a\\"b":1,"c\\nd":2}' },
  { name: 'string-key-unicode', text: '{"中":1,"é":2,"👍":3}' },
  { name: 'string-looks-like-number', text: '"123"' },
  // mixed realistic shapes (what a bundle actually looks like)
  {
    name: 'realistic-motion-track',
    text: '{"target":"body.scaleX","before":"hold","keys":[{"value":1,"frame":0},{"value":1.06,"frame":8},{"value":1,"frame":14}],"easing":"linear","after":"hold"}',
  },
  {
    name: 'realistic-frame',
    text: '{"width":240,"y":190,"height":280,"x":100}',
  },
];

const canonicalVectors = CANONICAL_CASES.map((item) => {
  // Parse with the JS engine, then let the CONTRACT implementation canonicalise.
  const value = JSON.parse(item.text);
  const canonical = stableStringify(value);
  return {
    name: item.name,
    input: item.text,
    canonical,
    sha256: sha256(canonical),
  };
});

// ---------------------------------------------------------------------------
// Motion sampling
// ---------------------------------------------------------------------------

/** A track as it appears in an artifact bundle. */
function track(target, keys) {
  return { target, keys, before: 'hold', after: 'hold', easing: 'linear' };
}

function samples(spec, frames) {
  return frames.map((frame) => ({ frame, value: sampleMotionTrack(spec, frame) }));
}

const MOTION_CASES = [
  {
    name: 'hold-before-and-after',
    track: track('a.opacity', [{ frame: 10, value: 0 }, { frame: 20, value: 1 }]),
    frameCount: 30,
    frames: [0, 5, 9, 10, 15, 20, 21, 29],
  },
  {
    name: 'exact-key-frames',
    track: track('a.translateY', [{ frame: 0, value: 0 }, { frame: 8, value: -24 }, { frame: 15, value: 0 }]),
    frameCount: 16,
    frames: [0, 8, 15],
  },
  {
    name: 'linear-midpoint',
    track: track('a.scaleX', [{ frame: 0, value: 1 }, { frame: 10, value: 2 }]),
    frameCount: 11,
    frames: [0, 1, 2, 5, 9, 10],
  },
  {
    name: 'multi-key-loop',
    track: track('a.translateY', [0, 15, 30, 45].flatMap((f) => [{ frame: f, value: 0 }, { frame: f + 8, value: -24 }])),
    frameCount: 60,
    frames: [0, 4, 8, 12, 15, 23, 30, 38, 45, 53, 59],
  },
  {
    name: 'descending-values',
    track: track('a.opacity', [{ frame: 0, value: 1 }, { frame: 12, value: 0 }]),
    frameCount: 13,
    frames: [0, 3, 6, 9, 12],
  },
  {
    name: 'negative-to-positive-crossing',
    track: track('a.translateX', [{ frame: 0, value: -48 }, { frame: 30, value: 0 }]),
    frameCount: 31,
    frames: [0, 15, 16, 30],
  },
  {
    name: 'progress-boundaries',
    track: track('link.progress', [{ frame: 5, value: 0 }, { frame: 25, value: 1 }]),
    frameCount: 30,
    frames: [0, 5, 10, 15, 20, 25, 29],
  },
  {
    name: 'scale-must-stay-positive',
    track: track('a.scaleY', [{ frame: 0, value: 0.25 }, { frame: 6, value: 1 }]),
    frameCount: 8,
    frames: [0, 3, 6, 7],
  },
  {
    name: 'degenerate-single-key',
    track: track('a.rotation', [{ frame: 3, value: 10 }]),
    frameCount: 6,
    frames: [0, 3, 5],
  },
  {
    name: 'non-integer-values',
    track: track('a.rotation', [{ frame: 0, value: 0 }, { frame: 10, value: 3.3 }]),
    frameCount: 11,
    frames: [0, 3, 7, 10],
  },
];

const motionVectors = MOTION_CASES.map((item) => ({
  name: item.name,
  track: item.track,
  frameCount: item.frameCount,
  samples: samples(item.track, item.frames),
}));

// ---------------------------------------------------------------------------
// Write (stable formatting, trailing newline)
// ---------------------------------------------------------------------------

function write(name, data) {
  mkdirSync(OUT, { recursive: true });
  const path = join(OUT, name);
  writeFileSync(path, `${JSON.stringify(data, null, 2)}\n`, 'utf8');
  return path;
}

const header = {
  generatedBy: 'node-compiler/agent-surface/generate-vectors.mjs',
  contract: 'TypeScript implementation is the owner; other repositories assert against these values.',
};

const canonicalPath = write('canonical-vectors.json', { ...header, vectors: canonicalVectors });
const motionPath = write('motion-sampling-vectors.json', { ...header, vectors: motionVectors });

console.log(`canonical vectors: ${canonicalVectors.length} -> ${resolve(canonicalPath)}`);
console.log(`motion sampling vectors: ${motionVectors.length} -> ${resolve(motionPath)}`);
// The negative-zero case is the one most likely to split the two engines; make
// it visible in the log rather than buried in a file.
const negZero = canonicalVectors.find((vector) => vector.name === 'negative-zero');
console.log(`negative-zero canonical: ${negZero.canonical} (sha ${negZero.sha256.slice(0, 12)})`);
