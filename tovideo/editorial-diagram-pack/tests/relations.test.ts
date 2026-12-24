import { describe, expect, it } from 'vitest';

import type {
  NodeArtifact,
  NodeCompiler,
  NodeContext,
  NodeIntent,
  ResolutionContext,
  ResolvedRelation,
  SceneRelation,
  SpatialFrame,
  SpatialPoint,
} from 'semantic-node-compiler';
import { createNodeCompiler } from 'semantic-node-compiler';
import { createDefaultStyleExpander } from 'semantic-node-compiler/algorithms';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';
import { composeNodePacksWithReport } from 'node-pack-sdk';
import { createTestPackContext } from 'node-pack-sdk/testing';

import { createCurvedConnectResolver, editorialDiagramPack } from '../src/index.js';

const BASE_CONTEXT: NodeContext = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'node-packs@1',
  seed: 42,
};

function setup(): { compiler: NodeCompiler } {
  const context = createTestPackContext();
  composeNodePacksWithReport([editorialDiagramPack], context);
  return {
    compiler: createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        algorithms: context.algorithms,
        definitions: context.definitions,
        shapes: context.shapes,
      },
    }),
  };
}

interface DiagramInput {
  children: unknown[];
  relations: unknown[];
}

function diagramIntent(input: DiagramInput): NodeIntent {
  return {
    specVersion: '5',
    nodeId: 'diagram',
    layout: { mode: 'free' },
    children: input.children,
    relations: input.relations,
    timeline: { end: 60 },
  } as unknown as NodeIntent;
}

async function compileDiagram(
  compiler: NodeCompiler,
  input: DiagramInput,
  viewport = { width: 960, height: 540 },
) {
  return compiler.compile(diagramIntent(input), { ...BASE_CONTEXT, viewport });
}

async function artifactOf(compiler: NodeCompiler, input: DiagramInput): Promise<NodeArtifact> {
  const result = await compileDiagram(compiler, input);
  if (!result.ok) {
    throw new Error(`expected diagram to compile, got ${result.errors.map((item) => item.code).join(', ')}`);
  }
  return result.artifact;
}

function relationOf(artifact: NodeArtifact, id: string): ResolvedRelation {
  const relation = artifact.scene.relations.find((candidate) => candidate.id === id);
  if (relation === undefined) throw new Error(`missing relation "${id}"`);
  return relation;
}

function connectorPoints(relation: ResolvedRelation): SpatialPoint[] {
  const part = relation.parts.find((candidate) => candidate.type === 'path');
  if (part === undefined || part.type !== 'path') throw new Error(`relation "${relation.id}" has no path part`);
  expect(part.role).toBe('connector');
  return part.path.points.map((point) => ({ x: point.x, y: point.y }));
}

function rect(id: string, frame: SpatialFrame): unknown {
  return {
    id,
    type: 'rect',
    frame,
    fill: 'surface',
    stroke: 'stroke',
    strokeWidth: 1,
    radius: 'card',
    role: 'data',
  };
}

function connect(id: string, algorithm: string, from: string, to: string, extra: Record<string, unknown> = {}): unknown {
  return {
    id,
    type: 'connect',
    algorithm,
    from: { ref: from },
    to: { ref: to },
    ...extra,
  };
}

/* --------------------------------------------------------- geometry checks */

function cross(origin: SpatialPoint, a: SpatialPoint, b: SpatialPoint): number {
  return (a.x - origin.x) * (b.y - origin.y) - (a.y - origin.y) * (b.x - origin.x);
}

function onSegment(start: SpatialPoint, point: SpatialPoint, end: SpatialPoint): boolean {
  return Math.abs(cross(start, end, point)) < 1e-9
    && point.x >= Math.min(start.x, end.x) - 1e-9
    && point.x <= Math.max(start.x, end.x) + 1e-9
    && point.y >= Math.min(start.y, end.y) - 1e-9
    && point.y <= Math.max(start.y, end.y) + 1e-9;
}

function segmentsIntersect(a: SpatialPoint, b: SpatialPoint, c: SpatialPoint, d: SpatialPoint): boolean {
  const d1 = cross(a, b, c);
  const d2 = cross(a, b, d);
  const d3 = cross(c, d, a);
  const d4 = cross(c, d, b);
  if (((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0))
    && ((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0))) {
    return true;
  }
  return onSegment(a, c, b) || onSegment(a, d, b) || onSegment(c, a, d) || onSegment(c, b, d);
}

function insideStrict(point: SpatialPoint, frame: SpatialFrame, inset = 0.5): boolean {
  return point.x > frame.x + inset
    && point.x < frame.x + frame.width - inset
    && point.y > frame.y + inset
    && point.y < frame.y + frame.height - inset;
}

