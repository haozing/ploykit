import { describe, expect, it } from 'vitest';

import { composeNodePacks } from '../src/index.js';
import { createTestPackContext } from '../src/testing.js';
import {
  declaration,
  registerDefinition,
  testDefinition,
  testPack,
  testShape,
} from './helpers.js';

describe('composeNodePacks: protocol versions', () => {
  it('rejects a pack requiring an older Intent version', () => {
    const context = createTestPackContext();
    const pack = testPack('old-intent', {
      requiredProtocol: { intent: '4', artifact: '9' },
    });

    expect(() => composeNodePacks([pack], context)).toThrow('PACK_PROTOCOL_MISMATCH');
  });

  it('rejects a pack requiring an older Artifact version', () => {
    const context = createTestPackContext();
    const pack = testPack('old-artifact', {
      requiredProtocol: { intent: '5', artifact: '7' },
    });

    expect(() => composeNodePacks([pack], context)).toThrow('PACK_PROTOCOL_MISMATCH');
  });
});

describe('composeNodePacks: declaration consistency', () => {
  it('rejects a declaration the pack never registered', () => {
    const context = createTestPackContext();
    const pack = testPack('declares-ghost', {
      provides: [declaration('definition', 'ghost')],
    });

    expect(() => composeNodePacks([pack], context)).toThrow('PACK_DECLARATION_MISSING');
  });

  it('rejects a registration the pack never declared', () => {
    const context = createTestPackContext();
    const pack = testPack('undeclared', {
      register: registerDefinition('extra-definition'),
    });

    expect(() => composeNodePacks([pack], context)).toThrow('PACK_UNDECLARED_REGISTRATION');
  });

  it('rejects the same semantic name in the same family across packs', () => {
    const context = createTestPackContext();
    const first = testPack('first', {
      provides: [declaration('definition', 'shared')],
      register: registerDefinition('shared'),
    });
    const second = testPack('second', {
      provides: [declaration('definition', 'shared')],
      register: registerDefinition('shared'),
    });

    expect(() => composeNodePacks([first, second], context)).toThrow('PACK_SEMANTIC_DUPLICATE');
  });

  it('allows the same name in different families', () => {
    const context = createTestPackContext();
    const definitionsPack = testPack('definitions-pack', {
      provides: [declaration('definition', 'shared')],
      register: registerDefinition('shared'),
    });
    const shapesPack = testPack('shapes-pack', {
      provides: [declaration('shape', 'shared')],
      register(registerContext) {
        registerContext.shapes.register(testShape('shared'));
      },
    });

    const manifests = composeNodePacks([definitionsPack, shapesPack], context);

    expect(manifests).toHaveLength(2);
    expect(context.definitions.has('shared')).toBe(true);
    expect(context.shapes.has('shared')).toBe(true);
  });

  it('rejects a duplicate declaration inside one pack', () => {
    const context = createTestPackContext();
    const pack = testPack('double-declare', {
      provides: [
        declaration('definition', 'twice'),
        declaration('definition', 'twice'),
      ],
      register: registerDefinition('twice'),
    });

    expect(() => composeNodePacks([pack], context)).toThrow('PACK_SEMANTIC_DUPLICATE');
  });
});

describe('composeNodePacks: manifests', () => {
  it('returns frozen, JSON-safe manifests that survive a real round trip', () => {
    const context = createTestPackContext();
    const pack = testPack('json-pack', {
      provides: [declaration('definition', 'json-definition')],
      register: registerDefinition('json-definition'),
    });

    const manifests = composeNodePacks([pack], context);
    const [manifest] = manifests;
    if (manifest === undefined) throw new Error('expected one manifest');

    expect(JSON.parse(JSON.stringify(manifest))).toEqual(manifest);
    expect(JSON.parse(JSON.stringify(manifests))).toEqual(manifests);
    expect(Object.isFrozen(manifests)).toBe(true);
    expect(Object.isFrozen(manifest)).toBe(true);
    expect(Object.isFrozen(manifest.provides)).toBe(true);
    expect(Object.isFrozen(manifest.provides[0])).toBe(true);
    expect(Object.isFrozen(manifest.requiredProtocol)).toBe(true);
    expect(manifest.requiredProtocol).toEqual({ intent: '5', artifact: '9' });
  });

  it('does not let a pack mutate the returned manifest', () => {
    const context = createTestPackContext();
    const pack = testPack('copy-pack', {
      provides: [declaration('definition', 'copy-definition')],
      register: registerDefinition('copy-definition'),
    });
    const original = pack.manifest.provides[0];

    const [manifest] = composeNodePacks([pack], context);
    if (manifest === undefined) throw new Error('expected one manifest');

    expect(manifest.provides[0]).not.toBe(original);
    (pack.manifest.provides as unknown as unknown[]).push({});
    expect(manifest.provides).toHaveLength(1);
  });

  it('rejects a manifest that is not JSON-safe', () => {
    const context = createTestPackContext();
    const pack = testPack('unsafe', {
      provides: [declaration('definition', 'unsafe')],
      register(registerContext) {
        registerContext.definitions.register(testDefinition('unsafe'));
      },
    });
    (pack.manifest as unknown as Record<string, unknown>).callback = () => undefined;

    expect(() => composeNodePacks([pack], context)).toThrow('PACK_MANIFEST_INVALID');
  });
});
