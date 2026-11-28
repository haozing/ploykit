import { readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

import type { VideoArtifact } from 'video-composer';

import { writeHyperFramesProject } from '../src/index.js';
import { captionDomId } from '../src/captions-html.js';
import { sceneElementIds, violationMapEntries } from '../src/scene-html.js';
import {
  createFixtureAssetResolver,
  createTestVideoArtifact,
  emptyTempDir,
} from './fixtures.js';

describe('violation map (plan Task 2)', () => {
  it('maps every element/relation DOM id to its semantic reference', async () => {
    const video = await createTestVideoArtifact();
    const scene = video.scenes[0];
    if (scene === undefined) throw new Error('fixture has no scenes');
    const entries = violationMapEntries(scene.bundle, scene.id);
    expect(entries.map((entry) => entry.domId).sort()).toEqual(['card', 'card-b', 'rel-flow', 'title']);
    expect(entries.find((entry) => entry.domId === 'card')).toEqual({
      domId: 'card', kind: 'element', ref: 'card', sceneId: 'test-scene',
    });
    expect(entries.find((entry) => entry.domId === 'rel-flow')).toEqual({
      domId: 'rel-flow', kind: 'relation', ref: 'flow', sceneId: 'test-scene',
    });
  });

  it('covers exactly the ids sceneElementIds publishes (single id source)', async () => {
    const video = await createTestVideoArtifact();
    const scene = video.scenes[0];
    if (scene === undefined) throw new Error('fixture has no scenes');
    const entries = violationMapEntries(scene.bundle, scene.id);
    expect(entries.map((entry) => entry.domId).sort()).toEqual(sceneElementIds(scene.bundle).sort());
  });

  it('writes violation-map.json with scene roots and captions', async () => {
    const video = JSON.parse(JSON.stringify(await createTestVideoArtifact())) as VideoArtifact;
    video.captions = [{ id: 'hook', text: '字幕', window: { start: 0, end: 30 } }];
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({ video, outDir, assets: createFixtureAssetResolver() });
    const map = JSON.parse(await readFile(join(outDir, 'violation-map.json'), 'utf8'));
    expect(map.formatVersion).toBe('hyperframes-violation-map@1');
    expect(map.scenes['test-scene']).toEqual({ composition: 'compositions/test-scene.html', domId: 'test-scene' });
    expect(map.entries.title).toEqual({ kind: 'element', ref: 'title', sceneId: 'test-scene' });
    expect(map.entries['rel-flow']).toEqual({ kind: 'relation', ref: 'flow', sceneId: 'test-scene' });
    expect(map.entries[captionDomId('hook')]).toEqual({ kind: 'caption', ref: 'hook', sceneId: null });
  });
});