function segmentHitsFrameInterior(a: SpatialPoint, b: SpatialPoint, frame: SpatialFrame): boolean {
  const inset = 0.5;
  const left = frame.x + inset;
  const top = frame.y + inset;
  const right = frame.x + frame.width - inset;
  const bottom = frame.y + frame.height - inset;
  if (right <= left || bottom <= top) return false;
  if (insideStrict(a, frame) || insideStrict(b, frame)) return true;
  return segmentsIntersect(a, b, { x: left, y: top }, { x: right, y: top })
    || segmentsIntersect(a, b, { x: right, y: top }, { x: right, y: bottom })
    || segmentsIntersect(a, b, { x: right, y: bottom }, { x: left, y: bottom })
    || segmentsIntersect(a, b, { x: left, y: bottom }, { x: left, y: top });
}

function pathHitsFrame(points: readonly SpatialPoint[], frame: SpatialFrame): boolean {
  for (let index = 1; index < points.length; index += 1) {
    const start = points[index - 1];
    const end = points[index];
    if (start === undefined || end === undefined) continue;
    if (segmentHitsFrameInterior(start, end, frame)) return true;
  }
  return false;
}

function pathsCross(left: readonly SpatialPoint[], right: readonly SpatialPoint[]): boolean {
  for (let i = 1; i < left.length; i += 1) {
    for (let j = 1; j < right.length; j += 1) {
      const a = left[i - 1];
      const b = left[i];
      const c = right[j - 1];
      const d = right[j];
      if (a === undefined || b === undefined || c === undefined || d === undefined) continue;
      if (segmentsIntersect(a, b, c, d)) return true;
    }
  }
  return false;
}

function lastDirection(points: readonly SpatialPoint[]): SpatialPoint {
  const last = points[points.length - 1];
  const previous = points[points.length - 2];
  if (last === undefined || previous === undefined) throw new Error('path has fewer than two points');
  return { x: last.x - previous.x, y: last.y - previous.y };
}

/* ------------------------------------------------------------------- tests */

describe('loop-back@v1', () => {
  it('routes a response below both nodes and enters the target from its own side', async () => {
    const { compiler } = setup();
    const request: SpatialFrame = { x: 120, y: 120, width: 140, height: 80 };
    const calendar: SpatialFrame = { x: 640, y: 120, width: 140, height: 80 };
    const artifact = await artifactOf(compiler, {
      children: [rect('request', request), rect('calendar', calendar)],
      relations: [connect('response', 'loop-back', 'calendar', 'request', {
        preferred: 'below',
        render: { strokePattern: 'dashed', markerEnd: 'arrow', crossing: 'avoid' },
      })],
    });
    const relation = relationOf(artifact, 'response');
    const points = connectorPoints(relation);

    expect(points.length).toBeGreaterThanOrEqual(3);
    expect(points.length).toBeLessThanOrEqual(5);
    expect(points[0]).toEqual({ x: 710, y: 200 });
    expect(points[points.length - 1]).toEqual({ x: 190, y: 200 });
    expect(points.every((point) => point.y >= 200)).toBe(true);
    expect(points[1]?.y).toBeGreaterThan(200);
    expect(relation.strokePattern).toBe('dashed');
    expect(relation.markerEnd).toBe('arrow');
    expect(pathHitsFrame(points, request)).toBe(false);
    expect(pathHitsFrame(points, calendar)).toBe(false);
    // The final tangent points up into the target's bottom anchor.
    expect(lastDirection(points).y).toBeLessThan(0);
  });

  it('routes a right-side retry loop from a lower source to an upper target', async () => {
    const { compiler } = setup();
    const retry: SpatialFrame = { x: 500, y: 380, width: 120, height: 70 };
    const plan: SpatialFrame = { x: 500, y: 100, width: 120, height: 70 };
    const artifact = await artifactOf(compiler, {
      children: [rect('retry', retry), rect('plan', plan)],
      relations: [connect('retry-loop', 'loop-back', 'retry', 'plan', {
        preferred: 'right',
        render: { markerEnd: 'arrow' },
      })],
    });
    const points = connectorPoints(relationOf(artifact, 'retry-loop'));
    expect(points[0]).toEqual({ x: 620, y: 415 });
    expect(points[points.length - 1]).toEqual({ x: 620, y: 135 });
    expect(points[1]?.x).toBeGreaterThan(620);
    expect(pathHitsFrame(points, retry)).toBe(false);
    expect(pathHitsFrame(points, plan)).toBe(false);
    // Approaching the target's right anchor means moving left.
    expect(lastDirection(points).x).toBeLessThan(0);
  });

  it('defaults to the above side', async () => {
    const { compiler } = setup();
    const first: SpatialFrame = { x: 120, y: 260, width: 120, height: 80 };
    const second: SpatialFrame = { x: 600, y: 260, width: 120, height: 80 };
    const artifact = await artifactOf(compiler, {
      children: [rect('first', first), rect('second', second)],
      relations: [connect('loop', 'loop-back', 'first', 'second')],
    });
    const points = connectorPoints(relationOf(artifact, 'loop'));
    expect(points[0]).toEqual({ x: 180, y: 260 });
    expect(points[points.length - 1]).toEqual({ x: 660, y: 260 });
    expect(points[1]?.y).toBeLessThan(260);
    expect(pathHitsFrame(points, first)).toBe(false);
    expect(pathHitsFrame(points, second)).toBe(false);
  });

  it('increments the safety margin until a blocking node is cleared', async () => {
    const { compiler } = setup();
    const request: SpatialFrame = { x: 120, y: 120, width: 140, height: 80 };
    const calendar: SpatialFrame = { x: 640, y: 120, width: 140, height: 80 };
    const blocker: SpatialFrame = { x: 300, y: 210, width: 180, height: 50 };
    const artifact = await artifactOf(compiler, {
      children: [rect('request', request), rect('calendar', calendar), rect('blocker', blocker)],
      relations: [connect('response', 'loop-back', 'calendar', 'request', { preferred: 'below' })],
    });
    const points = connectorPoints(relationOf(artifact, 'response'));
    expect(points[1]?.y).toBeGreaterThan(260);
    expect(pathHitsFrame(points, blocker)).toBe(false);
    expect(pathHitsFrame(points, request)).toBe(false);
    expect(pathHitsFrame(points, calendar)).toBe(false);
  });
});

