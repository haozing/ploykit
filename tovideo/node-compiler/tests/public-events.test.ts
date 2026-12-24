import { describe, expect, it } from 'vitest';

import {
  createDefaultDefinitionRegistry,
  type NodeDefinition,
  SceneError,
} from '../src/algorithms.js';
import { validateArtifact } from '../src/artifacts.js';
import { createNodeCompiler, selectPublicEvents, type NodeArtifact } from '../src/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT } from './helpers.js';

function stepperDefinition(events: string[] = ['enter', 'step.complete']): NodeDefinition {
  return {
    name: 'stepper',
    version: '1',
    description: 'Deterministic multi-event fixture.',
    accepts: { elements: ['rect'], relations: [], motions: ['fade-in'], instances: false },
    inputs: { properties: {}, additionalProperties: false },
    boundary: { anchors: ['center'], events },
    template: ({ instanceId }) => ({
      specVersion: '5',
      nodeId: instanceId,
      layout: { mode: 'free' },
      children: [{
        id: 'box',
        type: 'rect',
        frame: { x: 10, y: 10, width: 120, height: 60 },
        fill: 'accent',
        role: 'data',
      }],
      timeline: { windows: [{ id: 'step.complete', from: 5, until: 15 }], end: 20 },
    }),
  };
}

function patternedStepperDefinition(): NodeDefinition {
  return {
    name: 'patterned-stepper',
    version: '1',
    description: 'Declares a dynamic step.* namespace filled by its template.',
    accepts: { elements: ['rect'], relations: [], motions: ['fade-in'], instances: false },
    inputs: { properties: {}, additionalProperties: false },
    boundary: { anchors: ['center'], events: ['enter'], eventPatterns: ['step.*'] },
    template: ({ instanceId }) => ({
      specVersion: '5',
      nodeId: instanceId,
      layout: { mode: 'free' },
      children: [{
        id: 'box',
        type: 'rect',
        frame: { x: 10, y: 10, width: 120, height: 60 },
        fill: 'accent',
        role: 'data',
      }],
      timeline: {
        windows: [
          { id: 'step.first', from: 5, until: 15 },
          { id: 'step.second', from: 15, until: 25 },
        ],
        end: 30,
      },
    }),
  };
}

function compilerWith(definition: NodeDefinition) {
  const definitions = createDefaultDefinitionRegistry();
  definitions.register(definition);
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      definitions,
    },
  });
}

function parentIntent(): Record<string, unknown> {
  return {
    specVersion: '5',
    nodeId: 'parent',
    layout: { mode: 'free' },
    children: [{
      id: 'child',
      type: 'node-instance',
      definition: 'stepper',
      inputs: {},
      frame: { x: 80, y: 100, width: 280, height: 180 },
    }],
    motions: [{
      id: 'child-enter',
      preset: 'fade-in',
      target: 'child',
      after: ['child.step.complete'],
    }],
    timeline: { end: 30 },
  };
}

async function compileParent(definition: NodeDefinition = stepperDefinition()): Promise<NodeArtifact> {
  const result = await compilerWith(definition).compile(parentIntent(), BASE_CONTEXT);
  if (!result.ok) throw new Error(`expected ok, got ${result.errors.map((item) => `${item.code}:${item.path}`).join(', ')}`);
  return result.artifact;
}

describe('public events: definition declarations', () => {
  it('accepts enter/exit/emphasis/complete and step.<kebab-name>', () => {
    const definitions = createDefaultDefinitionRegistry();
    definitions.register(stepperDefinition(['enter', 'exit', 'emphasis', 'complete', 'step.first-step']));
    expect(definitions.get('stepper').boundary.events).toEqual([
      'enter', 'exit', 'emphasis', 'complete', 'step.first-step',
    ]);
  });

  it('rejects an invalid custom event name and a missing enter event', () => {
    const definitions = createDefaultDefinitionRegistry();
    expect(() => definitions.register(stepperDefinition(['enter', 'customEvent'])))
      .toThrow(SceneError);
    try {
      definitions.register(stepperDefinition(['enter', 'customEvent']));
    } catch (error) {
      expect(error).toBeInstanceOf(SceneError);
      expect((error as SceneError).code).toBe('INVALID_DEFINITION_BOUNDARY');
    }
    expect(() => definitions.register(stepperDefinition(['exit'])))
      .toThrow(SceneError);
  });

  it('publishes only declared and available event windows', () => {
    const selected = selectPublicEvents(
      ['enter', 'step.complete'],
      {
        enter: { start: 0, end: 18 },
        'step.complete': { start: 18, end: 18 },
        'step.private': { start: 20, end: 21 },
      },
    );
    expect(selected).toEqual({
      enter: { start: 0, end: 18 },
      'step.complete': { start: 18, end: 18 },
    });
    expect(selected['step.private']).toBeUndefined();
  });
});

