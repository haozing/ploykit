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

/** Intersection of two frames, or undefined when they do not overlap. */
export function intersectFrame(frame: SpatialFrame, bounds: SpatialFrame): SpatialFrame | undefined {
  const x = Math.max(frame.x, bounds.x);
  const y = Math.max(frame.y, bounds.y);
  const x2 = Math.min(frame.x + frame.width, bounds.x + bounds.width);
  const y2 = Math.min(frame.y + frame.height, bounds.y + bounds.height);
  const width = x2 - x;
  const height = y2 - y;
  if (!(width > 0 && height > 0)) return undefined;
  return { x, y, width, height };
}

/**
 * Fits a frame inside `bounds` by shrinking it when it is larger than the
 * bounds and translating it otherwise. The result is always a positive frame
 * fully inside the bounds (assuming positive bounds).
 */
export function clampFrameToBounds(frame: SpatialFrame, bounds: SpatialFrame): SpatialFrame {
  const width = Math.max(1, Math.min(frame.width, bounds.width));
  const height = Math.max(1, Math.min(frame.height, bounds.height));
  const maxX = bounds.x + Math.max(0, bounds.width - width);
  const maxY = bounds.y + Math.max(0, bounds.height - height);
  return {
    x: Math.min(Math.max(frame.x, bounds.x), maxX),
    y: Math.min(Math.max(frame.y, bounds.y), maxY),
    width,
    height,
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
