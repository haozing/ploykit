import { describe, expect, it } from 'vitest';

import {
  ARTIFACT_PROTOCOL_VERSION,
  createNodeCompiler,
  type CompileResult,
  type NodeIntent,
  type SpatialPoint,
} from '../src/index.js';
import {
  ArtifactError,
  parseArtifact,
  serializeArtifact,
  validateArtifact,
} from '../src/artifacts.js';
import type { RelationResolver, RelationSolveInput } from '../src/algorithms.js';
import { RELATION_DASH_PATTERN, relationArrowPolygon } from '../src/contract/relation-render.js';
import { createDefaultAlgorithmRegistrySet } from '../src/compiler/defaults.js';
import { pathDistance, pathIntersectsFrame } from '../src/solver/geometry/segments.js';
import { renderArtifactToSvg } from '../renderer/svg.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT, makeCompiler, registrationMetadata } from './helpers.js';

const VIEWPORT = { width: 960, height: 540 };

async function compile(intent: NodeIntent, options: { algorithms?: ReturnType<typeof createDefaultAlgorithmRegistrySet>; algorithmSetVersion?: string } = {}): Promise<CompileResult> {
  const compiler = options.algorithms === undefined
    ? makeCompiler()
    : createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        algorithms: options.algorithms,
      },
    });
  return compiler.compile(intent, {
    ...BASE_CONTEXT,
    viewport: VIEWPORT,
    ...(options.algorithmSetVersion !== undefined ? { algorithmSetVersion: options.algorithmSetVersion } : {}),
  });
}

function expectOk(result: CompileResult) {
  if (!result.ok) {
    throw new Error(`expected ok, got ${result.errors.map((item) => `${item.code}@${item.path}`).join(', ')}`);
  }
  return result.artifact;
}

/** Two plain cards and a caller-provided relation list. */
function pairScene(relations: unknown[]): NodeIntent {
  return {
    specVersion: '5',
    nodeId: 'policy',
    layout: { mode: 'free' },
    children: [
      { id: 'a', type: 'rect', frame: { x: 120, y: 220, width: 120, height: 100 }, role: 'decoration' },
      { id: 'b', type: 'rect', frame: { x: 720, y: 220, width: 120, height: 100 }, role: 'decoration' },
    ],
    relations,
    timeline: { end: 60 },
  } as unknown as NodeIntent;
}

function simplePairRelation(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    id: 'flow',
    type: 'connect',
    from: { ref: 'a', anchor: 'right' },
    to: { ref: 'b', anchor: 'left' },
    ...overrides,
  };
}

/**
 * The first relation is a short horizontal line at y=270. The second one is a
 * diagonal that crosses it when its endpoints choose right->left, but has a
 * right->bottom candidate that passes above/around the line.
 */
function crossingScene(secondCrossing: 'allow' | 'avoid'): NodeIntent {
  return {
    specVersion: '5',
    nodeId: 'crossing',
    layout: { mode: 'free' },
    children: [
      { id: 'a', type: 'rect', frame: { x: 260, y: 240, width: 40, height: 60 }, role: 'decoration' },
      { id: 'b', type: 'rect', frame: { x: 400, y: 240, width: 40, height: 60 }, role: 'decoration' },
      { id: 'c', type: 'rect', frame: { x: 150, y: 380, width: 100, height: 60 }, role: 'decoration' },
      { id: 'd', type: 'rect', frame: { x: 550, y: 100, width: 100, height: 60 }, role: 'decoration' },
    ],
    relations: [
      {
        id: 'first',
        type: 'connect',
        from: { ref: 'a', anchor: 'right' },
        to: { ref: 'b', anchor: 'left' },
        render: { crossing: 'allow' },
      },
      {
        id: 'second',
        type: 'connect',
        from: { ref: 'c' },
        to: { ref: 'd' },
        render: { crossing: secondCrossing },
      },
    ],
    timeline: { end: 30 },
  } as unknown as NodeIntent;
}

/** A title frame sits exactly on the direct a.top -> b.left path. */
function obstacleScene(crossing: 'allow' | 'avoid'): NodeIntent {
  return {
    specVersion: '5',
    nodeId: 'obstacle',
    layout: { mode: 'free' },
    children: [
      { id: 'a', type: 'rect', frame: { x: 80, y: 260, width: 100, height: 80 }, role: 'decoration' },
      { id: 'b', type: 'rect', frame: { x: 730, y: 200, width: 100, height: 80 }, role: 'decoration' },
      { id: 'pillar', type: 'rect', frame: { x: 340, y: 255, width: 120, height: 30 }, role: 'data' },
      { id: 'note', type: 'text', text: '避障文字', frame: { x: 330, y: 250, width: 120, height: 50 }, role: 'title' },
    ],
    relations: [{
      id: 'flow',
      type: 'connect',
      from: { ref: 'a', anchor: 'top' },
      to: { ref: 'b', anchor: 'left' },
      render: { crossing },
    }],
    timeline: { end: 30 },
  } as unknown as NodeIntent;
}

