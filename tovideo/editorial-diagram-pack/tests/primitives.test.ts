import { describe, expect, it } from 'vitest';

import type { NodeArtifact, NodeCompiler, NodeContext, NodeIntent } from 'semantic-node-compiler';
import { createNodeCompiler } from 'semantic-node-compiler';
import type { ExpandedStyle, NodeDefinition } from 'semantic-node-compiler/algorithms';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';
import type { NodeExtensionPack } from 'node-pack-sdk';
import { composeNodePacksWithReport } from 'node-pack-sdk';
import { createTestPackContext } from 'node-pack-sdk/testing';

import {
  EDITORIAL_DEFINITION_NAMES,
  EDITORIAL_RELATION_ALGORITHMS,
  EDITORIAL_STYLE_VERSIONS,
  editorialDiagramPack,
  splitColumns,
} from '../src/index.js';

const BASE_CONTEXT: NodeContext = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'node-packs@1',
  seed: 42,
};

function setup(extraPacks: readonly NodeExtensionPack[] = []) {
  const context = createTestPackContext();
  const report = composeNodePacksWithReport([editorialDiagramPack, ...extraPacks], context);
  const compiler = createNodeCompiler({
    services: {
      assets: createFakeAssetProvider({
        assets: {
          globe: { mimeType: 'image/svg+xml', intrinsicSize: { width: 64, height: 64 } },
        },
      }),
      measurements: createFakeMeasurementProvider(),
      algorithms: context.algorithms,
      definitions: context.definitions,
      shapes: context.shapes,
    },
  });
  return { context, report, compiler };
}

function rootIntent(definition: string, inputs: Record<string, unknown> = {}): NodeIntent {
  return {
    specVersion: '5',
    nodeId: definition,
    definition,
    inputs,
  } as unknown as NodeIntent;
}

async function compileOk(
  compiler: NodeCompiler,
  definition: string,
  inputs: Record<string, unknown> = {},
  context: NodeContext = BASE_CONTEXT,
): Promise<NodeArtifact> {
  const result = await compiler.compile(rootIntent(definition, inputs), context);
  if (!result.ok) {
    throw new Error(`expected ${definition} to compile, got ${result.errors.map((item) => item.code).join(', ')}`);
  }
  return result.artifact;
}

type Element = NodeArtifact['scene']['elements'][number];

function elementOf(artifact: NodeArtifact, id: string): Element {
  const element = artifact.scene.elements.find((candidate) => candidate.id === id);
  if (element === undefined) throw new Error(`missing element "${id}"`);
  return element;
}

function textOf(element: Element): Extract<NonNullable<Element['content']>, { type: 'text' }> {
  if (element.content?.type !== 'text') throw new Error(`element "${element.id}" is not text`);
  return element.content;
}

function imageOf(element: Element): Extract<NonNullable<Element['content']>, { type: 'image' }> {
  if (element.content?.type !== 'image') throw new Error(`element "${element.id}" is not an image`);
  return element.content;
}

function inside(inner: { x: number; y: number; width: number; height: number }, outer: { x: number; y: number; width: number; height: number }): boolean {
  return inner.x >= outer.x - 1e-6
    && inner.y >= outer.y - 1e-6
    && inner.x + inner.width <= outer.x + outer.width + 1e-6
    && inner.y + inner.height <= outer.y + outer.height + 1e-6;
}

function expandStyle(context: ReturnType<typeof setup>['context'], name: string): ExpandedStyle {
  const version = context.algorithms.getSet('node-packs@1').selections.style[name];
  if (version === undefined) throw new Error(`style ${name} is not selected`);
  const outcome = context.algorithms.style.get(name, version)({
    styleRef: { name, version },
    motionMood: 'normal',
  });
  if (!outcome.ok) throw new Error(`style ${name} failed to expand`);
  return outcome.value;
}

function channel(value: number): number {
  const normalized = value / 255;
  return normalized <= 0.03928 ? normalized / 12.92 : ((normalized + 0.055) / 1.055) ** 2.4;
}

function luminance(hex: string): number {
  const value = hex.replace('#', '');
  return 0.2126 * channel(Number.parseInt(value.slice(0, 2), 16))
    + 0.7152 * channel(Number.parseInt(value.slice(2, 4), 16))
    + 0.0722 * channel(Number.parseInt(value.slice(4, 6), 16));
}

function contrast(left: string, right: string): number {
  const a = luminance(left);
  const b = luminance(right);
  return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
}

