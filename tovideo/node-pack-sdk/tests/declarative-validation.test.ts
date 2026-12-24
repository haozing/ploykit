import { describe, expect, it } from 'vitest';
import { createDefaultDefinitionRegistry } from 'semantic-node-compiler/algorithms';

import type { ComponentDeclaration } from '../src/index.js';
import { compileComponentDeclaration } from '../src/index.js';
import { createTestPackContext } from '../src/testing.js';

const context = createTestPackContext();
const ALGORITHM_SET = context.algorithms.getSet('studio-default@4');

type Mutable = Record<string, any>;

function minimal(): ComponentDeclaration {
  return {
    specVersion: '1',
    name: 'schema-probe',
    version: '1',
    component: {
      category: 'data',
      variants: { tones: ['default'], densities: ['normal'], orientations: ['auto'] },
      constraints: { minViewport: { width: 100, height: 80 } },
    },
    inputs: {
      properties: { text: { type: 'string', required: true } },
      additionalProperties: false,
    },
    template: {
      children: [{
        id: 'label',
        type: 'text',
        text: '$inputs.text',
        frame: { x: 0, y: 0, width: 'vw', height: 'vh' },
      }],
      timeline: { end: 30 },
    },
  };
}

function mutate(mutator: (draft: Mutable) => void): unknown {
  const draft = JSON.parse(JSON.stringify(minimal())) as Mutable;
  mutator(draft);
  return draft;
}

function codesOf(declaration: unknown): string[] {
  const result = compileComponentDeclaration(declaration, { algorithmSet: ALGORITHM_SET });
  return result.ok ? [] : result.errors.map((error) => error.code);
}

describe('declarative validation: input schemas', () => {
  it('accepts structured object and array schemas and registers with the core registry', () => {
    const declaration = mutate((draft) => {
      draft.inputs.properties = {
        text: { type: 'string', required: true, maxLength: 20 },
        rows: {
          type: 'array',
          minItems: 1,
          maxItems: 8,
          items: {
            type: 'object',
            additionalProperties: false,
            properties: {
              label: { type: 'string' },
              values: { type: 'array', maxItems: 4, items: { type: 'number' } },
            },
          },
        },
        meta: {
          type: 'object',
          additionalProperties: false,
          properties: { note: { type: 'string' } },
        },
      };
    });
    const result = compileComponentDeclaration(declaration, { algorithmSet: ALGORITHM_SET });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.definition.inputs.properties.rows?.maxItems).toBe(8);
    const registry = createDefaultDefinitionRegistry();
    expect(() => registry.register(result.definition)).not.toThrow();
  });

  it('rejects a null schema, unknown type and malformed scalar metadata', () => {
    expect(codesOf(mutate((draft) => { draft.inputs.properties = { bad: null }; }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => { draft.inputs.properties = { bad: { type: 'integer' } }; }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => { draft.inputs.properties = { bad: { type: 'string', required: 'yes' } }; }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => { draft.inputs.properties = { bad: { type: 'number', maxLength: -1 } }; }))).toContain('DECLARATION_FIELD_INVALID');
  });

  it('rejects object schemas without properties or closed additionalProperties', () => {
    expect(codesOf(mutate((draft) => {
      draft.inputs.properties = { meta: { type: 'object', additionalProperties: false } };
    }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => {
      draft.inputs.properties = { meta: { type: 'object', properties: {} } };
    }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => {
      draft.inputs.properties = { meta: { type: 'object', properties: {}, additionalProperties: true } };
    }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => {
      draft.inputs.properties = {
        meta: {
          type: 'object',
          additionalProperties: false,
          properties: { nested: { type: 'object' } },
        },
      };
    }))).toContain('DECLARATION_FIELD_INVALID');
  });

  it('rejects array schemas without items or bounded maxItems', () => {
    expect(codesOf(mutate((draft) => {
      draft.inputs.properties = { list: { type: 'array', maxItems: 4 } };
    }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => {
      draft.inputs.properties = { list: { type: 'array', items: { type: 'string' } } };
    }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => {
      draft.inputs.properties = { list: { type: 'array', items: { type: 'string' }, maxItems: 0 } };
    }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => {
      draft.inputs.properties = { list: { type: 'array', items: { type: 'string' }, maxItems: 257 } };
    }))).toContain('DECLARATION_BUDGET_EXCEEDED');
    expect(codesOf(mutate((draft) => {
      draft.inputs.properties = { list: { type: 'array', items: { type: 'string' }, maxItems: 4, minItems: 5 } };
    }))).toContain('DECLARATION_FIELD_INVALID');
  });

  it('rejects unresolved $ref-style unknown schema fields', () => {
    expect(codesOf(mutate((draft) => {
      draft.inputs.properties = { bad: { type: 'string', pattern: '^[a-z]+$' } };
    }))).toContain('DECLARATION_UNKNOWN_FIELD');
  });
});

describe('declarative validation: component metadata', () => {
  it('rejects a category outside the core vocabulary', () => {
    const codes = codesOf(mutate((draft) => { draft.component.category = 'widget'; }));
    expect(codes).toContain('DECLARATION_FIELD_INVALID');
  });

  it('rejects malformed variants, slots and constraints', () => {
    expect(codesOf(mutate((draft) => { draft.component.variants.tones = ['neon']; }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => { draft.component.variants.states = ['Bad State']; }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => { delete draft.component.variants; }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => { delete draft.component.constraints; }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => { draft.component.constraints.minViewport.width = 0; }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => { draft.component.constraints.maxInputItems = 300; }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => { draft.component.constraints.emptyInput = 'ignore'; }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => { draft.component.constraints.overflow = 'scroll'; }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => { draft.component.slots = { body: { accepts: 'string' } }; }))).toContain('DECLARATION_FIELD_INVALID');
    expect(codesOf(mutate((draft) => { draft.component.slots = { Body: { accepts: 'node' } }; }))).toContain('DECLARATION_FIELD_INVALID');
  });
});
