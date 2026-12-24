import type { Diagnostic } from '../../contract/diagnostics.js';
import type { Anchors, ResolvedAnchorName, SpatialFrame, SpatialPoint } from '../../contract/spatial.js';
import type { SpatialPolicy } from '../../contract/style.js';
import { frameFromPoints } from '../geometry/frames.js';
import { compactPath, pathLength } from '../geometry/paths.js';
import { dot, normalize, subtract } from '../geometry/points.js';
import { pathDistance, pathIntersectsFrame } from '../geometry/segments.js';

type Shape = 'direct' | 'elbow-x' | 'elbow-y';

const ANCHOR_ORDER: ResolvedAnchorName[] = ['left', 'right', 'top', 'bottom'];
const SHAPE_ORDER: Shape[] = ['direct', 'elbow-x', 'elbow-y'];
/** Minimum clearance kept from an already solved relation path. */
const CROSSING_CLEARANCE = 2;

const OUTWARD: Record<ResolvedAnchorName, SpatialPoint> = {
  left: { x: -1, y: 0 },
  right: { x: 1, y: 0 },
  top: { x: 0, y: -1 },
  bottom: { x: 0, y: 1 },
};

export function anchorsOf(frame: SpatialFrame): Anchors {
  return {
    left: { x: frame.x, y: frame.y + frame.height / 2 },
    right: { x: frame.x + frame.width, y: frame.y + frame.height / 2 },
    top: { x: frame.x + frame.width / 2, y: frame.y },
    bottom: { x: frame.x + frame.width / 2, y: frame.y + frame.height },
  };
}

interface Candidate {
  points: SpatialPoint[];
  fromAnchor: string;
  toAnchor: string;
  shape: Shape;
  length: number;
  score: number;
}

interface CandidateInput {
  fromFrame: SpatialFrame;
  toFrame: SpatialFrame;
  fromAnchor: string;
  toAnchor: string;
  shape: Shape;
  viewport: SpatialFrame;
  safeMargin: number;
  obstacles: readonly SpatialFrame[];
  policy: SpatialPolicy;
  /** Boundary-provided anchor points for black-box instances. */
  fromPoint?: SpatialPoint;
  toPoint?: SpatialPoint;
}

/** Outward direction of a standard side. Named anchors are design-specified
 * internal points: no frame side constrains their departure direction. */
function outwardAt(anchor: string, _frame: SpatialFrame, _point?: SpatialPoint): SpatialPoint | undefined {
  return OUTWARD[anchor as ResolvedAnchorName];
}

function insideSafeArea(point: SpatialPoint, viewport: SpatialFrame, margin: number): boolean {
  return point.x >= viewport.x + margin
    && point.y >= viewport.y + margin
    && point.x <= viewport.x + viewport.width - margin
    && point.y <= viewport.y + viewport.height - margin;
}

/** The path must leave the source outward and arrive at the target from outside. */
function preservesDirection(
  points: readonly SpatialPoint[],
  fromOut: SpatialPoint | undefined,
  toOut: SpatialPoint | undefined,
): boolean {
  if (points.length < 2) return false;
  const first = points[0];
  const second = points[1];
  const beforeLast = points[points.length - 2];
  const last = points[points.length - 1];
  if (!first || !second || !beforeLast || !last) return false;
  const startDirection = normalize(subtract(second, first));
  const endDirection = normalize(subtract(last, beforeLast));
  if (fromOut !== undefined && dot(startDirection, fromOut) <= 0) return false;
  if (toOut === undefined) return true;
  const inwardAtTarget = { x: -toOut.x, y: -toOut.y };
  return dot(endDirection, inwardAtTarget) > 0;
}

