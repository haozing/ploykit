/**
 * A chart-heavy agent-authored segment: three metric cards plus a bar chart.
 *
 * Uses explainer-pack's `metric-card` and the core `bar-chart` definition,
 * with the editorial style and real resvg measurement.
 */
import { createNodeCompiler, type NodeIntent } from 'semantic-node-compiler';
import { createFakeAssetProvider } from 'semantic-node-compiler/testing';
import { editorialDiagramPack } from 'editorial-diagram-pack';
import { explainerPack } from 'explainer-pack';
import { createResvgMeasurementProvider } from 'measurement-resvg';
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
  nodeId: 'segment-agent-dashboard',
  style: 'editorial-mustard',
  layout: { mode: 'free' },
  children: [
    {
      id: 'eyebrow',
      type: 'text',
      text: 'COMPILER METRICS · 01',
      textStyle: 'label',
      role: 'label',
      align: 'center',
      frame: { x: 80, y: 28, width: 800, height: 28 },
    },
    {
      id: 'title',
      type: 'text',
      text: '一周编译质量',
      textStyle: 'display',
      role: 'title',
      align: 'center',
      frame: { x: 80, y: 62, width: 800, height: 58 },
    },
    {
      id: 'rule',
      type: 'rect',
      fill: 'accent',
      radius: 'pill',
      role: 'decoration',
      frame: { x: 440, y: 130, width: 80, height: 3 },
    },
    {
      id: 'metric-success',
      type: 'node-instance',
      definition: 'metric-card',
      inputs: { label: '编译成功率', value: '99.2%', delta: '+0.4%' },
      frame: { x: 80, y: 162, width: 220, height: 160 },
    },
    {
      id: 'metric-latency',
      type: 'node-instance',
      definition: 'metric-card',
      inputs: { label: '平均耗时', value: '1.8s', delta: '-12%' },
      frame: { x: 370, y: 162, width: 220, height: 160 },
    },
    {
      id: 'metric-tests',
      type: 'node-instance',
      definition: 'metric-card',
      inputs: { label: '确定性用例', value: '452', delta: '+48' },
      frame: { x: 660, y: 162, width: 220, height: 160 },
    },
    {
      id: 'chart',
      type: 'node-instance',
      definition: 'bar-chart',
      inputs: {
        values: [42, 58, 51, 73, 66, 81, 74],
        labels: ['一', '二', '三', '四', '五', '六', '日'],
        showValues: false,
      },
      frame: { x: 80, y: 344, width: 800, height: 172 },
    },
  ],
  motions: [
    { id: 'head-in', preset: 'fade-in', target: ['eyebrow', 'title', 'rule'] },
    {
      id: 'cards-in',
      preset: 'fade-in',
      target: ['metric-success', 'metric-latency', 'metric-tests'],
      after: ['title.enter.end'],
    },
    { id: 'chart-in', preset: 'fade-in', target: 'chart', after: ['metric-tests.enter.end'] },
  ],
  timeline: { end: 120 },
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
  outDir: 'out/pack-dashboard',
  compiler,
});

console.log(`summary: ${result.summary}`);
for (const check of result.checks) console.log(`  ${check.id}: ${check.status} — ${check.message}`);
console.log(
  `artifact: ${result.artifactSummary.artifactCount} artifact(s), `
  + `${result.artifactSummary.elementCount} elements`,
);
console.log(`images: ${result.images.contactSheet} / ${result.images.motionStrip}`);
