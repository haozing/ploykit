import type {
  ConnectorTarget,
  Diagnostic,
  RelationResolver,
  RelationSolveInput,
  RelationSolveValue,
} from 'semantic-node-compiler/algorithms';
import { diagnostic } from 'semantic-node-compiler/algorithms';
import type { ResolvedAnchorName, SpatialFrame, SpatialPoint } from 'semantic-node-compiler/algorithms';

export type LoopBackSide = 'above' | 'below' | 'left' | 'right';

const SIDE_ANCHOR: Readonly<Record<LoopBackSide, ResolvedAnchorName>> = Object.freeze({
  above: 'top',
  below: 'bottom',
  left: 'left',
  right: 'right',
});

const MAX_MARGIN_ATTEMPTS = 128;
const MARGIN_STEP = 8;

function frameAnchors(frame: SpatialFrame): Record<ResolvedAnchorName, SpatialPoint> {
  return {
    left: { x: frame.x, y: frame.y + frame.height / 2 },
    right: { x: frame.x + frame.width, y: frame.y + frame.height / 2 },
    top: { x: frame.x + frame.width / 2, y: frame.y },
    bottom: { x: frame.x + frame.width / 2, y: frame.y + frame.height },
  };
}

function anchorFor(target: ConnectorTarget, side: LoopBackSide): SpatialPoint {
  const anchorName = SIDE_ANCHOR[side];
  const custom = target.anchors?.[anchorName];
  if (custom !== undefined) return { x: custom.x, y: custom.y };
  return frameAnchors(target.frame)[anchorName];
}

function compactPath(points: readonly SpatialPoint[]): SpatialPoint[] {
  const compacted: SpatialPoint[] = [];
  for (const point of points) {
    const last = compacted[compacted.length - 1];
    if (last !== undefined && last.x === point.x && last.y === point.y) continue;
    compacted.push({ x: point.x, y: point.y });
  }
  return compacted;
}

function pathLength(points: readonly SpatialPoint[]): number {
  let length = 0;
  for (let index = 1; index < points.length; index += 1) {
    const previous = points[index - 1];
    const current = points[index];
    if (previous === undefined || current === undefined) continue;
    length += Math.hypot(current.x - previous.x, current.y - previous.y);
  }
  return length;
}

function frameFromPoints(points: readonly SpatialPoint[]): SpatialFrame {
  if (points.length === 0) return { x: 0, y: 0, width: 0, height: 0 };
  let minX = Number.POSITIVE_INFINITY;
  let minY = Number.POSITIVE_INFINITY;
  let maxX = Number.NEGATIVE_INFINITY;
  let maxY = Number.NEGATIVE_INFINITY;
  for (const point of points) {
    minX = Math.min(minX, point.x);
    minY = Math.min(minY, point.y);
    maxX = Math.max(maxX, point.x);
    maxY = Math.max(maxY, point.y);
  }
  return { x: minX, y: minY, width: maxX - minX, height: maxY - minY };
}

function shrinkFrame(frame: SpatialFrame, inset: number): SpatialFrame {
  return {
    x: frame.x + inset,
    y: frame.y + inset,
    width: Math.max(0, frame.width - inset * 2),
    height: Math.max(0, frame.height - inset * 2),
  };
}

function cross(origin: SpatialPoint, a: SpatialPoint, b: SpatialPoint): number {
  return (a.x - origin.x) * (b.y - origin.y) - (a.y - origin.y) * (b.x - origin.x);
}

function segmentsIntersect(a: SpatialPoint, b: SpatialPoint, c: SpatialPoint, d: SpatialPoint): boolean {
  const d1 = cross(a, b, c);
  const d2 = cross(a, b, d);
  const d3 = cross(c, d, a);
  const d4 = cross(c, d, b);
  return ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0))
    && ((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0));
}

function pointInside(point: SpatialPoint, frame: SpatialFrame): boolean {
  return point.x >= frame.x
    && point.x <= frame.x + frame.width
    && point.y >= frame.y
    && point.y <= frame.y + frame.height;
}

function segmentHitsFrame(start: SpatialPoint, end: SpatialPoint, frame: SpatialFrame): boolean {
  if (frame.width <= 0 || frame.height <= 0) return false;
  if (pointInside(start, frame) || pointInside(end, frame)) return true;
  const topLeft = { x: frame.x, y: frame.y };
  const topRight = { x: frame.x + frame.width, y: frame.y };
  const bottomRight = { x: frame.x + frame.width, y: frame.y + frame.height };
  const bottomLeft = { x: frame.x, y: frame.y + frame.height };
  return segmentsIntersect(start, end, topLeft, topRight)
    || segmentsIntersect(start, end, topRight, bottomRight)
    || segmentsIntersect(start, end, bottomRight, bottomLeft)
    || segmentsIntersect(start, end, bottomLeft, topLeft);
}

/** Interior-only hit test: endpoint frames may be touched exactly on their edge. */
function pathHitsFrame(points: readonly SpatialPoint[], frame: SpatialFrame): boolean {
  const inset = shrinkFrame(frame, 0.5);
  for (let index = 1; index < points.length; index += 1) {
    const start = points[index - 1];
    const end = points[index];
    if (start === undefined || end === undefined) continue;
    if (segmentHitsFrame(start, end, inset)) return true;
  }
  return false;
}

function baseMargin(input: RelationSolveInput, from: ConnectorTarget, to: ConnectorTarget): number {
  const shortSide = Math.min(
    from.frame.width,
    from.frame.height,
    to.frame.width,
    to.frame.height,
  );
  const nodeMargin = Math.max(12, Math.min(28, shortSide * 0.2));
  return input.policy.obstaclePadding + nodeMargin;
}

