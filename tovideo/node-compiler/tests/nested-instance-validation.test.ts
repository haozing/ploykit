import { describe, expect, it } from 'vitest';

import type { NodeIntent } from '../src/index.js';
import { BASE_CONTEXT, makeCompiler } from './helpers.js';

function groupedInstance(definition: string, inputs: Record<string, unknown>): NodeIntent {
  return {
    specVersion: '5',
    nodeId: 'grouped-instance',
    layout: { mode: 'flow', direction: 'column', padding: 24 },
    children: [{
      id: 'g',
      type: 'group',
      layout: { direction: 'row', padding: 8 },
      children: [{
        id: 'nested',
        type: 'node-instance',
        definition,
        inputs,
        size: { width: 200, height: 120 },
      }],
    }],
    timeline: { end: 30 },
  } as unknown as NodeIntent;
}

describe('semantic: node-instance validation inside groups', () => {
  it('rejects an unregistered definition nested in a group with its exact path', async () => {
    const result = await makeCompiler().compile(groupedInstance('no-such-definition-xyz', {}), BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    const failure = result.errors.find((item) => item.code === 'DEFINITION_NOT_FOUND');
    expect(failure).toBeDefined();
    expect(failure?.path).toBe('$.children[0].children[0].definition');
  });

  it('rejects missing, unknown and wrongly typed inputs on a nested instance', async () => {
    const missing = await makeCompiler().compile(groupedInstance('card', {}), BASE_CONTEXT);
    expect(missing.ok).toBe(false);
    if (!missing.ok) {
      const issue = missing.errors.find((item) => item.code === 'DEFINITION_MISSING_INPUT');
      expect(issue?.path).toBe('$.children[0].children[0].inputs.title');
    }

    const unknown = await makeCompiler().compile(groupedInstance('card', { title: 'ok', duraton: 5 }), BASE_CONTEXT);
    expect(unknown.ok).toBe(false);
    if (!unknown.ok) {
      const issue = unknown.errors.find((item) => item.code === 'DEFINITION_UNKNOWN_INPUT');
      expect(issue?.path).toBe('$.children[0].children[0].inputs.duraton');
    }

    const wrongType = await makeCompiler().compile(groupedInstance('card', { title: 123 }), BASE_CONTEXT);
    expect(wrongType.ok).toBe(false);
    if (!wrongType.ok) {
      const issue = wrongType.errors.find((item) => item.code === 'DEFINITION_INPUT_TYPE');
      expect(issue?.path).toBe('$.children[0].children[0].inputs.title');
    }
  });

  it('compiles a valid nested instance and places its child bundle', async () => {
    const result = await makeCompiler().compile(
      groupedInstance('card', { title: 'Nested card' }),
      BASE_CONTEXT,
    );
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.scene.instances).toHaveLength(1);
    expect(result.children).toHaveLength(1);
  });
});