function dashedArrowScene(withDraw: boolean): NodeIntent {
  return {
    specVersion: '5',
    nodeId: 'dashed',
    layout: { mode: 'free' },
    children: [
      { id: 'a', type: 'rect', frame: { x: 120, y: 220, width: 120, height: 100 }, role: 'decoration' },
      { id: 'b', type: 'rect', frame: { x: 720, y: 220, width: 120, height: 100 }, role: 'decoration' },
    ],
    relations: [simplePairRelation({
      render: { strokePattern: 'dashed', markerEnd: 'arrow', crossing: 'allow' },
    })],
    ...(withDraw
      ? {
        motions: [{ id: 'draw', preset: 'draw', target: 'flow', window: 'draw-window' }],
        timeline: { windows: [{ id: 'draw-window', from: 0, for: { frames: 24 } }], end: 30 },
      }
      : { timeline: { end: 30 } }),
  } as unknown as NodeIntent;
}

function polygonPoints(svg: string): SpatialPoint[] {
  const match = /<polygon points="([^"]+)"/u.exec(svg);
  if (match === null) return [];
  return (match[1] ?? '').split(' ').map((pair) => {
    const [x, y] = pair.split(',').map(Number);
    return { x: x ?? Number.NaN, y: y ?? Number.NaN };
  });
}

function round(value: number): number {
  return Math.round(value * 1000) / 1000;
}