describe('public events: compiled boundaries', () => {
  it('publishes the child step window to the parent and resolves it in a motion', async () => {
    const artifact = await compileParent();
    const boundary = artifact.scene.instances[0]?.boundary;
    expect(boundary?.events.enter).toBeDefined();
    expect(boundary?.events['step.complete']).toEqual({ start: 5, end: 15 });
    // The parent sees only the public boundary, never the child's element.
    expect(artifact.scene.elements.map((element) => element.id)).not.toContain('box');
    expect(artifact.scene.instances[0]?.boundaryHash).toMatch(/^[0-9a-f]{64}$/u);
  });

  it('keeps the parent boundary limited to its own declared events', async () => {
    const artifact = await compileParent();
    expect(artifact.boundary.events).toEqual({ enter: artifact.boundary.events.enter });
  });

  it('rejects an event window outside the frame domain at artifact validation', async () => {
    const artifact = JSON.parse(JSON.stringify(await compileParent())) as NodeArtifact;
    artifact.boundary.events.enter = {
      start: 0,
      end: artifact.temporal.frameCount + 1,
    };
    expect(validateArtifact(artifact).map((item) => item.code))
      .toContain('ARTIFACT_BOUNDARY_EVENT_INVALID');
  });

  it('reports a temporal cycle created by two mutually dependent motion events', async () => {
    const result = await compilerWith(stepperDefinition()).compile({
      specVersion: '5',
      nodeId: 'cycle-events',
      layout: { mode: 'free' },
      children: [
        { id: 'a', type: 'rect', frame: { x: 10, y: 10, width: 100, height: 60 }, fill: 'accent' },
        { id: 'b', type: 'rect', frame: { x: 300, y: 10, width: 100, height: 60 }, fill: 'surface' },
      ],
      motions: [
        { id: 'a', preset: 'fade-in', target: 'a', after: ['b.enter'] },
        { id: 'b', preset: 'fade-in', target: 'b', after: ['a.enter'] },
      ],
      timeline: { end: 30 },
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('TEMPORAL_CYCLE');
    }
  });

  it('does not publish a step event the definition did not declare', async () => {
    const result = await compilerWith(stepperDefinition(['enter'])).compile(parentIntent(), BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('UNKNOWN_REFERENCE');
    }
  });
});

describe('public events: eventPatterns', () => {
  function patternedParent(stepRef: string): Record<string, unknown> {
    return {
      specVersion: '5',
      nodeId: 'patterned-parent',
      layout: { mode: 'free' },
      children: [
        {
          id: 'child',
          type: 'node-instance',
          definition: 'patterned-stepper',
          inputs: {},
          frame: { x: 80, y: 100, width: 280, height: 180 },
        },
        { id: 'box', type: 'rect', frame: { x: 600, y: 100, width: 120, height: 80 }, fill: 'accent' },
      ],
      motions: [{ id: 'next', preset: 'fade-in', target: 'box', after: [stepRef] }],
      timeline: { end: 60 },
    };
  }

  it('publishes template windows that match a declared eventPatterns namespace', async () => {
    const result = await compilerWith(patternedStepperDefinition()).compile(patternedParent('child.step.first'), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const boundary = result.artifact.scene.instances[0]?.boundary;
    expect(boundary?.events['step.first']).toEqual({ start: 5, end: 15 });
    expect(boundary?.events['step.second']).toEqual({ start: 15, end: 25 });
    const track = result.artifact.motion.tracks.find((candidate) => candidate.target === 'box.opacity');
    expect(track?.keys[0]?.frame).toBe(15);
  });

  it('maps a wildcard subscription to the span of the matching published events', async () => {
    const result = await compilerWith(patternedStepperDefinition()).compile(patternedParent('child.step.*'), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const track = result.artifact.motion.tracks.find((candidate) => candidate.target === 'box.opacity');
    expect(track?.keys[0]?.frame).toBe(25);
  });

  it('rejects a pattern-matching event the template never published', async () => {
    const result = await compilerWith(patternedStepperDefinition()).compile(patternedParent('child.step.third'), BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    const failure = result.errors.find((item) => item.code === 'UNKNOWN_REFERENCE');
    expect(failure).toBeDefined();
    expect(failure?.ref).toContain('step.third');
  });
});
