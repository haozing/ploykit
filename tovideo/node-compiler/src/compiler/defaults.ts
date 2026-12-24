import type { CompilerDefaults } from './types.js';

/**
 * Default algorithms live in the solver layer so the public Algorithm SDK
 * barrel can re-export them without importing the compiler composition root.
 */
export { createDefaultAlgorithmRegistrySet } from '../solver/default-algorithms.js';

export const DEFAULT_COMPILER_DEFAULTS: CompilerDefaults = Object.freeze({
  definition: 'freeform',
  motionMood: 'normal',
  strictTotality: false,
});

/**
 * Degraded warnings whose output may be non-compliant. Under
 * `defaults.strictTotality` these become errors and no artifact is produced.
 * Semantic compromises (`SIZE_CLAMPED`, `PLACEMENT_DEGRADED`, `RELATION_LABEL_*`,
 * `MOTION_COMPRESSED`, …) are deliberate nearest-solution answers and stay
 * warnings in every mode. Single source: `node.ts` maps these codes at
 * finalize time when strict mode is on.
 *
 * Text overflow grading: `TEXT_TRUNCATED` is already an error and is listed so
 * strict mode keeps blocking it even if a future path downgrades it;
 * `TEXT_OVERFLOW_RECORDED` is a ledger entry for harmless spill (single glyph
 * wider than its frame, or height overflow that only trims line leading) and
 * deliberately stays a warning in every mode.
 */
export const STRICT_TOTALITY_BLOCKERS: readonly string[] = Object.freeze([
  'TEXT_TRUNCATED',
  'LAYOUT_MEASUREMENT_UNCONVERGED',
  'LAYOUT_CHILD_OUTSIDE_CONTAINER',
  'MOTION_ENVELOPE_CLIPPED',
] as const);
