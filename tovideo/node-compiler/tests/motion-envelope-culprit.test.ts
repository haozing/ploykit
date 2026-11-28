import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type CompileResult } from '../src/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT } from './helpers.js';

/**
 * `MOTION_ENVELOPE_CLIPPED` must name the culprit (2026-11-25).
 *
 * The envelope is a union over every animated target, so the old diagnostic —
 * "Motion overshoot extends past the viewport and was clipped" with no
 * detail — could not tell an author what to change. An agent driving the
 * compiler through MCP hit exactly this: a `key-message` banner in a 120px slot
 * failed with no hint whether to enlarge the slot, drop `pop-in`, or shrink
 * the element. The diagnostic now carries `<target>@<frame>: <sides><px>` plus
 * the fixes, and `ref` points at the first offender.
 */

const CONTEXT = BASE_CONTEXT;

function compiler(strict = false) {
  return createNodeCompiler({
    services: { assets: createFakeAssetProvider(), measurements: createFakeMeasurementProvider() },
    ...(strict ? { defaults: { strictTotality: true } } : {}),
  });
}

/** A card pinned flush to the viewport edge that pops in with overshoot. */
const OVERSHOOT_INTENT = {
  specVersion: '5',
  nodeId: 'envelope-culprit',
  layout: { mode: 'free' },
  children: [{
    id: 'card', type: 'rect', role: 'data',
    // Flush left and right: any scale > 1 leaves the viewport on both sides.
    frame: { x: 0, y: 100, width: 960, height: 160 },
    fill: '#dbeafe',
  }],
  motions: [{ id: 'pop', preset: 'pop-in', target: 'card' }],
  timeline: { end: 30 },
} as const;

const clip = (result: CompileResult) =>
  (result.ok ? result.artifact.diagnostics : result.diagnostics)
    .filter((item) => item.code === 'MOTION_ENVELOPE_CLIPPED');

describe('MOTION_ENVELOPE_CLIPPED names the offending target', () => {
  it('in lenient mode the warning carries target, frame, sides and a fix hint', async () => {
    const result = await compiler().compile(OVERSHOOT_INTENT, CONTEXT);
    expect(result.ok).toBe(true);
    const [diagnostic] = clip(result);
    expect(diagnostic).toBeDefined();
    if (diagnostic === undefined) return;

    expect(diagnostic.severity).toBe('warning');
    expect(diagnostic.ref).toBe('card');
    expect(diagnostic.detail).toBeDefined();
    const detail = diagnostic.detail ?? '';
    // "<target>@<frame>: <side> <px>, <side> <px>"
    expect(detail).toMatch(/^card@\d+: /u);
    expect(detail).toMatch(/\bleft \d+px/u);
    expect(detail).toMatch(/\bright \d+px/u);
    // Top and bottom stay inside the viewport, so they must not be reported.
    expect(detail).not.toMatch(/\b(top|bottom) \d+px/u);
    expect(detail).toContain('Fix:');
  });

  it('reports the FIRST offending frame, not an arbitrary one', async () => {
    const result = await compiler().compile(OVERSHOOT_INTENT, CONTEXT);
    const [diagnostic] = clip(result);
    const frame = /card@(\d+):/u.exec(diagnostic?.detail ?? '')?.[1];
    expect(frame).toBeDefined();
    // Frame 0 is the rest pose (scale 0.6 for pop-in), so the overshoot starts later.
    expect(Number(frame)).toBeGreaterThan(0);
  });

  it('the strict-mode error keeps the detail and ref of the warning it promotes', async () => {
    const result = await compiler(true).compile(OVERSHOOT_INTENT, CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    const error = result.errors.find((item) => item.code === 'MOTION_ENVELOPE_CLIPPED');
    expect(error).toBeDefined();
    if (error === undefined) return;
    expect(error.message).toContain('[strictTotality]');
    expect(error.ref).toBe('card');
    expect(error.detail).toMatch(/^card@\d+: left \d+px, right \d+px; Fix:/u);
  });

  it('does not fire when the overshooting element has room on every side', async () => {
    const roomy = {
      ...OVERSHOOT_INTENT,
      children: [{
        ...OVERSHOOT_INTENT.children[0],
        frame: { x: 200, y: 100, width: 400, height: 160 },
      }],
    } as const;
    const result = await compiler().compile(roomy, CONTEXT);
    expect(result.ok).toBe(true);
    expect(clip(result)).toEqual([]);
  });

  it('a multi-target scene names every offender, capped', async () => {
    const many = {
      ...OVERSHOOT_INTENT,
      children: [0, 1, 2].map((index) => ({
        id: `card-${index}`, type: 'rect' as const, role: 'data' as const,
        frame: { x: 0, y: index * 180, width: 960, height: 160 },
        fill: '#dbeafe',
      })),
      motions: [0, 1, 2].map((index) => ({
        id: `pop-${index}`, preset: 'pop-in' as const, target: `card-${index}`,
      })),
    } as const;
    const result = await compiler().compile(many, CONTEXT);
    const [diagnostic] = clip(result);
    const detail = diagnostic?.detail ?? '';
    for (const index of [0, 1, 2]) expect(detail).toContain(`card-${index}@`);
    expect(detail).not.toContain('more');
  });

  it('the added detail is deterministic (same input, same text)', async () => {
    const first = clip(await compiler().compile(OVERSHOOT_INTENT, BASE_CONTEXT))[0]?.detail;
    const second = clip(await compiler().compile(OVERSHOOT_INTENT, BASE_CONTEXT))[0]?.detail;
    expect(second).toBe(first);
  });
});