describe('relation render policy: intent, normalization and artifact', () => {
  it('omitted policy normalizes every field explicitly to solid/none/avoid', async () => {
    const artifact = expectOk(await compile(pairScene([simplePairRelation()])));
    const relation = artifact.scene.relations[0];
    expect(relation).toMatchObject({
      strokePattern: 'solid',
      markerEnd: 'none',
      crossing: 'avoid',
    });
  });

  it('explicit dashed/arrow/allow policy survives an Artifact JSON round trip', async () => {
    const artifact = expectOk(await compile(pairScene([simplePairRelation({
      render: { strokePattern: 'dashed', markerEnd: 'arrow', crossing: 'allow' },
    })])));
    const relation = artifact.scene.relations[0];
    expect(relation).toMatchObject({ strokePattern: 'dashed', markerEnd: 'arrow', crossing: 'allow' });

    const restored = parseArtifact(serializeArtifact(artifact));
    expect(restored).toEqual(artifact);
    expect(restored.scene.relations[0]).toMatchObject({
      strokePattern: 'dashed',
      markerEnd: 'arrow',
      crossing: 'allow',
    });
  });

  it('rejects unknown render fields and unknown enum values', async () => {
    const cases: Array<{ render: Record<string, unknown>; code: string; path: string }> = [
      { render: { strokePattern: 'dotted' }, code: 'INTENT_ENUM', path: '$.relations[0].render.strokePattern' },
      { render: { markerEnd: 'triangle' }, code: 'INTENT_ENUM', path: '$.relations[0].render.markerEnd' },
      { render: { crossing: 'prefer' }, code: 'INTENT_ENUM', path: '$.relations[0].render.crossing' },
      { render: { strokePattern: 'dashed', cap: 'round' }, code: 'INTENT_UNKNOWN_FIELD', path: '$.relations[0].render.cap' },
    ];
    for (const testCase of cases) {
      const result = await compile(pairScene([simplePairRelation({ render: testCase.render })]));
      expect(result.ok).toBe(false);
      if (result.ok) continue;
      expect(result.errors.map((item) => `${item.code}@${item.path}`)).toContain(`${testCase.code}@${testCase.path}`);
    }
  });

  it('publishes Artifact 9 and rejects a stale Artifact 8 explicitly', async () => {
    expect(ARTIFACT_PROTOCOL_VERSION).toBe('9');
    const artifact = expectOk(await compile(pairScene([simplePairRelation()])));
    expect(artifact.protocolVersion).toBe('9');

    const stale = JSON.parse(JSON.stringify(artifact)) as Record<string, unknown>;
    stale.protocolVersion = '8';
    expect(validateArtifact(stale).map((item) => item.code)).toContain('ARTIFACT_UNSUPPORTED_VERSION');
    expect(() => parseArtifact(JSON.stringify(stale))).toThrow(ArtifactError);

    // A genuine v7 artifact predates the policy fields. The version error must
    // still lead; schema diagnostics may follow.
    const legacy = JSON.parse(JSON.stringify(artifact)) as {
      protocolVersion: string;
      scene: { relations: Array<Record<string, unknown>> };
    };
    legacy.protocolVersion = '7';
    for (const relation of legacy.scene.relations) {
      delete relation.strokePattern;
      delete relation.markerEnd;
      delete relation.crossing;
    }
    expect(validateArtifact(legacy).map((item) => item.code)[0]).toBe('ARTIFACT_UNSUPPORTED_VERSION');
    expect(() => parseArtifact(JSON.stringify(legacy))).toThrow(/Unsupported artifact protocol version/u);
  });

  it('per-relation algorithm override selects a different resolver without changing type', async () => {
    const algorithms = createDefaultAlgorithmRegistrySet();
    const detourResolver: RelationResolver = (input: RelationSolveInput) => {
      const from = input.targets.find((target) => target.id === input.relation.from.ref);
      const to = input.targets.find((target) => target.id === input.relation.to.ref);
      if (from === undefined || to === undefined) throw new Error('missing endpoint');
      const points: SpatialPoint[] = [
        from.anchors?.right ?? { x: from.frame.x + from.frame.width, y: from.frame.y + from.frame.height / 2 },
        {
          x: ((from.anchors?.right?.x ?? from.frame.x + from.frame.width)
            + (to.anchors?.left?.x ?? to.frame.x)) / 2,
          y: 24,
        },
        to.anchors?.left ?? { x: to.frame.x, y: to.frame.y + to.frame.height / 2 },
      ];
      let length = 0;
      for (let index = 1; index < points.length; index += 1) {
        const previous = points[index - 1]!;
        const current = points[index]!;
        length += Math.hypot(current.x - previous.x, current.y - previous.y);
      }
      const xs = points.map((point) => point.x);
      const ys = points.map((point) => point.y);
      return {
        ok: true,
        value: {
          path: { points },
          fromAnchor: 'right',
          toAnchor: 'left',
          length,
          bbox: {
            x: Math.min(...xs),
            y: Math.min(...ys),
            width: Math.max(...xs) - Math.min(...xs),
            height: Math.max(...ys) - Math.min(...ys),
          },
          capabilities: ['svg-path'],
        },
        diagnostics: [],
      };
    };
    algorithms.relation.register(
      'curved-connect',
      'v1',
      detourResolver,
      registrationMetadata('relation', 'curved-connect'),
    );
    algorithms.defineSet({
      version: 'studio-policy@1',
      selections: {
        layout: { 'flow-overlay': 'v2' },
        relation: {
          connect: 'v1',
          'curved-connect': 'v1',
          callout: 'v1',
          'highlight-region': 'v1',
          'compare-bracket': 'v1',
        },
        temporal: { 'timeline-dag': 'v1' },
        motion: {},
        style: { default: '1' },
      },
    });

    const override = expectOk(await compile(
      pairScene([simplePairRelation({ algorithm: 'curved-connect' })]),
      { algorithms, algorithmSetVersion: 'studio-policy@1' },
    ));
    expect(override.scene.relations[0]?.path.points[1]).toEqual({ x: 480, y: 24 });

    const fallback = expectOk(await compile(
      pairScene([simplePairRelation()]),
      { algorithms, algorithmSetVersion: 'studio-policy@1' },
    ));
    expect(fallback.scene.relations[0]?.path.points[1]?.y).toBe(270);
  });
});

