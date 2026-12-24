/**
 * Mode A authoring observation.
 *
 * Public surface: `reviewIntent`. Helper exports exist for tests and for
 * consumers that want the frame plan or coarse checks without images. Core is
 * consumed only through the package's published entry points.
 */

export { reviewIntent } from './review.js';
export { selectKeyframes, selectMotionStripFrames, evenFrames } from './plan.js';
export type { ObservationSource } from './plan.js';
export { runCoarseChecks, aggregateStatus } from './checks.js';
export { resolveContext, DEFAULT_CONTEXT } from './context.js';
export { contrastRatio, minimumContrast, parseColor, relativeLuminance } from './color.js';
export type { Rgb } from './color.js';
export type {
  ArtifactSummary,
  MeasurementMode,
  ReviewCheck,
  ReviewCheckId,
  ReviewDiagnostic,
  ReviewedFrame,
  ReviewImages,
  ReviewInput,
  ReviewResult,
  ReviewStatus,
  SafeZone,
} from './types.js';
