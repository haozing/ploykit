import type { SpatialPath, SpatialPoint } from '../../contract/spatial.js';
import { distance } from './points.js';

export function pathLength(points: readonly SpatialPoint[]): number {
  let length = 0;
  for (let index = 1; index < points.length; index += 1) {
    const previous = points[index - 1];
    const current = points[index];
    if (!previous || !current) continue;
    length += distance(previous, current);
  }
  return length;
}

/** Drops consecutive duplicate points while preserving endpoints. */
export function compactPath(points: readonly SpatialPoint[]): SpatialPoint[] {
  const compacted: SpatialPoint[] = [];
  for (const point of points) {
    const last = compacted[compacted.length - 1];
    if (last && last.x === point.x && last.y === point.y) continue;
    compacted.push({ x: point.x, y: point.y });
  }
  return compacted;
}

export function toPath(points: readonly SpatialPoint[]): SpatialPath {
  return { points: points.map((point) => ({ x: point.x, y: point.y })) };
}
