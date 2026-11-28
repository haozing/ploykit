import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { afterAll, beforeAll, describe, expect, it } from 'vitest';

import { createLocalFileAssets, createLocalSvgAssets } from '../src/index.js';

/**
 * Fixtures are inline base64 so the suite does not depend on external files:
 * - a 13x7 baseline JPEG (SOF0) and a 13x7 progressive JPEG (SOF2),
 * - 13x7 WebP files for the VP8 (lossy), VP8L (lossless) and VP8X (extended)
 *   bitstream variants.
 * They were generated once with Pillow and are decoded/written to a temp dir
 * per run.
 */
const JPEG_BASELINE_BASE64 = [
  '/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAYEBQYFBAYGBQYHBwYIChAKCgkJChQODwwQFxQYGBcUFhYaHSUfGhsjHBYWICwg',
  'IyYnKSopGR8tMC0oMCUoKSj/2wBDAQcHBwoIChMKChMoGhYaKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgo',
  'KCgoKCgoKCgoKCgoKCj/wAARCAAHAA0DASIAAhEBAxEB/8QAHwAAAQUBAQEBAQEAAAAAAAAAAAECAwQFBgcICQoL/8QAtRAA',
  'AgEDAwIEAwUFBAQAAAF9AQIDAAQRBRIhMUEGE1FhByJxFDKBkaEII0KxwRVS0fAkM2JyggkKFhcYGRolJicoKSo0NTY3ODk6',
  'Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqDhIWGh4iJipKTlJWWl5iZmqKjpKWmp6ipqrKztLW2t7i5usLDxMXG',
  'x8jJytLT1NXW19jZ2uHi4+Tl5ufo6erx8vP09fb3+Pn6/8QAHwEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoL/8QAtREA',
  'AgECBAQDBAcFBAQAAQJ3AAECAxEEBSExBhJBUQdhcRMiMoEIFEKRobHBCSMzUvAVYnLRChYkNOEl8RcYGRomJygpKjU2Nzg5',
  'OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6goOEhYaHiImKkpOUlZaXmJmaoqOkpaanqKmqsrO0tba3uLm6wsPE',
  'xcbHyMnK0tPU1dbX2Nna4uPk5ebn6Onq8vP09fb3+Pn6/9oADAMBAAIRAxEAPwDmdC+GUXy/In5iu+074ZReR9xPzFFFcGDx',
  'ta254vDmfY7k+M//2Q==',
].join('');

const JPEG_PROGRESSIVE_BASE64 = [
  '/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAYEBQYFBAYGBQYHBwYIChAKCgkJChQODwwQFxQYGBcUFhYaHSUfGhsjHBYWICwg',
  'IyYnKSopGR8tMC0oMCUoKSj/2wBDAQcHBwoIChMKChMoGhYaKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgo',
  'KCgoKCgoKCgoKCgoKCj/wgARCAAHAA0DASIAAhEBAxEB/8QAFQABAQAAAAAAAAAAAAAAAAAAAAX/xAAUAQEAAAAAAAAAAAAA',
  'AAAAAAAE/9oADAMBAAIQAxAAAAGZfDi//8QAGBAAAwEBAAAAAAAAAAAAAAAAAQMFABH/2gAIAQEAAQUCRMGXMHP/xAAZEQAB',
  'BQAAAAAAAAAAAAAAAAAAAwQFETH/2gAIAQMBAT8Bjn69af/EABYRAQEBAAAAAAAAAAAAAAAAAAMAAv/aAAgBAgEBPwEW3f/E',
  'ABQQAQAAAAAAAAAAAAAAAAAAABD/2gAIAQEABj8CP//EABcQAAMBAAAAAAAAAAAAAAAAAAABIUH/2gAIAQEAAT8hgiMFH//a',
  'AAwDAQACAAMAAAAQC//EABQRAQAAAAAAAAAAAAAAAAAAAAD/2gAIAQMBAT8QT//EABYRAAMAAAAAAAAAAAAAAAAAAAARMf/a',
  'AAgBAgEBPxBKn//EABYQAAMAAAAAAAAAAAAAAAAAAAAB0f/aAAgBAQABPxC9ov6P/9k=',
].join('');

