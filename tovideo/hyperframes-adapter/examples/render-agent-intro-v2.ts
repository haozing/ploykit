import { copyFile, mkdir } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { VideoArtifact } from 'video-composer';

import {
  compileAgentIntro,
  LANDSCAPE_CONTEXT,
  PORTRAIT_CONTEXT,
} from '../../integrations/src/agent-intro.ts';
import { titleSafeInsets } from '../../integrations/src/canvas-policy.ts';
import { writeHyperFramesProject, type ProjectAssetResolver } from '../src/index.js';

const HERE = dirname(fileURLToPath(import.meta.url));
const AGENT_EXAMPLE_ASSETS = resolve(HERE, '../../integrations/assets/agent');
const AGENT_VECTOR_ASSETS = resolve(HERE, '../../agent-explainer-pack/assets');

function vectorSource(assetId: string): { source: string; name: string } | undefined {
  if (assetId.startsWith('agent-character-')) {
    return {
      source: join(AGENT_VECTOR_ASSETS, 'characters', `${assetId}`),
      name: `${assetId}`,
    };
  }
  const match = /^agent-(icon|tool)-(.+)\.svg$/u.exec(assetId);
  if (match === null) return undefined;
  const kind = match[1];
  const name = match[2];
  if (kind === undefined || name === undefined) return undefined;
  const directory = kind === 'icon' ? 'icons' : 'tools';
  return { source: join(AGENT_VECTOR_ASSETS, directory, `${name}.svg`), name: `${name}.svg` };
}

/**
 * Resolves the Agent reference video's two kinds of local assets.
 */
const resolver: ProjectAssetResolver = {
  async materialize(asset, outDir) {
    let source: string | undefined;
    let name: string | undefined;
    if (asset.assetId.startsWith('voice-')) {
      source = join(AGENT_EXAMPLE_ASSETS, 'voice.wav');
      name = 'voice.wav';
    } else if (asset.assetId.startsWith('music-')) {
      source = join(AGENT_EXAMPLE_ASSETS, 'music.wav');
      name = 'music.wav';
    } else if (asset.assetId.endsWith('.svg')) {
      const vector = vectorSource(asset.assetId);
      source = vector?.source;
      name = vector?.name;
    }
    if (source === undefined || name === undefined || !existsSync(source)) {
      throw new Error(`Missing sample asset "${asset.assetId}".`);
    }
    await mkdir(join(outDir, 'assets'), { recursive: true });
    await copyFile(source, join(outDir, 'assets', name));
    return { relativePath: `assets/${name}` };
  },
};

async function write(video: VideoArtifact, outDir: string, options: { portrait?: boolean } = {}): Promise<void> {
  const output = await writeHyperFramesProject({
    video,
    outDir,
    assets: resolver,
    ...(options.portrait === true
      ? { captionBand: { bottomOffset: Math.round(video.viewport.height * 0.10) } }
      : {}),
    holds: [{ sceneId: 'agent-hero' }],
  });
  console.log(`${output.projectDir}: ${output.frameCount} frames`);
}

/**
 * P0-a pilot: identical scenes/content to the reference agent-intro, compiled
 * against `studio-default@5` (baked-curve fade-in/pop-in/slide-in v2). Output
 * projects are separate so the existing reference MP4s stay untouched.
 */
async function main(): Promise<void> {
  const pilot = {
    baseAlgorithmSetVersion: 'studio-default@5',
    algorithmSetVersion: 'node-packs@2',
  } as const;
  const horizontal = await compileAgentIntro(LANDSCAPE_CONTEXT, pilot);
  const vertical = await compileAgentIntro(PORTRAIT_CONTEXT, {
    ...pilot,
    canvasInsetPolicy: titleSafeInsets(PORTRAIT_CONTEXT.viewport),
  });
  await write(horizontal, resolve(HERE, 'out/agent-intro-v2'));
  await write(vertical, resolve(HERE, 'out/agent-intro-vertical-v2'), { portrait: true });
}

await main();
