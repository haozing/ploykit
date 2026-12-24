import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { afterEach, describe, expect, it } from 'vitest';

import { createLocalFileAssets } from '../src/index.js';

const directories: string[] = [];
afterEach(async () => {
  await Promise.all(directories.splice(0).map((directory) => rm(directory, { recursive: true, force: true })));
});

async function svg(width: number): Promise<string> {
  const directory = await mkdtemp(join(tmpdir(), 'assets-hardening-'));
  directories.push(directory);
  const file = join(directory, 'icon.svg');
  await writeFile(file, `<svg viewBox="0 0 ${width} ${width}"></svg>`, 'utf8');
  return file;
}

describe('assets-local-svg hardening', () => {
  it('does not collide ids containing comma separators', async () => {
    const a = await svg(10);
    const b = await svg(20);
    const both = await svg(30);
    const assets = createLocalFileAssets({ files: { a, b, 'a,b': both } });
    const first = await assets.provider.prepare({ assetIds: ['a', 'b'] });
    const second = await assets.provider.prepare({ assetIds: ['a,b'] });
    expect(first.ok && second.ok).toBe(true);
    if (!first.ok || !second.ok) return;
    expect(second.value.requestedIds).toEqual(['a,b']);
    expect(second.value.assets['a,b']?.intrinsicSize).toEqual({ width: 30, height: 30 });
  });

  it('re-reads changed files for a new snapshotRef pin', async () => {
    const directory = await mkdtemp(join(tmpdir(), 'assets-stale-'));
    directories.push(directory);
    const file = join(directory, 'icon.svg');
    await writeFile(file, '<svg viewBox="0 0 10 10"></svg>', 'utf8');
    const assets = createLocalFileAssets({ files: { icon: file } });
    const first = await assets.provider.prepare({ assetIds: ['icon'], snapshotRef: 'pin-1' });
    expect(first.ok).toBe(true);
    await writeFile(file, '<svg viewBox="0 0 99 77"></svg>', 'utf8');
    const second = await assets.provider.prepare({ assetIds: ['icon'], snapshotRef: 'pin-2' });
    expect(second.ok).toBe(true);
    if (!first.ok || !second.ok) return;
    expect(second.value.assets.icon?.intrinsicSize).toEqual({ width: 99, height: 77 });
    expect(second.value.assets.icon?.hash).not.toBe(first.value.assets.icon?.hash);
  });

  it('handles a __proto__ asset id without rejecting', async () => {
    const file = await svg(16);
    const files = Object.create(null) as Record<string, string>;
    files.__proto__ = file;
    const assets = createLocalFileAssets({ files });
    const result = await assets.provider.prepare({ assetIds: ['__proto__'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(Object.hasOwn(result.value.assets, '__proto__')).toBe(true);
    expect(result.value.assets['__proto__']?.status).toBe('ready');
  });

  it('rejects invalid intrinsicSize overrides instead of returning ready bad sizes', async () => {
    const file = await svg(16);
    const assets = createLocalFileAssets({ files: { icon: file }, intrinsicSize: { icon: { width: -3, height: 0 } } });
    const result = await assets.provider.prepare({ assetIds: ['icon'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.value.assets.icon?.status).toBe('failed');
  });
});
