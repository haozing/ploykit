import type { SpatialFrame, SpatialPoint } from '../../contract/spatial.js';

function cross(origin: SpatialPoint, a: SpatialPoint, b: SpatialPoint): number {
  return (a.x - origin.x) * (b.y - origin.y) - (a.y - origin.y) * (b.x - origin.x);
}

function onSegment(start: SpatialPoint, point: SpatialPoint, end: SpatialPoint): boolean {
  return Math.min(start.x, end.x) <= point.x
    && point.x <= Math.max(start.x, end.x)
    && Math.min(start.y, end.y) <= point.y
    && point.y <= Math.max(start.y, end.y);
}

export function segmentsIntersect(a: SpatialPoint, b: SpatialPoint, c: SpatialPoint, d: SpatialPoint): boolean {
  const d1 = cross(a, b, c);
  const d2 = cross(a, b, d);
  const d3 = cross(c, d, a);
  const d4 = cross(c, d, b);
  if (((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) && ((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0))) {
    return true;
  }
  if (d1 === 0 && onSegment(a, c, b)) return true;
  if (d2 === 0 && onSegment(a, d, b)) return true;
  if (d3 === 0 && onSegment(c, a, d)) return true;
  if (d4 === 0 && onSegment(c, b, d)) return true;
  return false;
}

export function segmentIntersectsFrame(start: SpatialPoint, end: SpatialPoint, frame: SpatialFrame): boolean {
  const inside = (point: SpatialPoint): boolean => point.x >= frame.x
    && point.x <= frame.x + frame.width
    && point.y >= frame.y
    && point.y <= frame.y + frame.height;
  if (inside(start) || inside(end)) return true;
  const topLeft = { x: frame.x, y: frame.y };
  const topRight = { x: frame.x + frame.width, y: frame.y };
  const bottomLeft = { x: frame.x, y: frame.y + frame.height };
  const bottomRight = { x: frame.x + frame.width, y: frame.y + frame.height };
  return segmentsIntersect(start, end, topLeft, topRight)
    || segmentsIntersect(start, end, topRight, bottomRight)
    || segmentsIntersect(start, end, bottomRight, bottomLeft)
    || segmentsIntersect(start, end, bottomLeft, topLeft);
}

export function pathIntersectsFrame(points: readonly SpatialPoint[], frame: SpatialFrame): boolean {
  for (let index = 1; index < points.length; index += 1) {
    const start = points[index - 1];
    const end = points[index];
    if (!start || !end) continue;
    if (segmentIntersectsFrame(start, end, frame)) return true;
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

/** Shortest distance between two closed line segments; 0 when they intersect. */
export function segmentDistance(a: SpatialPoint, b: SpatialPoint, c: SpatialPoint, d: SpatialPoint): number {
  if (segmentsIntersect(a, b, c, d)) return 0;
  return Math.min(
    pointSegmentDistance(a, c, d),
    pointSegmentDistance(b, c, d),
    pointSegmentDistance(c, a, b),
    pointSegmentDistance(d, a, b),
  );
}

function pathSegments(points: readonly SpatialPoint[]): Array<[SpatialPoint, SpatialPoint]> {
  if (points.length === 1) {
    const only = points[0];
    return only === undefined ? [] : [[only, only]];
  }
  const segments: Array<[SpatialPoint, SpatialPoint]> = [];
  for (let index = 1; index < points.length; index += 1) {
    const start = points[index - 1];
    const end = points[index];
    if (start === undefined || end === undefined) continue;
    segments.push([start, end]);
  }
  return segments;
}

/** Shortest distance between two polylines; 0 when any segment pair touches. */
export function pathDistance(left: readonly SpatialPoint[], right: readonly SpatialPoint[]): number {
  let best = Number.POSITIVE_INFINITY;
  for (const [a, b] of pathSegments(left)) {
    for (const [c, d] of pathSegments(right)) {
      const candidate = segmentDistance(a, b, c, d);
      if (candidate < best) best = candidate;
      if (best === 0) return 0;
    }
  }
  return best;
}
