import type { SpatialFrame, SpatialPoint } from '../../contract/spatial.js';

export function isValidFrame(frame: SpatialFrame): boolean {
  return Number.isFinite(frame.x)
    && Number.isFinite(frame.y)
    && Number.isFinite(frame.width)
    && Number.isFinite(frame.height)
    && frame.width > 0
    && frame.height > 0;
}

export function frameCenter(frame: SpatialFrame): SpatialPoint {
  return { x: frame.x + frame.width / 2, y: frame.y + frame.height / 2 };
}

export function frameRight(frame: SpatialFrame): number {
  return frame.x + frame.width;
}

export function frameBottom(frame: SpatialFrame): number {
  return frame.y + frame.height;
}

export function frameFromPoints(points: readonly SpatialPoint[]): SpatialFrame {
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

export function unionFrames(frames: readonly SpatialFrame[]): SpatialFrame | undefined {
  if (frames.length === 0) return undefined;
  return frameFromPoints(frames.flatMap((frame) => [
    { x: frame.x, y: frame.y },
    { x: frame.x + frame.width, y: frame.y + frame.height },
    { x: frame.x + frame.width, y: frame.y },
    { x: frame.x, y: frame.y + frame.height },
  ]));
}

export function expandFrame(frame: SpatialFrame, padding: number): SpatialFrame {
  return {
    x: frame.x - padding,
    y: frame.y - padding,
    width: frame.width + padding * 2,
    height: frame.height + padding * 2,
  };
}

export function frameIntersects(left: SpatialFrame, right: SpatialFrame): boolean {
  return left.x < right.x + right.width
    && right.x < left.x + left.width
    && left.y < right.y + right.height
    && right.y < left.y + left.height;
}

export function containsPoint(frame: SpatialFrame, point: SpatialPoint): boolean {
  return point.x >= frame.x
    && point.x <= frame.x + frame.width
    && point.y >= frame.y
    && point.y <= frame.y + frame.height;
}

export function frameInside(inner: SpatialFrame, outer: SpatialFrame, epsilon = 1e-9): boolean {
  return inner.x >= outer.x - epsilon
    && inner.y >= outer.y - epsilon
    && inner.x + inner.width <= outer.x + outer.width + epsilon
    && inner.y + inner.height <= outer.y + outer.height + epsilon;
}
