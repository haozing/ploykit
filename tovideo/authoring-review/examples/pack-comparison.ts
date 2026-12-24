/**
 * A richer agent-authored segment using the fixed `comparison@2` definition.
 *
 * Closed loop: title + two-panel comparison + closing line; pack-aware review
 * catches child overlap/overflow, then the author adjusts frames.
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
  nodeId: 'segment-agent-comparison',
  style: 'editorial-mustard',
  layout: { mode: 'free' },
  children: [
    {
      id: 'eyebrow',
      type: 'text',
      text: 'AGENT TEARDOWN · 02',
      textStyle: 'label',
      role: 'label',
      align: 'center',
      frame: { x: 80, y: 28, width: 800, height: 28 },
    },
    {
      id: 'title',
      type: 'text',
      text: '两种 Agent，两种协作方式',
      textStyle: 'display',
      role: 'title',
      align: 'center',
      frame: { x: 80, y: 64, width: 800, height: 60 },
    },
    {
      id: 'rule',
      type: 'rect',
      fill: 'accent',
      radius: 'pill',
      role: 'decoration',
      frame: { x: 440, y: 136, width: 80, height: 3 },
    },
    {
      id: 'compare',
      type: 'node-instance',
      definition: 'comparison',
      inputs: {
        leftTitle: '只会回答',
        rightTitle: '会动手做事',
        leftPoints: ['等指令', '单轮输出', '没有工具'],
        rightPoints: ['主动执行', '多步协作', '能调工具'],
      },
      frame: { x: 80, y: 168, width: 800, height: 304 },
    },
    {
      id: 'closing',
      type: 'text',
      text: '区别不在模型，而在有没有工具与反馈闭环。',
      textStyle: 'body',
      role: 'data',
      align: 'center',
      frame: { x: 80, y: 486, width: 800, height: 42 },
    },
  ],
  motions: [
    { id: 'head-in', preset: 'fade-in', target: ['eyebrow', 'title', 'rule'] },
    { id: 'compare-in', preset: 'fade-in', target: 'compare', after: ['title.enter.end'] },
    { id: 'closing-in', preset: 'fade-in', target: 'closing', after: ['compare.enter.end'] },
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
  outDir: 'out/pack-comparison',
  compiler,
});

console.log(`summary: ${result.summary}`);
for (const check of result.checks) console.log(`  ${check.id}: ${check.status} — ${check.message}`);
console.log(
  `artifact: ${result.artifactSummary.artifactCount} artifact(s), `
  + `${result.artifactSummary.elementCount} elements`,
);
console.log(`images: ${result.images.contactSheet} / ${result.images.motionStrip}`);
