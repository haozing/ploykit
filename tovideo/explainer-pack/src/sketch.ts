import type { ChildIntent } from 'semantic-node-compiler';

/** Rough-path primitives shared by the hand-drawn pilot components. */
export type SketchPoint = { x: number; y: number };
export type SketchPaint = 'text' | 'stroke' | 'accent' | 'surface' | 'background' | 'muted';
export type SketchStrokeWidth = 'hairline' | 'regular' | 'bold';

export function rectPoints(x: number, y: number, width: number, height: number): SketchPoint[] {
  return [
    { x, y },
    { x: x + width, y },
    { x: x + width, y: y + height },
    { x, y: y + height },
  ];
}

export function circlePoints(cx: number, cy: number, radius: number, segments = 96): SketchPoint[] {
  return Array.from({ length: segments }, (_, index) => {
    const angle = (index / segments) * Math.PI * 2;
    return { x: cx + Math.cos(angle) * radius, y: cy + Math.sin(angle) * radius };
  });
}

export function path(
  id: string,
  points: SketchPoint[],
  options: { fill?: SketchPaint; stroke?: SketchPaint; strokeWidth?: SketchStrokeWidth; closed?: boolean } = {},
): ChildIntent {
  return {
    id,
    type: 'path',
    points,
    closed: options.closed ?? false,
    ...(options.fill !== undefined ? { fill: options.fill } : {}),
    ...(options.stroke !== undefined ? { stroke: options.stroke } : {}),
    ...(options.strokeWidth !== undefined ? { strokeWidth: options.strokeWidth } : {}),
  } as ChildIntent;
}
