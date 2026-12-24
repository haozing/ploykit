// measure_scene: where does a drawing PAINT on its canvas?
//
// The third of the free-scene tools, for drawings used as PARTS:
//
//   inspect_scene   sanitize only                 — will this be accepted?
//   freeze_scene    sanitize + compile + hash     — make the package
//   measure_scene   sanitize + rasterize + scan   — which rectangle has ink?
//
// Why it exists. A drawing of a character on a 1280x540 canvas freezes into a
// 1280x540 package: the host places a node at its package's viewport, so the
// character comes out tiny in the corner of a package the size of the whole
// stage — and every part then overlaps every other. To crop a drawing to a
// part (a different viewBox, the same picture) the author has to know where
// its ink is, and nothing told them: freeze_scene's answer is the canvas, not
// the drawing. This answers that one question and decides nothing else: how
// to crop and where to place stay the author's.
//
// How it measures, and what that is worth — both were established by
// comparing this rasterizer with the production renderer (Chrome) on the
// same drawings (reports/free-scene-measure-2026-11-26.md):
//
//   shapes, strokes, faint fills (1% opacity)      exact, to the pixel
//   blur radius up to about 10 (feGaussianBlur)    within 2 px
//   blur radius 30 with a wide filter region       20–64 px LARGER than Chrome
//
// The last line is why the answer says how it was measured and how far to
// trust it (`reliable`, `maxBlur`) instead of presenting one number as exact.
import { spawn } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const CHILD = resolve(dirname(fileURLToPath(import.meta.url)), 'measure-scene-child.mjs');
export const MEASURE_UNAVAILABLE = 'MEASURE_UNAVAILABLE';
export const MEASURE_INVALID = 'MEASURE_INVALID';
export const MEASURE_FAILED = 'MEASURE_FAILED';

// Above this blur radius the rasterizer's ink box is known to differ from the
// production renderer's (measured: 7 is exact, 30 is 20–64 px off). 12 sits
// between, on the careful side; there is no measurement AT 12, which is why
// it is called a threshold and not a fact.
const RELIABLE_BLUR = 12;

// The margin the suggested viewBox keeps around the ink, in canvas units.
//
// "Where the ink is" and "where the canvas may safely be cut" are not the
// same rectangle. Cropping a drawing to exactly its ink box and rendering the
// crop in Chrome was compared with rendering the uncropped drawing (4
// drawings with a glow filter of stdDeviation 7, reports/free-scene-measure-
// 2026-11-26.md):
//
//   cropped flush (0 px)     1 of the 4 changed: 45 px differed, 11 of them
//                            on the crop's own border
//   1 px of margin           the differences left the border (3 px remained)
//   6 px of margin           all 4 pixel-for-pixel the uncropped drawing
//
// WHY only that one drawing changed was not found out. What was established
// is the rule, on those four: 6 px is enough, 0 is not. It is a margin, not a
// property of the drawing — and it is NOT room to move in: a part that loops
// needs its travel on top of this (see the tool's description).
export const SAFE_MARGIN = 6;

export const measureSceneArguments = {
  svg: { type: 'string', minLength: 1, description: 'The SVG source text. Root must be <svg> with a viewBox.' },
  // SHAPE only: the aspect-ratio rule belongs to freeze_scene, which answers
  // with a code; the measure tool needs the numbers to rasterize at.
  viewport: {
    type: 'object',
    additionalProperties: false,
    required: ['width', 'height'],
    properties: {
      width: { type: 'number', exclusiveMinimum: 0 },
      height: { type: 'number', exclusiveMinimum: 0 },
    },
    description: 'Rasterize at this size, in pixels: the viewport the part will be frozen with. Omit to use the viewBox\'s own size.',
  },
};