describe('curved-connect@v1', () => {
  it('samples 24 segments with exact endpoints and a sensible bbox', async () => {
    const { compiler } = setup();
    const source: SpatialFrame = { x: 120, y: 180, width: 120, height: 80 };
    const target: SpatialFrame = { x: 600, y: 340, width: 120, height: 80 };
    const artifact = await artifactOf(compiler, {
      children: [rect('source', source), rect('target', target)],
      relations: [connect('curve', 'curved-connect', 'source', 'target', {
        render: { markerEnd: 'arrow' },
      })],
    });
    const relation = relationOf(artifact, 'curve');
    const points = connectorPoints(relation);
    expect(points).toHaveLength(25);
    expect(points[0]).toEqual({ x: 240, y: 220 });
    expect(points[24]).toEqual({ x: 600, y: 380 });
    expect(relation.bbox.x).toBeCloseTo(240, 6);
    expect(relation.bbox.y).toBeCloseTo(220, 6);
    expect(relation.bbox.width).toBeCloseTo(360, 6);
    expect(relation.bbox.height).toBeCloseTo(160, 6);
    expect(pathHitsFrame(points, source)).toBe(false);
    expect(pathHitsFrame(points, target)).toBe(false);
  });

  it('tries alternative anchors when an intervening node blocks the direct curve', async () => {
    const { compiler } = setup();
    const source: SpatialFrame = { x: 120, y: 200, width: 100, height: 80 };
    const target: SpatialFrame = { x: 620, y: 200, width: 100, height: 80 };
    const blocker: SpatialFrame = { x: 330, y: 160, width: 160, height: 160 };
    const artifact = await artifactOf(compiler, {
      children: [rect('source', source), rect('target', target), rect('blocker', blocker)],
      relations: [connect('curve', 'curved-connect', 'source', 'target')],
    });
    const points = connectorPoints(relationOf(artifact, 'curve'));
    expect(points).toHaveLength(25);
    expect(pathHitsFrame(points, blocker)).toBe(false);
    expect(pathHitsFrame(points, source)).toBe(false);
    expect(pathHitsFrame(points, target)).toBe(false);
  });

  it('keeps deliberate crossings when crossing is allowed', async () => {
    const { compiler } = setup();
    const a: SpatialFrame = { x: 80, y: 80, width: 100, height: 60 };
    const b: SpatialFrame = { x: 80, y: 420, width: 100, height: 60 };
    const c: SpatialFrame = { x: 720, y: 80, width: 100, height: 60 };
    const d: SpatialFrame = { x: 720, y: 420, width: 100, height: 60 };
    const artifact = await artifactOf(compiler, {
      children: [rect('a', a), rect('b', b), rect('c', c), rect('d', d)],
      relations: [
        connect('top-to-bottom', 'curved-connect', 'a', 'd', {
          render: { crossing: 'allow' },
        }),
        connect('bottom-to-top', 'curved-connect', 'b', 'c', {
          render: { crossing: 'allow' },
        }),
      ],
    });
    const first = connectorPoints(relationOf(artifact, 'top-to-bottom'));
    const second = connectorPoints(relationOf(artifact, 'bottom-to-top'));
    expect(first).toHaveLength(25);
    expect(second).toHaveLength(25);
    expect(relationOf(artifact, 'top-to-bottom').crossing).toBe('allow');
    expect(pathsCross(first, second)).toBe(true);
  });

  it('switches to a crossing-free candidate when crossing must be avoided', async () => {
    const { compiler } = setup();
    const top: SpatialFrame = { x: 360, y: 60, width: 80, height: 60 };
    const bottom: SpatialFrame = { x: 360, y: 380, width: 80, height: 60 };
    const left: SpatialFrame = { x: 100, y: 240, width: 80, height: 60 };
    const right: SpatialFrame = { x: 660, y: 240, width: 80, height: 60 };
    const artifact = await artifactOf(compiler, {
      children: [rect('top', top), rect('bottom', bottom), rect('left', left), rect('right', right)],
      relations: [
        connect('vertical', 'curved-connect', 'top', 'bottom'),
        connect('horizontal', 'curved-connect', 'left', 'right'),
      ],
    });
    const vertical = connectorPoints(relationOf(artifact, 'vertical'));
    const horizontal = connectorPoints(relationOf(artifact, 'horizontal'));
    expect(vertical).toHaveLength(25);
    expect(horizontal).toHaveLength(25);
    expect(pathsCross(vertical, horizontal)).toBe(false);
  });

  it('returns the best candidate plus a warning when every candidate is blocked', async () => {
    const { compiler } = setup();
    const source: SpatialFrame = { x: 80, y: 240, width: 100, height: 80 };
    const target: SpatialFrame = { x: 780, y: 240, width: 100, height: 80 };
    const result = await compileDiagram(compiler, {
      children: [rect('source', source), rect('target', target)],
      relations: [connect('curve', 'curved-connect', 'source', 'target', {
        avoidFrames: [{ x: 260, y: -8000, width: 440, height: 16000 }],
      })],
    });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const relation = relationOf(result.artifact, 'curve');
    expect(connectorPoints(relation)).toHaveLength(25);
    const warning = result.diagnostics.find((item) => item.code === 'CURVED_CONNECT_OBSTACLE_BLOCKED');
    expect(warning?.severity).toBe('warning');
    expect(warning?.degraded).toBe(true);
  });

  it('reports unavoidable crossings instead of silently ignoring the policy', () => {
    const style = createDefaultStyleExpander()({
      styleRef: { name: 'default', version: '1' },
      motionMood: 'normal',
    });
    if (!style.ok) throw new Error('default style failed to expand');
    const viewport = { width: 960, height: 540 };
    const source: ConnectorTargetFrame = { id: 'source', frame: { x: 80, y: 240, width: 100, height: 80 } };
    const target: ConnectorTargetFrame = { id: 'target', frame: { x: 600, y: 240, width: 120, height: 80 } };
    const relation: SceneRelation = {
      id: 'curve',
      kind: 'connector',
      algorithm: 'curved-connect',
      from: { ref: 'source', anchor: 'auto' },
      to: { ref: 'target', anchor: 'auto' },
      avoid: { includeImportant: true, extra: [] },
      style: {},
      render: { strokePattern: 'solid', markerEnd: 'none', crossing: 'avoid' },
    };
    const context: ResolutionContext = {
      viewport,
      frameRate: { numerator: 30, denominator: 1 },
      seed: 7,
      style: style.value,
      assets: { hash: 'assets', requestedIds: [], assets: {} },
      measurements: {
        hash: 'measurements',
        contextHash: 'context',
        viewport,
        texts: {},
        provider: { id: 'fake', version: '1', fontFingerprint: 'fake' },
      },
      measurementIdentity: { id: 'fake', version: '1', fontFingerprint: 'fake' },
      contextHash: 'context',
      assetSnapshotHash: 'assets',
    };
    // A closed ring around the target makes every candidate cross it.
    const ring: SpatialPoint[] = [
      { x: 588, y: 228 },
      { x: 732, y: 228 },
      { x: 732, y: 332 },
      { x: 588, y: 332 },
      { x: 588, y: 228 },
    ];
    const outcome = createCurvedConnectResolver()({
      relation,
      scene: { nodeId: 'direct', viewport, elements: [], relations: [relation], instances: [] },
      elements: [],
      targets: [source, target],
      avoidPaths: [{ points: ring }],
      context,
      policy: style.value.spatial,
    });
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    const warning = outcome.diagnostics.find((item) => item.code === 'CURVED_CONNECT_CROSSING_UNAVOIDABLE');
    expect(warning?.severity).toBe('warning');
    expect(warning?.degraded).toBe(true);
  });
});

interface ConnectorTargetFrame {
  id: string;
  frame: SpatialFrame;
}
