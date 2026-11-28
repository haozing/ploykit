import { readFile, stat } from 'node:fs/promises';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

import type { VideoArtifact } from 'video-composer';

import { audioAssetsHtml, audioTimelineLines, captionsHtml, writeHyperFramesProject } from '../src/index.js';
import {
  createFixtureAssetResolver,
  createMediaVideoArtifact,
  createTestVideoArtifact,
  emptyTempDir,
} from './fixtures.js';

describe('media and captions', () => {
  it('publishes video/image elements with local asset paths and media attributes', async () => {
    const video = await createMediaVideoArtifact();
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({ video, outDir, assets: createFixtureAssetResolver() });
    const scene = await readFile(join(outDir, 'compositions', 'media-scene.html'), 'utf8');
    expect(scene).toContain('<img id="shot-media" src="assets/shot.png"');
    expect(scene).toContain('<video id="clip-media" class="clip" src="assets/clip.mp4"');
    expect(scene).toContain('data-media-start="0"');
    expect(scene).toContain('object-fit:contain');
    await expect(stat(join(outDir, 'assets', 'shot.png'))).resolves.toBeTruthy();
    await expect(stat(join(outDir, 'assets', 'clip.mp4'))).resolves.toBeTruthy();
  });

  it('publishes audio clips with volume envelopes and media start offsets', async () => {
    const video = await createMediaVideoArtifact();
    const assets = { 'bed.wav': 'assets/bed.wav' };
    const html = audioAssetsHtml(video, assets, 30);
    expect(html).toContain('src="assets/bed.wav"');
    expect(html).toContain('data-media-start="0"');
    expect(html).toContain('data-volume="1"');
    const lines = audioTimelineLines(video.audio, 30);
    expect(lines.join('\n')).toContain('volume:0.2');
    expect(lines.join('\n')).toContain('#audio-bed');
  });

  it('publishes captions from CaptionCue windows and escapes text', async () => {
    const video = JSON.parse(JSON.stringify(await createTestVideoArtifact())) as VideoArtifact;
    video.captions = [{
      id: 'hook',
      text: '字幕 <测试>',
      window: { start: 0, end: 30 },
    }];
    const html = captionsHtml({ captions: video.captions, fps: 30, viewport: video.viewport });
    expect(html).toContain('data-start="0"');
    expect(html).toContain('data-duration="1"');
    expect(html).toContain('&lt;测试&gt;');
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({ video, outDir, assets: createFixtureAssetResolver() });
    const root = await readFile(join(outDir, 'index.html'), 'utf8');
    expect(root).toContain('data-caption-id="hook"');
    expect(root).toContain('字幕 &lt;测试&gt;');
    expect(root).toContain('class="clip caption"');
  });
});