/** The viewBox of a sanitized root <svg>: [x, y, width, height], or null. */
export function viewBoxOf(svg) {
  const root = /<svg\b[^>]*>/.exec(svg);
  if (!root) return null;
  const attribute = /\bviewBox="([^"]*)"/.exec(root[0]);
  if (!attribute) return null;
  const numbers = attribute[1].trim().split(/[\s,]+/u).map(Number);
  return numbers.length === 4 && numbers.every((n) => Number.isFinite(n)) ? numbers : null;
}

/** The largest feGaussianBlur stdDeviation in a sanitized SVG; 0 when there is none. */
export function maxBlurOf(svg) {
  let largest = 0;
  for (const match of svg.matchAll(/<feGaussianBlur\b[^>]*\bstdDeviation="([^"]+)"/gu)) {
    const value = Number(match[1]);
    if (Number.isFinite(value) && value > largest) largest = value;
  }
  return largest;
}

function invalid(message) {
  return { ok: false, errors: [{ code: MEASURE_INVALID, message }] };
}

/**
 * Rasterizes sanitized svg at width x height in a child process and returns
 * what it reports. The child never throws at this process: whatever goes
 * wrong there comes back as { ok: false, code, message }.
 */
function rasterize(svg, width, height) {
  return new Promise((resolvePromise) => {
    const dir = mkdtempSync(join(tmpdir(), 'measure-scene-'));
    const file = join(dir, 'scene.svg');
    let settled = false;
    const finish = (value) => {
      if (settled) return;
      settled = true;
      rmSync(dir, { recursive: true, force: true });
      resolvePromise(value);
    };
    try {
      writeFileSync(file, svg, 'utf8');
    } catch (error) {
      finish({ ok: false, code: MEASURE_FAILED, message: `could not write the drawing to measure: ${error instanceof Error ? error.message : String(error)}` });
      return;
    }
    // One JSON line on stdout is the whole protocol. stderr is kept out of
    // it: resvg may say things there that are not the answer.
    const child = spawn(process.execPath, [CHILD, file, String(width), String(height)], { stdio: ['ignore', 'pipe', 'pipe'] });
    let out = '';
    let err = '';
    child.stdout.on('data', (chunk) => { out += String(chunk); });
    child.stderr.on('data', (chunk) => { err += String(chunk); });
    const timer = setTimeout(() => {
      child.kill();
      finish({ ok: false, code: MEASURE_FAILED, message: 'rasterizing did not finish in 30 s' });
    }, 30_000);
    child.on('error', (error) => {
      clearTimeout(timer);
      finish({ ok: false, code: MEASURE_FAILED, message: `could not start the rasterizer: ${error instanceof Error ? error.message : String(error)}` });
    });
    child.on('close', (code) => {
      clearTimeout(timer);
      const last = out.trim().split('\n').pop() ?? '';
      try {
        const report = JSON.parse(last);
        finish(report && typeof report === 'object' && typeof report.ok === 'boolean'
          ? report
          : { ok: false, code: MEASURE_FAILED, message: 'the rasterizer answered something that is not a report' });
      } catch {
        finish({
          ok: false,
          code: MEASURE_FAILED,
          message: `the rasterizer ${code === null ? 'was killed' : `exited with ${code}`}${err.trim() ? `: ${err.trim().split('\n')[0]}` : ''}`,
        });
      }
    });
  });
}

/**
 * measureScene({ svg, viewport? }) -> a result that is always an object.
 *
 *   sanitize    -> refusals pass through with their codes (SVG_*)
 *   rasterize   -> ink, painted, empty
 *   read        -> maxBlur, reliable
 *
 * The numbers are in PIXELS of the requested size (the viewBox scaled to
 * fit it), because that is the space a part is placed in.
 */
