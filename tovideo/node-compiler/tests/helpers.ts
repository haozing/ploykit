import { createNodeCompiler } from '../src/index.js';
import type { SemanticDeclaration, SemanticFamily } from '../src/contract/semantics.js';
import type { RegistrationMetadata } from '../src/registry/versioned.js';
import { PLACEMENT_ANCHORS, SIZE_SCALES } from '../src/contract/vocabulary.js';
import {
  createFakeAssetProvider,
  createFakeMeasurementProvider,
  type FakeAssetDefinition,
} from '../src/testing.js';

export const BASE_CONTEXT = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
} as const;

/**
 * Text overflow is graded by axis and observable loss (stage 0.1/0.2):
 * `TEXT_TRUNCATED` is fatal, `TEXT_OVERFLOW_RECORDED` is a warning ledger.
 * Tests that assert "no text overflow" must cover both codes.
 */
export const TEXT_OVERFLOW_CODES = ['TEXT_TRUNCATED', 'TEXT_OVERFLOW_RECORDED'] as const;

export function isTextOverflow(code: string): boolean {
  return (TEXT_OVERFLOW_CODES as readonly string[]).includes(code);
}

export function makeCompiler(options: {
  assets?: Record<string, FakeAssetDefinition>;
  measurementFail?: boolean;
} = {}) {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider({ assets: options.assets ?? {} }),
      measurements: createFakeMeasurementProvider(options.measurementFail ? { fail: true } : {}),
    },
  });
}

export const DEMO_INTENT = {
  specVersion: '5',
  nodeId: 'comparison-demo',
  style: 'default',
  motionMood: 'normal',
  layout: { mode: 'free' },
  children: [
    {
      id: 'title',
      type: 'text',
      text: '两种渲染方案对比',
      frame: { x: 80, y: 48, width: 800, height: 60 },
      textStyle: 'title',
      role: 'title',
    },
    {
      id: 'card-a',
      type: 'rect',
      frame: { x: 80, y: 160, width: 320, height: 200 },
      fill: '#dbeafe',
      stroke: '#3e7bfa',
      strokeWidth: 2,
      radius: 16,
      role: 'data',
    },
    {
      id: 'label-a',
      type: 'text',
      text: '方案 A：本地确定性求解，逐帧可寻址',
      frame: { x: 104, y: 188, width: 272, height: 60 },
      textStyle: 'label',
      role: 'label',
    },
    {
      id: 'card-b',
      type: 'rect',
      frame: { x: 560, y: 160, width: 320, height: 200 },
      fill: '#dcfce7',
      stroke: '#2f9e44',
      strokeWidth: 2,
      radius: 16,
      role: 'data',
    },
    {
      id: 'label-b',
      type: 'text',
      text: '方案 B：外部后端适配，Artifact 驱动动画',
      frame: { x: 584, y: 188, width: 272, height: 60 },
      textStyle: 'label',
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

/** The same scene expressed with semantics only: no coordinates at all. */
export const SEMANTIC_INTENT = {
  specVersion: '5',
  nodeId: 'semantic-demo',
  children: [
    { id: 'title', type: 'text', text: '两种渲染方案对比', textStyle: 'title', role: 'title' },
    { id: 'card-a', type: 'rect', fill: 'accent', size: { height: 200 }, role: 'data' },
    { id: 'label-a', type: 'text', text: '方案 A：本地确定性求解', textStyle: 'label', role: 'label', place: { within: 'card-a', at: 'top-left', inset: 16 } },
    { id: 'card-b', type: 'rect', fill: 'surface', size: { height: 200 }, role: 'data' },
    { id: 'label-b', type: 'text', text: '方案 B：外部后端适配', textStyle: 'label', role: 'label', place: { within: 'card-b', at: 'top-left', inset: 16 } },
  ],
  relations: [{ id: 'flow', type: 'connect', from: { ref: 'card-a' }, to: { ref: 'card-b' }, avoid: 'important-content' }],
  motions: [
    { id: 'cards', preset: 'fade-in', target: ['card-a', 'card-b'] },
    { id: 'draw', preset: 'draw', target: 'flow', after: ['card-a.enter.end', 'card-b.enter.end'] },
  ],
} as const;

export const MINIMAL_INTENT = {
  specVersion: '5',
  nodeId: 'minimal',
} as const;

/**
 * Layout resolvers own the ordinal size scales and overlay placement anchors
 * they can honor, so their registration metadata must publish those words.
 */
export const LAYOUT_WORD_SEMANTICS: readonly SemanticDeclaration[] = [
  ...SIZE_SCALES.map((name): SemanticDeclaration => ({
    family: 'size',
    name,
    summary: `Ordinal size scale "${name}" resolved by the selected layout algorithm.`,
  })),
  ...PLACEMENT_ANCHORS.map((name): SemanticDeclaration => ({
    family: 'placement',
    name,
    summary: `Overlay placement anchor "${name}" resolved by the selected layout algorithm.`,
  })),
];

/** Minimal registration metadata for a test algorithm; extras declare more words. */
export function registrationMetadata(
  family: SemanticFamily,
  name: string,
  extras: readonly SemanticDeclaration[] = [],
): RegistrationMetadata {
  return {
    semantics: [
      { family, name, summary: `${family} implementation "${name}" registered by a test.` },
      ...extras.map((item) => ({ ...item })),
    ],
  };
}

/** Layout registrations must also publish the size/placement words they honor. */
export function layoutRegistrationMetadata(name: string): RegistrationMetadata {
  return registrationMetadata('layout', name, LAYOUT_WORD_SEMANTICS);
}
