import type { AnchorName } from './vocabulary.js';

export type { AnchorName } from './vocabulary.js';

export interface SpatialPoint {
  x: number;
  y: number;
}

/** Axis-aligned rectangle in node-local coordinates. */
export interface SpatialFrame {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface SpatialPath {
  points: SpatialPoint[];
  /** Explicit closure flag; never inferred from the point count. */
  closed?: boolean;
}

/**
 * Translation + independent scale in node-local coordinates:
 * mapped = point * scale + translate. Rotation is intentionally out of v1
 * because scaled text/stroke width must be re-solved, not visually stretched.
 */
export interface SpatialMap2D {
  translate: SpatialPoint;
  scale: SpatialPoint;
}

/** `auto` is a selection instruction, not a resolved anchor name. */
export type ResolvedAnchorName = Exclude<AnchorName, 'auto'>;

export type Anchors = Record<ResolvedAnchorName, SpatialPoint>;
