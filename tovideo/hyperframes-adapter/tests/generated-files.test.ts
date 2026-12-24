import { readFile, readdir, stat } from 'node:fs/promises';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

import type { VideoIntent } from 'video-composer';
import {
  createSequentialSceneNode,
  createTestVideoCompiler,
  createVideoTestContext,
} from 'video-composer/testing';

import { writeHyperFramesProject } from '../src/index.js';
import { createFixtureAssetResolver, emptyTempDir } from './fixtures.js';

async function compileVideo(intent: VideoIntent) {
  const result = await createTestVideoCompiler({ narration: null }).compile(
    intent,
    createVideoTestContext(),
  );
  if (!result.ok) {
    throw new Error(
      `fixture compile failed: ${result.errors.map((error) => `${error.code}: ${error.message}`).join(', ')}`,
    );
  }
  return result.artifact;
}

function inlineScripts(html: string): string[] {
  return [...html.matchAll(/<script>([\s\S]*?)<\/script>/gu)].map((match) => match[1] ?? '');
}

describe('generated inline scripts', () => {
  it('parses for slide, wipe and crossfade transitions (CSS custom properties quoted)', async () => {
    const video = await compileVideo({
      specVersion: '1',
      videoId: 'transition-scripts',
      scenes: [
        { id: 'one', node: createSequentialSceneNode('node-one', 60) },
        { id: 'two', node: createSequentialSceneNode('node-two', 60) },
        { id: 'three', node: createSequentialSceneNode('node-three', 60) },
        { id: 'four', node: createSequentialSceneNode('node-four', 60) },
      ],
      transitions: [
        { id: 't-slide', from: 'one', to: 'two', preset: 'slide' },
        { id: 't-wipe', from: 'two', to: 'three', preset: 'wipe' },
        { id: 't-fade', from: 'three', to: 'four', preset: 'crossfade' },
      ],
    });
    const outDir = await emptyTempDir();
    const output = await writeHyperFramesProject({
      video,
      outDir,
      assets: createFixtureAssetResolver(),
    });
    const root = await readFile(join(output.projectDir, 'index.html'), 'utf8');
    expect(root).toContain('"--wipe":');
    const rootScripts = inlineScripts(root);
    expect(rootScripts.length).toBeGreaterThan(0);
    for (const script of rootScripts) {
      expect(() => new Function(script)).not.toThrow();
    }
    const sceneFiles = await readdir(join(output.projectDir, 'compositions'));
    expect(sceneFiles.length).toBe(4);
    for (const file of sceneFiles) {
      const sceneHtml = await readFile(join(output.projectDir, 'compositions', file), 'utf8');
      for (const script of inlineScripts(sceneHtml)) {
        expect(() => new Function(script)).not.toThrow();
      }
    }
  });
});

describe('scene composition file mapping', () => {
  it('keeps root references, manifest, violation map and files consistent for non-safe ids', async () => {
    const sceneIds = ['开场 1', 'a b', 'a_b', 'CON'];
    const video = await compileVideo({
      specVersion: '1',
      videoId: 'scene-files',
      scenes: sceneIds.map((id, index) => ({
        id,
        node: createSequentialSceneNode(`node-${index}`, 30),
      })),
    });
    const outDir = await emptyTempDir();
    const output = await writeHyperFramesProject({
      video,
      outDir,
      assets: createFixtureAssetResolver(),
    });
    const root = await readFile(join(output.projectDir, 'index.html'), 'utf8');
    const manifest = JSON.parse(
      await readFile(join(output.projectDir, 'project-manifest.json'), 'utf8'),
    ) as { scenes: Array<{ id: string; file: string }> };
    const violationMap = JSON.parse(
      await readFile(join(output.projectDir, 'violation-map.json'), 'utf8'),
    ) as { scenes: Record<string, { composition: string }> };
    expect(manifest.scenes.map((scene) => scene.id)).toEqual(sceneIds);
    const files = manifest.scenes.map((scene) => scene.file);
    expect(new Set(files.map((file) => file.toLowerCase())).size).toBe(sceneIds.length);
    for (const scene of manifest.scenes) {
      expect(root).toContain(`data-composition-src="${scene.file}"`);
      expect(violationMap.scenes[scene.id]?.composition).toBe(scene.file);
      const fileStat = await stat(join(output.projectDir, scene.file));
      expect(fileStat.isFile()).toBe(true);
      expect(scene.file).toMatch(/^compositions\/[~A-Za-z0-9._-]+\.html$/u);
    }
    const onDisk = await readdir(join(output.projectDir, 'compositions'));
    expect(new Set(onDisk).size).toBe(sceneIds.length);
    const hostIds = [...root.matchAll(/id="(host-[^"]+)"/gu)].map((match) => match[1]);
    expect(hostIds).toHaveLength(sceneIds.length);
    expect(new Set(hostIds).size).toBe(sceneIds.length);
  });

  it('rejects scene ids whose files collide on case-insensitive filesystems', async () => {
    const video = await compileVideo({
      specVersion: '1',
      videoId: 'case-collision',
      scenes: [
        { id: 'Scene', node: createSequentialSceneNode('node-upper', 30) },
        { id: 'scene', node: createSequentialSceneNode('node-lower', 30) },
      ],
    });
    const outDir = await emptyTempDir();
    await expect(writeHyperFramesProject({
      video,
      outDir,
      assets: createFixtureAssetResolver(),
    })).rejects.toThrow(/Scene ids "Scene" and "scene" both map to composition file/u);
  });
});
