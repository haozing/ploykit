/**
 * Agent-authored segment using registered extensions.
 *
 * The compiler is built from the editorial + explainer packs, then the review
 * runs against that pack-aware world. This is the closed loop: discover a
 * definition, write its inputs, compile, look at the whole frame, revise.
 */
import { createNodeCompiler, type NodeIntent } from 'semantic-node-compiler';
import { createFakeAssetProvider } from 'semantic-node-compiler/testing';
import { createResvgMeasurementProvider } from 'measurement-resvg';
import { editorialDiagramPack } from 'editorial-diagram-pack';
import { explainerPack } from 'explainer-pack';
import { composeNodePacksWithReport } from 'node-pack-sdk';
import { createTestPackContext } from 'node-pack-sdk/testing';

import { reviewIntent } from '../src/index.js';

const packContext = createTestPackContext();
const report = composeNodePacksWithReport([editorialDiagramPack, explainerPack], packContext);
console.log(`composed packs: ${report.packOrder.join(', ')} -> ${report.algorithmSetVersion}`);

const compiler = createNodeCompiler({
  services: {
    assets: createFakeAssetProvider(),
    measurements: createResvgMeasurementProvider(),
    algorithms: packContext.algorithms,
    definitions: packContext.definitions,
    shapes: packContext.shapes,
  },
});

const intent: NodeIntent = {
  specVersion: '5',
  nodeId: 'segment-agent-pipeline',
  style: 'editorial-mustard',
  layout: { mode: 'free' },
  children: [
    {
      id: 'eyebrow',
      type: 'text',
      text: 'AGENT PIPELINE · 01',
      textStyle: 'label',
      role: 'label',
      align: 'center',
      frame: { x: 80, y: 32, width: 800, height: 36 },
    },
    {
      id: 'title',
      type: 'text',
      text: '从语义意图到可播放产物',
      textStyle: 'display',
      role: 'title',
      align: 'center',
      frame: { x: 80, y: 76, width: 800, height: 64 },
    },
    {
      id: 'rule',
      type: 'rect',
      fill: 'accent',
      radius: 'pill',
      role: 'decoration',
      frame: { x: 440, y: 150, width: 80, height: 3 },
    },
    {
      id: 'step-1-index',
      type: 'text',
      text: '01',
      textStyle: 'caption',
      role: 'label',
      align: 'center',
      frame: { x: 70, y: 196, width: 220, height: 28 },
    },
    {
      id: 'step-2-index',
      type: 'text',
      text: '02',
      textStyle: 'caption',
      role: 'label',
      align: 'center',
      frame: { x: 370, y: 196, width: 220, height: 28 },
    },
    {
      id: 'step-3-index',
      type: 'text',
      text: '03',
      textStyle: 'caption',
      role: 'label',
      align: 'center',
      frame: { x: 670, y: 196, width: 220, height: 28 },
    },
    {
      id: 'step-1',
      type: 'node-instance',
      definition: 'flow-node',
      inputs: { label: '语义意图', tone: 'muted' },
      frame: { x: 70, y: 230, width: 220, height: 110 },
    },
    {
      id: 'step-2',
      type: 'node-instance',
      definition: 'flow-node',
      inputs: { label: '确定性编译', tone: 'accent' },
      frame: { x: 370, y: 230, width: 220, height: 110 },
    },
    {
      id: 'step-3',
      type: 'node-instance',
      definition: 'flow-node',
      inputs: { label: '宿主执行', tone: 'default' },
      frame: { x: 670, y: 230, width: 220, height: 110 },
    },
    {
      id: 'closing',
      type: 'text',
      text: '同一份 Artifact，换宿主不改语义。',
      textStyle: 'body',
      role: 'data',
      align: 'center',
      frame: { x: 80, y: 420, width: 800, height: 40 },
    },
  ],
  relations: [
    {
      id: 'intent-to-compile',
      type: 'connect',
      from: { ref: 'step-1', anchor: 'right' },
      to: { ref: 'step-2', anchor: 'left' },
      avoid: 'none',
      label: { text: 'Intent', align: 'center', side: 'above' },
    },
    {
      id: 'compile-to-host',
      type: 'connect',
      from: { ref: 'step-2', anchor: 'right' },
      to: { ref: 'step-3', anchor: 'left' },
      avoid: 'none',
      label: { text: 'Artifact', align: 'center', side: 'above' },
    },
  ],
  motions: [
    { id: 'head-in', preset: 'fade-in', target: ['eyebrow', 'title', 'rule'] },
    {
      id: 'steps-in',
      preset: 'fade-in',
      target: ['step-1', 'step-2', 'step-3', 'step-1-index', 'step-2-index', 'step-3-index'],
      after: ['title.enter.end'],
    },
    { id: 'draw-intent', preset: 'draw', target: 'intent-to-compile', after: ['step-1.enter.end', 'step-2.enter.end'] },
    { id: 'draw-artifact', preset: 'draw', target: 'compile-to-host', after: ['step-2.enter.end', 'step-3.enter.end'] },
    { id: 'closing-in', preset: 'fade-in', target: 'closing', after: ['step-3.enter.end'] },
  ],
  timeline: { end: 96 },
};

const result = await reviewIntent({
  intent,
  context: {
    viewport: { width: 960, height: 540 },
    frameRate: { numerator: 30, denominator: 1 },
    styleRef: { name: 'editorial-mustard', version: '1' },
    algorithmSetVersion: report.algorithmSetVersion,
    seed: 42,
  },
  columns: 3,
  outDir: 'out/pack-segment',
  compiler,
});

console.log(`summary: ${result.summary}`);
for (const check of result.checks) console.log(`  ${check.id}: ${check.status} — ${check.message}`);
console.log(`frames: ${result.frames.map((frame) => `${frame.label}@${frame.frame}`).join(', ')}`);
console.log(
  `artifact: ${result.artifactSummary.artifactCount} artifact(s), `
  + `${result.artifactSummary.elementCount} elements, `
  + `${result.artifactSummary.relationCount} relations`,
);
console.log(`images: ${result.images.contactSheet} / ${result.images.motionStrip}`);