describe('editorial diagram pack: manifest', () => {
  it('declares the six shared definitions, two relations and three styles', () => {
    expect(editorialDiagramPack.manifest.name).toBe('editorial-diagram');
    expect(editorialDiagramPack.manifest.version).toBe('2');
    expect(editorialDiagramPack.manifest.requiredProtocol).toEqual({ intent: '5', artifact: '9' });
    expect(editorialDiagramPack.manifest.provides.map((entry) => `${entry.family}|${entry.name}`)).toEqual([
      ...EDITORIAL_DEFINITION_NAMES.map((name) => `definition|${name}`),
      ...Object.keys(EDITORIAL_RELATION_ALGORITHMS).map((name) => `relation|${name}`),
      ...Object.keys(EDITORIAL_STYLE_VERSIONS).map((name) => `style|${name}`),
    ]);
    expect(EDITORIAL_DEFINITION_NAMES).toEqual([
      'comparison-split', 'flow-node', 'protocol-node', 'capability-card', 'vertical-label', 'icon',
    ]);
    expect(editorialDiagramPack.algorithms).toEqual({
      relation: { 'loop-back': 'v1', 'curved-connect': 'v1' },
      style: { 'editorial-mustard': '1', 'editorial-mcp': '1', 'editorial-product': '1' },
    });
  });

  it('registers through the SDK, extends the composed set and leaves the baseline untouched', () => {
    const { context, report } = setup();

    expect(report.packOrder).toEqual(['editorial-diagram']);
    expect(report.algorithmSetVersion).toBe('node-packs@1');
    for (const name of EDITORIAL_DEFINITION_NAMES) {
      expect(context.definitions.entries().some((entry) => entry.name === name)).toBe(true);
    }
    const composed = context.algorithms.getSet('node-packs@1');
    expect(composed.selections.relation['loop-back']).toBe('v1');
    expect(composed.selections.relation['curved-connect']).toBe('v1');
    expect(composed.selections.style['editorial-mustard']).toBe('1');
    expect(composed.selections.style['editorial-mcp']).toBe('1');
    expect(composed.selections.style['editorial-product']).toBe('1');
    // The baseline composition is extended, never mutated.
    expect(composed.selections.layout['flow-overlay']).toBe('v2');
    expect(
      context.algorithms.getSet('studio-default@4').selections.style['editorial-mustard'],
    ).toBeUndefined();

    const relationSemantics = context.algorithms.relation.entries()
      .filter((entry) => entry.name === 'loop-back' || entry.name === 'curved-connect')
      .map((entry) => entry.metadata.semantics?.[0]);
    expect(relationSemantics).toContainEqual(expect.objectContaining({ family: 'relation', name: 'loop-back' }));
    expect(relationSemantics).toContainEqual(expect.objectContaining({ family: 'relation', name: 'curved-connect' }));
    const styleSemantics = context.algorithms.style.entries()
      .filter((entry) => entry.name.startsWith('editorial-'))
      .map((entry) => entry.metadata.semantics?.[0]);
    expect(styleSemantics).toContainEqual(expect.objectContaining({ family: 'style', name: 'editorial-mustard' }));
  });
});

