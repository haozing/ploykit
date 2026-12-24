import { describe, expect, it } from 'vitest';

import { CAPABILITIES, createDefaultDefinitionRegistry } from '../src/algorithms.js';
import { artifactHash } from '../src/artifacts.js';
import { DEFAULT_ALGORITHM_SET_VERSION, INTENT_SPEC_VERSION } from '../src/contract/version.js';
import { createNodeCompiler, type CompileResult } from '../src/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';

const CHART_CONTEXT = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: DEFAULT_ALGORITHM_SET_VERSION,
  seed: 42,
} as const;

const FRAME = { x: 0, y: 0, width: 600, height: 300 } as const;

function makeCompiler() {
  const definitions = createDefaultDefinitionRegistry();
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      definitions,
    },
  });
}

function parentIntent(
  definition: string,
  inputs: Record<string, unknown>,
  frame: { x: number; y: number; width: number; height: number } = FRAME,
) {
  return {
    specVersion: INTENT_SPEC_VERSION,
    nodeId: 'chart-parent',
    layout: { mode: 'free' },
    children: [
      { id: 'chart', type: 'node-instance', definition, inputs, frame },
    ],
  };
}

async function compileChart(
  definition: string,
  inputs: Record<string, unknown>,
  frame: { x: number; y: number; width: number; height: number } = FRAME,
  compiler = makeCompiler(),
): Promise<CompileResult> {
  return compiler.compile(parentIntent(definition, inputs, frame), CHART_CONTEXT);
}

function expectOk(result: CompileResult): Extract<CompileResult, { ok: true }> {
  if (!result.ok) {
    throw new Error(`expected ok, got ${result.errors.map((item) => `${item.code}:${item.path}`).join(', ')}`);
  }
  return result;
}

function errorCodes(result: CompileResult): string[] {
  if (result.ok) throw new Error('expected a failed compile');
  return result.errors.map((item) => item.code);
}

function childArtifact(result: CompileResult) {
  const ok = expectOk(result);
  const bundle = ok.children[0];
  if (bundle === undefined) throw new Error('expected one child bundle');
  return bundle.artifact;
}

function insideViewport(
  frame: { x: number; y: number; width: number; height: number },
  viewport: { width: number; height: number },
): void {
  expect(frame.x).toBeGreaterThanOrEqual(0);
  expect(frame.y).toBeGreaterThanOrEqual(0);
  expect(frame.width).toBeGreaterThan(0);
  expect(frame.height).toBeGreaterThan(0);
  expect(frame.x + frame.width).toBeLessThanOrEqual(viewport.width);
  expect(frame.y + frame.height).toBeLessThanOrEqual(viewport.height);
}