const WEBP_LOSSY_BASE64 = 'UklGRjwAAABXRUJQVlA4IDAAAAAQAgCdASoNAAcAAUAmJaACdLoB+AH4AAPIAP7u/5/+oLfJnnz2//r0QeIN+dkAAAA=';

const WEBP_LOSSLESS_BASE64 = 'UklGRh4AAABXRUJQVlA4TBEAAAAvDIABAAdQvCoUuf+BiOh/AAA=';

const WEBP_EXTENDED_BASE64 = [
  'UklGRogAAABXRUJQVlA4WAoAAAASAAAADAAABgAAQU5JTQYAAAAAAAAAAABBTk1GKgAAAAAAAAAAAAwAAAYAAGQAAAJWUDhM',
  'EQAAAC8MgAEQB1C8KhS5gIGI6H8AAEFOTUYqAAAAAAAAAAAADAAABgAAZAAAAlZQOEwRAAAALwyAARAHUJ4iV6HIgYjofwAA',
].join('');

const PNG_SCREENSHOT = fileURLToPath(
  new URL('./fixtures/settings-sketch.png', import.meta.url),
);

let directory: string;
let baselineJpeg: string;
let progressiveJpeg: string;
let lossyWebp: string;
let losslessWebp: string;
let extendedWebp: string;
let mislabeledPng: string;
let unsupportedGif: string;
let unsupportedWebpVariant: string;
let truncatedPng: string;
let svgFile: string;

function riffWebpChunk(fourcc: string, payload: Buffer): Buffer {
  const header = Buffer.alloc(12);
  header.write('RIFF', 0, 'ascii');
  header.writeUInt32LE(4 + 8 + payload.length, 4);
  header.write('WEBP', 8, 'ascii');
  const chunk = Buffer.alloc(8);
  chunk.write(fourcc, 0, 'ascii');
  chunk.writeUInt32LE(payload.length, 4);
  return Buffer.concat([header, chunk, payload]);
}

beforeAll(async () => {
  directory = await mkdtemp(join(tmpdir(), 'assets-local-files-'));
  baselineJpeg = join(directory, 'baseline.jpg');
  progressiveJpeg = join(directory, 'progressive.jpg');
  lossyWebp = join(directory, 'lossy.webp');
  losslessWebp = join(directory, 'lossless.webp');
  extendedWebp = join(directory, 'extended.webp');
  mislabeledPng = join(directory, 'actually-a-jpeg.png');
  unsupportedGif = join(directory, 'unsupported.gif');
  unsupportedWebpVariant = join(directory, 'unsupported-variant.webp');
  truncatedPng = join(directory, 'truncated.png');
  svgFile = join(directory, 'icon.svg');

  await writeFile(baselineJpeg, Buffer.from(JPEG_BASELINE_BASE64, 'base64'));
  await writeFile(progressiveJpeg, Buffer.from(JPEG_PROGRESSIVE_BASE64, 'base64'));
  await writeFile(lossyWebp, Buffer.from(WEBP_LOSSY_BASE64, 'base64'));
  await writeFile(losslessWebp, Buffer.from(WEBP_LOSSLESS_BASE64, 'base64'));
  await writeFile(extendedWebp, Buffer.from(WEBP_EXTENDED_BASE64, 'base64'));
  await writeFile(mislabeledPng, Buffer.from(JPEG_BASELINE_BASE64, 'base64'));
  await writeFile(unsupportedGif, Buffer.from('GIF89a\x01\x00\x01\x00\x00\x00\x00;', 'binary'));
  await writeFile(unsupportedWebpVariant, riffWebpChunk('ALPH', Buffer.from([0x00, 0x00])));
  await writeFile(truncatedPng, Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0]));
  await writeFile(
    svgFile,
    '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 16"><rect width="32" height="16"/></svg>',
    'utf8',
  );
});