export async function measureScene(args, sanitize) {
  if (args === null || typeof args !== 'object' || Array.isArray(args)) return invalid('measureScene requires an input object.');
  if (typeof args.svg !== 'string' || args.svg.trim().length === 0) return invalid('svg must be a non-empty string.');
  if (typeof sanitize !== 'function') return { ok: false, errors: [{ code: MEASURE_UNAVAILABLE, message: 'the sanitizer is not loaded.' }] };

  const cleaned = sanitize(args.svg);
  if (!cleaned.ok) return cleaned;
  const svg = cleaned.svg;

  const box = viewBoxOf(svg);
  if (!box || !(box[2] > 0) || !(box[3] > 0)) {
    return invalid('The SVG root has no usable viewBox. Add viewBox="<x> <y> <width> <height>"; without one there is no canvas to measure on.');
  }
  let width = box[2];
  let height = box[3];
  if (args.viewport !== undefined) {
    const v = args.viewport;
    if (typeof v !== 'object' || v === null || typeof v.width !== 'number' || typeof v.height !== 'number'
      || !(v.width > 0) || !(v.height > 0) || !Number.isFinite(v.width) || !Number.isFinite(v.height)) {
      return invalid('viewport.width and viewport.height must be finite numbers greater than 0.');
    }
    width = v.width;
    height = v.height;
  }
  // The rasterizer is asked for whole pixels; a fractional size is rounded,
  // and the answer is scaled back to the size that was asked for.
  const pixelWidth = Math.max(1, Math.round(width));
  const pixelHeight = Math.max(1, Math.round(height));
  const scaleX = width / pixelWidth;
  const scaleY = height / pixelHeight;

  const report = await rasterize(svg, pixelWidth, pixelHeight);
  if (!report.ok) return report;

  const maxBlur = maxBlurOf(svg);
  const base = {
    ok: true,
    hash: cleaned.hash,
    canvas: { width, height },
    paintedPixels: report.painted,
    coverage: report.width * report.height > 0 ? report.painted / (report.width * report.height) : 0,
    maxBlur,
    reliable: maxBlur <= RELIABLE_BLUR,
    measuredBy: 'resvg',
  };
  if (report.empty) {
    return {
      ...base,
      empty: true,
      ink: null,
      note: 'Nothing is painted: the drawing is empty, or everything in it was removed by sanitizing. There is no part to crop to.',
    };
  }
  const ink = {
    x: report.ink.x * scaleX,
    y: report.ink.y * scaleY,
    width: report.ink.width * scaleX,
    height: report.ink.height * scaleY,
  };
  const margin = { left: ink.x, top: ink.y, right: width - (ink.x + ink.width), bottom: height - (ink.y + ink.height) };
  const round = (n) => Math.round(n * 1000) / 1000;
  for (const key of Object.keys(ink)) ink[key] = round(ink[key]);
  for (const key of Object.keys(margin)) margin[key] = round(margin[key]);
  return {
    ...base,
    empty: false,
    ink,
    margin,
    // The viewBox to crop a still part to: the ink plus SAFE_MARGIN on every
    // side (see SAFE_MARGIN for why the ink alone is not enough). In the
    // drawing's own units. It is OFFERED, not applied: cropping is the
    // author's decision, and a part that LOOPS must add its travel to this.
    // For a drawing the measurement does not trust (a wide blur) the box is
    // already larger than what Chrome paints, so the margin is in it already.
    suggestedViewBox: [
      round(box[0] + (ink.x - SAFE_MARGIN) * box[2] / width),
      round(box[1] + (ink.y - SAFE_MARGIN) * box[3] / height),
      round((ink.width + 2 * SAFE_MARGIN) * box[2] / width),
      round((ink.height + 2 * SAFE_MARGIN) * box[3] / height),
    ],
    safeMargin: SAFE_MARGIN,
    ...(base.reliable ? {} : {
      note: `Measured with ${maxBlur} px of Gaussian blur in the drawing. Shapes and strokes are measured exactly, but with a blur this wide the production renderer (Chrome) paints ${maxBlur >= 30 ? '20–64 px' : 'a few px'} LESS haze than this measurement shows: the true ink box is smaller, inside this one. The suggested viewBox already has room to spare because of that.`,
    }),
  };
}
