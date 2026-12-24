import { readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

import type { VideoArtifact } from 'video-composer';

import { writeHyperFramesProject } from '../src/index.js';
import {
  createFixtureAssetResolver,
  createMediaVideoArtifact,
  createTestVideoArtifact,
  emptyTempDir,
} from './fixtures.js';

function cloneVideo(video: VideoArtifact): VideoArtifact {
  return JSON.parse(JSON.stringify(video)) as VideoArtifact;
}

describe('hyperframes project writer', () => {
  it('writes a root composition, scene templates, assets and a manifest', async () => {
    const video = await createTestVideoArtifact();
    const outDir = await emptyTempDir();
    const output = await writeHyperFramesProject({
      video,
      outDir,
      assets: createFixtureAssetResolver(),
    });
    const root = await readFile(join(output.projectDir, 'index.html'), 'utf8');
    expect(root).toContain('data-composition-id="test-video"');
    expect(root).toContain('data-duration="3"');
    expect(root).toContain('data-composition-src="compositions/test-scene.html"');
    expect(root).toContain('src="assets/gsap.js"');
    expect(root).not.toContain('https://');
    expect(root).toContain('window.__timelines["test-video"]');

    const scene = await readFile(join(output.projectDir, 'compositions', 'test-scene.html'), 'utf8');
    expect(scene).toContain('<template id="test-scene-template">');
    expect(scene).toContain('data-composition-id="test-scene"');
    expect(scene).toContain('id="title"');
    expect(scene).toContain('id="card"');
    expect(scene).toContain('id="rel-flow"');
    expect(scene).toContain('window.__timelines["test-scene"]');
    // Text is explicitly layered above its sibling surfaces.
    expect(scene).toMatch(/id="title"[^>]*z-index:2;/u);

    const manifest = JSON.parse(
      await readFile(join(output.projectDir, 'project-manifest.json'), 'utf8'),
    ) as { frameCount: number; scenes: Array<{ id: string; frames: number }> };
    expect(manifest.frameCount).toBe(90);
    expect(manifest.scenes[0]).toMatchObject({ id: 'test-scene', frames: 90 });
    expect(output.frameCount).toBe(90);
  });

  it('escapes HTML in text content', async () => {
    const video = cloneVideo(await createTestVideoArtifact());
    const title = video.scenes[0]?.bundle.artifact.scene.elements.find((element) => element.id === 'title');
    if (title?.content?.type !== 'text') throw new Error('missing title');
    title.content.text = '<script>alert(1)</script>';
    title.content.lines = [{ text: '<script>alert(1)</script>', width: 200 }];
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({ video, outDir, assets: createFixtureAssetResolver() });
    const scene = await readFile(join(outDir, 'compositions', 'test-scene.html'), 'utf8');
    expect(scene).toContain('&lt;script&gt;alert(1)&lt;/script&gt;');
    expect(scene).not.toContain('<script>alert(1)</script>');
  });

  it('marks background surfaces as layout-ignored so they cannot occlude their own labels', async () => {
    const video = cloneVideo(await createTestVideoArtifact());
    const card = video.scenes[0]?.bundle.artifact.scene.elements.find((element) => element.id === 'card');
    if (card === undefined) throw new Error('missing card');
    card.role = 'background';
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({ video, outDir, assets: createFixtureAssetResolver() });
    const scene = await readFile(join(outDir, 'compositions', 'test-scene.html'), 'utf8');
    expect(scene).toMatch(/id="card" data-artifact-kind="rect" data-layout-ignore="true"/u);
  });

  it('rejects asset paths that escape the project directory', async () => {
    const video = await createMediaVideoArtifact();
    const outDir = await emptyTempDir();
    await expect(writeHyperFramesProject({
      video,
      outDir,
      assets: {
        async materialize() {
          return { relativePath: '../escape.png' };
        },
      },
    })).rejects.toThrow(/escapes/u);
  });

  it('fails explicitly for a node capability it cannot render', async () => {
    const video = cloneVideo(await createTestVideoArtifact());
    video.scenes[0]?.bundle.artifact.requirements.push('line-boil');
    const outDir = await emptyTempDir();
    await expect(writeHyperFramesProject({
      video,
      outDir,
      assets: createFixtureAssetResolver(),
    })).rejects.toThrow(/capabilities/u);
  });

  it('rejects an invalid Video Artifact', async () => {
    const video = cloneVideo(await createTestVideoArtifact());
    video.frameCount += 1;
    const outDir = await emptyTempDir();
    await expect(writeHyperFramesProject({
      video,
      outDir,
      assets: createFixtureAssetResolver(),
    })).rejects.toThrow(/invalid/u);
  });

  it('rejects a stale Artifact 7 instead of filling relation policy defaults', async () => {
    const video = cloneVideo(await createTestVideoArtifact());
    const artifact = video.scenes[0]?.bundle.artifact;
    if (artifact === undefined) throw new Error('missing artifact');
    artifact.protocolVersion = '7';
    const outDir = await emptyTempDir();
    await expect(writeHyperFramesProject({
      video,
      outDir,
      assets: createFixtureAssetResolver(),
    })).rejects.toThrow(/ARTIFACT_UNSUPPORTED_VERSION/u);
  });
});