afterAll(async () => {
  await rm(directory, { recursive: true, force: true });
});

describe('local file assets', () => {
  it('reads the real product-demo PNG screenshot with its intrinsic size', async () => {
    const fileBytes = await readFile(PNG_SCREENSHOT);
    const assets = createLocalFileAssets({ files: { 'settings-sketch': PNG_SCREENSHOT } });

    const result = await assets.provider.prepare({ assetIds: ['settings-sketch'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;

    const record = result.value.assets['settings-sketch'];
    expect(record?.status).toBe('ready');
    expect(record?.mimeType).toBe('image/png');
    expect(record?.hash).toMatch(/^sha256:[0-9a-f]{64}$/u);
    expect(record?.intrinsicSize).toEqual({ width: 1440, height: 810 });

    const uri = assets.resolveAsset('settings-sketch');
    expect(uri).toMatch(/^data:image\/png;base64,/u);
    expect(Buffer.from((uri ?? '').split(',')[1] ?? '', 'base64').equals(fileBytes)).toBe(true);
  });

  it('parses baseline (SOF0) and progressive (SOF2) JPEG dimensions', async () => {
    const assets = createLocalFileAssets({
      files: { baseline: baselineJpeg, progressive: progressiveJpeg },
    });
    const result = await assets.provider.prepare({ assetIds: ['baseline', 'progressive'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;

    for (const id of ['baseline', 'progressive'] as const) {
      const record = result.value.assets[id];
      expect(record?.status).toBe('ready');
      expect(record?.mimeType).toBe('image/jpeg');
      expect(record?.intrinsicSize).toEqual({ width: 13, height: 7 });
      expect(assets.resolveAsset(id)).toMatch(/^data:image\/jpeg;base64,/u);
    }
  });

  it('detects the format from bytes even when the extension lies', async () => {
    const assets = createLocalFileAssets({ files: { mislabeled: mislabeledPng } });
    const result = await assets.provider.prepare({ assetIds: ['mislabeled'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.value.assets.mislabeled?.mimeType).toBe('image/jpeg');
    expect(result.value.assets.mislabeled?.status).toBe('ready');
  });

  it('parses VP8, VP8L and VP8X WebP dimensions', async () => {
    const assets = createLocalFileAssets({
      files: { lossy: lossyWebp, lossless: losslessWebp, extended: extendedWebp },
    });
    const result = await assets.provider.prepare({ assetIds: ['lossy', 'lossless', 'extended'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;

    for (const id of ['lossy', 'lossless', 'extended'] as const) {
      const record = result.value.assets[id];
      expect(record?.status).toBe('ready');
      expect(record?.mimeType).toBe('image/webp');
      expect(record?.intrinsicSize).toEqual({ width: 13, height: 7 });
      expect(assets.resolveAsset(id)).toMatch(/^data:image\/webp;base64,/u);
    }
  });

  it('keeps SVG behavior in the generic provider', async () => {
    const assets = createLocalFileAssets({ files: { icon: svgFile } });
    const result = await assets.provider.prepare({ assetIds: ['icon'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.value.assets.icon?.mimeType).toBe('image/svg+xml');
    expect(result.value.assets.icon?.intrinsicSize).toEqual({ width: 32, height: 16 });
    const uri = assets.resolveAsset('icon');
    expect(uri).toMatch(/^data:image\/svg\+xml;base64,/u);
    expect(Buffer.from((uri ?? '').split(',')[1] ?? '', 'base64').toString('utf8')).toContain('<svg');
  });

  it('lets an intrinsic-size override win for every format', async () => {
    const assets = createLocalFileAssets({
      files: { png: PNG_SCREENSHOT, jpeg: baselineJpeg, icon: svgFile },
      intrinsicSize: {
        png: { width: 100, height: 50 },
        jpeg: { width: 5, height: 9 },
        icon: { width: 40, height: 40 },
      },
    });
    const result = await assets.provider.prepare({ assetIds: ['png', 'jpeg', 'icon'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.value.assets.png?.intrinsicSize).toEqual({ width: 100, height: 50 });
    expect(result.value.assets.jpeg?.intrinsicSize).toEqual({ width: 5, height: 9 });
    expect(result.value.assets.icon?.intrinsicSize).toEqual({ width: 40, height: 40 });
    expect(result.value.assets.png?.mimeType).toBe('image/png');
  });

  it('fails unsupported magic bytes with a clear reason', async () => {
    const assets = createLocalFileAssets({ files: { gif: unsupportedGif } });
    const result = await assets.provider.prepare({ assetIds: ['gif'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const record = result.value.assets.gif;
    expect(record?.status).toBe('failed');
    expect(record?.mimeType).toBe('application/octet-stream');
    expect(record?.failureReason).toContain('unsupported asset type');
    expect(assets.resolveAsset('gif')).toBeUndefined();
  });

  it('fails a truncated PNG header instead of guessing dimensions', async () => {
    const assets = createLocalFileAssets({ files: { truncated: truncatedPng } });
    const result = await assets.provider.prepare({ assetIds: ['truncated'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const record = result.value.assets.truncated;
    expect(record?.status).toBe('failed');
    expect(record?.mimeType).toBe('image/png');
    expect(record?.failureReason).toContain('truncated before the IHDR chunk');
    expect(assets.resolveAsset('truncated')).toBeUndefined();
  });

  it('rejects an unsupported WebP variant with a clear reason', async () => {
    const assets = createLocalFileAssets({ files: { variant: unsupportedWebpVariant } });
    const result = await assets.provider.prepare({ assetIds: ['variant'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const record = result.value.assets.variant;
    expect(record?.status).toBe('failed');
    expect(record?.mimeType).toBe('image/webp');
    expect(record?.failureReason).toContain('unsupported WebP variant "ALPH"');
  });

  it('rejects remote URLs and data URIs', async () => {
    const assets = createLocalFileAssets({
      files: {
        remote: 'https://example.com/shot.png',
        inline: 'data:image/png;base64,iVBORw0KGgo=',
      },
    });
    const result = await assets.provider.prepare({ assetIds: ['remote', 'inline'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.value.assets.remote?.status).toBe('failed');
    expect(result.value.assets.remote?.failureReason).toContain('remote URLs and data URIs are not supported');
    expect(result.value.assets.inline?.status).toBe('failed');
    expect(assets.resolveAsset('remote')).toBeUndefined();
  });

  it('keeps createLocalSvgAssets SVG-only without emitting a wrong MIME', async () => {
    const assets = createLocalSvgAssets({ files: { screenshot: PNG_SCREENSHOT } });
    const result = await assets.provider.prepare({ assetIds: ['screenshot'] });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const record = result.value.assets.screenshot;
    expect(record?.status).toBe('failed');
    expect(record?.mimeType).toBe('image/png');
    expect(record?.failureReason).toContain('only accepts image/svg+xml');
    expect(assets.resolveAsset('screenshot')).toBeUndefined();
  });

  it('produces deterministic snapshot hashes for raster assets', async () => {
    const first = createLocalFileAssets({ files: { png: PNG_SCREENSHOT, jpeg: baselineJpeg } });
    const second = createLocalFileAssets({ files: { jpeg: baselineJpeg, png: PNG_SCREENSHOT } });
    const a = await first.provider.prepare({ assetIds: ['jpeg', 'png'] });
    const b = await second.provider.prepare({ assetIds: ['png', 'jpeg'] });
    expect(a.ok && b.ok).toBe(true);
    if (!a.ok || !b.ok) return;
    expect(a.value.hash).toBe(b.value.hash);
    expect(a.value.requestedIds).toEqual(['jpeg', 'png']);
  });
});
