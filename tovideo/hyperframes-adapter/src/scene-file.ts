import { createHash } from 'node:crypto';

const SAFE_SCENE_ID = /^[A-Za-z0-9._-]+$/u;
const WINDOWS_RESERVED = /^(?:con|prn|aux|nul|com[1-9]|lpt[1-9])$/iu;

function safeBase(id: string): string {
  const cleaned = id.replace(/[^A-Za-z0-9._-]/gu, '_').slice(0, 64);
  return cleaned.length > 0 ? cleaned : 'scene';
}

/**
 * Single source of truth for the scene id -> composition file mapping shared
 * by the project writer, the root composition's `data-composition-src`, the
 * manifest and the violation map.
 *
 * Safe ids keep their literal name (`test-scene.html`). Any other id lives in
 * the `~` namespace (unreachable by a safe id) with a deterministic hash
 * suffix, so distinct ids never map to the same file. The result contains only
 * filesystem-safe characters: HyperFrames resolves `data-composition-src` with
 * `decodeURIComponent`, so percent-encoding would name a different file on
 * disk than the one the root composition references.
 */
export function sceneCompositionFile(sceneId: string): string {
  if (
    SAFE_SCENE_ID.test(sceneId)
    && sceneId !== '.'
    && sceneId !== '..'
    && !WINDOWS_RESERVED.test(sceneId)
  ) {
    return `${sceneId}.html`;
  }
  const digest = createHash('sha256').update(sceneId, 'utf8').digest('hex').slice(0, 16);
  return `~${safeBase(sceneId)}-${digest}.html`;
}

/** Project-relative path of a scene composition file. */
export function sceneCompositionPath(sceneId: string): string {
  return `compositions/${sceneCompositionFile(sceneId)}`;
}