describe('editorial components: shared definitions', () => {
  it('lets two different composed packs reference the same flow-node definition', async () => {
    const domainPacks = [
      domainPack('agent-like', 'agent-hero-like'),
      domainPack('mcp-like', 'mcp-hub-like'),
    ];
    const { context, report, compiler } = setup(domainPacks);

    expect(report.packOrder).toEqual(['editorial-diagram', 'agent-like', 'mcp-like']);
    expect(context.definitions.entries().filter((definition) => definition.name === 'flow-node')).toHaveLength(1);

    for (const definition of ['agent-hero-like', 'mcp-hub-like']) {
      const artifact = await compileOk(compiler, definition);
      const instance = artifact.scene.instances[0];
      expect(instance?.definition.name).toBe('flow-node');
      expect(instance?.definition.version).toBe('2');
      expect(Object.keys(instance?.boundary.anchors ?? {}).sort()).toEqual(
        ['bottom', 'center', 'left', 'right', 'top'],
      );
    }
  });

  it('splits any viewport into equal, gap-separated columns', () => {
    const left = splitColumns({ width: 960, height: 540 });
    const right = splitColumns({ width: 960, height: 540 });
    expect(left).toEqual(right);
    expect(left.left).toEqual({ x: 0, y: 0, width: 468, height: 540 });
    expect(left.right).toEqual({ x: 492, y: 0, width: 468, height: 540 });

    const padded = splitColumns({ width: 600, height: 300 }, { gap: 40, padding: 20 });
    expect(padded.left).toEqual({ x: 20, y: 20, width: 260, height: 260 });
    expect(padded.right).toEqual({ x: 320, y: 20, width: 260, height: 260 });
    expect(padded.left.x + padded.left.width).toBeLessThan(padded.right.x);

    const framed = splitColumns({ x: 40, y: 30, width: 600, height: 300 }, { gap: 40, padding: 20 });
    expect(framed.left).toEqual({ x: 60, y: 50, width: 260, height: 260 });
    expect(framed.right).toEqual({ x: 360, y: 50, width: 260, height: 260 });
  });

  it('compiles comparison split with titles confined to their columns', async () => {
    const { compiler } = setup();
    const artifact = await compileOk(compiler, 'comparison-split', {
      leftTitle: '聊天机器人',
      rightTitle: 'AI Agent',
    });
    const leftTitle = elementOf(artifact, 'left-title').frame;
    const rightTitle = elementOf(artifact, 'right-title').frame;
    expect(leftTitle.x + leftTitle.width).toBeLessThanOrEqual(468);
    expect(rightTitle.x).toBeGreaterThanOrEqual(492);
    expect(leftTitle.y).toBe(16);
    expect(rightTitle.y).toBe(16);
  });

  it('compiles comparison split without titles', async () => {
    const { compiler } = setup();
    const artifact = await compileOk(compiler, 'comparison-split');
    expect(artifact.scene.elements.map((element) => element.id).sort()).toEqual(['left-panel', 'right-panel']);
  });
});

