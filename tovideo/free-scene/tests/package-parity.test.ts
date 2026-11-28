import { describe, expect, it } from 'vitest';

import { freezeScene } from '../src/index.js';
import type { FreezeSceneInput, FrozenScene } from '../src/index.js';

/**
 * `freezeScene` packages through `buildNodePackageTexts` from `arrangement`,
 * because the reference `buildNodePackage` lives in
 * `node-compiler/scripts/lib/node-package.ts`: outside the compiler package's
 * `exports`, importing `../../src/*.js` paths that only a TypeScript loader
 * resolves. A compiled `dist/index.js` loaded by plain Node cannot import it
 * (ERR_MODULE_NOT_FOUND), and the stale `dist/export/node-package.js` is
 * older than the reference and does not write `background` at all.
 *
 * The arrangement copy is pinned to the reference byte for byte by its own
 * parity test. This file pins this package's *actual output* to the reference
 * the same way, so the detour cannot hide a difference.
 */

interface ReferencePackage {
  manifest: unknown;
  manifestText: string;
  bundleText: string;
  bundleHash: string;
  bundleBytesSha256: string;
}

interface ReferenceBuilder {
  buildNodePackage(input: { bundle: unknown; workspace?: string; background?: string }): ReferencePackage;
}

const REFERENCE_URL = new URL('../../node-compiler/scripts/lib/node-package.ts', import.meta.url).href;

async function referenceBuilder(): Promise<ReferenceBuilder> {
  const module = (await import(REFERENCE_URL)) as unknown as ReferenceBuilder;
  if (typeof module.buildNodePackage !== 'function') throw new Error('reference buildNodePackage is missing');
  return module;
}

const SVG = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540">'
  + '<rect width="1280" height="540" fill="#123456"/>'
  + '<text x="40" y="60">Hello</text>'
  + '</svg>';

async function freeze(overrides: Partial<FreezeSceneInput> = {}): Promise<FrozenScene> {
  const result = await freezeScene({ svg: SVG, name: 'parity-scene', viewport: { width: 1280, height: 540 }, ...overrides });
  if (!result.ok) throw new Error(JSON.stringify(result.errors));
  return result.scene;
}

describe('the package is the reference buildNodePackage output', () => {
  it.each([
    { label: 'still scene', overrides: {} },
    { label: 'push-in', overrides: { motion: 'push-in' as const } },
    { label: 'fade-in', overrides: { motion: 'fade-in' as const } },
    // 60/1: an explicit rate the host renders at (see freeze.test.ts for why
    // 24000/1001 is no longer a legal input).
    { label: 'other frame rate and count', overrides: { frameRate: { numerator: 60, denominator: 1 }, frameCount: 45 } },
    { label: 'other workspace', overrides: { workspace: 'parity-ws' } },
  ])('$label: manifest and bundle texts are byte-identical', async ({ overrides }) => {
    const reference = await referenceBuilder();
    const scene = await freeze(overrides);
    // The bundle this package serialized is exactly the bundle that was
    // compiled; parsing it back gives the reference the same input it would
    // have had inside `freezeScene`. The background declaration is read back
    // from the package rather than restated here: what it must BE is the
    // subject of the test below.
    const expected = reference.buildNodePackage({
      bundle: JSON.parse(scene.package.bundleText),
      workspace: overrides.workspace ?? 'ws-demo',
      background: (scene.package.manifest as { background: string }).background,
    });
    expect(scene.package.manifestText).toBe(expected.manifestText);
    expect(scene.package.bundleText).toBe(expected.bundleText);
    expect(scene.package.bundleHash).toBe(expected.bundleHash);
    expect(scene.package.bundleBytesSha256).toBe(expected.bundleBytesSha256);
    expect(scene.package.manifest).toEqual(expected.manifest);
  });

  // Why "transparent": a frozen scene is a drawing, and whether it owns the
  // whole page only its author knows. With "page" the host painted an opaque
  // sheet (the default style's white) UNDER the scene. A drawing with a
  // backdrop of its own hid it; one without came out on white and covered
  // whatever it had been placed over — silently. With "transparent" the
  // scene paints what its author drew and nothing else.
  it('declares that nobody paints a page background behind the scene', async () => {
    const scene = await freeze();
    expect(scene.package.manifest).toMatchObject({ background: 'transparent', nodeId: 'parity-scene' });
    const reference = await referenceBuilder();
    expect(reference.buildNodePackage({ bundle: JSON.parse(scene.package.bundleText), workspace: 'ws-demo', background: 'transparent' }).manifest)
      .toEqual(scene.package.manifest);
  });
});
