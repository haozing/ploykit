import type {
  ConnectorTarget,
  CubicBezier,
  Diagnostic,
  RelationResolver,
  RelationSolveInput,
  RelationSolveValue,
} from 'semantic-node-compiler/algorithms';
import { diagnostic, sampleCubicBezier } from 'semantic-node-compiler/algorithms';
import type { ResolvedAnchorName, SpatialFrame, SpatialPoint } from 'semantic-node-compiler/algorithms';

/** Trusted sampling density for every curved connector. */
export const CURVED_CONNECT_SEGMENTS = 24;

const MIN_CONTROL_OFFSET = 24;
const CONTROL_FACTORS = [0.5, 0.6, 0.4] as const;
const CROSSING_CLEARANCE = 2;

const SIDES: readonly ResolvedAnchorName[] = ['left', 'right', 'top', 'bottom'];

const NATURAL_PARTNER: Readonly<Record<ResolvedAnchorName, ResolvedAnchorName>> = Object.freeze({
  left: 'right',
  right: 'left',
  top: 'bottom',
  bottom: 'top',
});

/**
 * Deterministic candidate order after the preferred pair: opposite horizontal,
 * opposite vertical, same-side pairs, then the remaining mixed pairs.
 */
const PAIR_PRIORITY: ReadonlyArray<readonly [ResolvedAnchorName, ResolvedAnchorName]> = Object.freeze([
  ['right', 'left'], ['left', 'right'], ['bottom', 'top'], ['top', 'bottom'],
  ['bottom', 'bottom'], ['top', 'top'], ['right', 'right'], ['left', 'left'],
  ['left', 'top'], ['left', 'bottom'], ['right', 'top'], ['right', 'bottom'],
  ['top', 'left'], ['top', 'right'], ['bottom', 'left'], ['bottom', 'right'],
]);

function frameAnchors(frame: SpatialFrame): Record<ResolvedAnchorName, SpatialPoint> {
  return {
    left: { x: frame.x, y: frame.y + frame.height / 2 },
    right: { x: frame.x + frame.width, y: frame.y + frame.height / 2 },
    top: { x: frame.x + frame.width / 2, y: frame.y },
    bottom: { x: frame.x + frame.width / 2, y: frame.y + frame.height },
  };
}

function anchorFor(target: ConnectorTarget, side: ResolvedAnchorName): SpatialPoint {
  const custom = target.anchors?.[side];
  if (custom !== undefined) return { x: custom.x, y: custom.y };
  return frameAnchors(target.frame)[side];
}

