import type { ExpandedStyle } from '../../contract/style.js';
import { lookupRadius, lookupSpacing, lookupStroke } from '../../contract/style.js';
import type {
  RadiusToken,
  SpacingScale,
  StrokeToken,
} from '../../contract/vocabulary.js';

/**
 * Solver-facing token resolution. Numeric values always win; a string token is
 * only resolved from the matching style table. A missing table yields
 * `undefined` (and, on the compile path, is already rejected by the
 * `STYLE_TOKEN_UNAVAILABLE` preflight before this point).
 */
export function resolveSpacing(value: number | SpacingScale, style: ExpandedStyle): number | undefined {
  return lookupSpacing(value, style);
}

export function resolveRadius(value: number | RadiusToken, style: ExpandedStyle): number | undefined {
  return lookupRadius(value, style);
}

export function resolveStroke(value: number | StrokeToken, style: ExpandedStyle): number | undefined {
  return lookupStroke(value, style);
}