describe('bar-chart@1', () => {
  it('draws one bar per value with ascending heights, value labels and category labels', async () => {
    const result = await compileChart('bar-chart', {
      values: [10, 20, 30, 40],
      labels: ['A', 'B', 'C', 'D'],
      showValues: true,
    });
    const child = childArtifact(result);

    expect(child.scene.viewport).toEqual({ width: 600, height: 300 });
    expect(child.scene.elements.map((element) => element.id)).toEqual([
      'bar-0', 'bar-1', 'bar-2', 'bar-3',
      'bar-value-0', 'bar-value-1', 'bar-value-2', 'bar-value-3',
      'bar-label-0', 'bar-label-1', 'bar-label-2', 'bar-label-3',
    ]);

    const bars = child.scene.elements.filter((element) => element.kind === 'rect');
    expect(bars.map((bar) => bar.id)).toEqual(['bar-0', 'bar-1', 'bar-2', 'bar-3']);
    const heights = bars.map((bar) => bar.frame.height);
    expect(heights.slice(1).every((height, index) => height > (heights[index] as number))).toBe(true);
    for (const bar of bars) insideViewport(bar.frame, child.scene.viewport);

    const valueTexts = child.scene.elements.filter((element) => element.id.startsWith('bar-value-'));
    expect(valueTexts.map((element) => (element.content?.type === 'text' ? element.content.text : undefined))).toEqual([
      '10',
      '20',
      '30',
      '40',
    ]);
    const categoryTexts = child.scene.elements.filter((element) => element.id.startsWith('bar-label-'));
    expect(categoryTexts.map((element) => (element.content?.type === 'text' ? element.content.text : undefined))).toEqual([
      'A',
      'B',
      'C',
      'D',
    ]);
  });

  it('uses the accent token by default and the caller paint when supplied', async () => {
    const child = childArtifact(await compileChart('bar-chart', { values: [1, 2] }));
    const bars = child.scene.elements.filter((element) => element.kind === 'rect');
    expect(bars.map((bar) => bar.style.fill)).toEqual(['#3e7bfa', '#3e7bfa']);

    const painted = childArtifact(await compileChart('bar-chart', { values: [1, 2], accent: 'muted' }));
    const paintedBars = painted.scene.elements.filter((element) => element.kind === 'rect');
    expect(paintedBars.map((bar) => bar.style.fill)).toEqual(['#9aa5b1', '#9aa5b1']);
  });

  it('ellipsizes long category labels even when bars are wide', async () => {
    // 540px / 4 bars -> ~131px per bar. A long CJK label would wrap to a
    // second line, but the 24px label band only holds one; it must ellipsize.
    const result = await compileChart(
      'bar-chart',
      { values: [10, 20, 30, 40], labels: ['很长的分类标签甲', '很长的分类标签乙', '很长的分类标签丙', '很长的分类标签丁'] },
      { x: 0, y: 0, width: 540, height: 540 },
    );
    const child = childArtifact(result);
    const labels = child.scene.elements.filter((element) => element.id.startsWith('bar-label-'));
    expect(labels).toHaveLength(4);
    for (const label of labels) {
      expect(label.content?.type).toBe('text');
      if (label.content?.type === 'text') {
        expect(label.content.lines).toHaveLength(1);
        expect(label.content.text.endsWith('…')).toBe(true);
      }
    }
    expect(child.diagnostics.filter((item) => item.code === 'TEXT_TRUNCATED')).toEqual([]);
  });

  it('rejects a missing values input', async () => {
    const result = await compileChart('bar-chart', {});
    expect(result.ok).toBe(false);
    expect(errorCodes(result)).toContain('DEFINITION_MISSING_INPUT');
  });

  it('rejects more than 24 values with an arity diagnostic', async () => {
    const values = Array.from({ length: 25 }, (_, index) => index + 1);
    const result = await compileChart('bar-chart', { values });
    expect(errorCodes(result)).toContain('DEFINITION_INPUT_ARITY');
  });

  it('rejects a string inside the values array', async () => {
    const result = await compileChart('bar-chart', { values: [1, 'two', 3] });
    expect(errorCodes(result)).toContain('DEFINITION_INPUT_TYPE');
  });

  it('rejects a negative value with a range diagnostic', async () => {
    const result = await compileChart('bar-chart', { values: [1, -2, 3] });
    expect(errorCodes(result)).toContain('DEFINITION_INPUT_RANGE');
  });

  it('rejects a viewport too small for 24 bars', async () => {
    const values = Array.from({ length: 24 }, (_, index) => index + 1);
    const result = await compileChart('bar-chart', { values }, { x: 0, y: 0, width: 32, height: 16 });
    expect(result.ok).toBe(false);
    expect(errorCodes(result)).toContain('DEFINITION_VIEWPORT_TOO_SMALL');
  });

  it('rejects a labels length that does not match values', async () => {
    const result = await compileChart('bar-chart', { values: [1, 2, 3], labels: ['A', 'B'] });
    expect(result.ok).toBe(false);
    expect(errorCodes(result)).toContain('DEFINITION_INPUT_MISMATCH');
  });
});

