import { describe, expect, it } from 'vitest';

import {
  cardDefinition,
  freeformDefinition,
  NodeDefinitionRegistry,
  type NodeSpec,
  type Outcome,
} from '../src/algorithms.js';
import { DEFAULT_LAYOUT } from '../src/contract/style.js';
import { compileIntent } from '../src/semantic/compile-intent.js';

const STYLE_VERSIONS = { default: '1', 'hand-drawn': 'v1' } as const;

function registry(): NodeDefinitionRegistry {
  const definitions = new NodeDefinitionRegistry();
  definitions.register(freeformDefinition());
  return definitions;
}

function compile(intent: unknown, definitions = registry()): Outcome<NodeSpec> {
  return compileIntent({
    intent,
    definitions,
    defaultDefinition: 'freeform',
    defaultStyleName: 'default',
    styleVersions: STYLE_VERSIONS,
    defaultMotionMood: 'normal',
  });
}

function expectOk(outcome: Outcome<NodeSpec>): NodeSpec {
  if (!outcome.ok) throw new Error(`expected ok, got ${outcome.errors.map((item) => item.code).join(', ')}`);
  return outcome.value;
}

function codes(outcome: Outcome<NodeSpec>): string[] {
  return outcome.diagnostics.map((item) => item.code);
}

const RECT_A = { id: 'a', type: 'rect', size: { width: 40, height: 40 } } as const;
const RECT_B = { id: 'b', type: 'rect', size: { width: 40, height: 40 } } as const;

