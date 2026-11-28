/**
 * Icon-bearing agent-authored segment: a 3x2 capability grid with local SVG
 * icons, real assets and real text measurement.
 */
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { createNodeCompiler, type NodeIntent } from 'semantic-node-compiler';
import { createLocalSvgAssets } from 'assets-local-svg';
import {
  CAPABILITY_GRID_ICONS,
  agentExplainerPack,
  capabilityIconAsset,
} from 'agent-explainer-pack';
import { editorialDiagramPack } from 'editorial-diagram-pack';
import { explainerPack } from 'explainer-pack';
import { createResvgMeasurementProvider } from 'measurement-resvg';
import { composeNodePacksWithReport } from 'node-pack-sdk';
import { createTestPackContext } from 'node-pack-sdk/testing';

import { reviewIntent } from '../src/index.js';

const here = dirname(fileURLToPath(import.meta.url));
const icons = resolve(here, '../../agent-explainer-pack/assets/icons');
const assets = createLocalSvgAssets({
  files: Object.fromEntries(
    CAPABILITY_GRID_ICONS.map((icon) => [capabilityIconAsset(icon), resolve(icons, `${icon}.svg`)]),
  ),
});

const packContext = createTestPackContext();
const report = composeNodePacksWithReport(
  [editorialDiagramPack, explainerPack, agentExplainerPack],
  packContext,
);

const compiler = createNodeCompiler({
  services: {
    assets: assets.provider,
    measurements: createResvgMeasurementProvider(),
    algorithms: packContext.algorithms,
    definitions: packContext.definitions,
    shapes: packContext.shapes,
  },
});

const TITLES = ['理解意图', '拆解任务', '调用工具', '观察反馈', '保持确定', '跨宿主交付'];
const DESCRIPTIONS = [
  '把自然语言变成结构化意图',
  '把目标拆成可执行的步骤',
  '在需要时调用外部能力',
  '根据结果继续或修正',
  '同一输入永远同一产物',
  '换宿主不改语义',
];
const GRID_ICONS = ['search', 'edit', 'terminal', 'globe', 'table', 'file'];

const intent: NodeIntent = {
  specVersion: '5',
  nodeId: 'segment-agent-capability-grid',
  style: 'editorial-mustard',
  layout: { mode: 'free' },
  children: [
    {
      id: 'eyebrow',
      type: 'text',
      text: 'AGENT CAPABILITIES · 01',
      textStyle: 'label',
      role: 'label',
      align: 'center',
      frame: { x: 80, y: 28, width: 800, height: 28 },
    },
    {
      id: 'title',
      type: 'text',
      text: '六种能力，组成一个闭环',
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
      id: 'grid',
      type: 'node-instance',
      definition: 'capability-grid',
      inputs: {
        titles: TITLES,
        descriptions: DESCRIPTIONS,
        icons: GRID_ICONS,
      },
      frame: { x: 200, y: 150, width: 560, height: 320 },
    },
    {
      id: 'closing',
      type: 'text',
      text: '从意图到产物，每一步都可验证。',
      textStyle: 'body',
      role: 'data',
      align: 'center',
      frame: { x: 80, y: 490, width: 800, height: 42 },
    },
  ],
  motions: [
    { id: 'head-in', preset: 'fade-in', target: ['eyebrow', 'title', 'rule'] },
    { id: 'grid-in', preset: 'fade-in', target: 'grid', after: ['title.enter.end'] },
    { id: 'closing-in', preset: 'fade-in', target: 'closing', after: ['grid.enter.end'] },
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
  outDir: 'out/pack-grid',
  compiler,
  resolveAsset: assets.resolveAsset,
});

console.log(`summary: ${result.summary}`);
for (const check of result.checks) console.log(`  ${check.id}: ${check.status} — ${check.message}`);
console.log(
  `artifact: ${result.artifactSummary.artifactCount} artifact(s), `
  + `${result.artifactSummary.elementCount} elements, `
  + `${result.artifactSummary.measurement?.id ?? 'unknown'} metrics`,
);
console.log(`images: ${result.images.contactSheet} / ${result.images.motionStrip}`);
