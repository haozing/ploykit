/**
 * Optional loaders for the free-scene tools.
 *
 * Why these are dynamic imports and not dependencies (same reason as
 * ./world.mjs): `semantic-node-compiler` must stay self-contained. Both
 * packages are siblings located by file path from the repository root, exactly
 * like a pack. When one is not built, only the tool that needs it answers with
 * a stable `FREE_SCENE_UNAVAILABLE` code; the server still starts and every
 * other tool works.
 *
 *   - freeze_scene  -> free-scene          (sanitize + compile into a NodePackage)
 *   - inspect_scene -> free-scene-sanitize (sanitize only: the pre-flight check)
 *
 * inspect_scene deliberately does NOT go through free-scene: a pre-flight
 * check needs only the sanitizer, so it works as soon as that package is
 * built, before the freeze entry exists.
 */

import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

const ENTRIES = {
  freeze: ['free-scene', 'dist', 'index.js'],
  sanitize: ['free-scene-sanitize', 'dist', 'index.js'],
};

/** What each entry must export to be usable. */
const REQUIRED_EXPORTS = { freeze: 'freezeScene', sanitize: 'sanitizeSvg' };

export const FREE_SCENE_UNAVAILABLE = 'FREE_SCENE_UNAVAILABLE';

function messageOf(error) {
  return error instanceof Error ? error.message : String(error);
}

async function importEntry(rootDir, kind) {
  const segments = ENTRIES[kind];
  const entryPath = resolve(rootDir, ...segments);
  const packageName = segments[0];
  let module;
  try {
    module = await import(pathToFileURL(entryPath).href);
  } catch (error) {
    throw new Error(
      `Cannot import ${packageName} (${entryPath}): ${messageOf(error)}. `
      + `Build it with: cd ${packageName} && npm install && npm run build`,
    );
  }
  const required = REQUIRED_EXPORTS[kind];
  if (typeof module[required] !== 'function') {
    throw new Error(`${packageName} does not export ${required}().`);
  }
  return module;
}

/**
 * Caches a successful import for the life of the process, so a built entry is
 * probed once. A failed probe is NOT cached: a package built after start-up
 * becomes available on the next tool call.
 */
export function createFreeSceneLoader(rootDir) {
  const settled = { freeze: null, sanitize: null };
  const once = (kind) => {
    if (settled[kind] === null) {
      const probe = importEntry(rootDir, kind).then(
        (module) => ({ ok: true, module }),
        (error) => {
          if (settled[kind] === probe) settled[kind] = null;
          return { ok: false, error: { code: FREE_SCENE_UNAVAILABLE, message: messageOf(error) } };
        },
      );
      settled[kind] = probe;
    }
    return settled[kind];
  };
  return { freeze: () => once('freeze'), sanitize: () => once('sanitize') };
}
