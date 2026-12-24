import { readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

import type { VideoIntent, VideoArtifact } from 'video-composer';
import { createTestVideoCompiler, createVideoTestContext } from 'video-composer/testing';

import { writeHyperFramesProject } from '../src/index.js';
import { transitionOverlapAnnotations } from '../src/transition-overlap.js';
import {
  createFixtureAssetResolver,
  emptyTempDir,
} from './fixtures.js';

/**
 * Two scenes with the same text block at the same canvas position, joined by a
 * crossfade: during the transition both are visible and legitimately overlap.
 */
async function compileOverlapVideo(): Promise<VideoArtifact> {
  const scene = (id: string, x: number, otherX: number): VideoIntent['scenes'][number] => ({
    id,
    node: {
      specVersion: '5',
      nodeId: id,
      layout: { mode: 'free' },
      children: [
        { id: 'bg', type: 'rect', frame: { x: 0, y: 0, width: 960, height: 540 }, fill: '#ffffff', role: 'background' },
        { id: 'label', type: 'text', text: '聊天 AI', textStyle: 'body', frame: { x, y: 100, width: 200, height: 40 } },
        { id: 'other', type: 'text', text: '别的文字', textStyle: 'body', frame: { x: otherX, y: 300, width: 200, height: 40 } },
      ],
      timeline: { end: 60 },
    },
  });
  const intent: VideoIntent = {
    specVersion: '1',
    videoId: 'overlap-video',
    // `label` sits at the same canvas position in both scenes (crossfade
    // overlap); `other` does not (must NOT be annotated).
    scenes: [scene('scene-a', 100, 600), scene('scene-b', 100, 700)],
    transitions: [{ id: 'a-b', from: 'scene-a', to: 'scene-b', preset: 'crossfade' }],
  };
  const result = await createTestVideoCompiler().compile(intent, createVideoTestContext());
  if (!result.ok) {
    throw new Error(`fixture compile failed: ${result.errors.map((error) => `${error.code}:${error.message}`).join(', ')}`);
  }
  return result.artifact;
}

describe('transition overlap annotations (plan Task 7, audit A6)', () => {
  it('annotates same-position text on both sides of a declared transition', async () => {
    const video = await compileOverlapVideo();
    const { byScene, annotations } = transitionOverlapAnnotations(video);
    expect(byScene.get('scene-a')).toEqual(new Set(['label']));
    expect(byScene.get('scene-b')).toEqual(new Set(['label']));
    expect(annotations).toHaveLength(2);
    expect(annotations[0]?.withSceneId).toBe('scene-b');
    expect(annotations[0]?.window.start).toBeTypeOf('number');
  });

  it('does not annotate text at different positions', async () => {
    const video = await compileOverlapVideo();
    const mismatched = JSON.parse(JSON.stringify(video)) as VideoArtifact;
    const sceneB = mismatched.scenes.find((scene) => scene.id === 'scene-b');
    const label = sceneB?.bundle.artifact.scene.elements.find((element) => element.id === 'label');
    if (label === undefined) throw new Error('fixture missing label');
    label.frame.x = 400;
    const { byScene } = transitionOverlapAnnotations(mismatched);
    expect(byScene.size).toBe(0);
  });

  it('writes the annotations into the compositions and the violation map', async () => {
    const video = await compileOverlapVideo();
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({ video, outDir, assets: createFixtureAssetResolver() });
    for (const scene of ['scene-a', 'scene-b']) {
      const html = await readFile(join(outDir, 'compositions', `${scene}.html`), 'utf8');
      expect(html).toContain('data-layout-allow-overlap="true"');
    }
    const map = JSON.parse(await readFile(join(outDir, 'violation-map.json'), 'utf8'));
    expect(Array.isArray(map.transitionOverlap)).toBe(true);
    expect(map.transitionOverlap.length).toBeGreaterThan(0);
  });
});
