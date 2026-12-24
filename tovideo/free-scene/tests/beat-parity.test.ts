import { createHash } from 'node:crypto';

import { describe, expect, it } from 'vitest';

import { freezeScene } from '../src/index.js';
import type { FreezeSceneInput } from '../src/index.js';

/**
 * The beat-locked loops are opt-in, so a request that does not use one must
 * freeze to EXACTLY the bytes it froze to before loops existed.
 *
 * The hashes below were read off the package BEFORE the loops were added, from
 * the same drawing and the same request, and were confirmed twice: once from
 * the source and once from the compiled `dist/` of that earlier version, which
 * agreed byte for byte. They pin `bundleText` itself (its sha256) as well as
 * the semantic `bundleHash`, so a change anywhere in the package text —
 * including `provenance`, which is where the Algorithm Set version is
 * recorded — fails here rather than passing unnoticed.
 */

const SVG = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540">'
  + '<rect width="1280" height="540" fill="#123456"/>'
  + '<circle cx="200" cy="270" r="80" fill="#ffaa00"/>'
  + '</svg>';

/** The nodeId the hashes were captured with; it is inside the bundle, so it must match. */
const NAME = 'baseline-scene';

const BEFORE = {
  none: '022cea9aa2dccbd2dbf39ef58dad740da58070e053155a5ffe5ba7a0c39b59e1',
  'push-in': '8a23be4679d215b60c92a25f964f20d9578d6435befb483c5f665c61f3eda267',
  'fade-in': '7ce57a3d4ec0ed95183ebaee2e537bd74ab779a3974701900d71c68ae117509c',
} as const;

const sha256 = (text: string): string => createHash('sha256').update(text, 'utf8').digest('hex');

async function bundleOf(overrides: Partial<FreezeSceneInput> = {}): Promise<{ text: string; hash: string; bytes: string }> {
  const result = await freezeScene({ svg: SVG, name: NAME, viewport: { width: 1280, height: 540 }, ...overrides });
  if (!result.ok) throw new Error(JSON.stringify(result.errors));
  return { text: result.scene.package.bundleText, hash: result.scene.package.bundleHash, bytes: result.scene.package.bundleBytesSha256 };
}

describe('a request without a loop freezes to the bytes it froze to before loops existed', () => {
  it.each([
    ['no motion (the default)', {}, BEFORE.none],
    ['motion "none"', { motion: 'none' }, BEFORE.none],
    ['motion "push-in"', { motion: 'push-in' }, BEFORE['push-in']],
    ['motion "fade-in"', { motion: 'fade-in' }, BEFORE['fade-in']],
  ] as const)('%s', async (_label, overrides, bundleHash) => {
    const bundle = await bundleOf(overrides);
    expect(bundle.hash).toBe(bundleHash);
    // The bytes themselves, not only the semantic hash the package reports.
    expect(sha256(bundle.text)).toBe(bundle.bytes);
  });
});

describe('the pinned hashes are the ones the package reports', () => {
  it('the bundle text really is what bundleBytesSha256 hashes', async () => {
    // Guards the pin above against a reporting change: if `bundleBytesSha256`
    // stopped being sha256(bundleText), the parity test would still pass while
    // comparing the wrong thing.
    const bundle = await bundleOf({ motion: 'push-in' });
    expect(sha256(bundle.text)).toBe('f84eaed03ab1cdc45112cb51a2a36c3397a27ba145b4afeaafbafac6aca04026');
  });

  it('none is byte-identical with and without the motion named', async () => {
    // The default IS "none", so the two spellings are one package.
    expect((await bundleOf()).text).toBe((await bundleOf({ motion: 'none' })).text);
  });
});
