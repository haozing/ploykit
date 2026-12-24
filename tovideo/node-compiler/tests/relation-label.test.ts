import { describe, expect, it } from 'vitest';

import { createNodeCompiler } from '../src/index.js';
import { parseArtifact, serializeArtifact, validateArtifact } from '../src/artifacts.js';
import type { MeasurementProvider } from '../src/spi/measurements.js';
import type { MeasurementRequest } from '../src/contract/measurements.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { frameIntersects } from '../src/solver/geometry/frames.js';
import { renderArtifactToSvg } from '../examples/svg-adapter.js';
import { BASE_CONTEXT, makeCompiler } from './helpers.js';

const RECT_A = { x: 120, y: 200, width: 240, height: 120 } as const;
const RECT_B = { x: 600, y: 200, width: 240, height: 120 } as const;
const LINE_Y = RECT_A.y + RECT_A.height / 2;

interface RelationIntentOptions {
  label?: Record<string, unknown>;
  avoid?: 'important-content' | 'none';
  extraChildren?: unknown[];
  relation?: Record<string, unknown>;
  children?: unknown[];
}

function relationIntent(options: RelationIntentOptions = {}): Record<string, unknown> {
  return {
    specVersion: '5',
    nodeId: 'relation-label',
    layout: { mode: 'free' },
    children: options.children ?? [
      { id: 'a', type: 'rect', frame: { ...RECT_A } },
      { id: 'b', type: 'rect', frame: { ...RECT_B } },
      ...(options.extraChildren ?? []),
    ],
    relations: [
      {
        id: 'r',
        type: 'connect',
        from: { ref: 'a' },
        to: { ref: 'b' },
        ...(options.avoid !== undefined ? { avoid: options.avoid } : {}),
        ...(options.label !== undefined ? { label: options.label } : {}),
        ...(options.relation ?? {}),
      },
    ],
  };
}

async function compileOk(intent: unknown) {
  const result = await makeCompiler().compile(intent, BASE_CONTEXT);
  if (!result.ok) throw new Error(`expected ok, got ${result.errors.map((item) => item.code).join(', ')}`);
  return result.artifact;
}

function codes(artifact: { diagnostics: Array<{ code: string }> }): string[] {
  return artifact.diagnostics.map((item) => item.code);
}

/** Fake provider that records every measurement request it receives. */
function recordingCompiler(): {
  compiler: ReturnType<typeof createNodeCompiler>;
  requests: MeasurementRequest[];
  calls: () => number;
} {
  const fake = createFakeMeasurementProvider();
  const requests: MeasurementRequest[] = [];
  const measurements: MeasurementProvider = {
    identity: () => fake.identity(),
    measure: (request: MeasurementRequest) => {
      requests.push(request);
      return fake.measure(request);
    },
  };
  return {
    compiler: createNodeCompiler({ services: { assets: createFakeAssetProvider(), measurements } }),
    requests,
    calls: () => fake.calls,
  };
}

