#!/usr/bin/env node
/**
 * Declared check policy per reference project (plan Task 3, audit A2).
 *
 * "Declare first, then re-solve": every project states which platform safe
 * zones it targets and whether warning-gates apply, so the check invocation is
 * a decision on record instead of an accidental default. HyperFrames defaults
 * `--safe-zone` to ALL social zones (tiktok/reels/shorts) and applies them
 * only to 9:16 canvases (`safeZonesFor`); `off` disables them; `standard` is
 * the 10%-inset title-safe box for any canvas.
 *
 * Policy decisions on record (2026-11-21):
 * - Landscape reference projects: `off` — social zones cannot apply to 16:9,
 *   and title-safe is not a target of the current landscape compositions.
 * - Portrait reference projects: `standard` — title-safe first, per the plan's
 *   risk note; platform-specific bands (TikTok bottom ≈ 65%) are a product
 *   decision and are NOT declared here.
 * - `strict` marks the intended end state (0 unexplained warnings, Task 9);
 *   `strictGate` in checkArgs turns it into an actual `--strict` flag. The
 *   gate stays OFF until Tasks 5–8 remove the declared-policy violations.
 *
 * Pure Node ESM, no third-party imports.
 */

export const CHECK_POLICY_VERSION = 'check-policy@1';

export const PROJECT_POLICIES = {
  'agent-intro': {
    safeZone: 'off',
    strict: false,
    reason: '16:9 landscape; social safe zones cannot apply (safeZonesFor filters non-9:16 canvases).',
  },
  'mcp-intro': {
    safeZone: 'off',
    strict: false,
    reason: '16:9 landscape; social safe zones cannot apply.',
  },
  'product-settings-tour': {
    safeZone: 'off',
    strict: false,
    reason: '16:9 landscape; social safe zones cannot apply.',
  },
  'agent-intro-vertical': {
    safeZone: 'standard',
    strict: true,
    captionZone: 'x0=0;y0=0.84;x1=1;y1=1;severity=warning',
    reason: '9:16 portrait; title-safe (10%-90%) first per plan risk note; platform bands are a later product decision. Caption band = bottom 16% reserve, captions end on the 10% line (plan Task 6).',
  },
  'mcp-intro-vertical': {
    safeZone: 'standard',
    strict: true,
    captionZone: 'x0=0;y0=0.84;x1=1;y1=1;severity=warning',
    reason: '9:16 portrait; title-safe (10%-90%) first per plan risk note; platform bands are a later product decision. Caption band = bottom 16% reserve, captions end on the 10% line (plan Task 6).',
  },
};

/** Every rendered reference project must have a policy on record. */
export function policyFor(projectId) {
  const policy = PROJECT_POLICIES[projectId];
  if (policy === undefined) {
    throw new Error(`${CHECK_POLICY_VERSION}: no declared check policy for project "${projectId}". Add it to PROJECT_POLICIES.`);
  }
  return { ...policy };
}

/**
 * The check CLI arguments for a declared policy. `strictGate` turns the
 * declared `strict` intent into an actual `--strict` flag ("also fail on
 * warnings"); keep it off while declared-policy violations are still being
 * resolved by Tasks 5–8.
 */
export function checkArgs(policy, { strictGate = false } = {}) {
  const args = ['check', '--safe-zone', policy.safeZone];
  if (typeof policy.captionZone === 'string' && policy.captionZone.length > 0) {
    args.push('--caption-zone', policy.captionZone);
  }
  if (policy.strict && strictGate === true) args.push('--strict');
  return args;
}
