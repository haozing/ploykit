import { describe, expect, it } from 'vitest';

import type { Diagnostic } from '../src/contract/diagnostics.js';
import { BASE_CONTEXT, makeCompiler } from './helpers.js';

/**
 * Text overflow grading (stage 0.1/0.2): the axis plus the measured line data
 * decide severity, never a naked width/height delta.
 *
 *   - width overflow that forces a re-wrap (line count changes) → fatal
 *     `TEXT_TRUNCATED`;
 *   - height overflow that cuts into the glyph box → fatal `TEXT_TRUNCATED`;
 *   - width overflow that cannot fold (one indivisible glyph) → warning
 *     `TEXT_OVERFLOW_RECORDED`;
 *   - height overflow that only trims line leading/descender space → warning
 *     `TEXT_OVERFLOW_RECORDED`.
 */

function textOverflowCodes(diagnostics: readonly Diagnostic[]): string[] {
  return diagnostics
    .filter((item) => item.code === 'TEXT_TRUNCATED' || item.code === 'TEXT_OVERFLOW_RECORDED')
    .map((item) => item.code);
}

describe('text overflow grading', () => {
  it('width overflow that changes the line count is TEXT_TRUNCATED (error, artifact withheld)', async () => {
    // Grid columns are 282.667px wide (960 - 2*32 padding, 2*24 gap, 3 columns).
    // The text is measured at its explicit 500px request, so its one 285.6px
    // line no longer holds at the column width → a re-wrap adds a line.
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'grading-width-fold',
      layout: { mode: 'grid', gap: 24, padding: 32 },
      children: [
        { id: 'copy', type: 'text', text: 'Hello world hello world', textStyle: 'body', size: { width: 500 }, span: 'single' },
      ],
    }, BASE_CONTEXT);

    expect(result.ok).toBe(false);
    if (result.ok) return;
    const truncated = result.errors.find((item) => item.ref === 'copy');
    expect(truncated?.code).toBe('TEXT_TRUNCATED');
    expect(truncated?.severity).toBe('error');
    expect(truncated?.path).toBe('$.children.copy');
    expect(truncated?.detail).toBe(
      'axis=width needed=285.6 available=282.667 lines=1 lineCountChanged=true previousCode=TEXT_OVERFLOW',
    );
  });

  it('single-line height overflow that cuts into glyphs is TEXT_TRUNCATED', async () => {
    // Body text is 24px; its line ink spans 24px inside a 33.6px line box.
    // A 20px frame cuts the glyph box itself, not just the leading.
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'grading-height-clip',
      layout: { mode: 'free' },
      children: [
        { id: 'copy', type: 'text', text: 'Hi', textStyle: 'body', frame: { x: 0, y: 0, width: 300, height: 20 } },
      ],
    }, BASE_CONTEXT);

    expect(result.ok).toBe(false);
    if (result.ok) return;
    const truncated = result.errors.find((item) => item.ref === 'copy');
    expect(truncated?.code).toBe('TEXT_TRUNCATED');
    expect(truncated?.severity).toBe('error');
    expect(truncated?.detail).toBe(
      'axis=height needed=33.6 available=20 lines=1 inkBottom=24 glyphClipped=true previousCode=TEXT_OVERFLOW',
    );
  });

  it('width overflow that cannot fold is TEXT_OVERFLOW_RECORDED (warning, artifact published)', async () => {
    // A single display "W" is 40.8px wide; it has no break opportunity, so the
    // 30px frame spills horizontally without changing the line count.
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'grading-width-recorded',
      layout: { mode: 'free' },
      children: [
        { id: 'mark', type: 'text', text: 'W', textStyle: 'display', frame: { x: 0, y: 0, width: 30, height: 80 } },
      ],
    }, BASE_CONTEXT);

    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const recorded = result.diagnostics.find((item) => item.code === 'TEXT_OVERFLOW_RECORDED');
    expect(recorded?.severity).toBe('warning');
    expect(recorded?.degraded).toBe(true);
    expect(recorded?.detail).toBe(
      'axis=width needed=40.8 available=30 lines=1 lineCountChanged=false previousCode=TEXT_OVERFLOW',
    );
    expect(textOverflowCodes(result.diagnostics)).toEqual(['TEXT_OVERFLOW_RECORDED']);
  });

  it('height overflow that only trims line leading is TEXT_OVERFLOW_RECORDED', async () => {
    // 30px frame vs a 33.6px line box: the 24px glyph ink still fits, so this
    // is the benign height delta (27.2 vs 28/30.8 in the real corpus), not a clip.
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'grading-height-recorded',
      layout: { mode: 'free' },
      children: [
        { id: 'copy', type: 'text', text: 'Hi', textStyle: 'body', frame: { x: 0, y: 0, width: 300, height: 30 } },
      ],
    }, BASE_CONTEXT);

    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const recorded = result.diagnostics.find((item) => item.code === 'TEXT_OVERFLOW_RECORDED');
    expect(recorded?.severity).toBe('warning');
    expect(recorded?.detail).toBe(
      'axis=height needed=33.6 available=30 lines=1 inkBottom=24 glyphClipped=false previousCode=TEXT_OVERFLOW',
    );
    expect(textOverflowCodes(result.diagnostics)).toEqual(['TEXT_OVERFLOW_RECORDED']);
  });
});