function createCandidate(input: CandidateInput): Candidate | undefined {
  const from = anchorsOf(input.fromFrame);
  const to = anchorsOf(input.toFrame);
  const first = input.fromPoint ?? (from as Record<string, SpatialPoint>)[input.fromAnchor];
  const last = input.toPoint ?? (to as Record<string, SpatialPoint>)[input.toAnchor];
  if (!first || !last) return undefined;

  let raw: SpatialPoint[];
  switch (input.shape) {
    case 'elbow-x':
      raw = [first, { x: last.x, y: first.y }, last];
      break;
    case 'elbow-y':
      raw = [first, { x: first.x, y: last.y }, last];
      break;
    default:
      raw = [first, last];
  }
  const points = compactPath(raw);
  if (points.length < 2) return undefined;
  if (!points.every((point) => insideSafeArea(point, input.viewport, input.safeMargin))) return undefined;
  if (input.obstacles.some((obstacle) => pathIntersectsFrame(points, obstacle))) return undefined;

  const length = pathLength(points);
  if (length < input.policy.pathScore.minConnectorLength) return undefined;
  if (!preservesDirection(
    points,
    outwardAt(input.fromAnchor, input.fromFrame, input.fromPoint),
    outwardAt(input.toAnchor, input.toFrame, input.toPoint),
  )) return undefined;

  const bends = points.length - 2;
  const score = length * input.policy.pathScore.lengthWeight + bends * input.policy.pathScore.bendPenalty;
  return { points, fromAnchor: input.fromAnchor, toAnchor: input.toAnchor, shape: input.shape, length, score };
}

function exportAnchor(anchor: string): ResolvedAnchorName | 'auto' {
  return (ANCHOR_ORDER as readonly string[]).includes(anchor)
    ? anchor as ResolvedAnchorName
    : 'auto';
}

function compare(left: Candidate, right: Candidate): number {
  if (left.score !== right.score) return left.score - right.score;
  if (left.length !== right.length) return left.length - right.length;
  const fromDelta = (ANCHOR_ORDER as readonly string[]).indexOf(left.fromAnchor) - (ANCHOR_ORDER as readonly string[]).indexOf(right.fromAnchor);
  if (fromDelta !== 0) return fromDelta;
  const toDelta = (ANCHOR_ORDER as readonly string[]).indexOf(left.toAnchor) - (ANCHOR_ORDER as readonly string[]).indexOf(right.toAnchor);
  if (toDelta !== 0) return toDelta;
  return SHAPE_ORDER.indexOf(left.shape) - SHAPE_ORDER.indexOf(right.shape);
}

export interface ConnectInput {
  relationId: string;
  fromId: string;
  toId: string;
  fromFrame: SpatialFrame;
  toFrame: SpatialFrame;
  viewport: SpatialFrame;
  obstacles: readonly SpatialFrame[];
  policy: SpatialPolicy;
  requestedFromAnchor: string;
  requestedToAnchor: string;
  /**
   * Line-to-line avoidance targets. Node/text obstacles are filtered by
   * `obstacles`; these paths are additional segment-clearance constraints.
   */
  avoidPaths?: readonly SpatialPoint[][];
  /** Public boundary anchors for instances; frame anchors are the default. */
  fromAnchors?: Readonly<Record<string, SpatialPoint>>;
  toAnchors?: Readonly<Record<string, SpatialPoint>>;
}

export interface ConnectValue {
  points: SpatialPoint[];
  /** Standard side, or `auto` when the requested anchor is a named point
   * (Artifact v9 keeps its closed four-side + auto vocabulary). */
  fromAnchor: ResolvedAnchorName | 'auto';
  toAnchor: ResolvedAnchorName | 'auto';
  length: number;
  bbox: SpatialFrame;
  capabilities: ['svg-path'];
}

/**
 * `connect@v1`: enumerate anchor pairs and three restricted path shapes,
 * hard-filter by safe area, obstacles, minimum length and direction, then pick
 * the lowest score with a total, deterministic tie-break. No random search.
 */
