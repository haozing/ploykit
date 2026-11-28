import { describe, expect, it } from 'vitest';

import {
  NodeDefinitionRegistry,
  type NodeDefinition,
  type NodeSpec,
  type Outcome,
} from '../src/algorithms.js';
import { compileIntent } from '../src/semantic/compile-intent.js';

/**
 * Task 1 (component-system plan): recursive structured Props under Intent v6.
 *
 * The language stays closed: objects must declare properties and
 * `additionalProperties:false`; arrays stay bounded; total schema size and
 * nesting depth are capped. Structured inputs are a v6-only surface, so a v5
 * intent naming a structured definition must fail loudly instead of silently
 * extending the old language.
 */

const STYLE_VERSIONS = { default: '1' } as const;

function objectSchema(properties: Record<string, any>, required: string[] = []): any {
  return {
    type: 'object',
    properties: Object.fromEntries(
      Object.entries(properties).map(([key, value]) => [key, required.includes(key) ? { required: true, ...value } : value]),
    ),
    additionalProperties: false,
  };
}

function operationDemoDefinition(): NodeDefinition {
  return {
    name: 'operation-demo',
    version: '1',
    description: 'Structured operations fixture for v6 input validation.',
    accepts: { elements: [], relations: [], motions: [], instances: false },
    inputs: {
      properties: {
        operations: {
          type: 'array',
          required: true,
          minItems: 1,
          maxItems: 3,
          items: objectSchema({
            kind: { type: 'string', enum: ['click', 'type', 'scroll'] },
            target: objectSchema({
              x: { type: 'number', minimum: 0, maximum: 1 },
              y: { type: 'number', minimum: 0, maximum: 1 },
            }, ['x', 'y']),
          }, ['kind', 'target']),
        },
      },
      additionalProperties: false,
    },
    boundary: { anchors: ['center'], events: ['enter'] },
  };
}

function registry(definition: NodeDefinition = operationDemoDefinition()): NodeDefinitionRegistry {
  const definitions = new NodeDefinitionRegistry();
  definitions.register(definition);
  return definitions;
}

function compile(intent: unknown, definitions = registry()): Outcome<NodeSpec> {
  return compileIntent({
    intent,
    definitions,
    defaultDefinition: 'operation-demo',
    defaultStyleName: 'default',
    styleVersions: STYLE_VERSIONS,
    defaultMotionMood: 'normal',
  });
}

function codes(outcome: Outcome<NodeSpec>): string[] {
  return outcome.diagnostics.map((item) => item.code);
}

const VALID_OPERATION = {
  kind: 'click',
  target: { x: 0.25, y: 0.75 },
};

describe('structured inputs: registration bounds', () => {
  it('registers a bounded recursive object schema', () => {
    expect(() => registry()).not.toThrow();
  });

  it('rejects an object without additionalProperties:false', () => {
    const definition = operationDemoDefinition();
    (definition.inputs.properties.operations as any).items.additionalProperties = true;
    expect(() => registry(definition)).toThrow(/additionalProperties:false/u);
  });

  it('rejects nesting deeper than 8', () => {
    let schema: any = { type: 'string' };
    for (let depth = 0; depth < 9; depth += 1) {
      schema = objectSchema({ inner: schema }, ['inner']);
    }
    const definition = operationDemoDefinition();
    definition.inputs.properties.operations = {
      type: 'array', required: true, minItems: 1, maxItems: 2,
      items: schema,
    };
    expect(() => registry(definition)).toThrow(/depth/u);
  });

  it('rejects more than 64 object properties', () => {
    const properties: Record<string, any> = {};
    for (let index = 0; index < 65; index += 1) properties[`p${index}`] = { type: 'string' };
    const definition = operationDemoDefinition();
    definition.inputs.properties.operations = {
      type: 'array', required: true, minItems: 1, maxItems: 2,
      items: { type: 'object', properties, additionalProperties: false },
    };
    expect(() => registry(definition)).toThrow(/64/u);
  });

  it('rejects an array maxItems above 256', () => {
    const definition = operationDemoDefinition();
    (definition.inputs.properties.operations as any).maxItems = 257;
    expect(() => registry(definition)).toThrow(/maxItems/u);
  });
});

describe('structured inputs: runtime validation (Intent v6)', () => {
  it('accepts a nested object array under v6', () => {
    const outcome = compile({
      specVersion: '6',
      nodeId: 'structured-ok',
      definition: 'operation-demo',
      inputs: { operations: [VALID_OPERATION] },
    });
    expect(outcome.ok).toBe(true);
  });

  it('reports the exact path of an undeclared nested field', () => {
    const outcome = compile({
      specVersion: '6',
      nodeId: 'structured-extra',
      definition: 'operation-demo',
      inputs: {
        operations: [{ ...VALID_OPERATION, target: { ...VALID_OPERATION.target, extra: true } }],
      },
    });
    expect(outcome.ok).toBe(false);
    expect(outcome.diagnostics.map((item) => item.code)).toContain('DEFINITION_UNKNOWN_INPUT');
    expect(outcome.diagnostics.map((item) => item.path)).toContain('$.inputs.operations[0].target.extra');
  });

  it('reports a missing required nested field', () => {
    const outcome = compile({
      specVersion: '6',
      nodeId: 'structured-missing',
      definition: 'operation-demo',
      inputs: { operations: [{ kind: 'click', target: { x: 0.5 } }] },
    });
    expect(outcome.ok).toBe(false);
    expect(outcome.diagnostics.map((item) => item.path)).toContain('$.inputs.operations[0].target.y');
    expect(codes(outcome)).toContain('DEFINITION_MISSING_INPUT');
  });

  it('rejects an invalid nested enum and out-of-range number', () => {
    const outcome = compile({
      specVersion: '6',
      nodeId: 'structured-invalid',
      definition: 'operation-demo',
      inputs: { operations: [{ kind: 'teleport', target: { x: 1.5, y: 0.2 } }] },
    });
    expect(outcome.ok).toBe(false);
    expect(codes(outcome)).toContain('DEFINITION_INPUT_ENUM');
    expect(codes(outcome)).toContain('DEFINITION_INPUT_RANGE');
    expect(outcome.diagnostics.map((item) => item.path)).toEqual(
      expect.arrayContaining(['$.inputs.operations[0].kind', '$.inputs.operations[0].target.x']),
    );
  });

  it('enforces array arity on structured inputs', () => {
    const outcome = compile({
      specVersion: '6',
      nodeId: 'structured-arity',
      definition: 'operation-demo',
      inputs: { operations: [] },
    });
    expect(outcome.ok).toBe(false);
    expect(codes(outcome)).toContain('DEFINITION_INPUT_ARITY');
    expect(outcome.diagnostics.map((item) => item.path)).toContain('$.inputs.operations');
  });

  it('rejects structured inputs in a v5 intent instead of silently extending v5', () => {
    const outcome = compile({
      specVersion: '5',
      nodeId: 'structured-v5',
      definition: 'operation-demo',
      inputs: { operations: [VALID_OPERATION] },
    });
    expect(outcome.ok).toBe(false);
    expect(codes(outcome)).toContain('DEFINITION_INPUT_VERSION');
    expect(outcome.diagnostics.map((item) => item.path)).toContain('$.inputs.operations');
  });
});