describe('sparkline@1', () => {
  it('draws a two-point path inside its viewport', async () => {
    const result = await compileChart(
      'sparkline',
      { values: [0, 10] },
      { x: 0, y: 0, width: 400, height: 100 },
    );
    const child = childArtifact(result);

    expect(child.scene.elements).toHaveLength(1);
    const element = child.scene.elements[0];
    expect(element?.id).toBe('sparkline');
    expect(element?.content?.type).toBe('path');
    if (element?.content?.type !== 'path') return;

    expect(element.content.points).toHaveLength(2);
    expect(element.content.closed).toBe(false);
    expect(element.content.points[0]).toEqual({ x: 8, y: 92 });
    expect(element.content.points[1]).toEqual({ x: 392, y: 8 });
    for (const point of element.content.points) {
      expect(point.x).toBeGreaterThanOrEqual(0);
      expect(point.y).toBeGreaterThanOrEqual(0);
      expect(point.x).toBeLessThanOrEqual(400);
      expect(point.y).toBeLessThanOrEqual(100);
    }
    insideViewport(element?.frame ?? { x: 0, y: 0, width: 0, height: 0 }, child.scene.viewport);
  });

  it('rejects more than 64 samples with an arity diagnostic', async () => {
    const values = Array.from({ length: 65 }, (_, index) => index);
    const result = await compileChart('sparkline', { values });
    expect(errorCodes(result)).toContain('DEFINITION_INPUT_ARITY');
  });

  it('rejects an item outside the declared range', async () => {
    const result = await compileChart('sparkline', { values: [0, 1e6 + 1] });
    expect(errorCodes(result)).toContain('DEFINITION_INPUT_RANGE');
  });
});

describe('chart component capabilities', () => {
  it('bar chart requires rect/text/text-metrics and no capability outside the protocol', async () => {
    const result = await compileChart('bar-chart', {
      values: [10, 20, 30, 40],
      labels: ['A', 'B', 'C', 'D'],
      showValues: true,
    });
    const artifact = expectOk(result).artifact;
    expect(artifact.requirements).toContain('rect');
    expect(artifact.requirements).toContain('text');
    expect(artifact.requirements).toContain('text-metrics');
    expect(artifact.requirements).not.toContain('svg-path');
    for (const requirement of artifact.requirements) {
      expect(CAPABILITIES).toContain(requirement);
    }
  });

  it('sparkline requires svg-path and no capability outside the protocol', async () => {
    const result = await compileChart('sparkline', { values: [1, 2, 3] });
    const artifact = expectOk(result).artifact;
    expect(artifact.requirements).toContain('svg-path');
    expect(artifact.requirements).not.toContain('rect');
    for (const requirement of artifact.requirements) {
      expect(CAPABILITIES).toContain(requirement);
    }
  });
});

describe('chart component determinism', () => {
  it('compiles the same inputs twice into identical child artifact hashes', async () => {
    const compiler = makeCompiler();
    const intent = parentIntent('bar-chart', {
      values: [3, 1, 4, 1, 5, 9, 2, 6],
      labels: ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h'],
      showValues: true,
      accent: 'accent',
    });

    const first = expectOk(await compiler.compile(intent, CHART_CONTEXT));
    const second = expectOk(await compiler.compile(intent, CHART_CONTEXT));
    const firstChild = first.children[0]?.artifact;
    const secondChild = second.children[0]?.artifact;
    expect(firstChild).toBeDefined();
    expect(secondChild).toBeDefined();
    if (!firstChild || !secondChild) return;
    expect(artifactHash(secondChild)).toBe(artifactHash(firstChild));

    const sparkIntent = parentIntent('sparkline', { values: [1, 2, 3, 4] }, FRAME);
    const sparkFirst = expectOk(await compiler.compile(sparkIntent, CHART_CONTEXT));
    const sparkSecond = expectOk(await compiler.compile(sparkIntent, CHART_CONTEXT));
    const sparkA = sparkFirst.children[0]?.artifact;
    const sparkB = sparkSecond.children[0]?.artifact;
    expect(sparkA).toBeDefined();
    expect(sparkB).toBeDefined();
    if (!sparkA || !sparkB) return;
    expect(artifactHash(sparkB)).toBe(artifactHash(sparkA));
  });
});

