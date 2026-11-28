import type { SpatialPath, SpatialPoint } from '../../contract/spatial.js';

/** A cubic Bezier in node-local coordinates. */
export interface CubicBezier {
  start: SpatialPoint;
  control1: SpatialPoint;
  control2: SpatialPoint;
  end: SpatialPoint;
}

function assertFinite(point: SpatialPoint, name: string): void {
  if (!Number.isFinite(point.x) || !Number.isFinite(point.y)) {
    throw new TypeError(`sampleCubicBezier requires finite coordinates; ${name} is (${String(point.x)}, ${String(point.y)}).`);
  }
}

/**
 * Samples a cubic Bezier into an ordinary polyline. The compiler samples
 * trusted curves at compile time, so no backend needs a Bezier ABI.
 *
 * `segments` must be a positive integer. Endpoints are copied exactly (no
 * floating-point drift) and the output is a pure function of the input.
 */
export function sampleCubicBezier(curve: CubicBezier, segments: number): SpatialPath {
  if (!Number.isSafeInteger(segments) || segments <= 0) {
    throw new RangeError(`sampleCubicBezier requires a positive integer segment count; received ${String(segments)}.`);
  }
  assertFinite(curve.start, 'start');
  assertFinite(curve.control1, 'control1');
  assertFinite(curve.control2, 'control2');
  assertFinite(curve.end, 'end');

  // A degenerate curve has exactly one mathematical point; do not let
  // Bernstein rounding invent 10.000000000000002 for a point at 10.
  if (curve.start.x === curve.control1.x
    && curve.start.y === curve.control1.y
    && curve.start.x === curve.control2.x
    && curve.start.y === curve.control2.y
    && curve.start.x === curve.end.x
    && curve.start.y === curve.end.y) {
    return {
      points: Array.from({ length: segments + 1 }, () => ({ x: curve.start.x, y: curve.start.y })),
    };
  }

  const points: SpatialPoint[] = [];
  for (let index = 0; index <= segments; index += 1) {
    if (index === 0) {
      points.push({ x: curve.start.x, y: curve.start.y });
      continue;
    }
    if (index === segments) {
      points.push({ x: curve.end.x, y: curve.end.y });
      continue;
    }
    const t = index / segments;
    const inverse = 1 - t;
    const a = inverse * inverse * inverse;
    const b = 3 * inverse * inverse * t;
    const c = 3 * inverse * t * t;
    const d = t * t * t;
    points.push({
      x: a * curve.start.x + b * curve.control1.x + c * curve.control2.x + d * curve.end.x,
      y: a * curve.start.y + b * curve.control1.y + c * curve.control2.y + d * curve.end.y,
    });
  }
  return { points };
}