describe('relation crossing policy', () => {
  it("crossing:'allow' keeps the natural line-line crossing", async () => {
    const artifact = expectOk(await compile(crossingScene('allow')));
    const first = artifact.scene.relations.find((relation) => relation.id === 'first');
    const second = artifact.scene.relations.find((relation) => relation.id === 'second');
    expect(first?.crossing).toBe('allow');
    expect(second?.crossing).toBe('allow');
    expect(first && second ? pathDistance(first.path.points, second.path.points) : -1).toBe(0);
  });

  it("crossing:'avoid' changes the candidate so the later relation does not cross", async () => {
    const allow = expectOk(await compile(crossingScene('allow')));
    const avoid = expectOk(await compile(crossingScene('avoid')));
    const allowSecond = allow.scene.relations.find((relation) => relation.id === 'second');
    const avoidFirst = avoid.scene.relations.find((relation) => relation.id === 'first');
    const avoidSecond = avoid.scene.relations.find((relation) => relation.id === 'second');
    if (allowSecond === undefined || avoidFirst === undefined || avoidSecond === undefined) {
      throw new Error('expected both relations');
    }
    expect(avoidSecond.crossing).toBe('avoid');
    expect(avoidSecond.path.points).not.toEqual(allowSecond.path.points);
    expect(pathDistance(avoidFirst.path.points, avoidSecond.path.points)).toBeGreaterThan(2);
    expect(avoid.diagnostics.map((item) => item.code)).not.toContain('SPATIAL_CROSSING_UNAVOIDABLE');
  });

  it('both crossing modes still avoid important text and node obstacles', async () => {
    for (const crossing of ['allow', 'avoid'] as const) {
      const artifact = expectOk(await compile(obstacleScene(crossing)));
      const relation = artifact.scene.relations[0];
      if (relation === undefined) throw new Error('missing relation');
      for (const obstacleId of ['note', 'pillar']) {
        const obstacle = artifact.scene.elements.find((element) => element.id === obstacleId);
        if (obstacle === undefined) throw new Error(`missing ${obstacleId}`);
        expect(pathIntersectsFrame(relation.path.points, obstacle.frame)).toBe(false);
      }
      expect(relation.path.points.length).toBeGreaterThan(2);
    }
  });
});

describe('relation marker geometry and SVG backend', () => {
  it('arrow geometry follows the final tangent and stays behind the tip', () => {
    const horizontal = relationArrowPolygon([{ x: 0, y: 0 }, { x: 100, y: 0 }], 2);
    expect(horizontal).toBeDefined();
    if (horizontal !== undefined) {
      const [tip, baseA, baseB] = horizontal;
      expect(tip).toEqual({ x: 100, y: 0 });
      expect(baseA.x).toBeLessThan(100);
      expect(baseB.x).toBeLessThan(100);
      expect((baseA.y < 0 && baseB.y > 0) || (baseA.y > 0 && baseB.y < 0)).toBe(true);
    }

    const diagonal = relationArrowPolygon([{ x: 0, y: 0 }, { x: 100, y: 100 }], 2);
    expect(diagonal).toBeDefined();
    if (diagonal !== undefined) {
      const [tip, baseA, baseB] = diagonal;
      expect(tip).toEqual({ x: 100, y: 100 });
      for (const base of [baseA, baseB]) {
        expect(base.x).toBeLessThan(100);
        expect(base.y).toBeLessThan(100);
      }
      const center = { x: (baseA.x + baseB.x) / 2, y: (baseA.y + baseB.y) / 2 };
      const forward = { x: tip.x - center.x, y: tip.y - center.y };
      const cross = forward.x * 1 - forward.y * 1;
      expect(Math.abs(cross)).toBeLessThan(1e-9);
      expect(forward.x + forward.y).toBeGreaterThan(0);
    }

    expect(relationArrowPolygon([{ x: 5, y: 5 }, { x: 5, y: 5 }], 1)).toBeUndefined();
  });

  it('SVG backend masks a partially drawn dashed relation and keeps the dash pattern', async () => {
    const artifact = expectOk(await compile(dashedArrowScene(true)));
    const mid = renderArtifactToSvg(artifact, 12);
    expect(mid).toContain(`stroke-dasharray="${RELATION_DASH_PATTERN}"`);
    expect(mid).toContain('<mask');
    expect(mid).toContain('mask="url(#');
    expect(mid).not.toContain('<polygon points=');
  });

  it('SVG backend draws the dashed arrow at completion, oriented at the path end', async () => {
    const artifact = expectOk(await compile(dashedArrowScene(true)));
    const done = renderArtifactToSvg(artifact, 24);
    expect(done).toContain(`stroke-dasharray="${RELATION_DASH_PATTERN}"`);
    expect(done).not.toContain('<mask');
    expect(done).toContain('<polygon points=');

    const relation = artifact.scene.relations[0];
    if (relation === undefined) throw new Error('missing relation');
    const points = polygonPoints(done);
    expect(points).toHaveLength(3);
    const last = relation.path.points[relation.path.points.length - 1]!;
    expect(points[0]).toEqual({ x: round(last.x), y: round(last.y) });
    expect(points[1]!.x).toBeLessThan(points[0]!.x);
    expect(points[2]!.x).toBeLessThan(points[0]!.x);

    const withoutDraw = expectOk(await compile(dashedArrowScene(false)));
    const still = renderArtifactToSvg(withoutDraw, 0);
    expect(still).toContain(`stroke-dasharray="${RELATION_DASH_PATTERN}"`);
    expect(still).toContain('<polygon points=');
    expect(still).not.toContain('<mask');
  });
});
