import { copyFile, mkdir } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  compileDesignerSkinSwap,
} from '../../integrations/src/designer-skin-swap.ts';
import { writeHyperFramesProject, type ProjectAssetResolver } from '../src/index.js';

const HERE = dirname(fileURLToPath(import.meta.url));
const PRODUCT_ASSETS = resolve(HERE, '../../product-demo-pack/assets');
/** Reused synthetic WAV; this demo never calls a TTS service. */
const VOICE_FIXTURE = resolve(HERE, '../../video-composer/examples/assets/voice-hook.wav');

/** Same assets as the product demo: settings screenshot + synthetic narration. */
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
      throw new Error(`Designer swap has no asset source for "${asset.assetId}".`);
    }
    if (!existsSync(source)) throw new Error(`Missing sample asset "${asset.assetId}" (${source}).`);
    await mkdir(join(outDir, 'assets'), { recursive: true });
    await copyFile(source, join(outDir, 'assets', name));
    return { relativePath: `assets/${name}` };
  },
};

async function main(): Promise<void> {
  const { baseline, designer } = await compileDesignerSkinSwap();
  const outputs = [] as string[];
  for (const [label, video] of [
    ['designer-swap-baseline', baseline],
    ['designer-swap-designer', designer],
  ] as const) {
    const output = await writeHyperFramesProject({
      video,
      outDir: resolve(HERE, `out/${label}`),
      assets: resolver,
    });
    outputs.push(`${output.projectDir}: ${output.frameCount} frames`);
  }
  for (const line of outputs) console.log(line);
}

await main();
