import { describe, expect, it } from 'vitest';

import { artifactHash } from '../src/artifacts.js';
import { createNodeCompiler, type CompileResult, type NodeArtifact } from '../src/index.js';
import type { CanvasInsets } from '../src/compiler/types.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT, isTextOverflow } from './helpers.js';

/**
 * `canvasInsetPolicy` (plan Task 5, audit A4, spike verdict C2): the
 * host-injected safe-band policy makes the inset content box the effective
 * authoring canvas for the root compile — measurement, root template expansion
 * and layout all solve inside it — and the solved plan is translated back into
 * full-canvas coordinates exactly once. Child instances are laid out inside
 * their own frame and must never be inset twice.
 */

const VERTICAL = { width: 540, height: 960 } as const;
const CONTEXT = { ...BASE_CONTEXT, viewport: VERTICAL } as const;
/** Reels-like safe bands from the spike: 32/121/32/336 → content box 476×503. */
const POLICY: CanvasInsets = { top: 121, right: 32, bottom: 336, left: 32 };

function makeCompiler(policy?: CanvasInsets): ReturnType<typeof createNodeCompiler> {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      ...(policy !== undefined ? { canvasInsetPolicy: policy } : {}),
    },
  });
}

function ok(result: CompileResult): NodeArtifact {
  if (!result.ok) {
    throw new Error(result.errors.map((item) => `${item.code}@${item.path}: ${item.message} ${item.detail ?? ''}`).join(', '));
  }
  return result.artifact;
}

const FLOW_INTENT = {
  specVersion: '5',
  nodeId: 'inset-flow',
  layout: { mode: 'flow', direction: 'column', align: 'stretch', gap: 16 },
  children: [
    { id: 'title', type: 'text', text: '安全区标题', textStyle: 'title' },
    { id: 'body', type: 'text', text: '这是一段足够长的正文，用来验证在收窄后的内容盒里文本换行与细化仍然收敛。', textStyle: 'body' },
    { id: 'block', type: 'rect', size: { height: 200 } },
    { id: 'bottom', type: 'rect', size: { height: 80 } },
  ],
} as const;

const INSTANCE_INTENT = {
  specVersion: '5',
  nodeId: 'inset-instance',
  layout: { mode: 'free' },
  children: [
    {
      id: 'card-1',
      type: 'node-instance',
      definition: 'card',
      inputs: { title: '方案 A' },
      frame: { x: 100, y: 200, width: 280, height: 180 },
    },
  ],
} as const;