export function solveConnect(input: ConnectInput): { ok: true; value: ConnectValue; diagnostics: Diagnostic[] }
  | { ok: false; errors: Diagnostic[]; diagnostics: Diagnostic[] } {
  const fromAnchors = input.requestedFromAnchor === 'auto'
    ? ANCHOR_ORDER.filter((name) => input.fromAnchors === undefined || input.fromAnchors[name] !== undefined)
    : [input.requestedFromAnchor];
  const toAnchors = input.requestedToAnchor === 'auto'
    ? ANCHOR_ORDER.filter((name) => input.toAnchors === undefined || input.toAnchors[name] !== undefined)
    : [input.requestedToAnchor];

  const candidates: Candidate[] = [];
  for (const fromAnchor of fromAnchors) {
    for (const toAnchor of toAnchors) {
      for (const shape of SHAPE_ORDER) {
        const candidate = createCandidate({
          fromFrame: input.fromFrame,
          toFrame: input.toFrame,
          fromAnchor,
          toAnchor,
          shape,
          viewport: input.viewport,
          safeMargin: input.policy.pathScore.safeMargin,
          obstacles: input.obstacles,
          policy: input.policy,
          ...(input.fromAnchors?.[fromAnchor] !== undefined ? { fromPoint: input.fromAnchors[fromAnchor] } : {}),
          ...(input.toAnchors?.[toAnchor] !== undefined ? { toPoint: input.toAnchors[toAnchor] } : {}),
        });
        if (candidate) candidates.push(candidate);
      }
    }
  }

  if (candidates.length === 0) {
    const failure: Diagnostic = {
      code: 'SPATIAL_NO_FEASIBLE_PATH',
      phase: 'spatial',
      severity: 'error',
      path: `$.relations.${input.relationId}`,
      ref: input.relationId,
      message: `No legal connector path exists between "${input.fromId}" and "${input.toId}".`,
      detail: `Checked ${fromAnchors.length * toAnchors.length * SHAPE_ORDER.length} candidates against ${input.obstacles.length} obstacle(s).`,
    };
    return { ok: false, errors: [failure], diagnostics: [failure] };
  }

  // Crossing avoidance is a preference over the node-legal candidate set. If
  // every candidate would cross (topologically possible between nested
  // endpoints), keep the best legal path and report the unavoidable crossing
  // instead of silently pretending the policy was honored.
  const avoidPaths = input.avoidPaths ?? [];
  const crossingFree = avoidPaths.length === 0
    ? candidates
    : candidates.filter((candidate) => avoidPaths.every(
      (path) => pathDistance(candidate.points, path) > CROSSING_CLEARANCE,
    ));
  const diagnostics: Diagnostic[] = [];
  let pool = candidates;
  if (avoidPaths.length > 0 && crossingFree.length > 0) {
    pool = crossingFree;
  } else if (avoidPaths.length > 0) {
    diagnostics.push({
      code: 'SPATIAL_CROSSING_UNAVOIDABLE',
      phase: 'spatial',
      severity: 'warning',
      path: `$.relations.${input.relationId}`,
      ref: input.relationId,
      message: `No crossing-free connector candidate exists for "${input.relationId}".`,
      detail: `Checked ${candidates.length} node-legal candidate(s) against ${avoidPaths.length} solved relation path(s).`,
      degraded: true,
    });
  }

  pool.sort(compare);
  const best = pool[0];
  if (!best) {
    const failure: Diagnostic = {
      code: 'SPATIAL_NO_FEASIBLE_PATH',
      phase: 'spatial',
      severity: 'error',
      path: `$.relations.${input.relationId}`,
      ref: input.relationId,
      message: `No legal connector path exists between "${input.fromId}" and "${input.toId}".`,
    };
    return { ok: false, errors: [failure], diagnostics: [failure] };
  }

  if (candidates.length > 1 && input.requestedFromAnchor === 'auto') {
    diagnostics.push({
      code: 'SPATIAL_ANCHOR_AUTO',
      phase: 'spatial',
      severity: 'info',
      path: `$.relations.${input.relationId}`,
      ref: input.relationId,
      message: `Auto-selected ${best.fromAnchor} -> ${best.toAnchor} (${best.shape}).`,
    });
  }

  return {
    ok: true,
    value: {
      points: best.points,
      fromAnchor: exportAnchor(best.fromAnchor),
      toAnchor: exportAnchor(best.toAnchor),
      length: best.length,
      bbox: frameFromPoints(best.points),
      capabilities: ['svg-path'],
    },
    diagnostics,
  };
}