describe('relation label: measurement', () => {
  it('label is measured with the label text role at min(content width, 360)', async () => {
    const { compiler, requests, calls } = recordingCompiler();
    const result = await compiler.compile(relationIntent({ label: { text: '改进点' } }), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;

    // The label is folded into the single measurement round trip, not a second one.
    expect(calls()).toBe(1);
    expect(requests).toHaveLength(1);
    const texts = requests[0]?.texts ?? [];
    expect(texts).toHaveLength(1);
    expect(texts[0]).toEqual({
      elementId: '@label:r',
      text: '改进点',
      fontSize: 20,
      fontFamily: 'Inter, system-ui, sans-serif',
      lineHeight: 1.4,
      maxWidth: 360,
      align: 'center',
    });

    const relation = result.artifact.scene.relations[0];
    expect(relation?.label).toMatchObject({
      text: '改进点',
      fontSize: 20,
      fontFamily: 'Inter, system-ui, sans-serif',
      lineHeight: 1.4,
      align: 'center',
      fill: '#1f2933',
    });
    expect(relation?.label?.anchorLength).toBeCloseTo((relation?.length ?? 0) / 2, 9);
    expect(relation?.label?.lines.length).toBeGreaterThan(0);
  });
});

describe('relation label: placement', () => {
  it('frame sits between the endpoints and inside the viewport', async () => {
    const artifact = await compileOk(relationIntent({ label: { text: '改进点' } }));
    const relation = artifact.scene.relations[0];
    const label = relation?.label;
    if (!relation || !label) throw new Error('expected a placed label');

    const start = relation.path.points[0];
    const end = relation.path.points[relation.path.points.length - 1];
    if (!start || !end) throw new Error('expected connector endpoints');
    const minX = Math.min(start.x, end.x);
    const maxX = Math.max(start.x, end.x);
    expect(label.frame.x).toBeGreaterThanOrEqual(minX);
    expect(label.frame.x + label.frame.width).toBeLessThanOrEqual(maxX);
    expect(label.frame.x).toBeGreaterThanOrEqual(0);
    expect(label.frame.y).toBeGreaterThanOrEqual(0);
    expect(label.frame.x + label.frame.width).toBeLessThanOrEqual(artifact.scene.viewport.width);
    expect(label.frame.y + label.frame.height).toBeLessThanOrEqual(artifact.scene.viewport.height);
    // The label is drawn geometry: its frame is part of the relation bbox.
    expect(relation.bbox.x).toBeLessThanOrEqual(label.frame.x + 1e-6);
    expect(relation.bbox.y).toBeLessThanOrEqual(label.frame.y + 1e-6);
    expect(relation.bbox.x + relation.bbox.width).toBeGreaterThanOrEqual(label.frame.x + label.frame.width - 1e-6);
    expect(relation.bbox.y + relation.bbox.height).toBeGreaterThanOrEqual(label.frame.y + label.frame.height - 1e-6);
    // Above the connector, but still closer to it than to the viewport edge.
    expect(label.frame.y + label.frame.height).toBeLessThan(LINE_Y);
  });

  it('align start/end moves the anchor and a short line falls back to its midpoint', async () => {
    const center = await compileOk(relationIntent({ label: { text: '改进点' } }));
    const start = await compileOk(relationIntent({ label: { text: '改进点', align: 'start' } }));
    const end = await compileOk(relationIntent({ label: { text: '改进点', align: 'end' } }));

    const length = center.scene.relations[0]?.length ?? 0;
    expect(length).toBe(240);
    const startLabel = start.scene.relations[0]?.label;
    const centerLabel = center.scene.relations[0]?.label;
    const endLabel = end.scene.relations[0]?.label;
    if (!startLabel || !centerLabel || !endLabel) throw new Error('expected placed labels');

    expect(startLabel.anchorLength).toBeCloseTo(length * 0.2, 6);
    expect(centerLabel.anchorLength).toBeCloseTo(length * 0.5, 6);
    expect(endLabel.anchorLength).toBeCloseTo(length * 0.8, 6);
    const middle = (label: typeof centerLabel): number => label.frame.x + label.frame.width / 2;
    expect(middle(startLabel)).toBeLessThan(middle(centerLabel));
    expect(middle(centerLabel)).toBeLessThan(middle(endLabel));

    // 40px connector, 60px label box: the clamp bracket flips, so the anchor is
    // the midpoint instead of an impossible `w/2 + safeMargin` offset.
    const short = await compileOk(relationIntent({
      label: { text: '改进点' },
      children: [
        { id: 'a', type: 'rect', frame: { x: 100, y: 200, width: 100, height: 120 } },
        { id: 'b', type: 'rect', frame: { x: 240, y: 200, width: 100, height: 120 } },
      ],
    }));
    const shortRelation = short.scene.relations[0];
    const shortLabel = shortRelation?.label;
    if (!shortRelation || !shortLabel) throw new Error('expected a short-line label');
    expect(shortRelation.length).toBeCloseTo(40, 6);
    expect(shortLabel.anchorLength).toBeCloseTo(20, 6);
    expect(shortLabel.frame.x + shortLabel.frame.width / 2).toBeCloseTo(220, 6);
  });

  it('places a wide label beside a vertical connector', async () => {
    const artifact = await compileOk(relationIntent({
      label: { text: '改进点' },
      children: [
        { id: 'a', type: 'rect', frame: { x: 420, y: 120, width: 120, height: 60 } },
        { id: 'b', type: 'rect', frame: { x: 420, y: 360, width: 120, height: 60 } },
      ],
    }));
    const label = artifact.scene.relations[0]?.label;
    if (!label) throw new Error('expected a placed label beside a vertical connector');
    expect(codes(artifact)).not.toContain('RELATION_LABEL_UNPLACED');
    const connectorX = 480;
    const crosses = label.frame.x <= connectorX
      && connectorX <= label.frame.x + label.frame.width;
    expect(crosses).toBe(false);
  });

  it('an important obstacle above the line pushes the label below it', async () => {
    const obstacle = { x: 430, y: 196, width: 100, height: 50 };
    const artifact = await compileOk(relationIntent({
      label: { text: '改进点' },
      extraChildren: [
        { id: 'note', type: 'text', text: '附近要点', frame: obstacle, textStyle: 'label', role: 'label' },
      ],
    }));
    const label = artifact.scene.relations[0]?.label;
    if (!label) throw new Error('expected a placed label');
    expect(label.frame.y).toBeGreaterThanOrEqual(LINE_Y);
    expect(frameIntersects(label.frame, obstacle)).toBe(false);
    expect(codes(artifact)).not.toContain('RELATION_LABEL_OVERLAP');
  });

  it("avoid:'none' still places the label", async () => {
    const obstacle = { x: 430, y: 196, width: 100, height: 50 };
    const artifact = await compileOk(relationIntent({
      label: { text: '改进点' },
      avoid: 'none',
      extraChildren: [
        { id: 'note', type: 'text', text: '附近要点', frame: obstacle, textStyle: 'label', role: 'label' },
      ],
    }));
    const label = artifact.scene.relations[0]?.label;
    if (!label) throw new Error('expected a placed label even with avoid:none');
    // avoid:'none' lets the connector cross content, but the label still
    // avoids important content (it may pick the other side of the line).
    expect(frameIntersects(label.frame, obstacle)).toBe(false);
    expect(codes(artifact)).not.toContain('RELATION_LABEL_OVERLAP');
  });

  it('reports overlap when every side is blocked and drops the label when no frame fits', async () => {
    const blocked = await compileOk(relationIntent({
      label: { text: '改进点' },
      extraChildren: [
        { id: 'above', type: 'rect', frame: { x: 380, y: 0, width: 240, height: 246 }, role: 'data' },
        { id: 'below', type: 'rect', frame: { x: 380, y: 274, width: 240, height: 260 }, role: 'data' },
      ],
    }));
    const blockedRelation = blocked.scene.relations[0];
    expect(blockedRelation?.label).toBeDefined();
    expect(blockedRelation?.degraded).toBe(true);
    expect(codes(blocked)).toContain('RELATION_LABEL_OVERLAP');

    // A 120x60 viewport leaves only 16px of vertical band for a 28px label and
    // the connector sits inside both clamped candidates.
    const unplaced = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'unplaced',
      layout: { mode: 'free' },
      children: [
        { id: 'a', type: 'rect', frame: { x: 2, y: 20, width: 30, height: 20 } },
        { id: 'b', type: 'rect', frame: { x: 88, y: 20, width: 30, height: 20 } },
      ],
      relations: [
        { id: 'r', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' }, label: { text: '改进点' } },
      ],
    }, { ...BASE_CONTEXT, viewport: { width: 120, height: 60 } });
    expect(unplaced.ok).toBe(true);
    if (!unplaced.ok) return;
    expect(unplaced.artifact.scene.relations[0]?.label).toBeUndefined();
    expect(unplaced.artifact.scene.relations[0]?.degraded).toBe(true);
    expect(codes(unplaced.artifact)).toContain('RELATION_LABEL_UNPLACED');
    expect(validateArtifact(unplaced.artifact)).toEqual([]);
  });
});

