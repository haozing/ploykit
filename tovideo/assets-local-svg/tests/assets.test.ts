import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { afterAll, beforeAll, describe, expect, it } from 'vitest';

import { createLocalSvgAssets, svgIntrinsicSize } from '../src/index.js';

let directory: string;
let globe: string;
let viewBoxOnly: string;

beforeAll(async () => {
  directory = await mkdtemp(join(tmpdir(), 'assets-local-svg-'));
  globe = join(directory, 'globe.svg');
  viewBoxOnly = join(directory, 'viewbox.svg');
  await writeFile(globe, '<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24"><circle cx="12" cy="12" r="10"/></svg>', 'utf8');
  await writeFile(viewBoxOnly, '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 16"><rect width="32" height="16"/></svg>', 'utf8');
});

afterAll(async () => {
  await rm(directory, { recursive: true, force: true });
});

describe('local svg assets', () => {
  it('prepares ready assets with hashes and intrinsic sizes', async () => {
    const assets = createLocalSvgAssets({ files: { globe } });
    const result = await assets.provider.prepare({ assetIds: ['globe'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const record = result.value.assets.globe;
    expect(record?.status).toBe('ready');
    expect(record?.mimeType).toBe('image/svg+xml');
    expect(record?.hash).toMatch(/^sha256:[0-9a-f]{64}$/u);
    expect(record?.intrinsicSize).toEqual({ width: 24, height: 24 });
    expect(result.value.requestedIds).toEqual(['globe']);
  });

  it('parses viewBox-only SVGs', () => {
    expect(svgIntrinsicSize('<svg viewBox="0 0 32 16"></svg>')).toEqual({ width: 32, height: 16 });
    expect(svgIntrinsicSize('<svg width="48px" height="20px"></svg>')).toEqual({ width: 48, height: 20 });
  });

  it('returns failed records for unmapped assets instead of throwing', async () => {
    const assets = createLocalSvgAssets({ files: {} });
    const result = await assets.provider.prepare({ assetIds: ['missing'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.value.assets.missing?.status).toBe('failed');
    expect(result.value.assets.missing?.failureReason).toContain('not mapped');
    expect(assets.resolveAsset('missing')).toBeUndefined();
  });

  it('resolves a data URI for renderers', () => {
    const assets = createLocalSvgAssets({ files: { globe } });
    const uri = assets.resolveAsset('globe');
    expect(uri).toMatch(/^data:image\/svg\+xml;base64,/u);
    expect(Buffer.from((uri ?? '').split(',')[1] ?? '', 'base64').toString('utf8')).toContain('<svg');
  });

  it('produces a deterministic snapshot hash', async () => {
    const first = createLocalSvgAssets({ files: { globe, viewbox: viewBoxOnly } });
    const second = createLocalSvgAssets({ files: { viewbox: viewBoxOnly, globe } });
    const a = await first.provider.prepare({ assetIds: ['viewbox', 'globe'] });
    const b = await second.provider.prepare({ assetIds: ['globe', 'viewbox'] });
    expect(a.ok && b.ok).toBe(true);
    if (!a.ok || !b.ok) return;
    expect(a.value.hash).toBe(b.value.hash);
    expect(a.value.requestedIds).toEqual(['globe', 'viewbox']);
  });
});
