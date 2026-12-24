import type { SpatialPoint } from './spatial.js';
import type { CrossingPolicy, MarkerMode, StrokePattern } from './vocabulary.js';

/** Intent-level render policy: omitted fields take the documented defaults. */
export interface RelationRenderPolicy {
  strokePattern?: StrokePattern;
  markerEnd?: MarkerMode;
  crossing?: CrossingPolicy;
}

/** Normalized render policy: every field is explicit in Spec/Scene/Artifact. */
export interface RelationRenderSpec {
  strokePattern: StrokePattern;
  markerEnd: MarkerMode;
  crossing: CrossingPolicy;
}

/** Same dash pattern every backend uses for `strokePattern: 'dashed'`. */
export const RELATION_DASH_PATTERN = '6 4';

/**
 * Arrow head geometry in node coordinates. The tip is exactly the final path
 * point; the base is derived from the final tangent, so a backend can never
 * invent a different direction. Deterministic and independent of the backend.
 */
export function relationArrowPolygon(
  points: readonly SpatialPoint[],
  strokeWidth: number,
): [SpatialPoint, SpatialPoint, SpatialPoint] | undefined {
  const tip = points[points.length - 1];
  if (tip === undefined) return undefined;
  let previous: SpatialPoint | undefined;
  for (let index = points.length - 2; index >= 0; index -= 1) {
    const candidate = points[index];
    if (candidate === undefined) continue;
    if (Math.hypot(tip.x - candidate.x, tip.y - candidate.y) > 1e-9) {
      previous = candidate;
      break;
    }
  }
  if (previous === undefined) return undefined;
  const dx = tip.x - previous.x;
  const dy = tip.y - previous.y;
  const length = Math.hypot(dx, dy);
  if (!(length > 0) || !Number.isFinite(length)) return undefined;
  const direction = { x: dx / length, y: dy / length };
  const width = Number.isFinite(strokeWidth) && strokeWidth > 0 ? strokeWidth : 1;
  const arrowLength = Math.max(6, width * 5);
  const halfWidth = Math.max(3, width * 2.5);
  const normal = { x: -direction.y, y: direction.x };
  const base = { x: tip.x - direction.x * arrowLength, y: tip.y - direction.y * arrowLength };
  return [
    { x: tip.x, y: tip.y },
    { x: base.x + normal.x * halfWidth, y: base.y + normal.y * halfWidth },
    { x: base.x - normal.x * halfWidth, y: base.y - normal.y * halfWidth },
  ];
}

/**
 * Dash-offset reveal for a partially drawn relation. Solid relations use the
 * partial polyline itself; dashed relations keep their dash pattern and apply
 * this offset to a separate mask stroke.
 */
export function relationRevealOffset(length: number, progress: number): number {
  const clamped = Math.min(1, Math.max(0, progress));
  return length * (1 - clamped);
}
