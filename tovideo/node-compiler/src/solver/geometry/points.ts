import type { SpatialPoint } from '../../contract/spatial.js';

export function distance(left: SpatialPoint, right: SpatialPoint): number {
  return Math.hypot(right.x - left.x, right.y - left.y);
}

export function add(left: SpatialPoint, right: SpatialPoint): SpatialPoint {
  return { x: left.x + right.x, y: left.y + right.y };
}

export function subtract(left: SpatialPoint, right: SpatialPoint): SpatialPoint {
  return { x: left.x - right.x, y: left.y - right.y };
}

export function dot(left: SpatialPoint, right: SpatialPoint): number {
  return left.x * right.x + left.y * right.y;
}

export function normalize(point: SpatialPoint): SpatialPoint {
  const length = Math.hypot(point.x, point.y);
  if (length === 0) return { x: 0, y: 0 };
  return { x: point.x / length, y: point.y / length };
}

export function roundPoint(point: SpatialPoint, digits = 3): SpatialPoint {
  const factor = 10 ** digits;
  return { x: Math.round(point.x * factor) / factor, y: Math.round(point.y * factor) / factor };
}