/**
 * Label bands follow the caption the style resolves (type scale, visual review
 * 2026-12-05). The bands and the per-character reservation were tuned for an
 * 18px caption; a larger caption — the host's type scale on a 1080p canvas —
 * takes a band that holds its line box and reserves its own em per character.
 * A caption up to the reference keeps the reference numbers, so nothing
 * compiled before changes.
 */
describe('bar-chart label bands follow the caption the style resolves', () => {
  const LABELED = parentIntent('bar-chart', {
    values: [10, 20, 30, 40],
    labels: ['一月', '二月', '三月', '四月'],
    showValues: true,
  });
  const overflowCodes = (diagnostics: Array<{ code: string }>): string[] =>
    diagnostics.filter((item) => item.code === 'TEXT_TRUNCATED' || item.code === 'TEXT_OVERFLOW_RECORDED').map((item) => item.code);

  it('keeps the 24px reference bands for a caption up to the reference em', async () => {
    const child = childArtifact(await makeCompiler().compile(LABELED, CHART_CONTEXT));
    const value = child.scene.elements.find((item) => item.id === 'bar-value-0');
    const label = child.scene.elements.find((item) => item.id === 'bar-label-0');
    expect(value?.frame.height).toBe(24);
    expect(label?.frame.height).toBe(24);
    expect(label?.frame.y).toBe(FRAME.height - 8 - 24);
    expect(overflowCodes(child.diagnostics)).toEqual([]);
  });

  it('widens both bands to the caption line box under a type scale, with no truncation', async () => {
    const child = childArtifact(await makeCompiler().compile(LABELED, { ...CHART_CONTEXT, typeScale: 2 }));
    // caption 16 -> 32px; its line box is 32 x 1.4 = 44.8px.
    const band = Math.ceil(32 * 1.4);
    expect(band).toBe(45);
    for (const id of ['bar-value-0', 'bar-label-0']) {
      const element = child.scene.elements.find((item) => item.id === id);
      expect(element?.style.fontSize).toBe(32);
      expect(element?.frame.height).toBe(band);
    }
    const label = child.scene.elements.find((item) => item.id === 'bar-label-0');
    expect(label?.frame.y).toBe(FRAME.height - 8 - band);
    const plotTop = child.scene.elements.find((item) => item.id === 'bar-0')?.frame;
    expect(plotTop).toBeDefined();
    expect(overflowCodes(child.diagnostics)).toEqual([]);
  });

  it('reserves the caption em per character when ellipsizing a narrow bar', async () => {
    // 8 bars in 600px -> 73px per bar: 4 characters at the reference em, 2 at 32px.
    const intent = parentIntent('bar-chart', {
      values: [1, 2, 3, 4, 5, 6, 7, 8],
      labels: ['十一月', '十二月', '一月', '二月', '三月', '四月', '五月', '六月'],
    });
    const textOf = (artifact: ReturnType<typeof childArtifact>, id: string): string | undefined => {
      const element = artifact.scene.elements.find((item) => item.id === id);
      return element?.content?.type === 'text' ? element.content.text : undefined;
    };
    const reference = childArtifact(await makeCompiler().compile(intent, CHART_CONTEXT));
    expect(textOf(reference, 'bar-label-0')).toBe('十一月');
    const scaled = childArtifact(await makeCompiler().compile(intent, { ...CHART_CONTEXT, typeScale: 2 }));
    expect(textOf(scaled, 'bar-label-0')).toBe('十…');
    expect(overflowCodes(scaled.diagnostics)).toEqual([]);
  });
});