describe('relation label: semantic rejection', () => {
  it('empty, over-long and multi-line labels are rejected', async () => {
    for (const text of ['', 'x'.repeat(33), 'a\nb']) {
      const result = await makeCompiler().compile(relationIntent({ label: { text } }), BASE_CONTEXT);
      expect(result.ok).toBe(false);
      if (result.ok) continue;
      expect(result.errors.map((item) => item.code)).toContain('RELATION_LABEL_INVALID');
    }
  });
});

describe('relation label: renderers', () => {
  it('draw motion reveals the label only once the connector reaches its anchor', async () => {
    const artifact = await compileOk({
      ...relationIntent({ label: { text: '改进点' } }),
      motions: [{ id: 'draw', preset: 'draw', target: 'r' }],
      timeline: { end: 60 },
    });
    const relation = artifact.scene.relations[0];
    const label = relation?.label;
    if (!relation || !label) throw new Error('expected a placed label');
    expect(label.anchorLength).toBeCloseTo(relation.length / 2, 6);

    const before = renderArtifactToSvg(artifact, 10);
    expect(before).not.toContain('改进点');
    const after = renderArtifactToSvg(artifact, 59);
    expect(after).toContain('改进点');
    expect(after).toContain('<polyline');
  });

  it('artifact validates against the v6 schema and label invariants', async () => {
    const artifact = await compileOk(relationIntent({ label: { text: '改进点' } }));
    expect(validateArtifact(artifact)).toEqual([]);
    expect(parseArtifact(serializeArtifact(artifact)).scene.relations[0]?.label)
      .toEqual(artifact.scene.relations[0]?.label);

    type Mutable = {
      scene: { relations: Array<{ length: number; label?: Record<string, unknown> }> };
    };
    const clone = (): Mutable => JSON.parse(serializeArtifact(artifact)) as Mutable;

    const badFill = clone();
    badFill.scene.relations[0]!.label!.fill = 'red';
    expect(validateArtifact(badFill).map((item) => item.code)).toContain('ARTIFACT_INVALID');

    const anchorPastEnd = clone();
    const firstRelation = anchorPastEnd.scene.relations[0]!;
    firstRelation.label!.anchorLength = firstRelation.length + 10;
    const anchorCodes = validateArtifact(anchorPastEnd);
    expect(anchorCodes.map((item) => item.code)).toContain('ARTIFACT_LABEL_INVALID');
    expect(anchorCodes.some((item) => item.path === '$.scene.relations[0].label.anchorLength')).toBe(true);

    const escaped = clone();
    (escaped.scene.relations[0]!.label!.frame as { x: number }).x = -4;
    const frameCodes = validateArtifact(escaped);
    expect(frameCodes.map((item) => item.code)).toContain('ARTIFACT_LABEL_INVALID');
    expect(frameCodes.some((item) => item.path === '$.scene.relations[0].label.frame')).toBe(true);
  });

  it('two compiles produce identical label frames', async () => {
    const first = await compileOk(relationIntent({ label: { text: '改进点' } }));
    const second = await compileOk(relationIntent({ label: { text: '改进点' } }));
    expect(second.scene.relations[0]?.label).toEqual(first.scene.relations[0]?.label);
    expect(second).toEqual(first);
  });
});

describe('relation label: absent label', () => {
  it('adds no measurement request and no snapshot key', async () => {
    const { compiler, requests, calls } = recordingCompiler();
    const result = await compiler.compile(relationIntent(), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(calls()).toBe(1);
    expect(requests[0]?.texts).toEqual([]);
    expect(result.artifact.scene.relations[0]?.label).toBeUndefined();
    expect(result.artifact.requirements).not.toContain('text-metrics');
    expect(result.artifact.requirements).not.toContain('text');
  });
});
