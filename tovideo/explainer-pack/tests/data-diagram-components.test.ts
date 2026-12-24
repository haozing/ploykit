import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type NodeIntent } from 'semantic-node-compiler';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';
import { createExplainerDefinitionRegistry } from '../src/index.js';
import { BASE_CONTEXT } from './helpers.js';

function compiler() {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      definitions: createExplainerDefinitionRegistry(),
    },
  });
}

function component(definition: string, inputs: Record<string, unknown>): NodeIntent {
  return { specVersion: '5', nodeId: definition, definition, inputs } as unknown as NodeIntent;
}

describe('explainer data components', () => {
  it('compiles a metric card', async () => {
    const result = await compiler().compile(component('metric-card', {
      label: '转化率',
      value: '34%',
      delta: '+6%',
    }), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.scene.elements.map((element) => element.id)).toEqual(
      expect.arrayContaining(['panel', 'label', 'value', 'delta']),
    );
  });

  it('compiles a line chart from a numeric series', async () => {
    const result = await compiler().compile(component('line-chart', {
      values: [4, 9, 7, 14, 18],
      caption: '增长趋势',
    }), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const line = result.artifact.scene.elements.find((element) => element.id === 'line');
    expect(line?.kind).toBe('path');
    if (line?.content?.type === 'path') expect(line.content.points).toHaveLength(5);
    expect(result.artifact.requirements).toContain('svg-path');
  });

  it('compiles comparison tables and timelines', async () => {
    const table = await compiler().compile(component('comparison-table', {
      headers: ['方案', '成本'],
      rows: ['本地求解 低', '云端渲染 高'],
    }), BASE_CONTEXT);
    expect(table.ok).toBe(true);
    if (table.ok) expect(table.artifact.scene.elements.map((element) => element.id)).toEqual(
      expect.arrayContaining(['headers', 'row-1', 'row-2']),
    );

    const timeline = await compiler().compile(component('timeline', {
      items: ['2024 立项', '2025 上线', '2026 规模化'],
    }), BASE_CONTEXT);
    expect(timeline.ok).toBe(true);
    if (timeline.ok) expect(timeline.artifact.scene.elements.filter((element) => element.id.startsWith('event-'))).toHaveLength(3);
  });

  it('rejects an invalid line series', async () => {
    const result = await compiler().compile(component('line-chart', { values: [1] }), BASE_CONTEXT);
    expect(result.ok).toBe(false);
  });
});

const DIAGRAM_ASSETS = {
  'shot.png': { mimeType: 'image/png', intrinsicSize: { width: 1280, height: 720 } },
};

function diagramCompiler() {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider({ assets: DIAGRAM_ASSETS }),
      measurements: createFakeMeasurementProvider(),
      definitions: createExplainerDefinitionRegistry(),
    },
  });
}

function diagramComponent(definition: string, inputs: Record<string, unknown>): NodeIntent {
  return { specVersion: '5', nodeId: definition, definition, inputs } as unknown as NodeIntent;
}

describe('explainer diagram components', () => {
  it('compiles process steps and flow diagrams', async () => {
    const steps = await diagramCompiler().compile(diagramComponent('process-steps', {
      steps: ['收集', '压缩', '行动'],
    }), BASE_CONTEXT);
    expect(steps.ok).toBe(true);
    if (steps.ok) expect(steps.artifact.scene.elements.filter((element) => element.id.endsWith('-card'))).toHaveLength(3);

    const flow = await diagramCompiler().compile(diagramComponent('flow-diagram', {
      steps: ['输入', '处理', '输出'],
    }), BASE_CONTEXT);
    expect(flow.ok).toBe(true);
    if (flow.ok) expect(flow.artifact.scene.relations).toHaveLength(2);
  });

  it('compiles a two-panel comparison', async () => {
    const result = await diagramCompiler().compile(diagramComponent('comparison', {
      leftTitle: '旧方案',
      rightTitle: '新方案',
      leftPoints: ['手工拼接', '不可寻址'],
      rightPoints: ['语义编排', '逐帧可寻址'],
    }), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.scene.elements.map((element) => element.id)).toEqual(
      expect.arrayContaining(['left-panel', 'right-panel', 'left-title', 'right-title']),
    );
  });

  it('compiles an annotated screenshot with a highlight and a rendered note', async () => {
    const result = await diagramCompiler().compile(diagramComponent('annotated-image', {
      asset: 'shot.png',
      note: '这里就是入口',
    }), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const focus = result.artifact.scene.relations.find((relation) => relation.id === 'focus');
    expect(focus?.parts?.[0]).toMatchObject({ type: 'region', role: 'highlight' });
    // The note is a real text element; the previous callout relation label was
    // not placeable and was dropped by the spatial solver.
    const noteText = result.artifact.scene.elements.find((element) => element.id === 'note-text');
    expect(noteText?.kind).toBe('text');
    expect(noteText?.content).toMatchObject({ type: 'text', text: '这里就是入口' });
    expect(result.artifact.scene.relations.some((relation) => relation.id === 'note')).toBe(false);
    expect(result.diagnostics).toEqual([]);
  });

  it('places the annotated note without spatial warnings across styles and viewports', async () => {
    const note = '截图里的入口就在右下角，点开以后可以看到更多设置和说明。';
    const styles = [
      { name: 'default', version: '1' },
      { name: 'hand-drawn-zh', version: 'v1' },
    ] as const;
    for (const style of styles) {
      for (const viewport of [{ width: 960, height: 540 }, { width: 540, height: 960 }, { width: 720, height: 720 }]) {
        const result = await diagramCompiler().compile(diagramComponent('annotated-image', {
          asset: 'shot.png',
          note,
        }), { ...BASE_CONTEXT, viewport, styleRef: style });
        expect(result.ok, `${style.name} ${viewport.width}x${viewport.height}`).toBe(true);
        if (!result.ok) continue;
        expect(
          result.diagnostics,
          `${style.name} ${viewport.width}x${viewport.height}`,
        ).toEqual([]);
        const noteText = result.artifact.scene.elements.find((element) => element.id === 'note-text');
        if (noteText === undefined) throw new Error('expected note-text');
        expect(noteText.frame.x).toBeGreaterThanOrEqual(0);
        expect(noteText.frame.y).toBeGreaterThanOrEqual(0);
        expect(noteText.frame.x + noteText.frame.width).toBeLessThanOrEqual(viewport.width);
        expect(noteText.frame.y + noteText.frame.height).toBeLessThanOrEqual(viewport.height);
      }
    }
  });
});
