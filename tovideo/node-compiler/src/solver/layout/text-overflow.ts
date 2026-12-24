import type { Diagnostic } from '../../contract/diagnostics.js';
import { diagnostic } from '../../contract/diagnostics.js';
import type { MeasuredText } from '../../contract/measurements.js';
import type { SpatialFrame } from '../../contract/spatial.js';

/**
 * Text overflow grading (stage 0.1/0.2).
 *
 * A single width/height difference cannot tell a harmless metric slip apart
 * from content that the renderer will actually lose: the axis decides what
 * "lost" means. This module turns the measurement the solver already owns
 * (`MeasuredText.lines`, `fontSize`, `lineHeight`) into two stable codes:
 *
 *   - `TEXT_TRUNCATED` (fatal): the frame changes the observable text — a
 *     width overflow that forces a re-wrap at the frame width (the measured
 *     line breaks no longer hold, so the line count grows), or a height
 *     overflow that cuts into the glyph box of a line.
 *   - `TEXT_OVERFLOW_RECORDED` (warning): an overflow that does not change
 *     what is drawn: a line that cannot be folded any further (one indivisible
 *     character) spills horizontally, or a height overflow that only trims the
 *     line box's leading/descender space. It is recorded, not fatal.
 *
 * `TEXT_TRUNCATED` is emitted here as a warning on purpose: the first layout
 * pass may wrap a text at an anticipated container width that layout-driven
 * refinement then re-measures (`solveLayoutWithRefinement`). Escalating to an
 * error inside the solver would abort that loop before it can fix a slot.
 * The refinement loop escalates every surviving `TEXT_TRUNCATED` to an error
 * after the final pass, so published artifacts never carry a truncation.
 *
 * Both codes replace the former `TEXT_OVERFLOW` warning; that name is kept in
 * `detail` as `previousCode` so replay tooling can map the rename.
 *
 * The criteria are metric-derived, never fixed pixel thresholds:
 *   - a line that is wider than the slot folds iff it carries more than one
 *     code point (every provider's greedy wrapper breaks words/characters and
 *     force-splits an over-long unit);
 *   - the glyph box of line `i` spans `[i * lineBox, i * lineBox + fontSize]`
 *     under the baseline formula both backends use
 *     (`frame.y + fontSize * 0.8 + i * lineBox`), so the block is glyph-clipped
 *     iff `available < (n - 1) * lineBox + fontSize`.
 */

const EPSILON = 1e-9;

/** Stable, locale-free number rendering: detail text is part of the artifact hash. */
function num(value: number): string {
  return Number(value.toFixed(3)).toString();
}

/** A line can fold only if it has more than one breakable code point. */
function foldable(text: string): boolean {
  return Array.from(text).length > 1;
}

/**
 * True when rendering at `available` would need more lines than the measured
 * block has: at least one measured line is wider than the slot and can be
 * split. `undefined` when the measurement carries no line data.
 */
function lineCountChanges(text: MeasuredText, available: number): boolean | undefined {
  if (text.lines.length === 0) return undefined;
  return text.lines.some((line) => line.width > available + EPSILON && foldable(line.text));
}

/**
 * Bottom of the glyph ink box for the last line, from the shared baseline
 * formula. Line boxes may be taller than the ink; only cutting above this line
 * destroys glyphs.
 */
function glyphInkBottom(text: MeasuredText): number {
  const lineBox = text.fontSize * text.lineHeight;
  return (text.lines.length - 1) * lineBox + text.fontSize;
}

function widthDetail(needed: number, available: number, lines: number, changed: boolean | undefined): string {
  return [
    'axis=width',
    `needed=${num(needed)}`,
    `available=${num(available)}`,
    `lines=${lines}`,
    ...(changed !== undefined ? [`lineCountChanged=${changed}`] : []),
    'previousCode=TEXT_OVERFLOW',
  ].join(' ');
}

function heightDetail(needed: number, available: number, text: MeasuredText, clipped: boolean): string {
  return [
    'axis=height',
    `needed=${num(needed)}`,
    `available=${num(available)}`,
    `lines=${text.lines.length}`,
    ...(text.lines.length > 0 ? [`inkBottom=${num(glyphInkBottom(text))}`] : []),
    `glyphClipped=${clipped}`,
    'previousCode=TEXT_OVERFLOW',
  ].join(' ');
}

/**
 * Reports the minimum set of text-overflow diagnostics for one solved frame:
 * at most one per axis. Width is checked first, then height; both axes can
 * disagree in code and severity.
 */
export function reportTextOverflow(
  item: { readonly id: string; readonly text?: MeasuredText },
  frame: Pick<SpatialFrame, 'width' | 'height'>,
  diagnostics: Diagnostic[],
): void {
  const text = item.text;
  if (text === undefined) return;
  const path = `$.children.${item.id}`;

  if (text.width > frame.width + EPSILON) {
    const changed = lineCountChanges(text, frame.width);
    if (changed === true) {
      diagnostics.push(diagnostic({
        code: 'TEXT_TRUNCATED',
        phase: 'layout',
        path,
        message: `Text "${item.id}" would wrap to more lines than its frame allows: it needs ${num(text.width)}px on a line, the frame allows ${num(frame.width)}px.`,
        detail: widthDetail(text.width, frame.width, text.lines.length, changed),
        severity: 'warning',
        degraded: true,
        ref: item.id,
      }));
    } else {
      diagnostics.push(diagnostic({
        code: 'TEXT_OVERFLOW_RECORDED',
        phase: 'layout',
        path,
        message: `Text "${item.id}" needs ${num(text.width)}px but the frame allows ${num(frame.width)}px on the width axis.`,
        detail: widthDetail(text.width, frame.width, text.lines.length, changed),
        severity: 'warning',
        degraded: true,
        ref: item.id,
      }));
    }
  }

  if (text.height > frame.height + EPSILON) {
    // No line data: the provider contract guarantees it, but without it the
    // glyph box is unknowable, so the overflow stays a recorded warning rather
    // than a false error.
    const clipped = text.lines.length > 0 && frame.height + EPSILON < glyphInkBottom(text);
    if (clipped) {
      diagnostics.push(diagnostic({
        code: 'TEXT_TRUNCATED',
        phase: 'layout',
        path,
        message: `Text "${item.id}" is clipped vertically: its glyphs need ${num(text.height)}px but the frame allows ${num(frame.height)}px.`,
        detail: heightDetail(text.height, frame.height, text, clipped),
        severity: 'warning',
        degraded: true,
        ref: item.id,
      }));
    } else {
      diagnostics.push(diagnostic({
        code: 'TEXT_OVERFLOW_RECORDED',
        phase: 'layout',
        path,
        message: `Text "${item.id}" needs ${num(text.height)}px but the frame allows ${num(frame.height)}px on the height axis.`,
        detail: heightDetail(text.height, frame.height, text, clipped),
        severity: 'warning',
        degraded: true,
        ref: item.id,
      }));
    }
  }
}
