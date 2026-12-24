import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { join } from 'node:path';

import { describe, expect, it } from 'vitest';

import type { VideoArtifact } from 'video-composer';

import { writeHyperFramesProject } from '../src/index.js';
import { createFixtureAssetResolver, createTestVideoArtifact, emptyTempDir } from './fixtures.js';

function cloneVideo(video: VideoArtifact): VideoArtifact {
  return JSON.parse(JSON.stringify(video)) as VideoArtifact;
}

describe('hyperframes adapter hardening', () => {
  it('escapes </script> and line separators in inline JSON', async () => {
    const video = cloneVideo(await createTestVideoArtifact());
    video.videoId = '</script><script>window.__PWNED=1</script>';
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({ video, outDir, assets: createFixtureAssetResolver() });
    const root = await readFile(join(outDir, 'index.html'), 'utf8');
    expect(root).not.toContain('</script><script>window.__PWNED=1');
    expect(root).toContain('\\u003c/script');
  });

  it('sanitizes hostile paint values instead of injecting HTML attributes', async () => {
    const video = cloneVideo(await createTestVideoArtifact());
    const element = video.scenes[0]?.bundle.artifact.scene.elements.find((item) => item.kind === 'text');
    if (element === undefined) throw new Error('missing title');
    element.style.fill = 'red"><img src=x onerror="window.__PWNED=1"><div style="';
    const outDir = await emptyTempDir();
    await writeHyperFramesProject({ video, outDir, assets: createFixtureAssetResolver() });
    const scene = await readFile(join(outDir, 'compositions', 'test-scene.html'), 'utf8');
    expect(scene).not.toContain('onerror="window.__PWNED');
    expect(scene).toContain('color:#1f2933');
  });

  it('refuses to wipe a non-empty directory that has no generated manifest', async () => {
    const video = await createTestVideoArtifact();
    const outDir = await emptyTempDir();
    await mkdir(join(outDir, 'assets'), { recursive: true });
    await writeFile(join(outDir, 'assets', 'keep.txt'), 'KEEP', 'utf8');
    await expect(
      writeHyperFramesProject({ video, outDir, assets: createFixtureAssetResolver() }),
    ).rejects.toThrow(/project-manifest\.json/);
    await expect(readFile(join(outDir, 'assets', 'keep.txt'), 'utf8')).resolves.toBe('KEEP');
  });
});
