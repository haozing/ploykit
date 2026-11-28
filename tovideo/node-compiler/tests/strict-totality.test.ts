import { describe, expect, it } from 'vitest';

import { STRICT_TOTALITY_BLOCKERS } from '../src/compiler/defaults.js';
import { createNodeCompiler, type CompileResult, type NodeArtifact } from '../src/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT } from './helpers.js';

/**
 * `strictTotality` (plan Task 11): closed-surface totality as an executable
 * switch. Computation failures on the closed surface (`STRICT_TOTALITY_BLOCKERS`)
 * become errors and no artifact is produced; semantic compromises
 * (`SIZE_CLAMPED` and friends) stay explicit warnings in every mode.
 *
 * Text overflow is graded by axis since stage 0.1/0.2: `TEXT_TRUNCATED` is
 * fatal in every mode (the measurement/layout loop escalates it once
 * refinement can no longer fix the slot), while `TEXT_OVERFLOW_RECORDED` is a
 * warning ledger and deliberately not a strict blocker.
 */

function compiler(strictTotality: boolean): ReturnType<typeof createNodeCompiler> {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
    },
    defaults: { strictTotality },
  });
}

function ok(result: CompileResult): NodeArtifact {
  if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}@${item.path}`).join(', '));
  return result.artifact;
}

/**
 * CJK text in a 60x40 frame: measurement wraps to several lines (3 body
 * characters per line), so the height overflow cuts into glyphs →
 * `TEXT_TRUNCATED` on the height axis.
 */
const TRUNCATED_INTENT = {
  specVersion: '5',
  nodeId: 'strict-truncated',
  layout: { mode: 'free' },
  children: [
    {
      id: 'tag',
      type: 'text',
      text: '这是一个没有任何空格的连续长词组',
      textStyle: 'body',
      frame: { x: 0, y: 0, width: 60, height: 40 },
    },
  ],
} as const;

/**
 * One display glyph wider than its frame: it cannot fold, and the frame is tall
 * enough → `TEXT_OVERFLOW_RECORDED` on the width axis.
 */
const RECORDED_INTENT = {
  specVersion: '5',
  nodeId: 'strict-recorded',
  layout: { mode: 'free' },
  children: [
    {
      id: 'mark',
      type: 'text',
      text: 'W',
      textStyle: 'display',
      frame: { x: 0, y: 0, width: 30, height: 80 },
    },
  ],
} as const;

/** `SIZE_CLAMPED`: a `large` badge inside a 200×200 card is a semantic compromise. */
const CLAMPED_INTENT = {
  specVersion: '5',
  nodeId: 'strict-clamped',
  layout: { mode: 'overlay' },
  children: [
    { id: 'card', type: 'rect', size: { width: 200, height: 200 }, place: { at: 'center' }, role: 'data' },
    { id: 'badge', type: 'rect', size: 'large', place: { within: 'card', at: 'center', inset: 20 }, role: 'decoration' },
  ],
} as const;

describe('strictTotality (closed-surface totality switch)', () => {
  it('default mode withholds the artifact and reports TEXT_TRUNCATED as an error', async () => {
    const result = await compiler(false).compile(TRUNCATED_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    const error = result.errors.find((item) => item.code === 'TEXT_TRUNCATED');
    expect(error?.severity).toBe('error');
    expect(error?.detail).toContain('axis=height');
    expect(error?.detail).toContain('glyphClipped=true');
    // No warning-severity shadow copy leaks into the diagnostics list.
    expect(result.diagnostics.every(
      (item) => item.code !== 'TEXT_TRUNCATED' || item.severity === 'error',
    )).toBe(true);
  });

  it('strict mode also withholds the artifact for TEXT_TRUNCATED', async () => {
    const result = await compiler(true).compile(TRUNCATED_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    const error = result.errors.find((item) => item.code === 'TEXT_TRUNCATED');
    expect(error?.severity).toBe('error');
  });

  it('default mode publishes TEXT_OVERFLOW_RECORDED as an explicit degraded warning', async () => {
    const result = await compiler(false).compile(RECORDED_INTENT, BASE_CONTEXT);
    const artifact = ok(result);
    const warning = artifact.diagnostics.find((item) => item.code === 'TEXT_OVERFLOW_RECORDED');
    expect(warning?.severity).toBe('warning');
    expect(warning?.degraded).toBe(true);
    expect(warning?.detail).toContain('axis=width');
    expect(warning?.detail).toContain('lineCountChanged=false');
  });

  it('strict mode does not block TEXT_OVERFLOW_RECORDED (ledger, artifact published)', async () => {
    const result = await compiler(true).compile(RECORDED_INTENT, BASE_CONTEXT);
    const artifact = ok(result);
    const warning = artifact.diagnostics.find((item) => item.code === 'TEXT_OVERFLOW_RECORDED');
    expect(warning?.severity).toBe('warning');
  });

  it('strict mode keeps semantic compromises as warnings (artifact published)', async () => {
    const result = await compiler(true).compile(CLAMPED_INTENT, BASE_CONTEXT);
    const artifact = ok(result);
    const clamped = artifact.diagnostics.find((item) => item.code === 'SIZE_CLAMPED');
    expect(clamped?.severity).toBe('warning');
    const badge = artifact.scene.elements.find((item) => item.id === 'badge');
    expect(badge?.frame.width).toBe(160);
  });

  it('blocker list names the fatal truncation code, not the recorded ledger', () => {
    expect(STRICT_TOTALITY_BLOCKERS).toContain('TEXT_TRUNCATED');
    expect(STRICT_TOTALITY_BLOCKERS).not.toContain('TEXT_OVERFLOW');
    expect(STRICT_TOTALITY_BLOCKERS).not.toContain('TEXT_OVERFLOW_RECORDED');
  });
});
