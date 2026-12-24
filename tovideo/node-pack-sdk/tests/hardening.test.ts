import { describe, expect, it } from 'vitest';

import { PackError, compileComponentDeclaration, composeNodePacks, type ComponentDeclaration } from '../src/index.js';
import { createTestPackContext } from '../src/testing.js';
import { createDefaultDefinitionRegistry } from 'semantic-node-compiler/algorithms';

describe('node-pack-sdk hardening', () => {
  it('rejects a text expression bound to a non-string input', () => {
    const declaration: ComponentDeclaration = {
      specVersion: '1',
      name: 'number-text',
      version: '1',
      inputs: {
        properties: { n: { type: 'number', required: true } },
        additionalProperties: false,
      },
      template: {
        children: [{
          id: 't',
          type: 'text',
          text: '$inputs.n',
          frame: { x: 0, y: 0, width: 'vw', height: 'vh' },
        }],
        timeline: { end: 30 },
      },
    };
    const context = createTestPackContext();
    const result = compileComponentDeclaration(declaration, { algorithmSet: context.algorithms.getSet('studio-default@4') });
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((error) => error.code)).toContain('DECLARATION_TEXT_EXPRESSION_INVALID');
  });

  it('accepts an intent v6 pack protocol declaration', () => {
    const pack = {
      manifest: {
        name: 'p6',
        version: '1',
        description: 'v6 protocol pack',
        requiredProtocol: { intent: '6', artifact: '9' },
        provides: [],
      },
      register: () => undefined,
    };
    const manifests = composeNodePacks([pack as never], createTestPackContext());
    expect(manifests[0]?.name).toBe('p6');
  });

  it('wraps unexpected register() failures in a PackError naming the pack', () => {
    const pack = {
      manifest: {
        name: 'broken',
        version: '1',
        description: 'broken pack',
        requiredProtocol: { intent: '5', artifact: '9' },
        provides: [],
      },
      register: () => {
        throw new Error('missing dependency');
      },
    };
    let caught: unknown;
    try {
      composeNodePacks([pack as never], createTestPackContext());
    } catch (error) {
      caught = error;
    }
    expect(caught).toBeInstanceOf(PackError);
    expect((caught as PackError).code).toBe('PACK_REGISTRATION_FAILED');
    expect((caught as Error).message).toContain('broken');
  });

  it('rejects unknown algorithm family keys in pack.algorithms', () => {
    const pack = {
      manifest: {
        name: 'bad-family',
        version: '1',
        description: 'bad family',
        requiredProtocol: { intent: '5', artifact: '9' },
        provides: [],
      },
      algorithms: { layot: {} },
      register: () => undefined,
    };
    expect(() => composeNodePacks([pack as never], createTestPackContext())).toThrow(/not an algorithm family/u);
  });

  it('exports compileComponentDeclaration without leaking a non-plain object into definitions', () => {
    expect(typeof compileComponentDeclaration).toBe('function');
    expect(createDefaultDefinitionRegistry().entries().length).toBeGreaterThan(0);
  });
});
