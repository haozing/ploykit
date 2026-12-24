/**
 * Minimal measurement-profile adapter for the MCP agent surface.
 *
 * Why a copy instead of importing `scripts/lib/measurement-profile.mts`:
 *   1. This server runs as plain `node agent-surface/mcp/server.mjs` (no tsx),
 *      so it cannot import a TypeScript module.
 *   2. `semantic-node-compiler` must stay self-contained: a static import of the
 *      sibling `measurement-resvg` package would make the compiler package
 *      depend on a non-declared demo sibling. The dynamic import below is the
 *      only cross-package edge and it degrades loudly instead of crashing the
 *      agent surface.
 *
 * Semantics mirror the script factory:
 *   - `TOVIDEO_MEASUREMENT` selects `resvg-system` (default) or `fake`;
 *   - `resvg-system` measures with resvg ink metrics and OS system fonts
 *     (no `fontFiles`; the repo does not commit fonts, see docs/fonts.md);
 *   - `fake` is the deterministic synthetic provider, kept for comparison.
 *
 * If the resvg provider cannot be loaded (dist missing / platform issue), the
 * server stays usable but logs a loud stderr warning and publishes the fake
 * identity in artifact provenance, so callers can see the downgrade.
 */

import { createFakeMeasurementProvider } from '../../dist/testing.js';

const PROFILE_NAMES = ['resvg-system', 'fake'];

function parseProfile(value, source) {
  const normalized = value.trim().toLowerCase();
  if (normalized === 'resvg-system' || normalized === 'resvg') return 'resvg-system';
  if (normalized === 'fake') return 'fake';
  throw new Error(
    `measurement-profile: unknown profile "${value}" (from ${source}). `
    + `Expected one of: ${PROFILE_NAMES.join(', ')}.`,
  );
}

const configured = process.env.TOVIDEO_MEASUREMENT;
export const MEASUREMENT_PROFILE = configured !== undefined && configured.trim().length > 0
  ? parseProfile(configured, 'TOVIDEO_MEASUREMENT')
  : 'resvg-system';

let createProvider;
let activeProfile = MEASUREMENT_PROFILE;

if (MEASUREMENT_PROFILE === 'resvg-system') {
  try {
    const module = await import('../../../measurement-resvg/dist/index.js');
    createProvider = () => module.createResvgMeasurementProvider();
  } catch (error) {
    activeProfile = 'fake';
    const message = error instanceof Error ? error.message : String(error);
    console.error(
      `[mcp] measurement profile resvg-system is unavailable (${message}); `
      + 'falling back to fake metrics. Build measurement-resvg or set TOVIDEO_MEASUREMENT=fake to silence this.',
    );
    createProvider = () => createFakeMeasurementProvider();
  }
} else {
  createProvider = () => createFakeMeasurementProvider();
}

/** True when the configured profile could not be honored. */
export const MEASUREMENT_PROFILE_FALLBACK = activeProfile !== MEASUREMENT_PROFILE;

/**
 * Provider factory with the same shape as the script factory. One provider per
 * compiler call is fine: resvg caches measured widths process-wide.
 */
export function createCanonicalMeasurementProvider() {
  return createProvider();
}

/** Human-facing label for stderr logs and tool responses. */
export function measurementProfileLabel() {
  if (activeProfile === 'fake') {
    return MEASUREMENT_PROFILE_FALLBACK
      ? 'fake (fallback: resvg-system unavailable; synthetic metrics)'
      : 'fake (synthetic deterministic metrics; non-production)';
  }
  return 'resvg-system (resvg ink metrics; OS system fonts)';
}
