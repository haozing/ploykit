import { mkdir, writeFile } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { createNodeCompiler } from '../src/index.js';
import { serializeArtifact } from '../src/artifacts.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';

const here = dirname(fileURLToPath(import.meta.url));

const intent = {
  specVersion: '5',
  nodeId: 'comparison-demo',
  style: 'default',
  motionMood: 'normal',
  // No coordinates: a document flow with two cards and overlaid labels.
  children: [
    { id: 'title', type: 'text', text: '两种渲染方案对比', textStyle: 'title', role: 'title' },
    { id: 'card-a', type: 'rect', fill: 'accent', size: { height: 180 }, radius: 16, role: 'data' },
    {
      id: 'label-a',
      type: 'text',
      text: '方案 A：本地确定性求解，逐帧可寻址',
      textStyle: 'body',
      place: { within: 'card-a', at: 'top-left', inset: 20 },
      role: 'label',
    },
    { id: 'card-b', type: 'rect', fill: '#dcfce7', stroke: '#2f9e44', size: { height: 180 }, radius: 16, role: 'data' },
    {
      id: 'label-b',
      type: 'text',
      text: '方案 B：外部后端适配，Artifact 驱动动画',
      textStyle: 'body',
      place: { within: 'card-b', at: 'top-left', inset: 20 },
      role: 'label',
    },
  ],
  relations: [
    {
      id: 'flow',
      type: 'connect',
      from: { ref: 'card-a', anchor: 'auto' },
      to: { ref: 'card-b', anchor: 'auto' },
      avoid: 'important-content',
      // Exercises the controlled render policy in the real backends: dashed
      // stroke, tangent-derived arrow, and the non-crossing default.
      render: { strokePattern: 'dashed', markerEnd: 'arrow' },
    },
  ],
  motions: [
    { id: 'cards-enter', preset: 'fade-in', target: ['card-a', 'card-b'] },
    { id: 'labels-enter', preset: 'fade-in', target: ['label-a', 'label-b'] },
    { id: 'title-enter', preset: 'fade-in', target: 'title' },
    { id: 'flow-draw', preset: 'draw', target: 'flow', after: ['card-a.enter.end', 'card-b.enter.end'] },
  ],
  timeline: { end: 90 },
} as const;

async function main(): Promise<void> {
  const compiler = createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
    },
  });

  const context = {
    viewport: { width: 960, height: 540 },
    frameRate: { numerator: 30, denominator: 1 },
    styleRef: { name: 'default', version: '1' },
    algorithmSetVersion: 'studio-default@4',
    seed: 42,
  };

  const result = await compiler.compile(intent, context);
  if (!result.ok) {
    console.error('compile failed');
    for (const error of result.errors) console.error(`- [${error.code}] ${error.phase} ${error.path}: ${error.message}`);
    process.exitCode = 1;
    return;
  }

  const artifact = result.artifact;
  console.log(`ok: ${result.ok}`);
  console.log(`node: ${artifact.nodeId} (${artifact.protocolVersion})`);
  console.log(`viewport: ${artifact.scene.viewport.width}x${artifact.scene.viewport.height}`);
  console.log(`frames: ${artifact.temporal.frameCount} @ ${artifact.temporal.frameRate.numerator}/${artifact.temporal.frameRate.denominator}`);
  console.log(`elements: ${artifact.scene.elements.map((element) => `${element.id}@${Math.round(element.frame.x)},${Math.round(element.frame.y)}`).join('  ')}`);
  for (const relation of artifact.scene.relations) {
    console.log(`relation ${relation.id}: ${relation.from.ref}.${relation.from.anchor} -> ${relation.to.ref}.${relation.to.anchor}, length=${relation.length.toFixed(1)}, points=${relation.path.points.length}`);
  }
  console.log(`events: ${Object.entries(artifact.boundary.events).map(([name, window]) => `${name}=[${window.start},${window.end})`).join('  ')}`);
  console.log(`temporal windows: ${Object.keys(artifact.temporal.windows).length}, instants: ${Object.keys(artifact.temporal.instants).length}`);
  for (const track of artifact.motion.tracks) {
    console.log(`track ${track.target}: ${track.keys.map((key) => `${key.frame}:${key.value}`).join(' -> ')} (hold)`);
  }
  console.log(`requirements: ${artifact.requirements.join(', ')}`);
  console.log(`diagnostics: ${artifact.diagnostics.length}`);
  for (const item of artifact.diagnostics) console.log(`  [${item.severity}] ${item.code} ${item.path}: ${item.message}`);
  console.log(`provenance: algorithmSet=${artifact.provenance.algorithmSetVersion} style=${artifact.provenance.styleVersion} context=${artifact.provenance.contextHash.slice(0, 12)} asset=${artifact.provenance.assetSnapshotHash.slice(0, 12)}`);

  const outputPath = resolve(here, 'out', 'artifact.json');
  await mkdir(dirname(outputPath), { recursive: true });
  await writeFile(outputPath, serializeArtifact(artifact), 'utf8');
  console.log(`artifact: ${outputPath} (${serializeArtifact(artifact).length} bytes)`);
}

await main();
