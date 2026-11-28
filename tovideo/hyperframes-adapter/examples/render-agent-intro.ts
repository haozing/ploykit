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
  // v2 agent-character: one illustration asset per mouth state.
  if (assetId.startsWith('agent-character-')) {
    return { source: join(AGENT_VECTOR_ASSETS, 'characters', assetId), name: assetId };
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
 * Resolves the Agent reference video's two kinds of local assets:
 * - narration/music map onto the pack's synthetic WAV fixtures;
 * - icon/tool SVGs map onto `agent-explainer-pack/assets/{icons,tools}`.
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
    // Plan Task 6 (audit A5): portrait captions end on the 10% line so they sit
    // inside the declared title-safe area and the bottom 16% caption band.
    ...(options.portrait === true
      ? { captionBand: { bottomOffset: Math.round(video.viewport.height * 0.10) } }
      : {}),
    // Plan Task 8 (audit A7): the hero scene's long narration windows are
    // deliberate stillness (as-built §8.1); declared, never inferred.
    holds: [{ sceneId: 'agent-hero' }],
  });
  console.log(`${output.projectDir}: ${output.frameCount} frames`);
}

async function main(): Promise<void> {
  const horizontal = await compileAgentIntro(LANDSCAPE_CONTEXT);
  // Plan Task 5 integration (audit A1): the portrait video solves every scene
  // inside the declared title-safe box, removing the 13 outside_safe_zone
  // findings at their root instead of annotating them.
  const vertical = await compileAgentIntro(PORTRAIT_CONTEXT, {
    canvasInsetPolicy: titleSafeInsets(PORTRAIT_CONTEXT.viewport),
  });
  await write(horizontal, resolve(HERE, 'out/agent-intro'));
  await write(vertical, resolve(HERE, 'out/agent-intro-vertical'), { portrait: true });
}

await main();
