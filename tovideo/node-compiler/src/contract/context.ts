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
}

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
