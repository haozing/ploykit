import { describe, expect, it } from 'vitest';

import {
  createConnectResolver,
  createFadeInPreset,
  createFlowOverlayLayoutResolver,
  createTimelineDagResolver,
  createDefaultDefinitionRegistry,
  freeformDefinition,
  NodeDefinitionRegistry,
  SceneError,
  type NodeDefinition,
} from '../src/algorithms.js';
import { artifactHash } from '../src/artifacts.js';
import { AlgorithmRegistrySet } from '../src/registry/algorithm-set.js';
import { RegistryError } from '../src/registry/contracts.js';
import { createDefaultStyleExpander } from '../src/solver/style/default.js';
import { ARTIFACT_PROTOCOL_VERSION, createNodeCompiler } from '../src/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import {
  BASE_CONTEXT,
  DEMO_INTENT,
  layoutRegistrationMetadata,
  makeCompiler,
  registrationMetadata,
} from './helpers.js';

function versionedDefinition(version: string): NodeDefinition {
  return { ...freeformDefinition(), name: 'widget', version };
}

function makeAlgorithms(): AlgorithmRegistrySet {
  const algorithms = new AlgorithmRegistrySet();
  algorithms.layout.register('flow-overlay', 'v1', createFlowOverlayLayoutResolver(), layoutRegistrationMetadata('flow-overlay'));
  algorithms.relation.register('connect', 'v1', createConnectResolver(), registrationMetadata('relation', 'connect'));
  algorithms.temporal.register('timeline-dag', 'v1', createTimelineDagResolver(), registrationMetadata('temporal', 'timeline-dag'));
  algorithms.motion.register('fade-in', 'v1', createFadeInPreset(), registrationMetadata('motion', 'fade-in'));
  algorithms.style.register('default', '1', createDefaultStyleExpander(), registrationMetadata('style', 'default'));
  algorithms.defineSet({
    version: 'studio-default@2',
    selections: {
      layout: { 'flow-overlay': 'v1' },
      relation: { connect: 'v1' },
      temporal: { 'timeline-dag': 'v1' },
      motion: { 'fade-in': 'v1' },
      style: { default: '1' },
    },
  });
  return algorithms;
}

describe('determinism: registry ownership', () => {
  it('createNodeCompiler 之后注册新定义抛 DEFINITIONS_FROZEN', () => {
    const definitions = createDefaultDefinitionRegistry();
    createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        definitions,
      },
    });
    expect(definitions.isSealed()).toBe(true);

    let caught: unknown;
    try {
      definitions.register({ ...freeformDefinition(), name: 'late-widget' });
    } catch (error) {
      caught = error;
    }
    expect(caught).toBeInstanceOf(SceneError);
    expect((caught as SceneError).code).toBe('DEFINITIONS_FROZEN');
  });

  it('注册时复制并冻结定义：改原对象和改取出的对象都不影响结果', async () => {
    const definitions = new NodeDefinitionRegistry();
    const original = versionedDefinition('1');
    definitions.register(original);
    const stored = definitions.get('widget');
    expect(stored).not.toBe(original);
    expect(Object.isFrozen(stored)).toBe(true);
    expect(Object.isFrozen(stored.boundary.anchors)).toBe(true);

    original.boundary.anchors.push('nope');
    expect(() => {
      (stored.boundary.anchors as string[]).push('nope');
    }).toThrow(TypeError);
    expect(definitions.get('widget').boundary.anchors).toEqual(['left', 'right', 'top', 'bottom', 'center']);
  });

  it('算法值注册时冻结，改原对象不能让同版本产出漂移', async () => {
    const algorithms = makeAlgorithms();
    const preset = createFadeInPreset();
    algorithms.motion.register('fade-in', 'v2', preset, registrationMetadata('motion', 'fade-in'));
    algorithms.defineSet({
      version: 'audit@2',
      selections: {
        layout: { 'flow-overlay': 'v1' },
        relation: { connect: 'v1' },
        temporal: { 'timeline-dag': 'v1' },
        motion: { 'fade-in': 'v2' },
        style: { default: '1' },
      },
    });
    const frozen = algorithms.motion.get('fade-in', 'v2');
    expect(Object.isFrozen(frozen)).toBe(true);
    preset.compile = () => {
      throw new Error('mutated');
    };
    expect(() => {
      (frozen as { compile: unknown }).compile = () => undefined;
    }).toThrow(TypeError);
  });

  it('算法注册表在编译器中封存，之后 register 抛 ALGORITHMS_FROZEN', () => {
    const algorithms = makeAlgorithms();
    createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        algorithms,
      },
    });
    let caught: unknown;
    try {
      algorithms.relation.register('connect', 'v9', createConnectResolver(), registrationMetadata('relation', 'connect'));
    } catch (error) {
      caught = error;
    }
    expect(caught).toBeInstanceOf(RegistryError);
    expect((caught as RegistryError).code).toBe('ALGORITHMS_FROZEN');
  });

  it('编译器只暴露 compile，不泄漏 services/defaults', () => {
    const compiler = makeCompiler();
    expect('services' in compiler).toBe(false);
    expect('defaults' in compiler).toBe(false);
  });

  it('同一 compiler.compile 连续两次结果 deep equal', async () => {
    const compiler = makeCompiler();
    const first = await compiler.compile(DEMO_INTENT, BASE_CONTEXT);
    const second = await compiler.compile(DEMO_INTENT, BASE_CONTEXT);
    expect(first.ok).toBe(true);
    expect(second).toEqual(first);
    if (!first.ok || !second.ok) return;
    expect(artifactHash(second.artifact)).toBe(artifactHash(first.artifact));
  });

  it('产物固定为 ARTIFACT_PROTOCOL_VERSION，宿主选项无法覆盖', async () => {
    const compiler = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
      },
      defaults: {
        // @ts-expect-error protocolVersion 不是 CompilerDefaults 的字段。
        protocolVersion: '99',
      },
    });

    const result = await compiler.compile(DEMO_INTENT, BASE_CONTEXT);
    if (!result.ok) throw new Error(`expected ok, got ${result.errors.map((item) => item.code).join(', ')}`);
    expect(result.artifact.protocolVersion).toBe(ARTIFACT_PROTOCOL_VERSION);
  });
});
