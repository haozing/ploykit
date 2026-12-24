import { readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

import type { VideoArtifact } from 'video-composer';

import { writeHyperFramesProject } from '../src/index.js';
import {
  createFixtureAssetResolver,
  createTestVideoArtifact,
  emptyTempDir,
} from './fixtures.js';

describe('hold declarations (plan Task 8, audit A7)', () => {
  it('declared scene-level hold puts data-hold on the composition root', async () => {
    const video = JSON.parse(JSON.stringify(await createTestVideoArtifact())) as VideoArtifact;
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({
      video,
      outDir,
      assets: createFixtureAssetResolver(),
      holds: [{ sceneId: 'test-scene' }],
    });
    const html = await readFile(join(outDir, 'compositions', 'test-scene.html'), 'utf8');
    expect(html).toContain('data-composition-id="test-scene" data-hold="true"');
  });

  it('declared element hold puts data-hold on that element only', async () => {
    const video = JSON.parse(JSON.stringify(await createTestVideoArtifact())) as VideoArtifact;
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({
      video,
      outDir,
      assets: createFixtureAssetResolver(),
      holds: [{ sceneId: 'test-scene', elementId: 'title' }],
    });
    const html = await readFile(join(outDir, 'compositions', 'test-scene.html'), 'utf8');
    expect(html).toMatch(/<div id="title" data-artifact-kind="text"[^>]*data-hold="true"/u);
    expect(html).not.toContain('data-composition-id="test-scene" data-hold');
  });

  it('without declarations no data-hold appears anywhere', async () => {
    const video = JSON.parse(JSON.stringify(await createTestVideoArtifact())) as VideoArtifact;
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({ video, outDir, assets: createFixtureAssetResolver() });
    const html = await readFile(join(outDir, 'compositions', 'test-scene.html'), 'utf8');
    expect(html).not.toContain('data-hold');
  });

  it('holds are recorded in the violation map for replay', async () => {
    const video = JSON.parse(JSON.stringify(await createTestVideoArtifact())) as VideoArtifact;
    const outDir = await emptyTempDir();
    const holds = [{ sceneId: 'test-scene' as const }];
    await writeHyperFramesProject({ video, outDir, assets: createFixtureAssetResolver(), holds });
    const map = JSON.parse(await readFile(join(outDir, 'violation-map.json'), 'utf8'));
    expect(map.holds).toEqual(holds);
  });
});
