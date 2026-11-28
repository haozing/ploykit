import { copyFile, mkdir } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  compileSettingsTour,
  LANDSCAPE_CONTEXT,
} from '../../integrations/src/product-settings-tour.ts';
import { writeHyperFramesProject, type ProjectAssetResolver } from '../src/index.js';

const HERE = dirname(fileURLToPath(import.meta.url));
const PRODUCT_ASSETS = resolve(HERE, '../../product-demo-pack/assets');
/** Reused synthetic WAV; this demo never calls a TTS service. */
const VOICE_FIXTURE = resolve(HERE, '../../video-composer/examples/assets/voice-hook.wav');

/**
 * Product demo assets: the local settings screenshot plus the shared synthetic
 * narration WAV. The two narration asset ids intentionally map to the same
 * local file, because the video is a deterministic fixture, not real TTS.
 */
const resolver: ProjectAssetResolver = {
  async materialize(asset, outDir) {
    let source: string;
    let name: string;
    if (asset.assetId === 'settings.svg') {
      source = join(PRODUCT_ASSETS, 'settings.svg');
      name = 'settings.svg';
    } else if (asset.assetId.startsWith('voice-settings-')) {
      source = VOICE_FIXTURE;
      name = 'voice.wav';
    } else {
      throw new Error(`Product demo has no asset source for "${asset.assetId}".`);
    }
    if (!existsSync(source)) throw new Error(`Missing sample asset "${asset.assetId}" (${source}).`);
    await mkdir(join(outDir, 'assets'), { recursive: true });
    await copyFile(source, join(outDir, 'assets', name));
    return { relativePath: `assets/${name}` };
  },
};

async function main(): Promise<void> {
  const video = await compileSettingsTour(LANDSCAPE_CONTEXT);
  const output = await writeHyperFramesProject({
    video,
    outDir: resolve(HERE, 'out/product-settings-tour'),
    assets: resolver,
  });
  console.log(`${output.projectDir}: ${output.frameCount} frames`);
}

await main();