describe('semantic: defaults and normalization', () => {
  it('最小 Intent 得到规范化 Node Spec', () => {
    const spec = expectOk(compile({ specVersion: '5', nodeId: 'minimal' }));
    expect(spec.specVersion).toBe('5');
    expect(spec.intentSpecVersion).toBe('5');
    expect(spec.definition).toEqual({ name: 'freeform', version: '1' });
    expect(spec.layout).toEqual({ ...DEFAULT_LAYOUT });
    expect(spec.childOrder).toEqual([]);
    expect(spec.elements).toEqual([]);
    expect(spec.relations).toEqual([]);
    expect(spec.motions).toEqual([]);
    expect(spec.style).toEqual({ name: 'default', version: '1' });
    expect(spec.motionMood).toBe('normal');
    expect(spec.inputs).toEqual({});
    expect(spec.timeline.windows).toEqual([]);
  });

  it('补齐元素 role 与语义尺寸默认值', () => {
    const spec = expectOk(compile({
      specVersion: '5',
      nodeId: 'text-node',
      children: [{ id: 't', type: 'text', text: '你好' }],
    }));
    const element = spec.elements[0];
    expect(element?.role).toBe('data');
    expect(element?.size).toBe('auto');
    expect(element?.frame).toBeUndefined();
    expect(element?.content).toEqual({ type: 'text', text: '你好' });
  });

  it('intent.style 覆盖名称，版本来自 Algorithm Set', () => {
    const spec = expectOk(compile({ specVersion: '5', nodeId: 'n', style: 'hand-drawn' }));
    expect(spec.style).toEqual({ name: 'hand-drawn', version: 'v1' });
  });

  it('after/with 被翻译成具名窗口引用', () => {
    const intent = {
      specVersion: '5',
      nodeId: 'n',
      children: [RECT_A, RECT_B],
      relations: [{ id: 'flow', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' } }],
      motions: [
        { id: 'cards', preset: 'fade-in', target: ['a', 'b'] },
        { id: 'draw', preset: 'draw', target: 'flow', after: ['a.enter.end', 'b.enter.end'] },
      ],
    };
    const spec = expectOk(compile(intent));
    const drawWindow = spec.timeline.windows.find((window) => window.id === 'motion.draw');
    expect(drawWindow?.from).toEqual({ op: 'latest', refs: ['motion.cards.end', 'motion.cards.end'] });
    expect(drawWindow?.for).toEqual({ motion: 'draw' });
  });

  it('单个 after 引用直接成为 from 字符串，with 使用 .start', () => {
    const single = expectOk(compile({
      specVersion: '5',
      nodeId: 'n2',
      children: [RECT_A, RECT_B],
      relations: [{ id: 'flow', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' } }],
      motions: [
        { id: 'enter', preset: 'fade-in', target: 'a' },
        { id: 'draw', preset: 'draw', target: 'flow', after: ['a.enter.end'] },
      ],
    }));
    const draw = single.timeline.windows.find((window) => window.id === 'motion.draw');
    expect(draw?.from).toBe('motion.enter.end');

    const withMotion = expectOk(compile({
      specVersion: '5',
      nodeId: 'n3',
      children: [RECT_A, RECT_B],
      motions: [
        { id: 'base', preset: 'fade-in', target: 'a' },
        { id: 'second', preset: 'fade-in', target: 'b', with: ['a.enter'] },
      ],
    }));
    const second = withMotion.timeline.windows.find((window) => window.id === 'motion.second');
    expect(second?.from).toBe('motion.base.start');
  });

  it('元素即使没有入场动效也有默认 enter 瞬时事件', () => {
    const spec = expectOk(compile({
      specVersion: '5',
      nodeId: 'n',
      children: [RECT_A, RECT_B],
      relations: [{ id: 'flow', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' } }],
      motions: [{ id: 'draw', preset: 'draw', target: 'flow', after: ['a.enter'] }],
    }));
    expect(spec.timeline.instants).toContainEqual({ id: 'event.a.enter', at: 0 });
    expect(spec.timeline.instants).toContainEqual({ id: 'event.b.enter', at: 0 });
    const draw = spec.timeline.windows.find((window) => window.id === 'motion.draw');
    expect(draw?.from).toBe('event.a.enter');
  });
});

describe('semantic: structural errors', () => {
  it('拒绝未知字段、未知版本和非对象输入', () => {
    expect(codes(compile({ specVersion: '5', nodeId: 'n', extra: true }))).toContain('INTENT_UNKNOWN_FIELD');
    expect(codes(compile({ specVersion: '1', nodeId: 'n' }))).toContain('INTENT_UNSUPPORTED_VERSION');
    expect(codes(compile(null))).toContain('INTENT_TYPE');
  });

  it('拒绝重复 id 与未知引用', () => {
    expect(codes(compile({
      specVersion: '5',
      nodeId: 'n',
      children: [RECT_A, { ...RECT_A }],
    }))).toContain('DUPLICATE_ID');

    expect(codes(compile({
      specVersion: '5',
      nodeId: 'n',
      children: [RECT_A],
      relations: [{ id: 'flow', type: 'connect', from: { ref: 'a' }, to: { ref: 'ghost' } }],
    }))).toContain('UNKNOWN_REFERENCE');
  });

  it('拒绝非法锚点、布局逃逸口混用和未知元素类型', () => {
    expect(codes(compile({
      specVersion: '5',
      nodeId: 'n',
      children: [RECT_A, RECT_B],
      relations: [{ id: 'flow', type: 'connect', from: { ref: 'a', anchor: 'middle' }, to: { ref: 'b' } }],
    }))).toContain('INTENT_ENUM');

    expect(codes(compile({
      specVersion: '5',
      nodeId: 'n',
      children: [{ id: 'r', type: 'rect', frame: { x: 0, y: 0, width: 10, height: 10 } }],
    }))).toContain('LAYOUT_FRAME_NOT_ALLOWED');

    expect(codes(compile({
      specVersion: '5',
      nodeId: 'n',
      layout: { mode: 'free' },
      children: [{ id: 'r', type: 'rect' }],
    }))).toContain('LAYOUT_FRAME_REQUIRED');

    expect(codes(compile({
      specVersion: '5',
      nodeId: 'n',
      children: [{ id: 'tri', type: 'triangle' }],
    }))).toContain('UNSUPPORTED_CHILD_KIND');
  });

  it('拒绝任意 CSS 与 URL 作为 paint', () => {
    for (const fill of ['url(https://example.invalid/x.svg)', 'var(--x)', 'red; background:url(x)', '#12']) {
      const outcome = compile({
        specVersion: '5',
        nodeId: 'n',
        children: [{ id: 'r', type: 'rect', fill }],
      });
      expect(codes(outcome), fill).toContain('INTENT_PAINT_INVALID');
    }
  });

  it('非 JSON 的子实例 inputs 被统一拒绝', () => {
    const definitions = new NodeDefinitionRegistry();
    definitions.register(freeformDefinition());
    definitions.register(cardDefinition());
    const outcome = compile({
      specVersion: '5',
      nodeId: 'n',
      children: [{
        id: 'card-a',
        type: 'node-instance',
        definition: 'card',
        inputs: { title: 'ok', callback: () => 1 },
        size: { width: 100, height: 80 },
      }],
    }, definitions);
    expect(outcome.ok).toBe(false);
    expect(codes(outcome)).toContain('INTENT_NON_SERIALIZABLE');
    expect(outcome.ok ? '' : outcome.errors[0]?.path).toBe('$.children[0].inputs.callback');
  });

  it('node-instance 必须是已注册且可实例化的定义', () => {
    const unknown = compile({
      specVersion: '5',
      nodeId: 'n',
      children: [{ id: 'card-a', type: 'node-instance', definition: 'missing', size: { width: 100, height: 80 } }],
    });
    expect(codes(unknown)).toContain('DEFINITION_NOT_FOUND');

    const notInstantiable = compile({
      specVersion: '5',
      nodeId: 'n',
      children: [{ id: 'card-a', type: 'node-instance', definition: 'freeform', size: { width: 100, height: 80 } }],
    });
    expect(codes(notInstantiable)).toContain('DEFINITION_NOT_INSTANTIABLE');
  });

  it('可实例化定义被规范化为 SpecInstance 并生成 enter 占位事件', () => {
    const definitions = new NodeDefinitionRegistry();
    definitions.register(freeformDefinition());
    definitions.register(cardDefinition());
    const outcome = compile({
      specVersion: '5',
      nodeId: 'parent',
      children: [{
        id: 'card-a',
        type: 'node-instance',
        definition: 'card',
        inputs: { title: '方案 A' },
        size: { width: 200, height: 120 },
        windowOffset: 10,
      }],
    }, definitions);
    const spec = expectOk(outcome);
    expect(spec.instances).toEqual([{
      id: 'card-a',
      definition: { name: 'card', version: '1' },
      size: { width: 200, height: 120 },
      frameOffset: 10,
      inputs: { title: '方案 A' },
    }]);
    expect(spec.childOrder).toEqual(['card-a']);
    expect(spec.timeline.instants).toContainEqual({ id: 'instance.card-a.enter.start', at: 0 });
    expect(spec.timeline.instants).toContainEqual({ id: 'instance.card-a.enter.end', at: 0 });
  });

  it('根定义不接受嵌套实例时报 DEFINITION_INSTANCES_NOT_ACCEPTED', () => {
    const definitions = new NodeDefinitionRegistry();
    definitions.register(freeformDefinition());
    definitions.register(cardDefinition());
    const outcome = compile({
      specVersion: '5',
      nodeId: 'card-root',
      definition: 'card',
      inputs: { title: '父卡片' },
      children: [{
        id: 'inner',
        type: 'node-instance',
        definition: 'card',
        inputs: { title: '内层卡片' },
        size: { width: 120, height: 80 },
      }],
    }, definitions);
    expect(outcome.ok).toBe(false);
    expect(codes(outcome)).toContain('DEFINITION_INSTANCES_NOT_ACCEPTED');
    expect(outcome.diagnostics.find((item) => item.code === 'DEFINITION_INSTANCES_NOT_ACCEPTED')?.path).toBe('$.children[0]');
  });

  it('freeform 根定义保持开放，允许嵌套实例', () => {
    const definitions = new NodeDefinitionRegistry();
    definitions.register(freeformDefinition());
    definitions.register(cardDefinition());
    const spec = expectOk(compile({
      specVersion: '5',
      nodeId: 'freeform-root',
      children: [{
        id: 'card-a',
        type: 'node-instance',
        definition: 'card',
        inputs: { title: '卡片' },
        size: { width: 100, height: 80 },
      }],
    }, definitions));
    expect(spec.instances).toHaveLength(1);
  });

  it('placement.within 只能引用更早声明的兄弟', () => {
    const unknown = compile({
      specVersion: '5',
      nodeId: 'n',
      children: [{ id: 'a', type: 'text', text: 'x', place: { within: 'ghost' } }],
    });
    expect(codes(unknown)).toContain('PLACEMENT_REF_UNKNOWN');

    const forward = compile({
      specVersion: '5',
      nodeId: 'n',
      children: [
        { id: 'a', type: 'text', text: 'x', place: { within: 'b' } },
        { id: 'b', type: 'rect', size: { width: 100, height: 100 } },
      ],
    });
    expect(codes(forward)).toContain('PLACEMENT_ORDER_INVALID');
  });

  it('窗口必须恰好指定 from/until/for 中的两个', () => {
    expect(codes(compile({
      specVersion: '5',
      nodeId: 'n',
      timeline: { windows: [{ id: 'w', from: 0 }] },
    }))).toContain('TEMPORAL_WINDOW_ARITY');
  });

  it('motion 的 after 与 with 不能同时出现', () => {
    expect(codes(compile({
      specVersion: '5',
      nodeId: 'n',
      children: [RECT_A],
      motions: [{ preset: 'fade-in', target: 'a', after: ['a.enter'], with: ['a.enter'] }],
    }))).toContain('MOTION_AMBIGUOUS_TIMING');
  });

  it('draw 只能指向关系，fade-in 只能指向元素', () => {
    expect(codes(compile({
      specVersion: '5',
      nodeId: 'n',
      children: [RECT_A],
      motions: [{ preset: 'draw', target: 'a' }],
    }))).toContain('MOTION_TARGET_KIND');
  });

  it('未知时间引用报错', () => {
    expect(codes(compile({
      specVersion: '5',
      nodeId: 'n',
      children: [RECT_A],
      motions: [{ preset: 'fade-in', target: 'a', after: ['ghost.enter.end'] }],
    }))).toContain('UNKNOWN_REFERENCE');
  });
});

describe('semantic: definition inputs', () => {
  function definitionRegistry(): NodeDefinitionRegistry {
    const definitions = new NodeDefinitionRegistry();
    definitions.register({
      ...freeformDefinition(),
      name: 'card',
      inputs: {
        properties: {
          tone: { type: 'string', required: true, enum: ['warm', 'cool'] },
          weight: { type: 'number', minimum: 1, maximum: 10 },
        },
        additionalProperties: false,
      },
    });
    return definitions;
  }

  it('校验 required、enum、未知字段和数值范围', () => {
    const missing = compile({ specVersion: '5', nodeId: 'n', definition: 'card' }, definitionRegistry());
    expect(codes(missing)).toContain('DEFINITION_MISSING_INPUT');

    const unknown = compile({ specVersion: '5', nodeId: 'n', definition: 'card', inputs: { tone: 'warm', extra: 1 } }, definitionRegistry());
    expect(codes(unknown)).toContain('DEFINITION_UNKNOWN_INPUT');

    const wrongEnum = compile({ specVersion: '5', nodeId: 'n', definition: 'card', inputs: { tone: 'hot' } }, definitionRegistry());
    expect(codes(wrongEnum)).toContain('DEFINITION_INPUT_ENUM');

    const outOfRange = compile({ specVersion: '5', nodeId: 'n', definition: 'card', inputs: { tone: 'warm', weight: 99 } }, definitionRegistry());
    expect(codes(outOfRange)).toContain('DEFINITION_INPUT_RANGE');
  });
});

describe('semantic: solver boundary', () => {
  it('语义层不判断可视可行性：越界元素交给布局求解器', () => {
    const outcome = compile({
      specVersion: '5',
      nodeId: 'n',
      layout: { mode: 'free' },
      children: [{ id: 'far', type: 'rect', frame: { x: 5000, y: 5000, width: 10, height: 10 } }],
    });
    expect(outcome.ok).toBe(true);
    expect(codes(outcome)).not.toContain('SPATIAL_ELEMENT_OUTSIDE');
  });
});
