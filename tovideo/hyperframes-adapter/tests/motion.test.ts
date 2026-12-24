import { readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

import type { VideoArtifact } from 'video-composer';
import { RELATION_DASH_PATTERN } from 'semantic-node-compiler';

import { buildSceneTimelineScript, writeHyperFramesProject } from '../src/index.js';
import {
  createDashedArrowVideoArtifact,
  createFixtureAssetResolver,
  createTestVideoArtifact,
  emptyTempDir,
} from './fixtures.js';

describe('scene motion', () => {
  it('emits paused GSAP timelines for opacity, draw progress and the scene duration', async () => {
    const video = await createTestVideoArtifact();
    const scene = video.scenes[0];
    if (scene === undefined) throw new Error('missing scene');
    const script = buildSceneTimelineScript({
      sceneId: scene.id,
      bundle: scene.bundle,
      fps: 30,
      frameCount: 90,
    });
    expect(script).toContain('const tl = gsap.timeline({ paused: true });');
    expect(script).toContain('"#title"');
    expect(script).toContain('opacity');
    expect(script).toContain('strokeDashoffset');
    expect(script).toContain('window.__timelines["test-scene"]');
    expect(script).toContain('duration:3');
  });

  it('maps transform tracks to GSAP x/y/scale/rotation', async () => {
    const video = JSON.parse(JSON.stringify(await createTestVideoArtifact())) as VideoArtifact;
    const artifact = video.scenes[0]?.bundle.artifact;
    if (artifact === undefined) throw new Error('missing artifact');
    artifact.motion.tracks.push(
      {
        target: 'card.translateX',
        keys: [{ frame: 0, value: 0 }, { frame: 12, value: 20 }],
        before: 'hold',
        after: 'hold',
        easing: 'linear',
      },
      {
        target: 'card.scaleX',
        keys: [{ frame: 0, value: 1 }, { frame: 12, value: 1.1 }],
        before: 'hold',
        after: 'hold',
        easing: 'linear',
      },
      {
        target: 'card.rotation',
        keys: [{ frame: 0, value: 0 }, { frame: 12, value: 6 }],
        before: 'hold',
        after: 'hold',
        easing: 'linear',
      },
    );
    if (!artifact.requirements.includes('affine-transform')) {
      artifact.requirements.push('affine-transform');
    }
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({ video, outDir, assets: createFixtureAssetResolver() });
    const scene = await readFile(join(outDir, 'compositions', 'test-scene.html'), 'utf8');
    expect(scene).toContain('x:20');
    expect(scene).toContain('scaleX:1.1');
    expect(scene).toContain('rotation:6');
  });

  it('renders dashed relations through a mask and reveals the arrow at progress 1', async () => {
    const video = await createDashedArrowVideoArtifact();
    const scene = video.scenes[0];
    if (scene === undefined) throw new Error('missing scene');
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({ video, outDir, assets: createFixtureAssetResolver() });
    const html = await readFile(join(outDir, 'compositions', 'styled-scene.html'), 'utf8');
    expect(html).toContain('data-relations="true"');
    expect(html).toContain(`stroke-dasharray="${RELATION_DASH_PATTERN}"`);
    expect(html).toContain('id="rel-flow-mask-line"');
    expect(html).toContain('mask="url(#rel-flow-mask)"');
    expect(html).toContain('id="rel-flow-arrow"');
    expect(html).toContain('opacity="0"');

    const script = buildSceneTimelineScript({
      sceneId: scene.id,
      bundle: scene.bundle,
      fps: 30,
      frameCount: 30,
    });
    expect(script).toContain('strokeDashoffset');
    expect(script).toContain('"#rel-flow-mask-line"');
    expect(script).toContain('"#rel-flow-arrow"');
    expect(script).toContain('opacity:1');
  });

  it('never emits a redundant tl.set on a tween endpoint', async () => {
    const video = await createTestVideoArtifact();
    const scene = video.scenes[0];
    if (scene === undefined) throw new Error('missing scene');
    const script = buildSceneTimelineScript({
      sceneId: scene.id,
      bundle: scene.bundle,
      fps: 30,
      frameCount: 90,
    });
    // The initial state still comes from an off-timeline `gsap.set`.
    expect(script).toContain('gsap.set("#title",{opacity:');
    // Multi-key tracks are pure tween chains: no per-key set can land on a
    // tween boundary (that is what HyperFrames' overlapping_gsap_tweens flags).
    expect(script).not.toMatch(/tl\.set\([^)]*strokeDashoffset/u);
    expect(script).not.toContain('tl.set("#title"');
    expect(script).toContain('tl.to("#title",{opacity:1,duration:');

    const dashed = await createDashedArrowVideoArtifact();
    const dashedScene = dashed.scenes[0];
    if (dashedScene === undefined) throw new Error('missing dashed scene');
    const dashedScript = buildSceneTimelineScript({
      sceneId: dashedScene.id,
      bundle: dashedScene.bundle,
      fps: 30,
      frameCount: 30,
    });
    // Only the arrow reveal is allowed to be a timed set; the draw itself is
    // one tween from the initial offset to zero.
    expect(dashedScript).not.toMatch(/tl\.set\([^)]*strokeDashoffset/u);
    expect(dashedScript).toContain('tl.set("#rel-flow-arrow",{opacity:1},');
    expect(dashedScript).toContain('tl.to("#rel-flow-mask-line",{strokeDashoffset:0,duration:');
  });
});
