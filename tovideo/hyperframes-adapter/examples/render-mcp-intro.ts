import { copyFile, mkdir } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { VideoArtifact } from 'video-composer';

import {
  compileMcpIntro,
  LANDSCAPE_CONTEXT,
  PORTRAIT_CONTEXT,
} from '../../integrations/src/mcp-intro.ts';
import { titleSafeInsets } from '../../integrations/src/canvas-policy.ts';
import { writeHyperFramesProject, type ProjectAssetResolver } from '../src/index.js';

const HERE = dirname(fileURLToPath(import.meta.url));
const MCP_EXAMPLE_ASSETS = resolve(HERE, '../../integrations/assets/mcp');

/**
 * MCP scenes are vector/text only. Narration and music map onto the pack's
 * synthetic WAV fixtures; any other asset id is a hard error.
 */
const resolver: ProjectAssetResolver = {
  async materialize(asset, outDir) {
    let name: string | undefined;
    if (asset.assetId.startsWith('voice-')) name = 'voice.wav';
    else if (asset.assetId.startsWith('music-')) name = 'music.wav';
    if (name === undefined) {
      throw new Error(`MCP video has no asset source for "${asset.assetId}".`);
    }
    const source = join(MCP_EXAMPLE_ASSETS, name);
    if (!existsSync(source)) throw new Error(`Missing sample asset "${asset.assetId}".`);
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
  });
  console.log(`${output.projectDir}: ${output.frameCount} frames`);
}

async function main(): Promise<void> {
  const horizontal = await compileMcpIntro(LANDSCAPE_CONTEXT);
  // Plan Task 5 integration: portrait scenes solve inside title-safe.
  const vertical = await compileMcpIntro(PORTRAIT_CONTEXT, {
    canvasInsetPolicy: titleSafeInsets(PORTRAIT_CONTEXT.viewport),
  });
  await write(horizontal, resolve(HERE, 'out/mcp-intro'));
  await write(vertical, resolve(HERE, 'out/mcp-intro-vertical'), { portrait: true });
}

await main();