function centerOf(frame: SpatialFrame): SpatialPoint {
  return { x: frame.x + frame.width / 2, y: frame.y + frame.height / 2 };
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

/** Interior-only frame hit: the sampled endpoints may touch the node edge. */
function pathHitsFrameInterior(points: readonly SpatialPoint[], frame: SpatialFrame): boolean {
  const inset = shrinkFrame(frame, 0.5);
  for (let index = 1; index < points.length; index += 1) {
    const start = points[index - 1];
    const end = points[index];
    if (start === undefined || end === undefined) continue;
    if (segmentHitsFrame(start, end, inset)) return true;
  }
  return false;
}

function pointSegmentDistance(point: SpatialPoint, start: SpatialPoint, end: SpatialPoint): number {
  const dx = end.x - start.x;
  const dy = end.y - start.y;
  const lengthSquared = dx * dx + dy * dy;
  if (lengthSquared === 0) return Math.hypot(point.x - start.x, point.y - start.y);
  const raw = ((point.x - start.x) * dx + (point.y - start.y) * dy) / lengthSquared;
  const t = Math.min(1, Math.max(0, raw));
  return Math.hypot(point.x - (start.x + dx * t), point.y - (start.y + dy * t));
}

function segmentDistance(a: SpatialPoint, b: SpatialPoint, c: SpatialPoint, d: SpatialPoint): number {
  if (segmentsIntersect(a, b, c, d)) return 0;
  return Math.min(
    pointSegmentDistance(a, c, d),
    pointSegmentDistance(b, c, d),
    pointSegmentDistance(c, a, b),
    pointSegmentDistance(d, a, b),
  );
}

function pathClearance(left: readonly SpatialPoint[], right: readonly SpatialPoint[]): number {
  let best = Number.POSITIVE_INFINITY;
  for (let i = 1; i < left.length; i += 1) {
    const a = left[i - 1];
    const b = left[i];
    if (a === undefined || b === undefined) continue;
    for (let j = 1; j < right.length; j += 1) {
      const c = right[j - 1];
      const d = right[j];
      if (c === undefined || d === undefined) continue;
      best = Math.min(best, segmentDistance(a, b, c, d));
      if (best === 0) return 0;
    }
  }
  return best;
}

interface CurveCandidate {
  points: SpatialPoint[];
  index: number;
  obstacleHits: number;
  crossingHits: number;
}

function controlsFor(
  fromPoint: SpatialPoint,
  toPoint: SpatialPoint,
  fromSide: ResolvedAnchorName,
  toSide: ResolvedAnchorName,
  factor: number,
): { control1: SpatialPoint; control2: SpatialPoint } {
  const span = Math.max(Math.abs(toPoint.x - fromPoint.x), Math.abs(toPoint.y - fromPoint.y));
  const offset = Math.max(MIN_CONTROL_OFFSET, factor * span);
  const control1: SpatialPoint = { x: fromPoint.x, y: fromPoint.y };
  const control2: SpatialPoint = { x: toPoint.x, y: toPoint.y };
  switch (fromSide) {
    case 'right':
      control1.x += offset;
      break;
    case 'left':
      control1.x -= offset;
      break;
    case 'bottom':
      control1.y += offset;
      break;
    case 'top':
      control1.y -= offset;
      break;
  }
  switch (toSide) {
    case 'left':
      control2.x -= offset;
      break;
    case 'right':
      control2.x += offset;
      break;
    case 'top':
      control2.y -= offset;
      break;
    case 'bottom':
      control2.y += offset;
      break;
  }
  return { control1, control2 };
}

function orderedPairs(
  preferredFrom: ResolvedAnchorName,
  preferredTo: ResolvedAnchorName,
  fromSides: readonly ResolvedAnchorName[],
  toSides: readonly ResolvedAnchorName[],
): Array<readonly [ResolvedAnchorName, ResolvedAnchorName]> {
  const pairs: Array<readonly [ResolvedAnchorName, ResolvedAnchorName]> = [[preferredFrom, preferredTo]];
  for (const pair of PAIR_PRIORITY) {
    if (!fromSides.includes(pair[0]) || !toSides.includes(pair[1])) continue;
    if (pair[0] === preferredFrom && pair[1] === preferredTo) continue;
    pairs.push(pair);
  }
  return pairs;
}

function boundaryAnchorError(
  relationId: string,
  side: 'from' | 'to',
  target: ConnectorTarget,
  anchor: string,
): Diagnostic {
  return diagnostic({
    code: 'BOUNDARY_ANCHOR_MISSING',
    phase: 'boundary',
    path: `$.relations.${relationId}.${side}`,
    ref: target.id,
    message: `Target "${target.id}" does not expose the anchor "${anchor}".`,
    detail: `Public anchors: ${Object.keys(target.anchors ?? {}).join(', ') || '(frame anchors)'}.`,
  });
}

/**
 * `curved-connect@v1`: outward cubic curves between public anchors. The
 * preferred pair follows the dominant axis; deterministic alternatives change
 * anchor pair and curvature until the curve clears every node interior. Line
 * crossings are only avoided when the relation asks for it.
 */
export function createCurvedConnectResolver(): RelationResolver {
  return (input: RelationSolveInput) => {
    const from = input.targets.find((target) => target.id === input.relation.from.ref);
    const to = input.targets.find((target) => target.id === input.relation.to.ref);
    if (from === undefined || to === undefined) {
      const ref = from === undefined ? input.relation.from.ref : input.relation.to.ref;
      const error = diagnostic({
        code: 'SPATIAL_ENDPOINT_MISSING',
        phase: 'spatial',
        path: `$.relations.${input.relation.id}`,
        ref,
        message: `Relation endpoint "${ref}" has no resolved target.`,
      });
      return { ok: false, errors: [error], diagnostics: [error] };
    }

    const requestedFrom = input.relation.from.anchor;
    const requestedTo = input.relation.to.anchor;
    // This resolver generates curves from frame sides; a named public point
    // has no side semantics. Reject it explicitly instead of silently
    // approximating the connector through a side.
    for (const [side, anchor] of [['from', requestedFrom], ['to', requestedTo]] as const) {
      if (anchor !== 'auto' && !(SIDES as readonly string[]).includes(anchor)) {
        const error = diagnostic({
          code: 'CURVED_ANCHOR_UNSUPPORTED',
          phase: 'spatial',
          path: `$.relations.${input.relation.id}.${side}.anchor`,
          ref: input.relation[side].ref,
          message: `curved-connect does not support the named anchor "${anchor}".`,
          detail: 'Named point anchors require the core connect resolver; curved-connect accepts left/right/top/bottom/auto.',
        });
        return { ok: false, errors: [error], diagnostics: [error] };
      }
    }
    const requestedFromSide: ResolvedAnchorName | 'auto' = requestedFrom !== 'auto'
      ? requestedFrom as ResolvedAnchorName
      : 'auto';
    const requestedToSide: ResolvedAnchorName | 'auto' = requestedTo !== 'auto'
      ? requestedTo as ResolvedAnchorName
      : 'auto';
    if (requestedFromSide !== 'auto' && from.anchors !== undefined && from.anchors[requestedFromSide] === undefined) {
      const error = boundaryAnchorError(input.relation.id, 'from', from, requestedFromSide);
      return { ok: false, errors: [error], diagnostics: [error] };
    }
    if (requestedToSide !== 'auto' && to.anchors !== undefined && to.anchors[requestedToSide] === undefined) {
      const error = boundaryAnchorError(input.relation.id, 'to', to, requestedToSide);
      return { ok: false, errors: [error], diagnostics: [error] };
    }

    const fromCenter = centerOf(from.frame);
    const toCenter = centerOf(to.frame);
    const horizontal = Math.abs(toCenter.x - fromCenter.x) >= Math.abs(toCenter.y - fromCenter.y);
    const naturalFrom: ResolvedAnchorName = horizontal
      ? (fromCenter.x <= toCenter.x ? 'right' : 'left')
      : (fromCenter.y <= toCenter.y ? 'bottom' : 'top');
    const preferredFrom: ResolvedAnchorName = requestedFromSide !== 'auto' ? requestedFromSide : naturalFrom;
    const preferredTo: ResolvedAnchorName = requestedToSide !== 'auto'
      ? requestedToSide
      : (requestedFromSide !== 'auto' ? NATURAL_PARTNER[preferredFrom] : NATURAL_PARTNER[naturalFrom]);
    const fromSides: readonly ResolvedAnchorName[] = requestedFromSide !== 'auto' ? [requestedFromSide] : SIDES;
    const toSides: readonly ResolvedAnchorName[] = requestedToSide !== 'auto' ? [requestedToSide] : SIDES;

    const endpointIds = new Set([from.id, to.id]);
    const obstacles: SpatialFrame[] = [
      ...input.targets.filter((target) => !endpointIds.has(target.id)).map((target) => target.frame),
      ...input.relation.avoid.extra,
    ];
    const avoidPaths = input.relation.render.crossing === 'avoid'
      ? (input.avoidPaths ?? [])
      : [];
    const pairs = orderedPairs(preferredFrom, preferredTo, fromSides, toSides);

    const candidates: CurveCandidate[] = [];
    let index = 0;
    for (const [fromSide, toSide] of pairs) {
      const fromPoint = anchorFor(from, fromSide);
      const toPoint = anchorFor(to, toSide);
      for (const factor of CONTROL_FACTORS) {
        const { control1, control2 } = controlsFor(fromPoint, toPoint, fromSide, toSide, factor);
        const curve: CubicBezier = { start: fromPoint, control1, control2, end: toPoint };
        const points = sampleCubicBezier(curve, CURVED_CONNECT_SEGMENTS).points;
        const obstacleHits = obstacles.filter((frame) => pathHitsFrameInterior(points, frame)).length;
        const endpointHits = pathHitsFrameInterior(points, from.frame)
          || pathHitsFrameInterior(points, to.frame);
        const crossingHits = avoidPaths.filter(
          (path) => pathClearance(points, path.points) <= CROSSING_CLEARANCE,
        ).length;
        if (!endpointHits) {
          candidates.push({ points, index, obstacleHits, crossingHits });
        }
        index += 1;
      }
    }

    if (candidates.length === 0) {
      const error = diagnostic({
        code: 'SPATIAL_NO_FEASIBLE_PATH',
        phase: 'spatial',
        path: `$.relations.${input.relation.id}`,
        ref: input.relation.id,
        message: `No curved connector reaches both endpoints of "${input.relation.id}" without entering a node.`,
      });
      return { ok: false, errors: [error], diagnostics: [error] };
    }

    const diagnostics: Diagnostic[] = [];
    let pool = candidates.filter((candidate) => candidate.obstacleHits === 0);
    if (pool.length === 0) {
      pool = candidates;
      diagnostics.push(diagnostic({
        code: 'CURVED_CONNECT_OBSTACLE_BLOCKED',
        phase: 'spatial',
        severity: 'warning',
        path: `$.relations.${input.relation.id}`,
        ref: input.relation.id,
        message: `No curved candidate clears every node interior for "${input.relation.id}".`,
        detail: `Checked ${candidates.length} node-legal candidate(s) against ${obstacles.length} obstacle frame(s).`,
        degraded: true,
      }));
    }

    if (avoidPaths.length > 0) {
      const clear = pool.filter((candidate) => candidate.crossingHits === 0);
      if (clear.length > 0) {
        pool = clear;
      } else {
        diagnostics.push(diagnostic({
          code: 'CURVED_CONNECT_CROSSING_UNAVOIDABLE',
          phase: 'spatial',
          severity: 'warning',
          path: `$.relations.${input.relation.id}`,
          ref: input.relation.id,
          message: `No crossing-free curved candidate exists for "${input.relation.id}".`,
          detail: `Checked ${pool.length} candidate(s) against ${avoidPaths.length} solved path(s).`,
          degraded: true,
        }));
      }
    }

    const best = [...pool].sort((left, right) => (
      left.obstacleHits - right.obstacleHits
      || left.crossingHits - right.crossingHits
      || left.index - right.index
    ))[0];
    if (best === undefined) {
      const error = diagnostic({
        code: 'SPATIAL_NO_FEASIBLE_PATH',
        phase: 'spatial',
        path: `$.relations.${input.relation.id}`,
        ref: input.relation.id,
        message: `No curved connector path exists for "${input.relation.id}".`,
      });
      return { ok: false, errors: [error], diagnostics: [error] };
    }

    const points = best.points;
    const value: RelationSolveValue = {
      parts: [{
        type: 'path',
        id: `${input.relation.id}.path`,
        role: 'connector',
        path: { points: points.map((point) => ({ x: point.x, y: point.y })) },
      }],
      anchors: {
        from: { x: points[0]?.x ?? 0, y: points[0]?.y ?? 0 },
        to: {
          x: points[points.length - 1]?.x ?? 0,
          y: points[points.length - 1]?.y ?? 0,
        },
      },
      length: pathLength(points),
      bbox: frameFromPoints(points),
      capabilities: ['svg-path'],
    };
    return { ok: true, value, diagnostics };
  };
}
