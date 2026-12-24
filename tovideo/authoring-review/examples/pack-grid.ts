/**
 * Icon-bearing agent-authored segment: a 3x2 capability grid with local SVG
 * icons, real assets and real text measurement.
 *
 * Every asset and definition comes from the in-repo open vocabulary
 * (`explainer-pack` / `editorial-diagram-pack`); vertical packs are not part of
 * this repository.
 */
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { createNodeCompiler, type NodeIntent } from 'semantic-node-compiler';
import { createLocalSvgAssets } from 'assets-local-svg';
import { editorialDiagramPack } from 'editorial-diagram-pack';
import { explainerPack } from 'explainer-pack';
import { createResvgMeasurementProvider } from 'measurement-resvg';
import { composeNodePacksWithReport } from 'node-pack-sdk';
import { createTestPackContext } from 'node-pack-sdk/testing';

import { reviewIntent } from '../src/index.js';

const here = dirname(fileURLToPath(import.meta.url));
const GRID_ICONS = ['search', 'edit', 'terminal', 'globe', 'table', 'file'];
const assets = createLocalSvgAssets({
  files: Object.fromEntries(
    GRID_ICONS.map((icon) => [`icon-${icon}.svg`, resolve(here, 'assets/icons', `${icon}.svg`)]),
  ),
});

const packContext = createTestPackContext();
const report = composeNodePacksWithReport([editorialDiagramPack, explainerPack], packContext);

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
  '自然语言变结构化意图',
  '目标拆成可执行步骤',
  '按需调用外部能力',
  '根据结果继续修正',
  '同一输入同一产物',
  '换宿主不改语义',
];

const CELL_WIDTH = 220;
const CELL_HEIGHT = 140;
const CELL_GAP_X = 24;
const CELL_GAP_Y = 24;
const GRID_LEFT = 126;
const GRID_TOP = 160;
const CELL_IDS = GRID_ICONS.flatMap((_, index) => [
  `cell-${index + 1}-card`,
  `cell-${index + 1}-icon`,
  `cell-${index + 1}-title`,
  `cell-${index + 1}-desc`,
]);

const gridChildren: NonNullable<NodeIntent['children']> = GRID_ICONS.flatMap((icon, index) => {
  const column = index % 3;
  const row = Math.floor(index / 3);
  const x = GRID_LEFT + column * (CELL_WIDTH + CELL_GAP_X);
  const y = GRID_TOP + row * (CELL_HEIGHT + CELL_GAP_Y);
  return [
    {
      id: `cell-${index + 1}-card`,
      type: 'rect' as const,
      fill: 'surface' as const,
      radius: 12,
      role: 'data' as const,
      frame: { x, y, width: CELL_WIDTH, height: CELL_HEIGHT },
    },
    {
      id: `cell-${index + 1}-icon`,
      type: 'image' as const,
      asset: `icon-${icon}.svg`,
      fit: 'contain' as const,
      role: 'decoration' as const,
      frame: { x: x + 18, y: y + 18, width: 40, height: 40 },
    },
    {
      id: `cell-${index + 1}-title`,
      type: 'text' as const,
      text: TITLES[index] as string,
      textStyle: 'label' as const,
      role: 'title' as const,
      frame: { x: x + 70, y: y + 24, width: CELL_WIDTH - 88, height: 28 },
    },
    {
      id: `cell-${index + 1}-desc`,
      type: 'text' as const,
      text: DESCRIPTIONS[index] as string,
      textStyle: 'caption' as const,
      role: 'data' as const,
      frame: { x: x + 18, y: y + 82, width: CELL_WIDTH - 36, height: 44 },
    },
  ];
});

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
    ...gridChildren,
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
    { id: 'grid-in', preset: 'fade-in', target: CELL_IDS, after: ['title.enter.end'] },
    { id: 'closing-in', preset: 'fade-in', target: 'closing', after: ['cell-6-card.enter.end'] },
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
