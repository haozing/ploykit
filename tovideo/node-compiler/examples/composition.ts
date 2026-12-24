import { mkdir, writeFile } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { createNodeCompiler, type NodeArtifact } from '../src/index.js';
import { serializeBundle, type ArtifactBundle } from '../src/artifacts.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { renderBundleToSvg } from './svg-adapter.js';

interface Composition {
  artifact: NodeArtifact;
  children: ArtifactBundle[];
}

const here = dirname(fileURLToPath(import.meta.url));

const parentIntent = (style: string) => ({
  specVersion: '5',
  nodeId: 'comparison',
  layout: { mode: 'free' },
  style,
  children: [
    {
      id: 'card-a',
      type: 'node-instance',
      definition: 'card',
      inputs: { title: '方案 A：本地确定性求解', accent: '#3e7bfa' },
      frame: { x: 80, y: 150, width: 340, height: 220 },
    },
    {
      id: 'card-b',
      type: 'node-instance',
      definition: 'card',
      inputs: { title: '方案 B：外部后端适配', accent: '#2f9e44' },
      frame: { x: 540, y: 150, width: 340, height: 220 },
      windowOffset: 12,
    },
  ],
  relations: [
    {
      id: 'flow',
      type: 'connect',
      from: { ref: 'card-a', anchor: 'right' },
      to: { ref: 'card-b', anchor: 'left' },
    },
  ],
  motions: [
    { id: 'draw', preset: 'draw', target: 'flow', after: ['card-a.enter.end', 'card-b.enter.end'] },
  ],
  timeline: { end: 120 },
});

async function compile(style: string): Promise<Composition> {
  const compiler = createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
    },
  });
  const result = await compiler.compile(parentIntent(style), {
    viewport: { width: 960, height: 540 },
    frameRate: { numerator: 30, denominator: 1 },
    styleRef: { name: 'default', version: '1' },
    algorithmSetVersion: 'studio-default@4',
    seed: 7,
  });
  if (!result.ok) {
    for (const error of result.errors) console.error(`- [${error.code}] ${error.phase} ${error.path}: ${error.message}`);
    throw new Error(`compile failed with ${result.errors.length} error(s)`);
  }
  return { artifact: result.artifact, children: result.children };
}

async function main(): Promise<void> {
  const outputDirectory = resolve(here, 'out');
  await mkdir(outputDirectory, { recursive: true });

  const clean = await compile('default');
  console.log(`clean: ${clean.children.length} children, ${clean.artifact.scene.instances.length} instances`);
  for (const child of clean.children) {
    console.log(`  child ${child.artifact.nodeId}: ${child.artifact.scene.elements.length} elements, enter=${JSON.stringify(child.artifact.boundary.events.enter)}`);
  }
  for (const instance of clean.artifact.scene.instances) {
    console.log(`  instance ${instance.id}: bounds=${JSON.stringify(instance.boundary.bounds)} boundary=${instance.boundaryHash.slice(0, 10)}`);
  }
  console.log(`  relation flow: ${clean.artifact.scene.relations[0]?.from.anchor} -> ${clean.artifact.scene.relations[0]?.to.anchor}, length=${clean.artifact.scene.relations[0]?.length.toFixed(1)}`);
  console.log(`  events: ${Object.entries(clean.artifact.boundary.events).map(([name, window]) => `${name}=[${window.start},${window.end})`).join(' ')}`);
  for (const frame of [0, 12, 30, 60]) {
    await writeFile(resolve(outputDirectory, `composition-frame-${frame}.svg`), renderBundleToSvg(clean, frame), 'utf8');
  }
  await writeFile(resolve(outputDirectory, 'composition-bundle.json'), serializeBundle(clean), 'utf8');
  console.log(`  bundle: ${resolve(outputDirectory, 'composition-bundle.json')}`);
  console.log(`  svg frames: 0, 12, 30, 60`);

  const handDrawn = await compile('hand-drawn');
  await writeFile(resolve(outputDirectory, 'composition-hand-drawn-30.svg'), renderBundleToSvg(handDrawn, 30), 'utf8');
  await writeFile(resolve(outputDirectory, 'composition-hand-drawn-bundle.json'), serializeBundle(handDrawn), 'utf8');
  console.log(`hand-drawn: style=${handDrawn.artifact.scene.style.stroke}, requirements=${handDrawn.artifact.requirements.join(', ')}`);
}

await main();