describe('editorial components: flow-node and protocol-node', () => {
  it('maps flow-node tones to the active style stroke/accent/muted colors', async () => {
    const { context, compiler } = setup();
    const style = expandStyle(context, 'default');
    const cases = [
      ['default', style.tokens.colors.stroke],
      ['accent', style.tokens.colors.accent],
      ['muted', style.tokens.colors.muted],
    ] as const;
    for (const [tone, color] of cases) {
      const artifact = await compileOk(compiler, 'flow-node', { label: '检查', tone });
      const panel = elementOf(artifact, 'panel');
      expect(panel.kind).toBe('path');
      expect(panel.style.stroke).toBe(color);
      expect(panel.style.strokeWidth).toBe(1);
      expect(textOf(elementOf(artifact, 'label')).text).toBe('检查');
      expect(textOf(elementOf(artifact, 'label')).align).toBe('center');
    }
    expect(Object.keys(artifactBoundary(await compileOk(compiler, 'flow-node', { label: '检查' }))).sort())
      .toEqual(['bottom', 'center', 'left', 'right', 'top']);
  });

  it('wraps a long flow-node label without losing content', async () => {
    const { compiler } = setup();
    const label = '这是一个需要换行的很长很长的流程节点标签文本';
    const artifact = await compileOk(compiler, 'flow-node', { label }, {
      ...BASE_CONTEXT,
      viewport: { width: 260, height: 120 },
    });
    const text = textOf(elementOf(artifact, 'label'));
    expect(text.text).toBe(label);
    expect(text.lines.length).toBeGreaterThan(1);
  });

  it('rejects an empty flow-node label in a black-box instance', async () => {
    const { compiler } = setup();
    const result = await compiler.compile(hostWithInstance('flow-node', { label: '   ' }), BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('FLOW_NODE_EMPTY_LABEL');
  });

  it('rejects an unknown flow-node tone through the input schema', async () => {
    const { compiler } = setup();
    const result = await compiler.compile(rootIntent('flow-node', { label: '检查', tone: 'loud' }), BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('DEFINITION_INPUT_ENUM');
  });

  it('renders protocol nodes heavier than flow nodes', async () => {
    const { compiler } = setup();
    const flow = elementOf(await compileOk(compiler, 'flow-node', { label: '应用' }), 'panel');
    const protocol = elementOf(await compileOk(compiler, 'protocol-node', { label: 'MCP' }), 'panel');
    expect(protocol.style.strokeWidth).toBeGreaterThan(flow.style.strokeWidth ?? 0);
    expect(protocol.style.strokeWidth).toBe(2);
  });
});

describe('editorial components: capability-card', () => {
  it('keeps icon, title and description inside the card and wraps long text', async () => {
    const { compiler } = setup();
    const title = '一个非常长的能力卡片标题用来验证自动换行';
    const description = '把网页打开，读取正文，找到真正相关的那一段，再把结果整理成可以复用的摘要内容。';
    const artifact = await compileOk(compiler, 'capability-card', {
      title,
      description,
      iconAsset: 'globe',
    }, {
      ...BASE_CONTEXT,
      viewport: { width: 420, height: 300 },
    });

    const card = elementOf(artifact, 'card');
    expect(card.kind).toBe('path');
    expect(card.frame).toEqual({ x: 0, y: 0, width: 420, height: 300 });

    const icon = elementOf(artifact, 'icon');
    const titleElement = elementOf(artifact, 'title');
    const descriptionElement = elementOf(artifact, 'description');
    expect(imageOf(icon).assetId).toBe('globe');
    expect(imageOf(icon).fit).toBe('contain');
    expect(inside(icon.frame, card.frame)).toBe(true);
    expect(inside(titleElement.frame, card.frame)).toBe(true);
    expect(inside(descriptionElement.frame, card.frame)).toBe(true);

    const titleText = textOf(titleElement);
    const descriptionText = textOf(descriptionElement);
    expect(titleText.text).toBe(title);
    expect(descriptionText.text).toBe(description);
    expect(titleText.lines.length).toBeGreaterThan(1);
    expect(descriptionText.lines.length).toBeGreaterThan(1);
    expect(titleElement.frame.width).toBeLessThanOrEqual(420 - 32 + 1e-6);
  });

  it('keeps a short card readable and rejects an empty title', async () => {
    const { compiler } = setup();
    const artifact = await compileOk(compiler, 'capability-card', {
      title: '读文件',
      description: '把文档打开来看。',
    }, {
      ...BASE_CONTEXT,
      viewport: { width: 320, height: 200 },
    });
    expect(textOf(elementOf(artifact, 'title')).text).toBe('读文件');
    expect(artifact.scene.elements.some((element) => element.id === 'icon')).toBe(false);

    const result = await compiler.compile(hostWithInstance('capability-card', {
      title: '  ',
      description: '说明',
    }), BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('CAPABILITY_CARD_EMPTY_TITLE');
  });
});

describe('editorial components: vertical-label', () => {
  it('splits text into one local text element per character, stacked vertically', async () => {
    const { compiler } = setup();
    const artifact = await compileOk(compiler, 'vertical-label', { text: '循环', align: 'center' });
    const first = elementOf(artifact, 'char-0');
    const second = elementOf(artifact, 'char-1');
    expect(first.kind).toBe('text');
    expect(second.kind).toBe('text');
    expect(textOf(first).text).toBe('循');
    expect(textOf(second).text).toBe('环');
    expect(textOf(first).align).toBe('center');
    expect(first.frame.y + first.frame.height).toBeLessThanOrEqual(second.frame.y + 1e-6);
    expect(artifact.scene.elements.filter((element) => element.kind === 'text')).toHaveLength(2);
  });

  it('supports start alignment and rejects empty or over-long text', async () => {
    const { compiler } = setup();
    const aligned = await compileOk(compiler, 'vertical-label', { text: 'MCP', align: 'start' });
    expect(textOf(elementOf(aligned, 'char-0')).align).toBe('left');

    const empty = await compiler.compile(hostWithInstance('vertical-label', { text: '  ' }), BASE_CONTEXT);
    expect(empty.ok).toBe(false);
    if (!empty.ok) expect(empty.errors.map((item) => item.code)).toContain('VERTICAL_LABEL_EMPTY');

    const tooLong = await compiler.compile(hostWithInstance('vertical-label', {
      text: '一'.repeat(13),
    }), BASE_CONTEXT);
    expect(tooLong.ok).toBe(false);
    if (!tooLong.ok) expect(tooLong.errors.map((item) => item.code)).toContain('VERTICAL_LABEL_TOO_LONG');
  });
});

describe('editorial components: icon', () => {
  it('uses an image plus a tone-colored backdrop, never a raster tint', async () => {
    const { context, compiler } = setup();
    const style = expandStyle(context, 'default');
    const artifact = await compileOk(compiler, 'icon', { asset: 'globe', tone: 'accent' }, {
      ...BASE_CONTEXT,
      viewport: { width: 120, height: 120 },
    });
    const backdrop = elementOf(artifact, 'backdrop');
    const image = elementOf(artifact, 'glyph');
    expect(backdrop.kind).toBe('path');
    expect(backdrop.style.fill).toBe(style.tokens.colors.surface);
    expect(backdrop.style.stroke).toBe(style.tokens.colors.accent);
    expect(imageOf(image).assetId).toBe('globe');
    expect(imageOf(image).fit).toBe('contain');
    expect(image.style.fill).toBeUndefined();
    expect(inside(image.frame, backdrop.frame)).toBe(true);
  });
});

describe('editorial styles', () => {
  it('expands mustard without rough paths and with mustard/success colors', () => {
    const { context } = setup();
    const style = expandStyle(context, 'editorial-mustard');
    expect(style.ref).toEqual({ name: 'editorial-mustard', version: '1' });
    expect(style.profile.visual.stroke).toBe('clean');
    expect(style.profile.visual.typography).toBe('serif');
    expect(style.tokens.textStyles.body.font).toBe('serif');
    expect(style.tokens.colors.background).toBe('#f7f3e8');
    expect(style.tokens.colors.stroke).toBe('#c8a12a');
    expect(style.tokens.colors.accent).toBe('#3f8f5f');
    expect(style.effects.roughPath).toBeUndefined();
    expect(style.effects.lineBoil).toBeUndefined();
    expect(style.capabilities).not.toContain('rough-path');
  });

  it('keeps every editorial palette above WCAG AA text contrast', () => {
    const { context } = setup();
    for (const name of ['editorial-mustard', 'editorial-mcp', 'editorial-product']) {
      const style = expandStyle(context, name);
      expect(contrast(
        style.tokens.colors.text,
        style.tokens.colors.background,
      )).toBeGreaterThanOrEqual(4.5);
    }
    const mcp = expandStyle(context, 'editorial-mcp');
    expect(mcp.tokens.colors.accent).toBe('#2563eb');
    expect(mcp.tokens.colors.background).toBe('#f5f7fb');
    const product = expandStyle(context, 'editorial-product');
    expect(product.tokens.colors.accent).toBe('#0f766e');
    expect(product.profile.visual.stroke).toBe('clean');
  });

  it('applies the mustard style end to end and keeps components structural', async () => {
    const { compiler } = setup();
    const artifact = await compileOk(compiler, 'flow-node', { label: '检查', tone: 'default' }, {
      ...BASE_CONTEXT,
      styleRef: { name: 'editorial-mustard', version: '1' },
    });
    expect(artifact.scene.style.background).toBe('#f7f3e8');
    expect(artifact.scene.style.stroke).toBe('clean');
    expect(artifact.scene.style.roughPath).toBeUndefined();
    expect(artifact.scene.style.lineBoil).toBeUndefined();
    expect(elementOf(artifact, 'panel').style.stroke).toBe('#c8a12a');
  });
});

function artifactBoundary(artifact: NodeArtifact): Record<string, unknown> {
  return artifact.boundary.anchors;
}

function hostWithInstance(definition: string, inputs: Record<string, unknown>, frame = {
  x: 80, y: 80, width: 240, height: 200,
}): NodeIntent {
  return {
    specVersion: '5',
    nodeId: 'host',
    layout: { mode: 'free' },
    children: [{
      id: 'shared',
      type: 'node-instance',
      definition,
      inputs,
      frame,
    }],
    timeline: { end: 30 },
  } as unknown as NodeIntent;
}

function domainPack(packName: string, definitionName: string): NodeExtensionPack {
  const definition: NodeDefinition = {
    name: definitionName,
    version: '1',
    description: `${packName} scene that reuses the shared flow-node definition.`,
    accepts: {
      elements: [],
      relations: [],
      motions: [],
      instances: true,
    },
    inputs: { properties: {}, additionalProperties: false },
    boundary: {
      anchors: ['left', 'right', 'top', 'bottom', 'center'],
      events: ['enter'],
    },
    template: ({ instanceId }) => ({
      specVersion: '5',
      nodeId: instanceId,
      layout: { mode: 'free' },
      children: [{
        id: 'hero',
        type: 'node-instance',
        definition: 'flow-node',
        inputs: { label: '共享的原语' },
        frame: { x: 40, y: 40, width: 180, height: 72 },
      }],
      timeline: { end: 30 },
    } as unknown as NodeIntent),
  };
  return {
    manifest: {
      name: packName,
      version: '1',
      description: `Test domain pack ${packName}.`,
      requiredProtocol: { intent: '5', artifact: '9' },
      provides: [{
        family: 'definition',
        name: definitionName,
        summary: `Domain scene ${definitionName}.`,
      }],
    },
    register(registerContext) {
      registerContext.definitions.register(definition);
    },
  };
}
