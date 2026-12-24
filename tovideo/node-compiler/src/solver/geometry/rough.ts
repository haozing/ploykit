import type { SpatialFrame, SpatialPoint } from '../../contract/spatial.js';
import { createSeededRandom } from './rng.js';

export interface RoughPathOptions {
  seed: number;
  amplitude: number;
  segments: number;
  /** Keeps jittered interior points inside a frame (usually the viewport). */
  bounds?: SpatialFrame;
}

export interface BoilOptions {
  seed: number;
  cadence: number;
  amplitude: number;
  bounds?: SpatialFrame;
}

function clampPoint(point: SpatialPoint, bounds: SpatialFrame | undefined): SpatialPoint {
  if (!bounds) return point;
  return {
    x: Math.min(bounds.x + bounds.width, Math.max(bounds.x, point.x)),
    y: Math.min(bounds.y + bounds.height, Math.max(bounds.y, point.y)),
  };
}

/**
 * Stable per-object seed: `key` makes different elements/relations jitter
 * independently while remaining fully reproducible from the context seed.
 */
export function seedFrom(baseSeed: number, key: string): number {
  let hash = 0x811c9dc5;
  for (let index = 0; index < key.length; index += 1) {
    hash ^= key.charCodeAt(index);
    hash = Math.imul(hash, 0x01000193);
  }
  return ((hash >>> 0) ^ (baseSeed >>> 0)) >>> 0;
}

/**
 * Subdivides each segment and offsets interior points along the normal.
 * Endpoints never move, so anchors keep their exact geometry.
 */
export function roughPolyline(points: readonly SpatialPoint[], options: RoughPathOptions): SpatialPoint[] {
  if (
    points.length < 2
    || !Number.isFinite(options.amplitude) || options.amplitude <= 0
    || !Number.isFinite(options.segments) || options.segments < 1
  ) {
    return points.map((point) => ({ x: point.x, y: point.y }));
  }
  const random = createSeededRandom(options.seed);
  const steps = Math.min(64, Math.max(1, Math.round(options.segments)));
  const output: SpatialPoint[] = [];
  const first = points[0];
  if (!first) return [];
  output.push({ x: first.x, y: first.y });

  for (let index = 1; index < points.length; index += 1) {
    const from = points[index - 1];
    const to = points[index];
    if (!from || !to) continue;
    const dx = to.x - from.x;
    const dy = to.y - from.y;
    const length = Math.hypot(dx, dy);
    if (length === 0) {
      output.push({ x: to.x, y: to.y });
      continue;
    }
    const normal = { x: -dy / length, y: dx / length };
    for (let step = 1; step < steps; step += 1) {
      const progress = step / steps;
      const offset = (random() * 2 - 1) * options.amplitude;
      output.push(clampPoint({
        x: from.x + dx * progress + normal.x * offset,
        y: from.y + dy * progress + normal.y * offset,
      }, options.bounds));
    }
    output.push({ x: to.x, y: to.y });
  }
  return output;
}

/**
 * Per-frame wobble for line boil. Deterministic in (seed, frame, cadence);
 * endpoints stay fixed so anchors remain stable.
 */
export function boilPolyline(
  points: readonly SpatialPoint[],
  frame: number,
  options: BoilOptions,
): SpatialPoint[] {
  if (
    points.length < 3
    || !Number.isFinite(options.amplitude) || options.amplitude <= 0
    || !Number.isFinite(options.cadence) || options.cadence < 1
  ) {
    return points.map((point) => ({ x: point.x, y: point.y }));
  }
  const variant = Math.floor(frame / options.cadence);
  const random = createSeededRandom((options.seed + Math.imul(variant | 0, 0x9e3779b1)) >>> 0);
  return points.map((point, index) => {
    if (index === 0 || index === points.length - 1) return { x: point.x, y: point.y };
    return clampPoint({
      x: point.x + (random() * 2 - 1) * options.amplitude,
      y: point.y + (random() * 2 - 1) * options.amplitude,
    }, options.bounds);
  });
}