function laneFor(
  side: LoopBackSide,
  from: ConnectorTarget,
  to: ConnectorTarget,
  margin: number,
): number {
  switch (side) {
    case 'above':
      return Math.min(from.frame.y, to.frame.y) - margin;
    case 'below':
      return Math.max(from.frame.y + from.frame.height, to.frame.y + to.frame.height) + margin;
    case 'left':
      return Math.min(from.frame.x, to.frame.x) - margin;
    case 'right':
    default:
      return Math.max(from.frame.x + from.frame.width, to.frame.x + to.frame.width) + margin;
  }
}

function laneInsideViewport(
  side: LoopBackSide,
  lane: number,
  viewport: { width: number; height: number },
  safeMargin: number,
): boolean {
  switch (side) {
    case 'above':
      return lane >= safeMargin;
    case 'below':
      return lane <= viewport.height - safeMargin;
    case 'left':
      return lane >= safeMargin;
    case 'right':
    default:
      return lane <= viewport.width - safeMargin;
  }
}

function buildRoute(
  side: LoopBackSide,
  fromPoint: SpatialPoint,
  toPoint: SpatialPoint,
  lane: number,
): SpatialPoint[] {
  const points = side === 'above' || side === 'below'
    ? [
      { x: fromPoint.x, y: fromPoint.y },
      { x: fromPoint.x, y: lane },
      { x: toPoint.x, y: lane },
      { x: toPoint.x, y: toPoint.y },
    ]
    : [
      { x: fromPoint.x, y: fromPoint.y },
      { x: lane, y: fromPoint.y },
      { x: lane, y: toPoint.y },
      { x: toPoint.x, y: toPoint.y },
    ];
  return compactPath(points);
}

function missingTarget(relationId: string, ref: string): Diagnostic {
  return diagnostic({
    code: 'SPATIAL_ENDPOINT_MISSING',
    phase: 'spatial',
    path: `$.relations.${relationId}`,
    ref,
    message: `Relation endpoint "${ref}" has no resolved target.`,
  });
}

/**
 * `loop-back@v1`: a deterministic return loop around one side of the two
 * endpoints. The route leaves and enters through the same side anchors, then
 * increases its outward margin in fixed steps until every node frame is
 * cleared. The resolver never draws an arrow and never reverses from/to.
 */
export function createLoopBackResolver(): RelationResolver {
  return (input: RelationSolveInput) => {
    const from = input.targets.find((target) => target.id === input.relation.from.ref);
    const to = input.targets.find((target) => target.id === input.relation.to.ref);
    if (from === undefined || to === undefined) {
      const ref = from === undefined ? input.relation.from.ref : input.relation.to.ref;
      const error = missingTarget(input.relation.id, ref);
      return { ok: false, errors: [error], diagnostics: [error] };
    }

    const side: LoopBackSide = input.relation.preferred ?? 'above';
    const fromPoint = anchorFor(from, side);
    const toPoint = anchorFor(to, side);
    const obstacles: SpatialFrame[] = [
      ...input.targets.map((target) => target.frame),
      ...input.relation.avoid.extra,
    ];
    const startMargin = baseMargin(input, from, to);
    const safeMargin = input.policy.pathScore.safeMargin;

    let feasible: SpatialPoint[] | undefined;
    let lastCandidate: SpatialPoint[] | undefined;
    let usedMargin = startMargin;
    for (let attempt = 0; attempt < MAX_MARGIN_ATTEMPTS; attempt += 1) {
      const margin = startMargin + attempt * MARGIN_STEP;
      const lane = laneFor(side, from, to, margin);
      if (!laneInsideViewport(side, lane, input.scene.viewport, safeMargin)) break;
      const points = buildRoute(side, fromPoint, toPoint, lane);
      lastCandidate = points;
      usedMargin = margin;
      if (!obstacles.some((frame) => pathHitsFrame(points, frame))) {
        feasible = points;
        break;
      }
    }

    const points = feasible ?? lastCandidate ?? buildRoute(
      side,
      fromPoint,
      toPoint,
      laneFor(side, from, to, startMargin),
    );
    const diagnostics: Diagnostic[] = [];
    if (feasible === undefined) {
      diagnostics.push(diagnostic({
        code: 'LOOP_BACK_ROUTE_BLOCKED',
        phase: 'spatial',
        severity: 'warning',
        path: `$.relations.${input.relation.id}`,
        ref: input.relation.id,
        message: `No clear ${side} loop-back route exists for "${input.relation.id}".`,
        detail: `Tried margins from ${startMargin} in steps of ${MARGIN_STEP} until the viewport bound; last margin ${usedMargin}.`,
        degraded: true,
      }));
    }

    const value: RelationSolveValue = {
      parts: [{
        type: 'path',
        id: `${input.relation.id}.path`,
        role: 'connector',
        path: { points: points.map((point) => ({ x: point.x, y: point.y })) },
      }],
      anchors: {
        from: { x: points[0]?.x ?? fromPoint.x, y: points[0]?.y ?? fromPoint.y },
        to: {
          x: points[points.length - 1]?.x ?? toPoint.x,
          y: points[points.length - 1]?.y ?? toPoint.y,
        },
      },
      length: pathLength(points),
      bbox: frameFromPoints(points),
      capabilities: ['svg-path'],
    };
    return { ok: true, value, diagnostics };
  };
}
