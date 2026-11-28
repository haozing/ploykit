import { copyFile, mkdir } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { VideoArtifact } from 'video-composer';
import {
  compileComplexExplainer,
  complexExplainerContext,
  verticalExplainerContext,
} from '../../video-composer/examples/complex-explainer.ts';

import { writeHyperFramesProject, type ProjectAssetResolver } from '../src/index.js';

const HERE = dirname(fileURLToPath(import.meta.url));
const ASSET_SOURCE = resolve(HERE, '../../video-composer/examples/assets');

const resolver: ProjectAssetResolver = {
  async materialize(asset, outDir) {
    const safe = asset.assetId.replace(/[^A-Za-z0-9._-]/gu, '_');
    const candidates = [
      safe,
      asset.mimeType.startsWith('audio/') ? `${safe}.wav` : safe,
      asset.mimeType === 'video/mp4' ? `${safe}.mp4` : safe,
      asset.mimeType === 'image/png' ? `${safe}.png` : safe,
    ];
    const source = candidates.find((name) => existsSync(join(ASSET_SOURCE, name)));
    if (source === undefined) throw new Error(`Missing sample asset "${asset.assetId}".`);
    await mkdir(join(outDir, 'assets'), { recursive: true });
    await copyFile(join(ASSET_SOURCE, source), join(outDir, 'assets', source));
    return { relativePath: `assets/${source}` };
  },
};

async function write(video: VideoArtifact, outDir: string): Promise<string> {
  const output = await writeHyperFramesProject({ video, outDir, assets: resolver });
  console.log(`${outDir}: ${output.frameCount} frames`);
  return output.projectDir;
}

async function main(): Promise<void> {
  const horizontal = await compileComplexExplainer(complexExplainerContext);
  const vertical = await compileComplexExplainer(verticalExplainerContext);
  await write(horizontal, resolve(HERE, 'out/complex-explainer'));
  await write(vertical, resolve(HERE, 'out/complex-explainer-vertical'));
}

await main();
