import type { PreparedAssetSnapshot } from './assets.js';
import type { MeasurementProviderIdentity, MeasurementSnapshot } from './measurements.js';
import type { Rational } from './rational.js';
import type { ExpandedStyle, StyleRef } from './style.js';

/**
 * Pure, serializable replay input. It never contains ports, clients or
 * backend handles. Everything that can change the artifact is hashed here.
 */
export interface NodeContext {
  viewport: { width: number; height: number };
  frameRate: Rational;
  styleRef: StyleRef;
  algorithmSetVersion: string;
  seed: number;
  assetSnapshotRef?: string;
  /**
   * The type scale of the host's style profile (`typography.scale`): a
   * multiplier applied to every text role's font size after the style expands
   * and before measurement, so wrapping and layout solve at the scaled
   * metrics. It is the same relayout contract the native templates honor for
   * `Theme.FontScale` — a scale change is re-measured and re-laid out, never
   * applied to an already-solved artifact. Omitted (or 1) leaves the style's
   * roles untouched; child instances inherit it. Finite, in (0, MAX_TYPE_SCALE].
   */
  typeScale?: number;
}

/** Upper bound of `NodeContext.typeScale`; mirrors the host's style-profile validation. */
export const MAX_TYPE_SCALE = 4;

/**
 * The frozen inputs a solver may read. Ports have already been awaited; the
 * solve itself is synchronous and deterministic.
 */
export interface ResolutionContext {
  viewport: { width: number; height: number };
  frameRate: Rational;
  seed: number;
  style: ExpandedStyle;
  assets: PreparedAssetSnapshot;
  measurements: MeasurementSnapshot;
  /** Identity of the provider that produced the measurement snapshot. */
  measurementIdentity: MeasurementProviderIdentity;
  contextHash: string;
  assetSnapshotHash: string;
}
