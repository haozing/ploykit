import { readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

import type { VideoArtifact } from 'video-composer';

import { captionsHtml, captionDomId } from '../src/captions-html.js';
import { writeHyperFramesProject } from '../src/index.js';
import {
  createFixtureAssetResolver,
  createTestVideoArtifact,
  emptyTempDir,
} from './fixtures.js';

const CAPTION = {
  id: 'hook',
  text: '字幕标题一行',
  window: { start: 0, end: 30 },
};

describe('caption band (plan Task 6, audit A5)', () => {
  it('default captions keep the historical bottom:6% baseline', () => {
    const html = captionsHtml({
      captions: [CAPTION],
      fps: 30,
      viewport: { width: 540, height: 960 },
    });
    expect(html).toContain('bottom:6%');
    expect(html).not.toContain('bottom:96px');
  });

  it('captionBand moves the caption block to the declared bottom offset', () => {
    const html = captionsHtml({
      captions: [CAPTION],
      fps: 30,
      viewport: { width: 540, height: 960 },
      captionBand: { bottomOffset: 96 },
    });
    expect(html).toContain('bottom:96px');
    expect(html).not.toContain('bottom:6%');
    // 960 − 96 = 864px = exactly the 90% title-safe line.
  });

  it('captions opt out of the caption-zone collision gate (they are its tenants)', () => {
    const html = captionsHtml({
      captions: [CAPTION],
      fps: 30,
      viewport: { width: 540, height: 960 },
      captionBand: { bottomOffset: 96 },
    });
    expect(html).toContain('data-layout-allow-caption-zone="true"');
  });

  it('writeHyperFramesProject passes the band through to the project root', async () => {
    const video = JSON.parse(JSON.stringify(await createTestVideoArtifact())) as VideoArtifact;
    video.captions = [CAPTION];
    const portrait = JSON.parse(JSON.stringify(video)) as VideoArtifact;
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({
      video: portrait,
      outDir,
      assets: createFixtureAssetResolver(),
      captionBand: { bottomOffset: 96 },
    });
    const root = await readFile(join(outDir, 'index.html'), 'utf8');
    expect(root).toContain('bottom:96px');
    expect(root).toContain(captionDomId('hook'));
  });

  it('without a band the project root keeps the baseline', async () => {
    const video = JSON.parse(JSON.stringify(await createTestVideoArtifact())) as VideoArtifact;
    video.captions = [CAPTION];
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({ video, outDir, assets: createFixtureAssetResolver() });
    const root = await readFile(join(outDir, 'index.html'), 'utf8');
    expect(root).toContain('bottom:6%');
    expect(root).not.toContain('bottom:96px');
  });
});