describe('canvasInsetPolicy (root-level safe bands)', () => {
  it('solves the root scene inside the inset box and translates it back', async () => {
    const artifact = ok(await makeCompiler(POLICY).compile(FLOW_INTENT, CONTEXT));
    const box = { x: POLICY.left, y: POLICY.top, width: VERTICAL.width - POLICY.left - POLICY.right, height: VERTICAL.height - POLICY.top - POLICY.bottom };

    for (const element of artifact.scene.elements) {
      expect(element.frame.x).toBeGreaterThanOrEqual(box.x);
      expect(element.frame.y).toBeGreaterThanOrEqual(box.y);
      expect(element.frame.x + element.frame.width).toBeLessThanOrEqual(box.x + box.width + 1e-6);
      expect(element.frame.y + element.frame.height).toBeLessThanOrEqual(box.y + box.height + 1e-6);
    }
    expect(artifact.scene.viewport).toEqual(VERTICAL);
  });

  it('measures text against the inset width (no overflow diagnostics)', async () => {
    const result = await makeCompiler(POLICY).compile(FLOW_INTENT, CONTEXT);
    ok(result);
    const codes = result.diagnostics.map((item) => item.code);
    expect(codes.some((code) => isTextOverflow(code))).toBe(false);
    expect(codes).not.toContain('LAYOUT_MEASUREMENT_UNCONVERGED');
    expect(codes).not.toContain('LAYOUT_OVERFLOW');
    expect(codes).not.toContain('SPATIAL_ELEMENT_OUTSIDE');
  });

  it('reports the applied policy as a replayable info diagnostic', async () => {
    const artifact = ok(await makeCompiler(POLICY).compile(FLOW_INTENT, CONTEXT));
    const applied = artifact.diagnostics.find((item) => item.code === 'CANVAS_INSET_APPLIED');
    expect(applied).toBeDefined();
    expect(applied?.detail).toContain(JSON.stringify(POLICY));
  });

  it('does not double-inset child instances (policy is root-only)', async () => {
    const result = await makeCompiler(POLICY).compile(INSTANCE_INTENT, CONTEXT);
    if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}: ${item.message}`).join(', '));
    // The instance frame itself moves into the inset box…
    const instanceFrame = result.artifact.scene.instances[0]?.frame;
    expect(instanceFrame?.x).toBe(100 + POLICY.left);
    expect(instanceFrame?.y).toBe(200 + POLICY.top);
    // …but the child's own viewport is untouched: the card panel still fills it.
    const panel = result.children[0]?.artifact.scene.elements.find((item) => item.id === 'panel');
    expect(panel?.frame.x).toBe(0);
    expect(panel?.frame.y).toBe(0);
  });

  it('free-layout frames are authored in inset coordinates', async () => {
    const intent = {
      specVersion: '5',
      nodeId: 'inset-free',
      layout: { mode: 'free' },
      children: [
        { id: 'tag', type: 'rect', frame: { x: 24, y: 24, width: 120, height: 48 } },
      ],
    } as const;
    const artifact = ok(await makeCompiler(POLICY).compile(intent, CONTEXT));
    const tag = artifact.scene.elements.find((item) => item.id === 'tag');
    expect(tag?.frame.x).toBe(24 + POLICY.left);
    expect(tag?.frame.y).toBe(24 + POLICY.top);
  });

  it('zero insets compile byte-equal to no policy', async () => {
    const zero: CanvasInsets = { top: 0, right: 0, bottom: 0, left: 0 };
    const withPolicy = ok(await makeCompiler(zero).compile(FLOW_INTENT, CONTEXT));
    const without = ok(await makeCompiler().compile(FLOW_INTENT, CONTEXT));
    expect(artifactHash(withPolicy)).toBe(artifactHash(without));
  });

  it('same input + same policy compiles byte-identically', async () => {
    const first = ok(await makeCompiler(POLICY).compile(FLOW_INTENT, CONTEXT));
    const second = ok(await makeCompiler(POLICY).compile(FLOW_INTENT, CONTEXT));
    expect(artifactHash(second)).toBe(artifactHash(first));
  });

  it('an impossible inset fails loudly with CANVAS_INSET_UNSATISFIABLE', async () => {
    const result = await makeCompiler({ top: 500, right: 0, bottom: 500, left: 0 }).compile(FLOW_INTENT, CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('CANVAS_INSET_UNSATISFIABLE');
  });

  it('a malformed policy is rejected at construction', () => {
    expect(() => makeCompiler({ top: -1, right: 0, bottom: 0, left: 0 })).toThrow(TypeError);
    expect(() => makeCompiler({ top: Number.NaN, right: 0, bottom: 0, left: 0 })).toThrow(TypeError);
  });

  it('policy never reaches child compiles (depth guard)', async () => {
    // A definition whose root template receives the inset viewport would
    // produce different child internals; the card template must see its own
    // instance viewport, proving the policy does not leak past depth 0.
    const result = await makeCompiler(POLICY).compile(INSTANCE_INTENT, CONTEXT);
    if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}: ${item.message}`).join(', '));
    const title = result.children[0]?.artifact.scene.elements.find((item) => item.id === 'title');
    expect(title?.frame).toEqual({ x: 16, y: 16, width: 248, height: 148 });
  });
});
