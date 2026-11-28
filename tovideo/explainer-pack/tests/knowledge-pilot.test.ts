import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type NodeIntent } from 'semantic-node-compiler';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';

import { createExplainerDefinitionRegistry, explainerPack } from '../src/index.js';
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

describe('knowledge pilot components', () => {
  it('publishes the three definitions with catalog metadata', () => {
    for (const name of ['question-hook', 'concept-card', 'claim-evidence']) {
      const entry = explainerPack.manifest.provides.find((item) => item.name === name);
      expect(entry?.family).toBe('definition');
    }
    const registry = createExplainerDefinitionRegistry();
    expect(registry.get('question-hook').component?.category).toBe('narrative');
    expect(registry.get('concept-card').version).toBe('2');
  });

  it('compiles question-hook with a display question and context', async () => {
    const result = await compiler().compile(component('question-hook', {
      question: '为什么同一句话，两个 AI 的表现完全不同？',
      kicker: '开场问题',
      context: '答案不在模型大小，而在它能否动手做事。',
    }), BASE_CONTEXT);
    expect(result.ok, JSON.stringify(result.diagnostics)).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.scene.elements.map((element) => element.id)).toEqual(
      expect.arrayContaining(['plate', 'panel', 'rail', 'question', 'context']),
    );
    expect(result.artifact.boundary.events.enter).toBeDefined();
  });

  it('compiles concept-card with a term, definition and example chip', async () => {
    const result = await compiler().compile(component('concept-card', {
      term: '语义节点',
      definition: '把设计意图编译成可验证、可复现的动画片段。',
      example: '例：一个指标卡 = 背板 + 色带 + 数字。',
    }), BASE_CONTEXT);
    expect(result.ok, JSON.stringify(result.diagnostics)).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.scene.elements.map((element) => element.id)).toEqual(
      expect.arrayContaining(['panel', 'band', 'term', 'definition', 'example-chip', 'example']),
    );
  });

  it('compiles claim-evidence rows and rejects an empty evidence list', async () => {
    const result = await compiler().compile(component('claim-evidence', {
      claim: '约束不等于丑。',
      evidence: ['曲线可以烤进关键帧', '皮肤是预造资产', '排版有明确层级'],
      source: '— 组件体系试点',
    }), BASE_CONTEXT);
    expect(result.ok, JSON.stringify(result.diagnostics)).toBe(true);
    if (result.ok) {
      expect(result.artifact.scene.elements.map((element) => element.id)).toEqual(
        expect.arrayContaining(['claim', 'evidence-1', 'evidence-2', 'evidence-3', 'source']),
      );
    }

    const empty = await compiler().compile(component('claim-evidence', {
      claim: '缺少证据', evidence: [],
    }), BASE_CONTEXT);
    expect(empty.ok).toBe(false);
  });

  it('compiles in portrait without throwing', async () => {
    const result = await compiler().compile(component('concept-card', {
      term: '竖屏', definition: '同一组件在 9:16 下重新求解，而不是拉伸。',
    }), { ...BASE_CONTEXT, viewport: { width: 540, height: 960 } });
    expect(result.ok, JSON.stringify(result.diagnostics)).toBe(true);
  });
});
